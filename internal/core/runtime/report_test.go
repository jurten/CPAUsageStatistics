package runtime

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestMixedPricingAndReusedTrace(t *testing.T) {
	var totals usageTotals
	event := usageEvent{TraceID: "shared", RequestedAt: time.Now()}
	addUsage(&totals, event, costEstimate{Priced: true}, 1)
	addUsage(&totals, event, costEstimate{}, 1)
	event.RequestedAt = event.RequestedAt.Add(time.Hour)
	addUsage(&totals, event, costEstimate{Priced: true}, 1)
	if totals.Requests != 2 || totals.PricedRequests != 1 || totals.UnpricedRequests != 1 {
		t.Fatalf("pricing: %+v", totals)
	}
}

func TestRequestAndAttemptAccounting(t *testing.T) {
	var totals usageTotals
	now := time.Now()
	for index, trace := range []string{"a", "b", "a", "b", "", ""} {
		addUsage(&totals, usageEvent{TraceID: trace, RequestedAt: now, Failed: index != 2, Latency: time.Second, TotalTokens: 10}, costEstimate{TotalUSD: 1}, 1)
	}
	finalizeUsage(&totals)
	if totals.Requests != 4 || totals.Attempts != 6 || totals.FailedRequests != 3 || totals.FailedAttempts != 5 || totals.Uncorrelated != 2 || totals.AverageLatencyMS != 1000 || totals.TotalTokens != 60 || totals.TotalUSD != 6 {
		t.Fatalf("unexpected totals: %+v", totals)
	}
}

func TestBuildReportGroupsByAuthFileAndSurfacesMissingPrices(t *testing.T) {
	cfg := testConfig(t)
	cfg.USDToCNY = 7.25
	store, err := openUsageStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	now := time.Now().UTC()
	store.enqueue(usageEvent{AuthID: "codex-a.json", AuthIndex: "account-a", Provider: "codex", Model: "gpt-5.6", RequestedAt: now.Add(-time.Hour), Generate: true, InputTokens: 1_000_000, OutputTokens: 100_000, TotalTokens: 1_100_000})
	store.enqueue(usageEvent{AuthID: "codex-b.json", Provider: "codex", Model: "unknown-model", RequestedAt: now.Add(-time.Hour), Generate: true, InputTokens: 50, TotalTokens: 50})
	prices := testPriceManager(map[string]modelPrice{
		"openai/gpt-5.6": {Input: 5, Output: 30, AccountingMode: accountingInputIncludesCache, Source: "manual"},
	})
	report, err := buildReport(context.Background(), url.Values{"range": {"24h"}}, cfg, store, prices)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(report.Accounts))
	}
	if report.Accounts[0].AuthID != "codex-a.json" {
		t.Fatalf("first account = %q", report.Accounts[0].AuthID)
	}
	assertClose(t, report.Accounts[0].Usage.TotalUSD, 8)
	assertClose(t, report.Accounts[0].Usage.TotalCNY, 58)
	if report.Totals.UnpricedTokens != 50 || len(report.MissingPrices) != 1 {
		t.Fatalf("unpriced = %d, missing = %+v", report.Totals.UnpricedTokens, report.MissingPrices)
	}
	if report.Totals.PriceCoverage >= 1 {
		t.Fatalf("coverage = %f, want < 1", report.Totals.PriceCoverage)
	}
}

func TestParseAuthDisplay(t *testing.T) {
	tests := map[string][2]string{
		"codex-2f4ea6e8-geralddunno1058@outlook.de-plus.json":    {"geralddunno1058@outlook.de", "Plus"},
		"nested/codex-a1b2c3d4-first-last@example.com-team.json": {"first-last@example.com", "Team"},
		`nested\codex-a1b2c3d4-user@example.com-k12.json`:        {"user@example.com", "K12"},
		"codex-user@example.com-plus.json":                       {"", ""},
		"logical-auth-id":                                        {"", ""},
	}
	for authID, want := range tests {
		email, plan := parseAuthDisplay(authID)
		if email != want[0] || plan != want[1] {
			t.Errorf("parseAuthDisplay(%q) = (%q, %q), want (%q, %q)", authID, email, plan, want[0], want[1])
		}
	}
}

func TestParseReportRangeMonthUsesConfiguredTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 7, 12, 0, 0, 0, time.UTC)
	window, err := parseReportRange(url.Values{"range": {"month"}}, location, now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 8, 1, 0, 0, 0, 0, location).UTC()
	if !window.From.Equal(want) {
		t.Fatalf("from = %s, want %s", window.From, want)
	}
}
