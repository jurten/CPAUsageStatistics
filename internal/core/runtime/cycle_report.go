package runtime

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

type cycleReportResponse struct {
	GeneratedAt       time.Time           `json:"generated_at"`
	Currency          currencyInfo        `json:"currency"`
	EstimateBasis     string              `json:"estimate_basis"`
	BillingDisclaimer string              `json:"billing_disclaimer"`
	RetentionDays     int                 `json:"retention_days"`
	Timezone          string              `json:"timezone"`
	Monitor           quotaMonitorStatus  `json:"monitor"`
	Accounts          []accountCycleStats `json:"accounts"`
}

type accountCycleStats struct {
	AuthID              string             `json:"auth_id"`
	Status              string             `json:"status"`
	StatusReason        string             `json:"status_reason,omitempty"`
	AuthIndex           string             `json:"auth_index,omitempty"`
	AuthName            string             `json:"auth_name,omitempty"`
	DisplayEmail        string             `json:"display_email,omitempty"`
	DisplayPlan         string             `json:"display_plan,omitempty"`
	Provider            string             `json:"provider,omitempty"`
	UsedPercent         *float64           `json:"used_percent,omitempty"`
	EstimatedQuotaUSD   *float64           `json:"estimated_quota_usd,omitempty"`
	EstimatedQuotaCNY   *float64           `json:"estimated_quota_cny,omitempty"`
	QuotaEstimateBasis  string             `json:"quota_estimate_basis,omitempty"`
	QuotaSourceWindow   string             `json:"quota_source_window,omitempty"`
	QuotaLastObservedAt *time.Time         `json:"quota_last_observed_at,omitempty"`
	QuotaLastSuccessAt  *time.Time         `json:"quota_last_success_at,omitempty"`
	QuotaError          string             `json:"quota_error,omitempty"`
	QuotaWindows        []quotaWindowStats `json:"quota_windows,omitempty"`
	Cycles              []cycleStats       `json:"cycles"`
	cyclesAsc           []*cycleStats
}

type quotaWindowStats struct {
	ID                string     `json:"id"`
	Label             string     `json:"label"`
	UsedPercent       *float64   `json:"used_percent,omitempty"`
	EquivalentUSD     float64    `json:"equivalent_usd"`
	EquivalentCNY     float64    `json:"equivalent_cny"`
	EstimatedQuotaUSD *float64   `json:"estimated_quota_usd,omitempty"`
	EstimatedQuotaCNY *float64   `json:"estimated_quota_cny,omitempty"`
	ResetAt           *time.Time `json:"reset_at,omitempty"`
	WindowSeconds     int64      `json:"window_seconds,omitempty"`
}

type cycleStats struct {
	ID              string      `json:"id"`
	StartedAt       time.Time   `json:"started_at"`
	EndedAt         *time.Time  `json:"ended_at,omitempty"`
	DurationSeconds int64       `json:"duration_seconds"`
	StartedBy       string      `json:"started_by"`
	EndedBy         string      `json:"ended_by,omitempty"`
	ResetDetectedAt *time.Time  `json:"reset_detected_at,omitempty"`
	TriggerWindows  []string    `json:"trigger_windows,omitempty"`
	Partial         bool        `json:"partial,omitempty"`
	Status          string      `json:"status"`
	Usage           usageTotals `json:"usage"`
}

