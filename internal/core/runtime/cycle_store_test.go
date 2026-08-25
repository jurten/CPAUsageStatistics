package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"testing"
	"time"
)

func TestUsageStoreCreatesBaselineAndResetCycles(t *testing.T) {
	cfg := testConfig(t)
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	account := quotaAccount{AuthID: "/auth/codex-key-user@example.com-plus.json", AuthIndex: "auth-index-1", Name: "codex-key-user@example.com-plus.json", Provider: "codex"}
	store.enqueue(usageEvent{AuthID: account.AuthID, AuthIndex: account.AuthIndex, Provider: "codex", Model: "gpt-5.6", RequestedAt: now.Add(-2 * time.Hour), InputTokens: 100, TotalTokens: 100})
	store.enqueue(usageEvent{AuthID: account.AuthID, AuthIndex: account.AuthIndex, Provider: "codex", Model: "gpt-5.6", RequestedAt: now.Add(-30 * time.Minute), OutputTokens: 50, TotalTokens: 50})
	initial := quotaSnapshot{ObservedAt: now, Windows: []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: now.Add(4 * time.Hour), WindowSeconds: 5 * 60 * 60}}}
	if err = store.recordQuotaObservation(context.Background(), account, initial, time.Minute); err != nil {
		t.Fatal(err)
	}
	cycles, err := store.listCycles()
	if err != nil {
		t.Fatal(err)
	}
	if len(cycles) != 2 {
		t.Fatalf("initial cycles = %+v", cycles)
	}
	if cycles[0].StartedBy != cycleStartedInitial || !cycles[0].StartedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("active initial cycle = %+v", cycles[0])
	}
	if cycles[1].StartedBy != cycleStartedBaseline || !cycles[1].Partial || !cycles[1].EndedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("baseline cycle = %+v", cycles[1])
	}
	earlyAt := now.Add(10 * time.Minute)
	early := quotaSnapshot{ObservedAt: earlyAt, Windows: []quotaWindowSnapshot{{ID: "codex.primary", ResetAt: earlyAt.Add(5 * time.Hour), WindowSeconds: 5 * 60 * 60}}}
	if err = store.recordQuotaObservation(context.Background(), account, early, time.Minute); err != nil {
		t.Fatal(err)
	}
	cycles, err = store.listCycles()
	if err != nil {
		t.Fatal(err)
	}
	if len(cycles) != 3 || cycles[0].StartedBy != cycleResetEarly || !cycles[0].StartedAt.Equal(earlyAt) {
		t.Fatalf("cycles after early reset = %+v", cycles)
	}
	if cycles[1].EndedBy != cycleResetEarly || !cycles[1].EndedAt.Equal(earlyAt) {
		t.Fatalf("closed cycle = %+v", cycles[1])
	}
	prices := testPriceManager(map[string]modelPrice{"openai/gpt-5.6": {Input: 5, Output: 30, AccountingMode: accountingInputIncludesCache, Source: "manual"}})
	report, err := buildCycleReport(context.Background(), url.Values{}, cfg, store, prices, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Accounts) != 1 || len(report.Accounts[0].Cycles) != 3 {
		t.Fatalf("cycle report = %+v", report.Accounts)
	}
	var requests int64
	var activeFound bool
	for _, cycle := range report.Accounts[0].Cycles {
		requests += cycle.Usage.Requests
		if cycle.Status == "active" {
			activeFound = true
			if cycle.EndedAt != nil {
				t.Fatalf("active cycle ended_at = %v, want nil", cycle.EndedAt)
			}
		}
	}
	if requests != 2 {
		t.Fatalf("cycle requests = %d, want 2", requests)
	}
	if !activeFound {
		t.Fatal("cycle report has no active cycle")
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("0001-01-01")) {
		t.Fatalf("cycle report contains zero time: %s", raw)
	}
}

func TestApplyQuotaStatusEstimatesCurrentCycleTotal(t *testing.T) {
	used := 25.0
	now := time.Now().UTC()
	account := &accountCycleStats{AuthID: "account-1", Cycles: []cycleStats{{Status: "active", Usage: usageTotals{TotalUSD: 8}}}}
	applyQuotaStatus(account, quotaMonitorStatus{Accounts: []quotaAccountStatus{{AuthID: "account-1", UsedPercent: &used, SourceWindow: "codex.primary", LastSuccessAt: &now}}}, 7.2)
	if account.EstimatedQuotaUSD == nil || *account.EstimatedQuotaUSD != 32 {
		t.Fatalf("estimated USD = %v", account.EstimatedQuotaUSD)
	}
	if account.EstimatedQuotaCNY == nil || *account.EstimatedQuotaCNY != 230.4 {
		t.Fatalf("estimated CNY = %v", account.EstimatedQuotaCNY)
	}
}

func TestApplyQuotaWindowStatsEstimatesBothWindows(t *testing.T) {
	fiveHour, weekly := 25.0, 10.0
	account := &accountCycleStats{AuthID: "account-1"}
	applyQuotaWindowStats(account, quotaMonitorStatus{Accounts: []quotaAccountStatus{{
		AuthID: "account-1",
		Windows: []quotaWindowStatus{
			{ID: "codex.primary", Label: "5 小时", UsedPercent: &fiveHour},
			{ID: "codex.secondary", Label: "周", UsedPercent: &weekly},
		},
	}}}, map[string]map[string]quotaWindowUsage{"account-1": {
		"codex.primary":   {EquivalentUSD: 8, EquivalentCNY: 57.6},
		"codex.secondary": {EquivalentUSD: 20, EquivalentCNY: 144},
	}})
	if len(account.QuotaWindows) != 2 {
		t.Fatalf("quota windows = %+v", account.QuotaWindows)
	}
	if account.QuotaWindows[0].EstimatedQuotaUSD == nil || *account.QuotaWindows[0].EstimatedQuotaUSD != 32 {
		t.Fatalf("5h estimate = %+v", account.QuotaWindows[0])
	}
	if account.QuotaWindows[1].EstimatedQuotaUSD == nil || *account.QuotaWindows[1].EstimatedQuotaUSD != 200 {
		t.Fatalf("weekly estimate = %+v", account.QuotaWindows[1])
	}
}
