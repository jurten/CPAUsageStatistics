package runtime

import (
	"context"
	"github.com/onevent/cpa-usage-statistics/internal/core/domain"
	pricingpkg "github.com/onevent/cpa-usage-statistics/internal/core/pricing"
	"math"
	"testing"
)

type priceManager struct{ manager *pricingpkg.PriceManager }
type pricingStatus = pricingpkg.PricingStatus
type priceMatch = pricingpkg.PriceMatch
type costEstimate = pricingpkg.CostEstimate
type modelPrice = domain.ModelPrice
type tokenRates = domain.TokenRates
type contextPriceTier = domain.ContextPriceTier
type serviceTierPrice = domain.ServiceTierPrice
type pricingConfig = domain.PricingConfig

const accountingInputIncludesCache = "input_includes_cache"

func testPriceManager(manual map[string]modelPrice) *priceManager {
	if manual == nil {
		manual = make(map[string]modelPrice)
	}
	manager, _ := newPriceManager(pluginConfig{Pricing: pricingConfig{Manual: manual}, ProviderAliases: defaultProviderAliases()})
	return manager
}

func assertClose(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.0000001 {
		t.Fatalf("got %.9f, want %.9f", got, want)
	}
}

func newPriceManager(cfg pluginConfig) (*priceManager, error) {
	manager, err := pricingpkg.New(pricingpkg.Config{Pricing: cfg.Pricing, ProviderAliases: cfg.ProviderAliases})
	if err != nil {
		return nil, err
	}
	return &priceManager{manager: manager}, nil
}
func (m *priceManager) sync(ctx context.Context) error              { return m.manager.Sync(ctx) }
func (m *priceManager) status() pricingStatus                       { return m.manager.Status() }
func (m *priceManager) close()                                      { m.manager.Close() }
func (m *priceManager) resolve(event usageEvent) (priceMatch, bool) { return m.manager.Resolve(event) }
func estimateCost(event usageEvent, manager *priceManager) costEstimate {
	return pricingpkg.EstimateCost(event, manager.manager)
}
