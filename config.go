package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultDataFile       = "./data/cpa-usage-statistics.db"
	defaultPriceCacheFile = "./data/cpa-usage-statistics-prices.json"
	defaultPriceURL       = "https://models.dev/api.json"
)

type pluginConfig struct {
	Enabled              bool              `yaml:"enabled"`
	Priority             int               `yaml:"priority"`
	DataFile             string            `yaml:"data_file"`
	RetentionDays        int               `yaml:"retention_days"`
	QueueSize            int               `yaml:"queue_size"`
	FlushIntervalSeconds int               `yaml:"flush_interval_seconds"`
	IncludeNonGeneration bool              `yaml:"include_non_generation"`
	CycleTrackingEnabled bool              `yaml:"cycle_tracking_enabled"`
	QuotaPollIntervalSec int               `yaml:"quota_poll_interval_seconds"`
	USDToCNY             float64           `yaml:"usd_to_cny"`
	Timezone             string            `yaml:"timezone"`
	Pricing              pricingConfig     `yaml:"pricing"`
	ProviderAliases      map[string]string `yaml:"provider_aliases"`
}

type pricingConfig struct {
	AutoSync              bool                  `yaml:"auto_sync"`
	SourceURL             string                `yaml:"source_url"`
	CacheFile             string                `yaml:"cache_file"`
	SyncIntervalHours     int                   `yaml:"sync_interval_hours"`
	RequestTimeoutSeconds int                   `yaml:"request_timeout_seconds"`
	Manual                map[string]modelPrice `yaml:"manual"`
}

func defaultConfig() pluginConfig {
	return pluginConfig{
		Enabled:              true,
		DataFile:             defaultDataFile,
		RetentionDays:        400,
		QueueSize:            10_000,
		FlushIntervalSeconds: 1,
		CycleTrackingEnabled: true,
		QuotaPollIntervalSec: 60,
		USDToCNY:             7.20,
		Timezone:             "Asia/Shanghai",
		Pricing: pricingConfig{
			AutoSync:              true,
			SourceURL:             defaultPriceURL,
			CacheFile:             defaultPriceCacheFile,
			SyncIntervalHours:     24,
			RequestTimeoutSeconds: 15,
			Manual:                make(map[string]modelPrice),
		},
		ProviderAliases: defaultProviderAliases(),
	}
}

func parseConfig(raw []byte) (pluginConfig, error) {
	cfg := defaultConfig()
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return pluginConfig{}, fmt.Errorf("解析插件配置失败: %w", err)
		}
	}
	if err := cfg.normalize(); err != nil {
		return pluginConfig{}, err
	}
	return cfg, nil
}

func (c *pluginConfig) normalize() error {
	if c == nil {
		return errors.New("插件配置为空")
	}
	c.DataFile = expandPath(c.DataFile, defaultDataFile)
	c.Pricing.CacheFile = expandPath(c.Pricing.CacheFile, defaultPriceCacheFile)
	c.Pricing.SourceURL = strings.TrimSpace(c.Pricing.SourceURL)
	if c.Pricing.SourceURL == "" {
		c.Pricing.SourceURL = defaultPriceURL
	}
	if !strings.HasPrefix(strings.ToLower(c.Pricing.SourceURL), "https://") {
		return errors.New("pricing.source_url 必须使用 HTTPS")
	}
	if c.RetentionDays < 0 || c.RetentionDays > 3650 {
		return errors.New("retention_days 必须在 0 到 3650 之间，0 表示永久保留")
	}
	if c.QueueSize == 0 {
		c.QueueSize = 10_000
	}
	if c.QueueSize < 128 || c.QueueSize > 1_000_000 {
		return errors.New("queue_size 必须在 128 到 1000000 之间")
	}
	if c.FlushIntervalSeconds == 0 {
		c.FlushIntervalSeconds = 1
	}
	if c.FlushIntervalSeconds < 1 || c.FlushIntervalSeconds > 60 {
		return errors.New("flush_interval_seconds 必须在 1 到 60 之间")
	}
	if c.QuotaPollIntervalSec == 0 {
		c.QuotaPollIntervalSec = 60
	}
	const maxQuotaPollIntervalSeconds = 24 * 60 * 60
	if c.QuotaPollIntervalSec < 30 || c.QuotaPollIntervalSec > maxQuotaPollIntervalSeconds {
		return errors.New("quota_poll_interval_seconds 必须在 30 到 86400 之间（最长 1 Day）")
	}
	if c.USDToCNY <= 0 || math.IsInf(c.USDToCNY, 0) || math.IsNaN(c.USDToCNY) {
		return errors.New("usd_to_cny 必须是大于 0 的有限数值")
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("timezone 不是有效的 IANA 时区: %w", err)
	}
	if c.Pricing.SyncIntervalHours == 0 {
		c.Pricing.SyncIntervalHours = 24
	}
	if c.Pricing.SyncIntervalHours < 1 || c.Pricing.SyncIntervalHours > 720 {
		return errors.New("pricing.sync_interval_hours 必须在 1 到 720 之间")
	}
	if c.Pricing.RequestTimeoutSeconds == 0 {
		c.Pricing.RequestTimeoutSeconds = 15
	}
	if c.Pricing.RequestTimeoutSeconds < 1 || c.Pricing.RequestTimeoutSeconds > 60 {
		return errors.New("pricing.request_timeout_seconds 必须在 1 到 60 之间")
	}
	if c.Pricing.Manual == nil {
		c.Pricing.Manual = make(map[string]modelPrice)
	}
	manual := make(map[string]modelPrice, len(c.Pricing.Manual))
	for rawKey, rawPrice := range c.Pricing.Manual {
		key := normalizeCatalogKey(rawKey)
		if key == "" {
			return errors.New("pricing.manual 包含空模型名")
		}
		price, err := normalizeModelPrice(rawPrice)
		if err != nil {
			return fmt.Errorf("pricing.manual.%s: %w", rawKey, err)
		}
		price.Source = "manual"
		manual[key] = price
	}
	c.Pricing.Manual = manual
	aliases := defaultProviderAliases()
	for source, target := range c.ProviderAliases {
		source = normalizeDimension(source)
		target = normalizeDimension(target)
		if source != "" && target != "" {
			aliases[source] = target
		}
	}
	c.ProviderAliases = aliases
	return nil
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