func buildCycleReport(ctx context.Context, query url.Values, cfg pluginConfig, store *usageStore, prices *priceManager, monitor *quotaMonitor) (cycleReportResponse, error) {
	if store == nil || prices == nil {
		return cycleReportResponse{}, fmt.Errorf("插件尚未初始化")
	}
	if err := store.flush(ctx); err != nil {
		return cycleReportResponse{}, err
	}
	cycles, err := store.listCycles()
	if err != nil {
		return cycleReportResponse{}, err
	}
	now := time.Now().UTC()
	response := cycleReportResponse{
		GeneratedAt: now, Currency: currencyInfo{USDToCNY: cfg.USDToCNY, USD: "USD", CNY: "CNY"},
		EstimateBasis: "current_price_book", RetentionDays: cfg.RetentionDays, Timezone: cfg.Timezone, Monitor: monitor.snapshotStatus(),
		BillingDisclaimer: "周期金额按当前模型价格与固定汇率计算，仅代表等效 API 成本；周期用量回看范围受 retention_days 逐请求保留期限约束。",
	}
	authFilter := strings.TrimSpace(query.Get("auth_id"))
	accounts := make(map[string]*accountCycleStats)
	var earliest time.Time
	for _, cycle := range cycles {
		if authFilter != "" && authFilter != cycle.AuthID && authFilter != cycle.AuthIndex && authFilter != cycle.AuthName {
			continue
		}
		account := accounts[cycle.AuthID]
		if account == nil {
			displaySource := cycle.AuthName
			if displaySource == "" {
				displaySource = cycle.AuthID
			}
			email, plan := parseAuthDisplay(displaySource)
			account = &accountCycleStats{
				AuthID: cycle.AuthID, Status: "enabled", AuthIndex: cycle.AuthIndex, AuthName: cycle.AuthName,
				DisplayEmail: email, DisplayPlan: plan, Provider: cycle.Provider,
			}
			accounts[cycle.AuthID] = account
		}
		end := cycle.EndedAt
		status := "closed"
		if end.IsZero() {
			end = now
			status = "active"
		}
		var endedAt *time.Time
		if !cycle.EndedAt.IsZero() {
			value := cycle.EndedAt
			endedAt = &value
		}
		var resetDetectedAt *time.Time
		if !cycle.ResetDetectedAt.IsZero() {
			value := cycle.ResetDetectedAt
			resetDetectedAt = &value
		}
		item := cycleStats{
			ID: cycle.ID, StartedAt: cycle.StartedAt, EndedAt: endedAt,
			DurationSeconds: maxInt64(0, int64(end.Sub(cycle.StartedAt)/time.Second)),
			StartedBy:       cycle.StartedBy, EndedBy: cycle.EndedBy, ResetDetectedAt: resetDetectedAt,
			TriggerWindows: append([]string(nil), cycle.TriggerWindows...), Partial: cycle.Partial, Status: status,
		}
		account.Cycles = append(account.Cycles, item)
		if earliest.IsZero() || cycle.StartedAt.Before(earliest) {
			earliest = cycle.StartedAt
		}
	}
	monitorSnapshot := quotaMonitorStatus{}
	if monitor != nil {
		monitorSnapshot = monitor.snapshotStatus()
		for _, status := range monitorSnapshot.Accounts {
			if authFilter != "" && authFilter != status.AuthID && authFilter != status.AuthIndex && authFilter != status.AuthName {
				continue
			}
			account := findCycleAccount(accounts, status)
			if account == nil {
				account = &accountCycleStats{
					AuthID: status.AuthID, Status: status.Status, StatusReason: status.StatusReason, AuthIndex: status.AuthIndex, AuthName: status.AuthName,
					DisplayEmail: status.DisplayEmail, DisplayPlan: status.DisplayPlan, Provider: status.Provider,
				}
				accounts[status.AuthID] = account
			} else {
				account.Status = status.Status
				account.StatusReason = status.StatusReason
				if account.AuthIndex == "" {
					account.AuthIndex = status.AuthIndex
				}
				if account.AuthName == "" {
					account.AuthName = status.AuthName
				}
			}
		}
	}
	byAuthID := make(map[string]*accountCycleStats)
	byAuthIndex := make(map[string]*accountCycleStats)
	byName := make(map[string]*accountCycleStats)
	for _, account := range accounts {
		sort.Slice(account.Cycles, func(i, j int) bool { return account.Cycles[i].StartedAt.Before(account.Cycles[j].StartedAt) })
		for index := range account.Cycles {
			account.cyclesAsc = append(account.cyclesAsc, &account.Cycles[index])
		}
		byAuthID[account.AuthID] = account
		if account.AuthIndex != "" {
			byAuthIndex[account.AuthIndex] = account
		}
		if account.AuthName != "" {
			byName[account.AuthName] = account
		}
	}
	if !earliest.IsZero() {
		err = store.query(ctx, earliest, now.Add(time.Nanosecond), func(event usageEvent) error {
			account := cycleAccountForEvent(event, byAuthID, byAuthIndex, byName)
			if account == nil {
				return nil
			}
			index := sort.Search(len(account.cyclesAsc), func(index int) bool {
				return account.cyclesAsc[index].StartedAt.After(event.RequestedAt)
			}) - 1
			if index < 0 {
				return nil
			}
			cycle := account.cyclesAsc[index]
			if cycle.EndedAt != nil && !event.RequestedAt.Before(*cycle.EndedAt) {
				return nil
			}
			addUsage(&cycle.Usage, event, estimateCost(event, prices), cfg.USDToCNY)
			return nil
		})
		if err != nil {
			return cycleReportResponse{}, err
		}
	}
	windowUsage := collectQuotaWindowUsage(ctx, monitorSnapshot, store, prices, now, cfg.USDToCNY)
	for _, account := range accounts {
		for index := range account.Cycles {
			finalizeUsage(&account.Cycles[index].Usage)
		}
		applyQuotaStatus(account, monitorSnapshot, cfg.USDToCNY)
		applyQuotaWindowStats(account, monitorSnapshot, windowUsage)
		sort.Slice(account.Cycles, func(i, j int) bool { return account.Cycles[i].StartedAt.After(account.Cycles[j].StartedAt) })
		account.cyclesAsc = nil
		response.Accounts = append(response.Accounts, *account)
	}
	sort.Slice(response.Accounts, func(i, j int) bool {
		left, right := response.Accounts[i], response.Accounts[j]
		if len(left.Cycles) > 0 && len(right.Cycles) > 0 && !left.Cycles[0].StartedAt.Equal(right.Cycles[0].StartedAt) {
			return left.Cycles[0].StartedAt.After(right.Cycles[0].StartedAt)
		}
		return left.AuthID < right.AuthID
	})
	return response, nil
}

