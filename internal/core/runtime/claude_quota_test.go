package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

type claudeQuotaHost struct {
	t     *testing.T
	body  string
	calls []map[string]any
}

func (f *claudeQuotaHost) Call(method string, request any, response any) error {
	f.t.Helper()
	switch method {
	case methodHostAuthList:
		*response.(*hostAuthListResponse) = hostAuthListResponse{Files: []hostAuthFileEntry{{
			ID: "/auth/claude-user@example.com.json", AuthIndex: "claude-index-1",
			Name: "claude-user@example.com.json", Provider: "claude",
		}}}
	case methodHostAuthGet:
		document, _ := json.Marshal(map[string]any{"type": "claude", "access_token": "claude-secret-token"})
		*response.(*hostAuthGetResponse) = hostAuthGetResponse{AuthIndex: "claude-index-1", Name: "claude-user@example.com.json", JSON: document}
	case methodHostHTTPDo:
		f.calls = append(f.calls, request.(map[string]any))
		*response.(*hostHTTPResponse) = hostHTTPResponse{StatusCode: http.StatusOK, Body: []byte(f.body)}
	default:
		f.t.Fatalf("unexpected host method %q", method)
	}
	return nil
}

func claudeBody(fiveUsed float64, fiveReset time.Time, weekUsed float64, weekReset time.Time) string {
	part := func(used float64, reset time.Time) string {
		if reset.IsZero() {
			return `{"utilization":0,"resets_at":null}`
		}
		return fmt.Sprintf(`{"utilization":%g,"resets_at":%q}`, used, reset.Format(time.RFC3339))
	}
	return `{"five_hour":` + part(fiveUsed, fiveReset) + `,"seven_day":` + part(weekUsed, weekReset) +
		`,"seven_day_opus":{"utilization":90,"resets_at":"` + weekReset.Add(-time.Hour).Format(time.RFC3339) + `"}}`
}

func TestParseClaudeQuotaSnapshotUsesAccountWindowsOnly(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	snapshot, err := parseClaudeQuotaSnapshot([]byte(claudeBody(40, now.Add(2*time.Hour), 25, now.Add(3*24*time.Hour))), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Windows) != 2 || snapshot.Windows[0].ID != "claude.five_hour" || snapshot.Windows[1].ID != "claude.seven_day" {
		t.Fatalf("windows = %+v", snapshot.Windows)
	}
	if snapshot.Windows[0].WindowSeconds != quotaFiveHourSeconds || *snapshot.Windows[1].UsedPercent != 25 {
		t.Fatalf("windows = %+v", snapshot.Windows)
	}
	if _, err = parseClaudeQuotaSnapshot([]byte(`{"five_hour":{"utilization":0,"resets_at":null}}`), now); err == nil {
		t.Fatal("expected error for response with no usable windows")
	}
}

func TestQuotaMonitorTracksClaudeCyclesAcrossIdleWindow(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	start := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	fiveReset, weekReset := start.Add(2*time.Hour), start.Add(3*24*time.Hour)
	host := &claudeQuotaHost{t: t, body: claudeBody(40, fiveReset, 25, weekReset)}
	monitor := &quotaMonitor{client: host, store: store, pollInterval: time.Minute,
		status: quotaMonitorStatus{Enabled: true, Provider: "codex,claude", PollIntervalSeconds: 60}}
	if err = monitor.poll("cb", start); err != nil {
		t.Fatal(err)
	}
	call := host.calls[0]
	headers := call["headers"].(http.Header)
	if call["url"] != claudeUsageURL || headers.Get("Anthropic-Beta") != "oauth-2025-04-20" || headers.Get("Authorization") != "Bearer claude-secret-token" {
		t.Fatalf("request = %+v", call)
	}
	status := monitor.snapshotStatus()
	if len(status.Accounts) != 1 || status.Accounts[0].Provider != "claude" || len(status.Accounts[0].Windows) != 2 {
		t.Fatalf("status = %+v", status.Accounts)
	}

	// The five-hour window expires and Claude omits it while the account is idle.
	idle := fiveReset.Add(30 * time.Minute)
	host.body = claudeBody(0, time.Time{}, 26, weekReset)
	if err = monitor.poll("cb", idle); err != nil {
		t.Fatal(err)
	}
	// The next request opens a new five-hour window; the reset must still be recorded.
	active := idle.Add(time.Hour)
	host.body = claudeBody(3, active.Add(5*time.Hour), 27, weekReset)
	if err = monitor.poll("cb", active); err != nil {
		t.Fatal(err)
	}
	cycles, err := store.listCycles()
	if err != nil {
		t.Fatal(err)
	}
	if len(cycles) != 2 {
		t.Fatalf("cycles = %+v", cycles)
	}
	var closed, open int
	for _, cycle := range cycles {
		if cycle.Provider != "claude" {
			t.Fatalf("provider = %q", cycle.Provider)
		}
		if cycle.EndedAt.IsZero() {
			open++
			if !cycle.StartedAt.Equal(fiveReset) || cycle.StartedBy != cycleResetScheduled {
				t.Fatalf("new cycle = %+v", cycle)
			}
		} else {
			closed++
		}
	}
	if closed != 1 || open != 1 {
		t.Fatalf("cycles = %+v", cycles)
	}
	if err = store.db.Sync(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfg.DataFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"claude-secret-token", "claude-user@example.com", "claude-index-1"} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatalf("BoltDB persisted private field %q", value)
		}
	}
}
