package core

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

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
	err = store.query(ctx, now.Add(-time.Hour), now.Add(time.Hour), func(event usageEvent) error {
		events = append(events, event)
		return nil
	})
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
	if err = reopened.query(ctx, time.Time{}, now.Add(time.Hour), func(event usageEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("persisted events = %d, want 2", len(events))
	}
}

func TestEventFromUsageDoesNotPersistSensitiveFields(t *testing.T) {
	record := usageRecord{
		APIKey: "secret-client-key", AuthID: "codex-user.json", RequestedAt: time.Now(),
		Failure: usageFailure{StatusCode: 401, Body: "upstream body with token"},
		Detail:  usageDetail{InputTokens: 10, OutputTokens: 5},
	}
	event := eventFromUsage(record)
	if event.AuthID != "codex-user.json" || event.FailureStatusCode != 401 {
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