type quotaWindowUsage struct {
	EquivalentUSD float64
	EquivalentCNY float64
}

func collectQuotaWindowUsage(ctx context.Context, monitor quotaMonitorStatus, store *usageStore, prices *priceManager, now time.Time, usdToCNY float64) map[string]map[string]quotaWindowUsage {
	result := make(map[string]map[string]quotaWindowUsage)
	if store == nil || prices == nil || len(monitor.Accounts) == 0 {
		return result
	}
	_ = store.query(ctx, time.Time{}, now.Add(time.Nanosecond), func(event usageEvent) error {
		for _, account := range monitor.Accounts {
			if !eventMatchesQuotaAccount(event, quotaAccount{AuthID: account.AuthID, AuthIndex: account.AuthIndex, Name: account.AuthName}) {
				continue
			}
			for _, window := range account.Windows {
				seconds := window.WindowSeconds
				if seconds <= 0 {
					seconds = quotaWindowSeconds(window.Label)
				}
				if seconds <= 0 || window.ResetAt == nil {
					continue
				}
				start := window.ResetAt.Add(-time.Duration(seconds) * time.Second)
				if event.RequestedAt.Before(start) || !event.RequestedAt.Before(now.Add(time.Nanosecond)) {
					continue
				}
				estimate := estimateCost(event, prices)
				byWindow := result[account.AuthID]
				if byWindow == nil {
					byWindow = make(map[string]quotaWindowUsage)
					result[account.AuthID] = byWindow
				}
				value := byWindow[window.ID]
				value.EquivalentUSD += estimate.TotalUSD
				value.EquivalentCNY += estimate.TotalUSD * usdToCNY
				byWindow[window.ID] = value
			}
		}
		return nil
	})
	return result
}

func quotaWindowSeconds(label string) int64 {
	if label == "5 小时" {
		return 5 * 60 * 60
	}
	if label == "周" {
		return 7 * 24 * 60 * 60
	}
	return 0
}

