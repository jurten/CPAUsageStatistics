package domain

import "time"

type Config struct {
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
	Pricing              PricingConfig     `yaml:"pricing"`
	ProviderAliases      map[string]string `yaml:"provider_aliases"`
}

type PricingConfig struct {
	AutoSync              bool                  `yaml:"auto_sync"`
	SourceURL             string                `yaml:"source_url"`
	CacheFile             string                `yaml:"cache_file"`
	SyncIntervalHours     int                   `yaml:"sync_interval_hours"`
	RequestTimeoutSeconds int                   `yaml:"request_timeout_seconds"`
	Manual                map[string]ModelPrice `yaml:"manual"`
}

type TokenRates struct {
	Input         float64 `yaml:"input" json:"input"`
	Output        float64 `yaml:"output" json:"output"`
	CacheRead     float64 `yaml:"cache_read" json:"cache_read"`
	CacheCreation float64 `yaml:"cache_creation" json:"cache_creation"`
}

type ContextPriceTier struct {
	Threshold     int64   `yaml:"threshold" json:"threshold"`
	Input         float64 `yaml:"input" json:"input"`
	Output        float64 `yaml:"output" json:"output"`
	CacheRead     float64 `yaml:"cache_read" json:"cache_read"`
	CacheCreation float64 `yaml:"cache_creation" json:"cache_creation"`
}

func (p ContextPriceTier) Rates() TokenRates {
	return TokenRates{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheCreation: p.CacheCreation}
}

type ServiceTierPrice struct {
	Input         float64            `yaml:"input" json:"input"`
	Output        float64            `yaml:"output" json:"output"`
	CacheRead     float64            `yaml:"cache_read" json:"cache_read"`
	CacheCreation float64            `yaml:"cache_creation" json:"cache_creation"`
	ContextTiers  []ContextPriceTier `yaml:"context_tiers" json:"context_tiers,omitempty"`
}

func (p ServiceTierPrice) Rates() TokenRates {
	return TokenRates{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheCreation: p.CacheCreation}
}

type ModelPrice struct {
	Input          float64                     `yaml:"input" json:"input"`
	Output         float64                     `yaml:"output" json:"output"`
	CacheRead      float64                     `yaml:"cache_read" json:"cache_read"`
	CacheCreation  float64                     `yaml:"cache_creation" json:"cache_creation"`
	AccountingMode string                      `yaml:"accounting_mode" json:"accounting_mode,omitempty"`
	ContextTiers   []ContextPriceTier          `yaml:"context_tiers" json:"context_tiers,omitempty"`
	ServiceTiers   map[string]ServiceTierPrice `yaml:"service_tiers" json:"service_tiers,omitempty"`
	Source         string                      `yaml:"-" json:"source,omitempty"`
	UpdatedAt      time.Time                   `yaml:"-" json:"updated_at,omitempty"`
}

func (p ModelPrice) Rates() TokenRates {
	return TokenRates{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheCreation: p.CacheCreation}
}

type UsageEvent struct {
	Provider            string        `json:"provider,omitempty"`
	ExecutorType        string        `json:"executor_type,omitempty"`
	Model               string        `json:"model,omitempty"`
	Alias               string        `json:"alias,omitempty"`
	AuthID              string        `json:"auth_id,omitempty"`
	AuthIndex           string        `json:"auth_index,omitempty"`
	AuthType            string        `json:"auth_type,omitempty"`
	TraceID             string        `json:"trace_id,omitempty"`
	ReasoningEffort     string        `json:"reasoning_effort,omitempty"`
	ServiceTier         string        `json:"service_tier,omitempty"`
	Generate            bool          `json:"generate"`
	RequestedAt         time.Time     `json:"requested_at"`
	Latency             time.Duration `json:"latency_ns,omitempty"`
	TTFT                time.Duration `json:"ttft_ns,omitempty"`
	Failed              bool          `json:"failed,omitempty"`
	FailureStatusCode   int           `json:"failure_status_code,omitempty"`
	InputTokens         int64         `json:"input_tokens,omitempty"`
	OutputTokens        int64         `json:"output_tokens,omitempty"`
	ReasoningTokens     int64         `json:"reasoning_tokens,omitempty"`
	CachedTokens        int64         `json:"cached_tokens,omitempty"`
	CacheReadTokens     int64         `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64         `json:"cache_creation_tokens,omitempty"`
	TotalTokens         int64         `json:"total_tokens,omitempty"`
}

type QuotaAccount struct {
	AuthID    string `json:"auth_id"`
	AuthIndex string `json:"auth_index,omitempty"`
	Name      string `json:"name,omitempty"`
	Provider  string `json:"provider,omitempty"`
}

type QuotaWindowSnapshot struct {
	ID            string    `json:"id"`
	UsedPercent   *float64  `json:"used_percent,omitempty"`
	ResetAt       time.Time `json:"reset_at"`
	WindowSeconds int64     `json:"window_seconds,omitempty"`
}

type QuotaSnapshot struct {
	ObservedAt time.Time             `json:"observed_at"`
	Windows    []QuotaWindowSnapshot `json:"windows"`
}

type QuotaResetBoundary struct {
	At       time.Time
	Source   string
	Windows  []string
	Detected time.Time
}

type UsageCycle struct {
	ID              string    `json:"id"`
	AuthID          string    `json:"auth_id"`
	AuthIndex       string    `json:"auth_index,omitempty"`
	AuthName        string    `json:"auth_name,omitempty"`
	Provider        string    `json:"provider,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	EndedAt         time.Time `json:"ended_at,omitempty"`
	StartedBy       string    `json:"started_by"`
	EndedBy         string    `json:"ended_by,omitempty"`
	ResetDetectedAt time.Time `json:"reset_detected_at,omitempty"`
	TriggerWindows  []string  `json:"trigger_windows,omitempty"`
	Partial         bool      `json:"partial,omitempty"`
}
