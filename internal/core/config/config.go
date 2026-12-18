package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Oniokey/CPAUsageStatistics/internal/core/domain"
	"gopkg.in/yaml.v3"
)

const (
	defaultDataFile       = "./data/cpa-usage-statistics.db"
	defaultPriceCacheFile = "./data/cpa-usage-statistics-prices.json"
	defaultPriceURL       = "https://models.dev/api.json"
)

type Config struct {
	Enabled              bool                 `yaml:"enabled"`
	Priority             int                  `yaml:"priority"`
	DataFile             string               `yaml:"data_file"`
	RetentionDays        int                  `yaml:"retention_days"`
	QueueSize            int                  `yaml:"queue_size"`
	FlushIntervalSeconds int                  `yaml:"flush_interval_seconds"`
	IncludeNonGeneration bool                 `yaml:"include_non_generation"`
	CycleTrackingEnabled bool                 `yaml:"cycle_tracking_enabled"`
	QuotaPollIntervalSec int                  `yaml:"quota_poll_interval_seconds"`
	USDToCNY             float64              `yaml:"usd_to_cny"`
	Timezone             string               `yaml:"timezone"`
	Pricing              domain.PricingConfig `yaml:"pricing"`
	ProviderAliases      map[string]string    `yaml:"provider_aliases"`
}

func Default() Config {
	return Config{
		Enabled:              true,
		DataFile:             defaultDataFile,
		RetentionDays:        400,
		QueueSize:            10_000,
		FlushIntervalSeconds: 1,
		CycleTrackingEnabled: true,
		QuotaPollIntervalSec: 60,
		USDToCNY:             7.20,
		Timezone:             "Asia/Shanghai",
		Pricing: domain.PricingConfig{
			AutoSync:              true,
			SourceURL:             defaultPriceURL,
			CacheFile:             defaultPriceCacheFile,
			SyncIntervalHours:     24,
			RequestTimeoutSeconds: 15,
			Manual:                make(map[string]domain.ModelPrice),
		},
		ProviderAliases: defaultProviderAliases(),
	}
}

func Parse(raw []byte) (Config, error) {
	cfg := Default()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("failed to parse plugin config: %w", err)
		}
	}
	if err := cfg.Normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) Normalize() error {
	if c == nil {
		return errors.New("plugin config is empty")
	}
	c.DataFile = expandPath(c.DataFile, defaultDataFile)
	c.Pricing.CacheFile = expandPath(c.Pricing.CacheFile, defaultPriceCacheFile)
	c.Pricing.SourceURL = strings.TrimSpace(c.Pricing.SourceURL)
	if c.Pricing.SourceURL == "" {
		c.Pricing.SourceURL = defaultPriceURL
	}
	if !strings.HasPrefix(strings.ToLower(c.Pricing.SourceURL), "https://") {
		return errors.New("pricing.source_url must use HTTPS")
	}
	if c.RetentionDays < 0 || c.RetentionDays > 3650 {
		return errors.New("retention_days must be between 0 and 3650; 0 means keep forever")
	}
	if c.QueueSize == 0 {
		c.QueueSize = 10_000
	}
	if c.QueueSize < 128 || c.QueueSize > 1_000_000 {
		return errors.New("queue_size must be between 128 and 1000000")
	}
	if c.FlushIntervalSeconds == 0 {
		c.FlushIntervalSeconds = 1
	}
	if c.FlushIntervalSeconds < 1 || c.FlushIntervalSeconds > 60 {
		return errors.New("flush_interval_seconds must be between 1 and 60")
	}
	if c.QuotaPollIntervalSec == 0 {
		c.QuotaPollIntervalSec = 60
	}
	const maxQuotaPollIntervalSeconds = 24 * 60 * 60
	if c.QuotaPollIntervalSec < 30 || c.QuotaPollIntervalSec > maxQuotaPollIntervalSeconds {
		return errors.New("quota_poll_interval_seconds must be between 30 and 86400 (max 1 day)")
	}
	if c.USDToCNY <= 0 || math.IsInf(c.USDToCNY, 0) || math.IsNaN(c.USDToCNY) {
		return errors.New("usd_to_cny must be a finite number greater than 0")
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("timezone is not a valid IANA time zone: %w", err)
	}
	if c.Pricing.SyncIntervalHours == 0 {
		c.Pricing.SyncIntervalHours = 24
	}
	if c.Pricing.SyncIntervalHours < 1 || c.Pricing.SyncIntervalHours > 720 {
		return errors.New("pricing.sync_interval_hours must be between 1 and 720")
	}
	if c.Pricing.RequestTimeoutSeconds == 0 {
		c.Pricing.RequestTimeoutSeconds = 15
	}
	if c.Pricing.RequestTimeoutSeconds < 1 || c.Pricing.RequestTimeoutSeconds > 60 {
		return errors.New("pricing.request_timeout_seconds must be between 1 and 60")
	}
	if c.Pricing.Manual == nil {
		c.Pricing.Manual = make(map[string]domain.ModelPrice)
	}
	manual := make(map[string]domain.ModelPrice, len(c.Pricing.Manual))
	for rawKey, rawPrice := range c.Pricing.Manual {
		key := strings.Trim(strings.ToLower(strings.TrimSpace(rawKey)), "/")
		if key == "" {
			return errors.New("pricing.manual contains an empty model name")
		}
		price, err := normalizeManualPrice(rawPrice)
		if err != nil {
			return fmt.Errorf("pricing.manual.%s: %w", rawKey, err)
		}
		price.Source = "manual"
		manual[key] = price
	}
	c.Pricing.Manual = manual
	aliases := defaultProviderAliases()
	for source, target := range c.ProviderAliases {
		source = strings.ToLower(strings.TrimSpace(source))
		target = strings.ToLower(strings.TrimSpace(target))
		if source != "" && target != "" {
			aliases[source] = target
		}
	}
	c.ProviderAliases = aliases
	return nil
}

