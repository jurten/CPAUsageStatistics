package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type queueQuotaHost struct {
	t          *testing.T
	callbackID string
}

type authStatusHost struct{}

func (authStatusHost) Call(method string, _ any, response any) error {
	if method != methodHostAuthList {
		return errors.New("unexpected method")
	}
	*response.(*hostAuthListResponse) = hostAuthListResponse{Files: []hostAuthFileEntry{
		{ID: "auth-enabled", AuthIndex: "index-enabled", Name: "codex-key-enabled@example.com-plus.json", Provider: "codex"},
		{ID: "auth-disabled", AuthIndex: "index-disabled", Name: "codex-key-disabled@example.com-plus.json", Provider: "codex", Disabled: true},
	}}
	return nil
}

func (f *queueQuotaHost) Call(method string, request any, response any) error {
	f.t.Helper()
	switch method {
	case methodHostAuthList:
		*response.(*hostAuthListResponse) = hostAuthListResponse{Files: []hostAuthFileEntry{
			{ID: "auth-failed", AuthIndex: "auth-failed", Name: "codex-key-failed@example.com-plus.json", Provider: "codex"},
			{ID: "auth-ok", AuthIndex: "auth-ok", Name: "codex-key-ok@example.com-plus.json", Provider: "codex"},
		}}
	case methodHostAuthGet:
		authIndex := request.(map[string]any)["auth_index"].(string)
		if authIndex == "auth-failed" {
			return errors.New("simulated auth failure")
		}
		document, _ := json.Marshal(map[string]any{"access_token": "queue-token", "account_id": "queue-account", "type": "codex"})
		*response.(*hostAuthGetResponse) = hostAuthGetResponse{AuthIndex: authIndex, Name: "codex-key-ok@example.com-plus.json", JSON: document}
	case methodHostHTTPDo:
		payload := request.(map[string]any)
		if payload["host_callback_id"] != f.callbackID {
			f.t.Fatalf("host callback id = %#v", payload["host_callback_id"])
		}
		*response.(*hostHTTPResponse) = hostHTTPResponse{StatusCode: http.StatusOK, Body: []byte(`{"rate_limit":{"primary_window":{"used_percent":12,"limit_window_seconds":18000,"reset_at":1786442400}}}`)}
	default:
		f.t.Fatalf("unexpected host method %q", method)
	}
	return nil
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

func TestParseCodexQuotaSnapshotReadsCLIProxyWindowMinutes(t *testing.T) {
	observed := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	raw := []byte(`{
  "rate_limit":{
    "primary_window":{"used_percent":19,"window_minutes":10080,"reset_after_seconds":3600},
    "secondary_window":{"used_percent":7,"window_minutes":300,"reset_after_seconds":1200}
  }
}`)
	snapshot, err := parseCodexQuotaSnapshot(raw, observed)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Windows) != 2 {
		t.Fatalf("windows = %+v", snapshot.Windows)
	}
	if snapshot.Windows[0].ID != "codex.primary" || snapshot.Windows[0].WindowSeconds != quotaWeeklySeconds {
		t.Fatalf("primary window = %+v", snapshot.Windows[0])
	}
	if snapshot.Windows[1].ID != "codex.secondary" || snapshot.Windows[1].WindowSeconds != quotaFiveHourSeconds {
		t.Fatalf("secondary window = %+v", snapshot.Windows[1])
	}
	if !snapshot.Windows[0].ResetAt.Equal(observed.Add(time.Hour)) || !snapshot.Windows[1].ResetAt.Equal(observed.Add(20*time.Minute)) {
		t.Fatalf("reset times = %+v", snapshot.Windows)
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
	if len(cycles) != 1 || cycles[0].AuthIndex != store.pseudonym("idx", "auth-index-1") {
		t.Fatalf("cycles = %+v", cycles)
	}
	raw, err := os.ReadFile(cfg.DataFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{host.accessToken, "user@example.com", "auth-index-1"} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatal("BoltDB persisted a private account field")
		}
	}
}

func TestQuotaUsagePercentPrefersFiveHourWindowByDuration(t *testing.T) {
	weekly, fiveHour := 41.0, 8.0
	used, source := quotaUsagePercent(quotaSnapshot{Windows: []quotaWindowSnapshot{
		{ID: "codex.primary", UsedPercent: &weekly, WindowSeconds: quotaWeeklySeconds},
		{ID: "codex.secondary", UsedPercent: &fiveHour, WindowSeconds: quotaFiveHourSeconds},
	}})
	if used == nil || *used != fiveHour || source != "codex.secondary" {
		t.Fatalf("used=%v source=%q", used, source)
	}
}

