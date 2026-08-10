package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

type fakeQuotaHost struct {
	t           *testing.T
	callbackID  string
	accessToken string
}

func (f *fakeQuotaHost) Call(method string, request any, response any) error {
	f.t.Helper()
	switch method {
	case methodHostAuthList:
		*response.(*hostAuthListResponse) = hostAuthListResponse{Files: []hostAuthFileEntry{{
			ID: "/auth/codex-key-user@example.com-plus.json", AuthIndex: "auth-index-1",
			Name: "codex-key-user@example.com-plus.json", Provider: "codex",
		}}}
	case methodHostAuthGet:
		document, _ := json.Marshal(map[string]any{"access_token": f.accessToken, "account_id": "account-1", "type": "codex"})
		*response.(*hostAuthGetResponse) = hostAuthGetResponse{AuthIndex: "auth-index-1", Name: "codex-key-user@example.com-plus.json", JSON: document}
	case methodHostHTTPDo:
		payload := request.(map[string]any)
		if payload["host_callback_id"] != f.callbackID {
			f.t.Fatalf("host callback id = %#v", payload["host_callback_id"])
		}
		headers := payload["headers"].(http.Header)
		if headers.Get("Authorization") != "Bearer "+f.accessToken || headers.Get("Chatgpt-Account-Id") != "account-1" {
			f.t.Fatalf("quota headers = %#v", headers)
		}
		*response.(*hostHTTPResponse) = hostHTTPResponse{StatusCode: http.StatusOK, Body: []byte(`{
  "rate_limit":{"primary_window":{"used_percent":12,"limit_window_seconds":18000,"reset_at":1786442400}}
}`)}
	default:
		f.t.Fatalf("unexpected host method %q", method)
	}
	return nil
}

func TestParseCodexQuotaSnapshotIncludesMainAndAdditionalWindows(t *testing.T) {
	observed := time.Date(2026, 8, 11, 10, 0, 0, 0, time.UTC)
	raw := []byte(`{
  "rate_limit":{"primary_window":{"used_percent":23,"limit_window_seconds":18000,"reset_at":1786442400}},
  "code_review_rate_limit":{"secondary_window":{"used_percent":5,"limit_window_seconds":604800,"reset_at":1787047200}},
  "additional_rate_limits":[{"metered_feature":"codex_bengalfox","rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":604800,"reset_at":1787047300}}}]
}`)
	snapshot, err := parseCodexQuotaSnapshot(raw, observed)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Windows) != 3 {
		t.Fatalf("windows = %+v", snapshot.Windows)
	}
	wantIDs := []string{"additional-codex-bengalfox.primary", "code-review.secondary", "codex.primary"}
	for index, want := range wantIDs {
		if snapshot.Windows[index].ID != want {
			t.Fatalf("window[%d].ID = %q, want %q", index, snapshot.Windows[index].ID, want)
		}
	}
	if snapshot.Windows[2].UsedPercent == nil || *snapshot.Windows[2].UsedPercent != 23 {
		t.Fatalf("used percent = %+v", snapshot.Windows[2].UsedPercent)
	}
}

func TestDetectQuotaResetBoundariesDistinguishesScheduledAndEarlyReset(t *testing.T) {
	oldReset := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	previous := quotaSnapshot{
		ObservedAt: oldReset.Add(-time.Hour),
		Windows:    []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: oldReset, WindowSeconds: 18000}},
	}
	scheduled := quotaSnapshot{
		ObservedAt: oldReset.Add(time.Minute),
		Windows:    []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: oldReset.Add(5 * time.Hour), WindowSeconds: 18000}},
	}
	boundaries := detectQuotaResetBoundaries(previous, scheduled, time.Minute)
	if len(boundaries) != 1 || boundaries[0].Source != cycleResetScheduled || !boundaries[0].At.Equal(oldReset) {
		t.Fatalf("scheduled boundaries = %+v", boundaries)
	}
	earlyObserved := oldReset.Add(-30 * time.Minute)
	early := quotaSnapshot{
		ObservedAt: earlyObserved,
		Windows:    []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: earlyObserved.Add(5 * time.Hour), WindowSeconds: 18000}},
	}
	boundaries = detectQuotaResetBoundaries(previous, early, time.Minute)
	if len(boundaries) != 1 || boundaries[0].Source != cycleResetEarly || !boundaries[0].At.Equal(earlyObserved) {
		t.Fatalf("early boundaries = %+v", boundaries)
	}
}

func TestDetectQuotaResetBoundariesIgnoresUnchangedWindow(t *testing.T) {
	reset := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	previous := quotaSnapshot{ObservedAt: reset.Add(-time.Hour), Windows: []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: reset}}}
	current := quotaSnapshot{ObservedAt: reset.Add(-30 * time.Minute), Windows: []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: reset.Add(10 * time.Second)}}}
	if got := detectQuotaResetBoundaries(previous, current, time.Minute); len(got) != 0 {
		t.Fatalf("boundaries = %+v, want none", got)
	}
}

func TestDetectQuotaResetBoundariesUsesRemainingUsageDrop(t *testing.T) {
	reset := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	before, after := 73.0, 2.0
	previous := quotaSnapshot{
		ObservedAt: reset.Add(-time.Hour),
		Windows:    []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: reset, UsedPercent: &before}},
	}
	observed := reset.Add(-30 * time.Minute)
	current := quotaSnapshot{
		ObservedAt: observed,
		Windows:    []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: reset, UsedPercent: &after}},
	}
	boundaries := detectQuotaResetBoundaries(previous, current, time.Minute)
	if len(boundaries) != 1 || boundaries[0].Source != cycleResetEarly || !boundaries[0].At.Equal(observed) {
		t.Fatalf("boundaries = %+v", boundaries)
	}
}

func TestQuotaMonitorPollCreatesCycleWithoutPersistingAccessToken(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	host := &fakeQuotaHost{t: t, callbackID: "callback-1", accessToken: "secret-access-token-for-test"}
	monitor := &quotaMonitor{
		client: host, store: store, pollInterval: time.Minute,
		status: quotaMonitorStatus{Enabled: true, Provider: "codex", PollIntervalSeconds: 60},
	}
	if err = monitor.poll(host.callbackID, time.Date(2026, 8, 11, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	cycles, err := store.listCycles()
	if err != nil {
		t.Fatal(err)
	}
	if len(cycles) != 1 || cycles[0].AuthIndex != "auth-index-1" {
		t.Fatalf("cycles = %+v", cycles)
	}
	raw, err := os.ReadFile(cfg.DataFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(host.accessToken)) {
		t.Fatal("BoltDB persisted the Codex access token")
	}
}
