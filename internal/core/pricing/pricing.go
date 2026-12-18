package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Oniokey/CPAUsageStatistics/internal/core/domain"
	"github.com/Oniokey/CPAUsageStatistics/internal/core/normalize"
)

type Config struct {
	Pricing         domain.PricingConfig
	ProviderAliases map[string]string
}
type pluginConfig = Config
type UsageEvent = domain.UsageEvent
type usageEvent = domain.UsageEvent

const (
	pluginID      = "cpa-usage-statistics"
	pluginVersion = "0.6.1"
)

func saturatingAddInt64(left, right int64) int64 {
	if right > 0 && left > int64(^uint64(0)>>1)-right {
		return int64(^uint64(0) >> 1)
	}
	return left + right
}

type priceManager = PriceManager
type pricingStatus = PricingStatus
type priceMatch = PriceMatch
type costEstimate = CostEstimate

func newPriceManager(cfg pluginConfig) (*priceManager, error) { return New(cfg) }
func estimateCost(event usageEvent, manager *priceManager) costEstimate {
	return EstimateCost(event, manager)
}

func defaultProviderAliases() map[string]string {
	return map[string]string{"codex": "openai", "openai": "openai", "claude": "anthropic", "anthropic": "anthropic", "gemini": "google", "google": "google", "xai": "xai", "grok": "xai", "deepseek": "deepseek"}
}

const (
	accountingInputIncludesCache = "input_includes_cache"
	accountingInputExcludesCache = "input_excludes_cache"
	maxPriceCatalogBytes         = 16 << 20
)

type tokenRates = domain.TokenRates
type contextPriceTier = domain.ContextPriceTier
type serviceTierPrice = domain.ServiceTierPrice
type modelPrice = domain.ModelPrice
type pricingConfig = domain.PricingConfig

type PriceManager struct {
	config      pricingConfig
	aliases     map[string]string
	mu          sync.RWMutex
	catalog     map[string]modelPrice
	lastSyncAt  time.Time
	lastAttempt time.Time
	lastError   string
	entryCount  int
	syncMu      sync.Mutex
	stop        chan struct{}
	done        chan struct{}
	closeOnce   sync.Once
}