func normalizeManualPrice(price domain.ModelPrice) (domain.ModelPrice, error) {
	validate := func(input, output, cacheRead, cacheCreation float64) error {
		for name, value := range map[string]float64{"input": input, "output": output, "cache_read": cacheRead, "cache_creation": cacheCreation} {
			if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) || value > 1_000_000 {
				return fmt.Errorf("%s must be a finite number between 0 and 1000000", name)
			}
		}
		return nil
	}
	if err := validate(price.Input, price.Output, price.CacheRead, price.CacheCreation); err != nil {
		return domain.ModelPrice{}, err
	}
	if price.AccountingMode != "" && price.AccountingMode != "input_includes_cache" && price.AccountingMode != "input_excludes_cache" {
		return domain.ModelPrice{}, errors.New("accounting_mode must be input_includes_cache or input_excludes_cache")
	}
	for index, tier := range price.ContextTiers {
		if tier.Threshold <= 0 {
			return domain.ModelPrice{}, fmt.Errorf("context_tiers[%d].threshold must be greater than 0", index)
		}
		if err := validate(tier.Input, tier.Output, tier.CacheRead, tier.CacheCreation); err != nil {
			return domain.ModelPrice{}, fmt.Errorf("context_tiers[%d]: %w", index, err)
		}
	}
	sort.Slice(price.ContextTiers, func(i, j int) bool { return price.ContextTiers[i].Threshold < price.ContextTiers[j].Threshold })
	normalizedTiers := make(map[string]domain.ServiceTierPrice, len(price.ServiceTiers))
	for rawName, tier := range price.ServiceTiers {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if name == "" {
			return domain.ModelPrice{}, errors.New("service_tiers contains an empty name")
		}
		if err := validate(tier.Input, tier.Output, tier.CacheRead, tier.CacheCreation); err != nil {
			return domain.ModelPrice{}, fmt.Errorf("service_tiers.%s: %w", rawName, err)
		}
		for index, contextTier := range tier.ContextTiers {
			if contextTier.Threshold <= 0 {
				return domain.ModelPrice{}, fmt.Errorf("service_tiers.%s.context_tiers[%d].threshold must be greater than 0", rawName, index)
			}
			if err := validate(contextTier.Input, contextTier.Output, contextTier.CacheRead, contextTier.CacheCreation); err != nil {
				return domain.ModelPrice{}, fmt.Errorf("service_tiers.%s.context_tiers[%d]: %w", rawName, index, err)
			}
		}
		sort.Slice(tier.ContextTiers, func(i, j int) bool { return tier.ContextTiers[i].Threshold < tier.ContextTiers[j].Threshold })
		normalizedTiers[name] = tier
	}
	price.ServiceTiers = normalizedTiers
	return price, nil
}

func expandPath(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fallback
	}
	value = os.ExpandEnv(value)
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if value == "~" {
				value = home
			} else {
				value = filepath.Join(home, strings.TrimPrefix(value, "~/"))
			}
		}
	}
	if absolute, err := filepath.Abs(value); err == nil {
		return filepath.Clean(absolute)
	}
	return filepath.Clean(value)
}

func defaultProviderAliases() map[string]string {
	return map[string]string{
		"codex":             "openai",
		"openai":            "openai",
		"claude":            "anthropic",
		"anthropic":         "anthropic",
		"gemini":            "google",
		"antigravity":       "google",
		"aistudio":          "google",
		"google":            "google",
		"vertex":            "google-vertex",
		"xai":               "xai",
		"grok":              "xai",
		"kimi":              "moonshotai",
		"moonshot":          "moonshotai",
		"deepseek":          "deepseek",
		"zhipu":             "zhipuai",
		"zhipuai":           "zhipuai",
		"glm":               "zhipuai",
		"minimax":           "minimax",
		"openai-compatible": "",
	}
}