func TestQuotaWindowStatusesClassifyReversedMainWindowsByDuration(t *testing.T) {
	fiveHour, weekly := 37.5, 12.25
	reset := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	windows := quotaWindowStatuses(quotaSnapshot{Windows: []quotaWindowSnapshot{
		{ID: "codex.primary", UsedPercent: &weekly, ResetAt: reset, WindowSeconds: quotaWeeklySeconds},
		{ID: "codex.secondary", UsedPercent: &fiveHour, ResetAt: reset, WindowSeconds: quotaFiveHourSeconds},
	}})
	if len(windows) != 2 || windows[0].Label != "5h" || windows[1].Label != "Weekly" {
		t.Fatalf("windows = %+v", windows)
	}
	if windows[0].ID != "codex.secondary" || windows[1].ID != "codex.primary" {
		t.Fatalf("window sources = %+v", windows)
	}
	if windows[0].UsedPercent == nil || *windows[0].UsedPercent != fiveHour || windows[1].UsedPercent == nil || *windows[1].UsedPercent != weekly {
		t.Fatalf("window percentages = %+v", windows)
	}
}

func TestQuotaWindowStatusesUseAdditionalWindowsAsFallback(t *testing.T) {
	fiveHour, weekly := 14.0, 36.0
	windows := quotaWindowStatuses(quotaSnapshot{Windows: []quotaWindowSnapshot{
		{ID: "additional-alpha.primary", UsedPercent: &fiveHour, WindowSeconds: quotaFiveHourSeconds},
		{ID: "additional-alpha.secondary", UsedPercent: &weekly, WindowSeconds: quotaWeeklySeconds},
	}})
	if len(windows) != 2 || windows[0].ID != "additional-alpha.primary" || windows[1].ID != "additional-alpha.secondary" {
		t.Fatalf("windows = %+v", windows)
	}
}

func TestQuotaWindowStatusesPreferMainAndIgnoreUnknownDurations(t *testing.T) {
	mainFiveHour, additionalFiveHour, weekly := 9.0, 91.0, 22.0
	windows := quotaWindowStatuses(quotaSnapshot{Windows: []quotaWindowSnapshot{
		{ID: "additional-alpha.primary", UsedPercent: &additionalFiveHour, WindowSeconds: quotaFiveHourSeconds},
		{ID: "codex.secondary", UsedPercent: &mainFiveHour, WindowSeconds: quotaFiveHourSeconds},
		{ID: "additional-alpha.secondary", UsedPercent: &weekly, WindowSeconds: quotaWeeklySeconds},
		{ID: "codex.primary", UsedPercent: &weekly, WindowSeconds: 24 * 60 * 60},
	}})
	if len(windows) != 2 || windows[0].ID != "codex.secondary" || windows[1].ID != "additional-alpha.secondary" {
		t.Fatalf("windows = %+v", windows)
	}
	if windows[0].UsedPercent == nil || *windows[0].UsedPercent != mainFiveHour {
		t.Fatalf("five-hour window = %+v", windows[0])
	}
	if used, source := quotaUsagePercent(quotaSnapshot{Windows: []quotaWindowSnapshot{{ID: "code-review.primary", UsedPercent: &weekly, WindowSeconds: quotaFiveHourSeconds}}}); used != nil || source != "" {
		t.Fatalf("code review fallback = %v, %q", used, source)
	}
}

func TestQuotaMonitorPollContinuesAfterAccountFailure(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	host := &queueQuotaHost{t: t, callbackID: "queue-callback"}
	monitor := &quotaMonitor{client: host, store: store, pollInterval: time.Minute, status: quotaMonitorStatus{Enabled: true, Provider: "codex", PollIntervalSeconds: 60}}
	if err = monitor.poll(host.callbackID, time.Date(2026, 8, 11, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("poll returned error: %v", err)
	}
	status := monitor.snapshotStatus()
	if status.AccountsObserved != 1 || len(status.Accounts) != 2 {
		t.Fatalf("status = %+v", status)
	}
	for _, account := range status.Accounts {
		if account.AuthID == store.pseudonym("acct", "auth-failed") && account.Error == "" {
			t.Fatal("failed account has no error")
		}
		if account.AuthID == store.pseudonym("acct", "auth-ok") && account.Error != "" {
			t.Fatalf("successful account error = %q", account.Error)
		}
	}
}

func TestQuotaMonitorSyncAuthStatusesClassifiesDisabledAndDeleted(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	store.enqueue(usageEvent{AuthID: "codex-key-deleted@example.com-plus.json", AuthIndex: "index-deleted", Provider: "codex", RequestedAt: time.Now().UTC(), TotalTokens: 10})
	if err = store.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	monitor := &quotaMonitor{client: authStatusHost{}, store: store, pollInterval: time.Minute, status: quotaMonitorStatus{Enabled: false, Provider: "codex"}}
	if err = monitor.syncAuthStatuses(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	status := monitor.snapshotStatus()
	got := make(map[string]string)
	for _, account := range status.Accounts {
		got[account.AuthID] = account.Status
	}
	if got[store.pseudonym("acct", "auth-enabled")] != "enabled" || got[store.pseudonym("acct", "auth-disabled")] != "disabled" || got["codex-key-deleted@example.com-plus.json"] != "deleted" {
		t.Fatalf("statuses = %+v", got)
	}
}