type PricingStatus struct {
	AutoSync       bool      `json:"auto_sync"`
	SourceURL      string    `json:"source_url"`
	CacheFile      string    `json:"cache_file"`
	CatalogEntries int       `json:"catalog_entries"`
	ManualEntries  int       `json:"manual_entries"`
	LastSyncAt     time.Time `json:"last_sync_at,omitempty"`
	LastAttemptAt  time.Time `json:"last_attempt_at,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
}

type PriceMatch struct {
	Price modelPrice
	Key   string
	Model string
}

type CostEstimate struct {
	Priced                bool    `json:"priced"`
	PriceKey              string  `json:"price_key,omitempty"`
	PriceSource           string  `json:"price_source,omitempty"`
	AccountingMode        string  `json:"accounting_mode,omitempty"`
	ServiceTier           string  `json:"service_tier,omitempty"`
	ContextTierThreshold  int64   `json:"context_tier_threshold,omitempty"`
	BillableInputTokens   int64   `json:"billable_input_tokens,omitempty"`
	BilledCacheReadTokens int64   `json:"billed_cache_read_tokens,omitempty"`
	InputUSD              float64 `json:"input_usd"`
	OutputUSD             float64 `json:"output_usd"`
	CacheReadUSD          float64 `json:"cache_read_usd"`
	CacheCreationUSD      float64 `json:"cache_creation_usd"`
	TotalUSD              float64 `json:"total_usd"`
}

func New(cfg Config) (*PriceManager, error) {
	manager := &PriceManager{
		config:  cfg.Pricing,
		aliases: cloneStringMap(cfg.ProviderAliases),
		catalog: make(map[string]modelPrice),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	if raw, err := os.ReadFile(cfg.Pricing.CacheFile); err == nil {
		catalog, parseErr := parseModelsDevCatalog(raw, time.Now().UTC())
		if parseErr != nil {
			manager.lastError = "failed to read price cache: " + parseErr.Error()
		} else {
			manager.catalog = catalog
			manager.entryCount = len(catalog)
			if info, statErr := os.Stat(cfg.Pricing.CacheFile); statErr == nil {
				manager.lastSyncAt = info.ModTime().UTC()
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("failed to read price cache: %w", err)
	}
	go manager.loop()
	return manager, nil
}

func (m *PriceManager) loop() {
	defer close(m.done)
	if !m.config.AutoSync {
		<-m.stop
		return
	}
	interval := time.Duration(m.config.SyncIntervalHours) * time.Hour
	if m.lastSyncAt.IsZero() || time.Since(m.lastSyncAt) >= interval {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(m.config.RequestTimeoutSeconds)*time.Second)
		_ = m.Sync(ctx)
		cancel()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(m.config.RequestTimeoutSeconds)*time.Second)
			_ = m.Sync(ctx)
			cancel()
		case <-m.stop:
			return
		}
	}
}

func (m *PriceManager) Sync(ctx context.Context) error {
	if m == nil {
		return errors.New("price manager is not initialized")
	}
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	now := time.Now().UTC()
	m.mu.Lock()
	m.lastAttempt = now
	m.mu.Unlock()
	raw, err := fetchPriceCatalog(ctx, m.config.SourceURL, m.config.RequestTimeoutSeconds)
	if err != nil {
		m.setSyncError(err)
		return err
	}
	catalog, err := parseModelsDevCatalog(raw, now)
	if err != nil {
		m.setSyncError(err)
		return err
	}
	if err = writeFileAtomic(m.config.CacheFile, raw, 0o600); err != nil {
		m.setSyncError(err)
		return err
	}
	m.mu.Lock()
	m.catalog = catalog
	m.entryCount = len(catalog)
	m.lastSyncAt = now
	m.lastError = ""
	m.mu.Unlock()
	return nil
}

func (m *PriceManager) setSyncError(err error) {
	m.mu.Lock()
	if err != nil {
		m.lastError = err.Error()
	} else {
		m.lastError = ""
	}
	m.mu.Unlock()
}

func (m *PriceManager) Status() PricingStatus {
	if m == nil {
		return PricingStatus{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return PricingStatus{
		AutoSync:       m.config.AutoSync,
		SourceURL:      m.config.SourceURL,
		CacheFile:      m.config.CacheFile,
		CatalogEntries: m.entryCount,
		ManualEntries:  len(m.config.Manual),
		LastSyncAt:     m.lastSyncAt,
		LastAttemptAt:  m.lastAttempt,
		LastError:      m.lastError,
	}
}

func (m *PriceManager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		close(m.stop)
		<-m.done
	})
}

func (m *PriceManager) Resolve(event usageEvent) (PriceMatch, bool) {
	if m == nil {
		return PriceMatch{}, false
	}
	provider := normalizeDimension(event.Provider)
	if alias, ok := m.aliases[provider]; ok && alias != "" {
		provider = alias
	}
	models := normalizedModelCandidates(event.Model, event.Alias)
	manual := m.config.Manual
	for _, model := range models {
		for _, key := range []string{provider + "/" + model, model} {
			key = strings.TrimPrefix(key, "/")
			if price, ok := manual[key]; ok {
				return PriceMatch{Price: price, Key: key, Model: model}, true
			}
		}
	}
	patterns := sortedPricePatterns(manual)
	for _, model := range models {
		for _, candidate := range []string{provider + "/" + model, model} {
			candidate = strings.TrimPrefix(candidate, "/")
			for _, pattern := range patterns {
				matched, err := path.Match(pattern, candidate)
				if err == nil && matched {
					return PriceMatch{Price: manual[pattern], Key: pattern, Model: model}, true
				}
			}
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, model := range models {
		candidates := []string{}
		if strings.Contains(model, "/") {
			candidates = append(candidates, model)
		}
		if provider != "" {
			candidates = append(candidates, provider+"/"+strings.TrimPrefix(model, provider+"/"))
		}
		for _, key := range candidates {
			if price, ok := m.catalog[key]; ok {
				return PriceMatch{Price: price, Key: key, Model: model}, true
			}
		}
	}
	return PriceMatch{}, false
}

func (m *PriceManager) resolve(event usageEvent) (PriceMatch, bool) { return m.Resolve(event) }

func EstimateCost(event usageEvent, manager *PriceManager) CostEstimate {
	match, ok := manager.Resolve(event)
	if !ok {
		return CostEstimate{}
	}
	price := match.Price
	mode := price.AccountingMode
	if mode == "" {
		mode = defaultAccountingMode(event.Provider, event.ExecutorType)
	}
	cacheRead := event.CacheReadTokens
	if cacheRead == 0 {
		cacheRead = event.CachedTokens
	}
	cacheCreation := event.CacheCreationTokens
	billableInput := event.InputTokens
	contextTokens := event.InputTokens
	if mode == accountingInputIncludesCache {
		cacheTokens := saturatingAddInt64(cacheRead, cacheCreation)
		if billableInput > cacheTokens {
			billableInput -= cacheTokens
		} else {
			billableInput = 0
		}
		contextTokens = saturatingAddInt64(billableInput, cacheTokens)
	} else {
		contextTokens = saturatingAddInt64(event.InputTokens, saturatingAddInt64(cacheRead, cacheCreation))
	}
	rates := price.Rates()
	tiers := price.ContextTiers
	selectedServiceTier := ""
	serviceTier := normalizeDimension(event.ServiceTier)
	if schedule, exists := price.ServiceTiers[serviceTier]; exists {
		rates = schedule.Rates()
		tiers = schedule.ContextTiers
		selectedServiceTier = serviceTier
	}
	var selectedThreshold int64
	for _, tier := range tiers {
		if contextTokens > tier.Threshold && tier.Threshold >= selectedThreshold {
			rates = tier.Rates()
			selectedThreshold = tier.Threshold
		}
	}
	estimate := CostEstimate{
		Priced:                true,
		PriceKey:              match.Key,
		PriceSource:           price.Source,
		AccountingMode:        mode,
		ServiceTier:           selectedServiceTier,
		ContextTierThreshold:  selectedThreshold,
		BillableInputTokens:   billableInput,
		BilledCacheReadTokens: cacheRead,
		InputUSD:              costForTokens(billableInput, rates.Input),
		OutputUSD:             costForTokens(event.OutputTokens, rates.Output),
		CacheReadUSD:          costForTokens(cacheRead, rates.CacheRead),
		CacheCreationUSD:      costForTokens(cacheCreation, rates.CacheCreation),
	}
	estimate.TotalUSD = estimate.InputUSD + estimate.OutputUSD + estimate.CacheReadUSD + estimate.CacheCreationUSD
	return estimate
}

func defaultAccountingMode(provider, executor string) string {
	provider = normalizeDimension(provider)
	executor = normalizeDimension(executor)
	if provider == "anthropic" || provider == "claude" || executor == "claude" {
		return accountingInputExcludesCache
	}
	return accountingInputIncludesCache
}

func costForTokens(tokens int64, rate float64) float64 {
	if tokens <= 0 || rate <= 0 {
		return 0
	}
	return float64(tokens) / 1_000_000 * rate
}

func normalizedModelCandidates(model, alias string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, 6)
	appendCandidate := func(value string) {
		value = normalizeCatalogKey(value)
		if value == "" {
			return
		}
		if _, exists := seen[value]; !exists {
			seen[value] = struct{}{}
			result = append(result, value)
		}
		stripped := stripModelDecorations(value)
		if stripped != value {
			if _, exists := seen[stripped]; !exists {
				seen[stripped] = struct{}{}
				result = append(result, stripped)
			}
		}
	}
	appendCandidate(model)
	appendCandidate(alias)
	return result
}

func stripModelDecorations(model string) string {
	suffixes := []string{"(thinking)", "(xhigh)", "(high)", "(medium)", "(low)", "-thinking", "-xhigh", "-high", "-medium", "-low"}
	for _, suffix := range suffixes {
		if strings.HasSuffix(model, suffix) {
			return strings.TrimSpace(strings.TrimSuffix(model, suffix))
		}
	}
	return model
}

func sortedPricePatterns(prices map[string]modelPrice) []string {
	patterns := make([]string, 0)
	for key := range prices {
		if strings.ContainsAny(key, "*?[") {
			patterns = append(patterns, key)
		}
	}
	sort.Slice(patterns, func(i, j int) bool {
		return literalPatternLength(patterns[i]) > literalPatternLength(patterns[j])
	})
	return patterns
}

func literalPatternLength(pattern string) int {
	return len(strings.Map(func(r rune) rune {
		if strings.ContainsRune("*?[]", r) {
			return -1
		}
		return r
	}, pattern))
}

func normalizeModelPrice(price modelPrice) (modelPrice, error) {
	if err := validateRates(price.Rates()); err != nil {
		return modelPrice{}, err
	}
	price.AccountingMode = strings.TrimSpace(price.AccountingMode)
	if price.AccountingMode != "" && price.AccountingMode != accountingInputIncludesCache && price.AccountingMode != accountingInputExcludesCache {
		return modelPrice{}, fmt.Errorf("accounting_mode must be %s or %s", accountingInputIncludesCache, accountingInputExcludesCache)
	}
	for index, tier := range price.ContextTiers {
		if tier.Threshold <= 0 {
			return modelPrice{}, fmt.Errorf("context_tiers[%d].threshold must be greater than 0", index)
		}
		if err := validateRates(tier.Rates()); err != nil {
			return modelPrice{}, fmt.Errorf("context_tiers[%d]: %w", index, err)
		}
	}
	sort.Slice(price.ContextTiers, func(i, j int) bool { return price.ContextTiers[i].Threshold < price.ContextTiers[j].Threshold })
	normalizedTiers := make(map[string]serviceTierPrice, len(price.ServiceTiers))
	for rawName, tier := range price.ServiceTiers {
		name := normalizeDimension(rawName)
		if name == "" {
			return modelPrice{}, errors.New("service_tiers contains an empty name")
		}
		if err := validateRates(tier.Rates()); err != nil {
			return modelPrice{}, fmt.Errorf("service_tiers.%s: %w", rawName, err)
		}
		for index, contextTier := range tier.ContextTiers {
			if contextTier.Threshold <= 0 {
				return modelPrice{}, fmt.Errorf("service_tiers.%s.context_tiers[%d].threshold must be greater than 0", rawName, index)
			}
			if err := validateRates(contextTier.Rates()); err != nil {
				return modelPrice{}, fmt.Errorf("service_tiers.%s.context_tiers[%d]: %w", rawName, index, err)
			}
		}
		sort.Slice(tier.ContextTiers, func(i, j int) bool { return tier.ContextTiers[i].Threshold < tier.ContextTiers[j].Threshold })
		normalizedTiers[name] = tier
	}
	price.ServiceTiers = normalizedTiers
	return price, nil
}

func validateRates(rates tokenRates) error {
	for name, value := range map[string]float64{
		"input": rates.Input, "output": rates.Output, "cache_read": rates.CacheRead, "cache_creation": rates.CacheCreation,
	} {
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) || value > 1_000_000 {
			return fmt.Errorf("%s must be a finite number between 0 and 1000000", name)
		}
	}
	return nil
}

type modelsDevProvider struct {
	Models map[string]modelsDevModel `json:"models"`
}

type modelsDevModel struct {
	Cost         *modelsDevCost         `json:"cost"`
	Experimental *modelsDevExperimental `json:"experimental"`
}

type modelsDevExperimental struct {
	Modes map[string]modelsDevMode `json:"modes"`
}

type modelsDevMode struct {
	Cost     *modelsDevCost        `json:"cost"`
	Provider modelsDevModeProvider `json:"provider"`
}

type modelsDevModeProvider struct {
	Body modelsDevModeBody `json:"body"`
}

type modelsDevModeBody struct {
	ServiceTier string `json:"service_tier"`
}

type modelsDevCost struct {
	Input      float64             `json:"input"`
	Output     float64             `json:"output"`
	CacheRead  float64             `json:"cache_read"`
	CacheWrite float64             `json:"cache_write"`
	Tiers      []modelsDevCostTier `json:"tiers"`
}

type modelsDevCostTier struct {
	Input      float64           `json:"input"`
	Output     float64           `json:"output"`
	CacheRead  float64           `json:"cache_read"`
	CacheWrite float64           `json:"cache_write"`
	Tier       modelsDevTierKind `json:"tier"`
}

type modelsDevTierKind struct {
	Type string `json:"type"`
	Size int64  `json:"size"`
}

func parseModelsDevCatalog(raw []byte, updatedAt time.Time) (map[string]modelPrice, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var providers map[string]modelsDevProvider
	if err := decoder.Decode(&providers); err != nil {
		return nil, fmt.Errorf("failed to parse models.dev price catalog: %w", err)
	}
	catalog := make(map[string]modelPrice)
	for rawProvider, provider := range providers {
		providerName := normalizeDimension(rawProvider)
		if providerName == "" {
			continue
		}
		for rawModel, model := range provider.Models {
			if model.Cost == nil {
				continue
			}
			price := modelPriceFromModelsDev(model.Cost, providerName, updatedAt)
			if model.Experimental != nil {
				for _, mode := range model.Experimental.Modes {
					tier := normalizeDimension(mode.Provider.Body.ServiceTier)
					if tier == "" || mode.Cost == nil {
						continue
					}
					modePrice := modelPriceFromModelsDev(mode.Cost, providerName, updatedAt)
					price.ServiceTiers[tier] = serviceTierPrice{
						Input: modePrice.Input, Output: modePrice.Output, CacheRead: modePrice.CacheRead,
						CacheCreation: modePrice.CacheCreation, ContextTiers: modePrice.ContextTiers,
					}
				}
			}
			if normalized, err := normalizeModelPrice(price); err == nil {
				price = normalized
			} else {
				continue
			}
			key := providerName + "/" + normalizeCatalogKey(rawModel)
			if strings.HasSuffix(key, "/") {
				continue
			}
			catalog[key] = price
		}
	}
	if len(catalog) == 0 {
		return nil, errors.New("models.dev price catalog has no usable model prices")
	}
	return catalog, nil
}

func modelPriceFromModelsDev(cost *modelsDevCost, provider string, updatedAt time.Time) modelPrice {
	price := modelPrice{
		Input: cost.Input, Output: cost.Output, CacheRead: cost.CacheRead, CacheCreation: cost.CacheWrite,
		Source: "models.dev", UpdatedAt: updatedAt, ServiceTiers: make(map[string]serviceTierPrice),
	}
	if provider == "anthropic" || provider == "google-vertex-anthropic" {
		price.AccountingMode = accountingInputExcludesCache
	} else {
		price.AccountingMode = accountingInputIncludesCache
	}
	for _, tier := range cost.Tiers {
		if normalizeDimension(tier.Tier.Type) != "context" || tier.Tier.Size <= 0 {
			continue
		}
		price.ContextTiers = append(price.ContextTiers, contextPriceTier{
			Threshold: tier.Tier.Size, Input: tier.Input, Output: tier.Output,
			CacheRead: tier.CacheRead, CacheCreation: tier.CacheWrite,
		})
	}
	return price
}

func fetchPriceCatalog(ctx context.Context, sourceURL string, timeoutSeconds int) ([]byte, error) {
	parsed, err := url.Parse(sourceURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("price catalog URL is invalid or not HTTPS")
	}
	client := &http.Client{
		Timeout: time.Duration(timeoutSeconds) * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many price catalog redirects")
			}
			if request.URL.Scheme != "https" {
				return errors.New("price catalog redirects must stay on HTTPS")
			}
			return nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", pluginID+"/"+pluginVersion)
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("failed to download price catalog: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download price catalog: HTTP %d", response.StatusCode)
	}
	contentType := strings.ToLower(response.Header.Get("Content-Type"))
	if contentType != "" && !strings.Contains(contentType, "json") && !strings.Contains(contentType, "octet-stream") {
		return nil, fmt.Errorf("price catalog response is not JSON: %s", contentType)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxPriceCatalogBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read price catalog: %w", err)
	}
	if len(raw) > maxPriceCatalogBytes {
		return nil, fmt.Errorf("price catalog exceeds %d bytes", maxPriceCatalogBytes)
	}
	return raw, nil
}

func writeFileAtomic(filePath string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(filePath), ".price-cache-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err = temporary.Chmod(mode); err == nil {
		_, err = temporary.Write(data)
	}
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporaryPath, filePath)
}

func normalizeCatalogKey(value string) string {
	return normalize.CatalogKey(value)
}

func normalizeDimension(value string) string {
	return normalize.Dimension(value)
}

func cleanDimension(value string) string {
	return normalize.Text(value)
}

func cloneStringMap(input map[string]string) map[string]string {
	result := make(map[string]string, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}
