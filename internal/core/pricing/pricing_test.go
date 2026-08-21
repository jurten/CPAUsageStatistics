package pricing

import (
	"math"
	"os"
	"testing"
	"time"
)

func TestModelsDevFixture(t *testing.T) {
	fixture := os.Getenv("CPA_USAGE_MODELS_DEV_FIXTURE")
	if fixture == "" {
		t.Skip("CPA_USAGE_MODELS_DEV_FIXTURE is not set")
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := parseModelsDevCatalog(raw, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"openai/gpt-5.6", "anthropic/claude-sonnet-5", "google/gemini-3.5-flash", "xai/grok-4.5"} {
		if _, ok := catalog[key]; !ok {
			t.Fatalf("current catalog missing %s", key)
		}
	}
}

func TestEstimateCostSubtractsCachedInputWithoutDoubleCharging(t *testing.T) {
	manager := testPriceManager(map[string]modelPrice{
		"openai/gpt-5.6": {
			Input: 5, Output: 30, CacheRead: 0.5, CacheCreation: 6.25,
			AccountingMode: accountingInputIncludesCache, Source: "manual",
		},
	})
	event := usageEvent{
		Provider: "codex", Model: "gpt-5.6", InputTokens: 1_000_000, OutputTokens: 500_000,
		CacheReadTokens: 200_000, CacheCreationTokens: 100_000,
	}
	estimate := estimateCost(event, manager)
	if !estimate.Priced {
		t.Fatal("estimate is unpriced")
	}
	if estimate.BillableInputTokens != 700_000 {
		t.Fatalf("billable input = %d, want 700000", estimate.BillableInputTokens)
	}
	assertClose(t, estimate.InputUSD, 3.5)
	assertClose(t, estimate.OutputUSD, 15)
	assertClose(t, estimate.CacheReadUSD, 0.1)
	assertClose(t, estimate.CacheCreationUSD, 0.625)
	assertClose(t, estimate.TotalUSD, 19.225)
}

func TestEstimateCostUsesAnthropicAdditiveCacheAccounting(t *testing.T) {
	manager := testPriceManager(map[string]modelPrice{
		"anthropic/claude-sonnet-5": {
			Input: 2, Output: 10, CacheRead: 0.2, CacheCreation: 2.5,
			AccountingMode: accountingInputExcludesCache, Source: "manual",
		},
	})
	event := usageEvent{
		Provider: "claude", Model: "claude-sonnet-5", InputTokens: 100_000, OutputTokens: 50_000,
		CacheReadTokens: 20_000, CacheCreationTokens: 10_000,
	}
	estimate := estimateCost(event, manager)
	if estimate.BillableInputTokens != 100_000 {
		t.Fatalf("billable input = %d, want 100000", estimate.BillableInputTokens)
	}
	assertClose(t, estimate.TotalUSD, 0.729)
}

func TestEstimateCostAppliesServiceAndContextTiersPerRequest(t *testing.T) {
	manager := testPriceManager(map[string]modelPrice{
		"openai/gpt-5.6": {
			Input: 5, Output: 30, AccountingMode: accountingInputIncludesCache, Source: "manual",
			ContextTiers: []contextPriceTier{{Threshold: 200_000, Input: 10, Output: 45}},
			ServiceTiers: map[string]serviceTierPrice{
				"priority": {Input: 10, Output: 60, ContextTiers: []contextPriceTier{{Threshold: 200_000, Input: 20, Output: 90}}},
			},
		},
	})
	event := usageEvent{Provider: "openai", Model: "gpt-5.6", ServiceTier: "priority", InputTokens: 300_000, OutputTokens: 100_000}
	estimate := estimateCost(event, manager)
	if estimate.ServiceTier != "priority" || estimate.ContextTierThreshold != 200_000 {
		t.Fatalf("selected tier = %q/%d", estimate.ServiceTier, estimate.ContextTierThreshold)
	}
	assertClose(t, estimate.TotalUSD, 15)
}

func TestParseModelsDevCatalogIncludesProviderAliasAndFastTier(t *testing.T) {
	raw := []byte(`{
  "openai": {"models": {"gpt-5.6": {
    "cost": {"input":5,"output":30,"cache_read":0.5,"cache_write":6.25,"tiers":[{"input":10,"output":45,"cache_read":1,"cache_write":12.5,"tier":{"type":"context","size":272000}}]},
    "experimental":{"modes":{"fast":{"cost":{"input":10,"output":60,"cache_read":1,"cache_write":12.5},"provider":{"body":{"service_tier":"priority"}}}}}
  }}}
}`)
	catalog, err := parseModelsDevCatalog(raw, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	price, ok := catalog["openai/gpt-5.6"]
	if !ok {
		t.Fatal("openai/gpt-5.6 missing")
	}
	if len(price.ContextTiers) != 1 || price.ServiceTiers["priority"].Output != 60 {
		t.Fatalf("parsed price = %+v", price)
	}
	manager := testPriceManager(nil)
	manager.catalog = catalog
	match, ok := manager.resolve(usageEvent{Provider: "codex", Model: "gpt-5.6"})
	if !ok || match.Key != "openai/gpt-5.6" {
		t.Fatalf("match = %+v, %v", match, ok)
	}
}

func testPriceManager(manual map[string]modelPrice) *priceManager {
	if manual == nil {
		manual = make(map[string]modelPrice)
	}
	return &priceManager{
		config: pricingConfig{Manual: manual}, aliases: defaultProviderAliases(), catalog: make(map[string]modelPrice),
	}
}

func assertClose(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.0000001 {
		t.Fatalf("got %.9f, want %.9f", got, want)
	}
}
