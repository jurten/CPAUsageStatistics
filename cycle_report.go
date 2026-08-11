package main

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
	AuthID       string       `json:"auth_id"`
	AuthIndex    string       `json:"auth_index,omitempty"`
	AuthName     string       `json:"auth_name,omitempty"`
	DisplayEmail string       `json:"display_email,omitempty"`
	DisplayPlan  string       `json:"display_plan,omitempty"`
	Provider     string       `json:"provider,omitempty"`
	Cycles       []cycleStats `json:"cycles"`
	cyclesAsc    []*cycleStats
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
				AuthID: cycle.AuthID, AuthIndex: cycle.AuthIndex, AuthName: cycle.AuthName,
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
	for _, account := range accounts {
		for index := range account.Cycles {
			finalizeUsage(&account.Cycles[index].Usage)
		}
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