func applyQuotaWindowStats(account *accountCycleStats, monitor quotaMonitorStatus, usage map[string]map[string]quotaWindowUsage) {
	if account == nil {
		return
	}
	var quota *quotaAccountStatus
	for index := range monitor.Accounts {
		candidate := &monitor.Accounts[index]
		if authIdentifiersMatch(candidate.AuthID, account.AuthID) || (candidate.AuthIndex != "" && candidate.AuthIndex == account.AuthIndex) || (candidate.AuthName != "" && authIdentifiersMatch(candidate.AuthName, account.AuthName)) {
			quota = candidate
			break
		}
	}
	if quota == nil {
		return
	}
	values := usage[quota.AuthID]
	account.QuotaWindows = make([]quotaWindowStats, 0, len(quota.Windows))
	for _, window := range quota.Windows {
		item := quotaWindowStats{ID: window.ID, Label: window.Label, UsedPercent: window.UsedPercent, WindowSeconds: window.WindowSeconds}
		item.EquivalentUSD = values[window.ID].EquivalentUSD
		item.EquivalentCNY = values[window.ID].EquivalentCNY
		item.ResetAt = window.ResetAt
		if window.UsedPercent != nil && *window.UsedPercent > 0 && item.EquivalentUSD > 0 {
			estimatedUSD := item.EquivalentUSD / (*window.UsedPercent / 100)
			estimatedCNY := item.EquivalentCNY / (*window.UsedPercent / 100)
			item.EstimatedQuotaUSD = &estimatedUSD
			item.EstimatedQuotaCNY = &estimatedCNY
		}
		account.QuotaWindows = append(account.QuotaWindows, item)
	}
}

func findCycleAccount(accounts map[string]*accountCycleStats, status quotaAccountStatus) *accountCycleStats {
	for _, account := range accounts {
		if authIdentifiersMatch(account.AuthID, status.AuthID) || (status.AuthIndex != "" && account.AuthIndex == status.AuthIndex) || (status.AuthName != "" && authIdentifiersMatch(account.AuthName, status.AuthName)) {
			return account
		}
	}
	return nil
}

func applyQuotaStatus(account *accountCycleStats, monitor quotaMonitorStatus, usdToCNY float64) {
	if account == nil {
		return
	}
	var quota *quotaAccountStatus
	for index := range monitor.Accounts {
		candidate := &monitor.Accounts[index]
		if authIdentifiersMatch(candidate.AuthID, account.AuthID) || (candidate.AuthIndex != "" && candidate.AuthIndex == account.AuthIndex) || (candidate.AuthName != "" && authIdentifiersMatch(candidate.AuthName, account.AuthName)) {
			quota = candidate
			break
		}
	}
	if quota == nil {
		return
	}
	account.UsedPercent = quota.UsedPercent
	account.QuotaSourceWindow = quota.SourceWindow
	account.QuotaLastObservedAt = quota.LastObservedAt
	account.QuotaLastSuccessAt = quota.LastSuccessAt
	account.QuotaError = quota.Error
	account.Status = quota.Status
	account.StatusReason = quota.StatusReason
	if quota.UsedPercent == nil || *quota.UsedPercent <= 0 {
		return
	}
	var active *cycleStats
	for index := range account.Cycles {
		if account.Cycles[index].Status == "active" {
			active = &account.Cycles[index]
			break
		}
	}
	if active == nil || active.Usage.TotalUSD <= 0 {
		return
	}
	estimatedUSD := active.Usage.TotalUSD / (*quota.UsedPercent / 100)
	if estimatedUSD <= 0 {
		return
	}
	estimatedCNY := estimatedUSD * usdToCNY
	account.EstimatedQuotaUSD = &estimatedUSD
	account.EstimatedQuotaCNY = &estimatedCNY
	account.QuotaEstimateBasis = "当前周期等效成本 ÷ 主额度已使用百分比；仅为估算"
}

func cycleAccountForEvent(event usageEvent, byAuthID, byAuthIndex, byName map[string]*accountCycleStats) *accountCycleStats {
	if event.AuthIndex != "" {
		if account := byAuthIndex[event.AuthIndex]; account != nil {
			return account
		}
	}
	for _, value := range []string{event.AuthID, usageAccountKey(event)} {
		if account := byAuthID[value]; account != nil {
			return account
		}
		base := value
		if separator := strings.LastIndexAny(base, `/\\`); separator >= 0 {
			base = base[separator+1:]
		}
		if account := byName[base]; account != nil {
			return account
		}
	}
	return nil
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
