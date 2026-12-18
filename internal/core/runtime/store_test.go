package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestRejectLegacyStore(t *testing.T) {
	cfg := testConfig(t)
	db, err := bolt.Open(cfg.DataFile, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		_, createErr := tx.CreateBucket(usageEventsBucket)
		return createErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err := openUsageStore(cfg); err == nil {
		store.close()
		t.Fatal("opened unsanitized legacy database")
	}
}

func TestUsageStorePersistsAndFiltersEvents(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	store.enqueue(usageEvent{AuthID: "a.json", Model: "gpt-5.6", RequestedAt: now.Add(-2 * time.Hour), TotalTokens: 100})
	store.enqueue(usageEvent{AuthID: "b.json", Model: "gpt-5.6", RequestedAt: now, TotalTokens: 200})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var events []usageEvent
	err = store.query(ctx, now.Add(-time.Hour), now.Add(time.Hour), func(event usageEvent) error { events = append(events, event); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].AuthID != "b.json" {
		t.Fatalf("events = %+v", events)
	}
	store.close()
	reopened, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	events = nil
	if err = reopened.query(ctx, time.Time{}, now.Add(time.Hour), func(event usageEvent) error { events = append(events, event); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("persisted events = %d, want 2", len(events))
	}
}

func TestEventFromUsageDoesNotPersistSensitiveFields(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var record usageRecord
	if err = json.Unmarshal([]byte(`{"APIKey":"secret-client","Source":"secret-provider","AuthID":"secret-email","AuthIndex":"secret-index","TraceID":"secret-trace","Failure":{"StatusCode":401,"Body":"secret-body"},"Detail":{"InputTokens":10,"OutputTokens":5}}`), &record); err != nil {
		t.Fatal(err)
	}
	event := store.eventFromUsage(record)
	store.enqueue(event)
	if err = store.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.close()
	data, err := os.ReadFile(cfg.DataFile)
	if err != nil || bytes.Contains(data, []byte("secret-")) {
		t.Fatal("private data persisted or database unavailable")
	}
	reopened, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	if event.AuthID == "" || event.AuthID != reopened.pseudonym("acct", "secret-email") || event.FailureStatusCode != 401 {
		t.Fatalf("event = %+v", event)
	}
	if event.TotalTokens != 15 {
		t.Fatalf("total tokens = %d, want 15", event.TotalTokens)
	}
}

func testConfig(t *testing.T) pluginConfig {
	t.Helper()
	cfg := defaultConfig()
	cfg.DataFile = filepath.Join(t.TempDir(), "usage.db")
	cfg.QueueSize = 128
	cfg.FlushIntervalSeconds = 1
	cfg.RetentionDays = 0
	cfg.Pricing.AutoSync = false
	cfg.Pricing.CacheFile = filepath.Join(t.TempDir(), "prices.json")
	return cfg
}
