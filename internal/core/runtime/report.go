package runtime

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
)

type reportResponse struct {
	GeneratedAt       time.Time           `json:"generated_at"`
	Range             reportRange         `json:"range"`
	Currency          currencyInfo        `json:"currency"`
	EstimateBasis     string              `json:"estimate_basis"`
	BillingDisclaimer string              `json:"billing_disclaimer"`
	Totals            usageTotals         `json:"totals"`
	Accounts          []accountStats      `json:"accounts"`
	Models            []modelStats        `json:"models"`
	Series            []seriesPoint       `json:"series"`
	MissingPrices     []missingPriceStats `json:"missing_prices"`
	Pricing           pricingStatus       `json:"pricing"`
}

type reportRange struct {
	Name string    `json:"name"`
	From time.Time `json:"from,omitempty"`
	To   time.Time `json:"to"`
}

type currencyInfo struct {
	USDToCNY float64 `json:"usd_to_cny"`
	USD      string  `json:"usd"`
	CNY      string  `json:"cny"`
}

type usageTotals struct {
	Attempts            int64 `json:"upstream_attempts"`
	FailedAttempts      int64 `json:"failed_attempts"`
	Uncorrelated        int64 `json:"uncorrelated_attempts"`
	traces              map[string]traceState
	Requests            int64   `json:"requests"`
	FailedRequests      int64   `json:"failed_requests"`
	PricedRequests      int64   `json:"priced_requests"`
	UnpricedRequests    int64   `json:"unpriced_requests"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	ReasoningTokens     int64   `json:"reasoning_tokens"`
	CachedTokens        int64   `json:"cached_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	PricedTokens        int64   `json:"priced_tokens"`
	UnpricedTokens      int64   `json:"unpriced_tokens"`
	PriceCoverage       float64 `json:"price_coverage"`
	AverageLatencyMS    float64 `json:"average_latency_ms"`
	AverageTTFTMS       float64 `json:"average_ttft_ms"`
	InputUSD            float64 `json:"input_usd"`
	OutputUSD           float64 `json:"output_usd"`
	CacheReadUSD        float64 `json:"cache_read_usd"`
	CacheCreationUSD    float64 `json:"cache_creation_usd"`
	TotalUSD            float64 `json:"total_usd"`
	TotalCNY            float64 `json:"total_cny"`
	latencyNS           int64
	ttftNS              int64
	ttftRequests        int64
}

type accountStats struct {
	AuthID       string      `json:"auth_id"`
	Status       string      `json:"status"`
	StatusReason string      `json:"status_reason,omitempty"`
	DisplayEmail string      `json:"display_email,omitempty"`
	DisplayPlan  string      `json:"display_plan,omitempty"`
	AuthIndex    string      `json:"auth_index,omitempty"`
	AuthType     string      `json:"auth_type,omitempty"`
	Providers    []string    `json:"providers"`
	Models       []string    `json:"models"`
	Usage        usageTotals `json:"usage"`
	providers    map[string]struct{}
	models       map[string]struct{}
}

type modelStats struct {
	Provider string      `json:"provider"`
	Model    string      `json:"model"`
	Usage    usageTotals `json:"usage"`
}

type seriesPoint struct {
	Attempts int64   `json:"upstream_attempts"`
	Date     string  `json:"date"`
	Requests int64   `json:"requests"`
	Tokens   int64   `json:"tokens"`
	USD      float64 `json:"usd"`
	CNY      float64 `json:"cny"`
}

type missingPriceStats struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

func buildReport(ctx context.Context, query url.Values, cfg pluginConfig, store *usageStore, prices *priceManager, monitors ...*quotaMonitor) (reportResponse, error) {
	if store == nil || prices == nil {
		return reportResponse{}, fmt.Errorf("plugin is not initialized yet")
	}
	location, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return reportResponse{}, err
	}
	reportWindow, err := parseReportRange(query, location, time.Now().UTC())
	if err != nil {
		return reportResponse{}, err
	}
	authFilter := strings.TrimSpace(query.Get("auth_id"))
	response := reportResponse{
		GeneratedAt:       time.Now().UTC(),
		Range:             reportWindow,
		Currency:          currencyInfo{USDToCNY: cfg.USDToCNY, USD: "USD", CNY: "CNY"},
		EstimateBasis:     "current_price_book",
		BillingDisclaimer: "Amounts are equivalent API cost estimates based on current model prices and a fixed exchange rate; they are not actual OAuth/subscription bills. Reasoning tokens are usually included in output tokens and are not billed twice.",
		Pricing:           prices.status(),
	}
	accounts := make(map[string]*accountStats)
	models := make(map[string]*modelStats)
	series := make(map[string]*seriesPoint)
	missing := make(map[string]*missingPriceStats)
	err = store.query(ctx, reportWindow.From, reportWindow.To, func(event usageEvent) error {
		accountKey := usageAccountKey(event)
		if authFilter != "" && accountKey != authFilter && event.AuthID != authFilter && event.AuthIndex != authFilter {
			return nil
		}
		estimate := estimateCost(event, prices)
		newRequest := addUsage(&response.Totals, event, estimate, cfg.USDToCNY)
		account := accounts[accountKey]
		if account == nil {
			displayEmail, displayPlan := parseAuthDisplay(accountKey)
			account = &accountStats{
				AuthID: accountKey, Status: "enabled", DisplayEmail: displayEmail, DisplayPlan: displayPlan, AuthIndex: event.AuthIndex, AuthType: event.AuthType,
				providers: make(map[string]struct{}), models: make(map[string]struct{}),
			}
			accounts[accountKey] = account
		}
		if event.Provider != "" {
			account.providers[event.Provider] = struct{}{}
		}
		if event.Model != "" {
			account.models[event.Model] = struct{}{}
		}
		addUsage(&account.Usage, event, estimate, cfg.USDToCNY)
		modelKey := event.Provider + "\x00" + displayModel(event)
		model := models[modelKey]
		if model == nil {
			model = &modelStats{Provider: valueOrUnknown(event.Provider), Model: displayModel(event)}
			models[modelKey] = model
		}
		newModelRequest := addUsage(&model.Usage, event, estimate, cfg.USDToCNY)
		date := event.RequestedAt.In(location).Format("2006-01-02")
		point := series[date]
		if point == nil {
			point = &seriesPoint{Date: date}
			series[date] = point
		}
		point.Attempts++
		if newRequest {
			point.Requests++
		}
		point.Tokens = saturatingAddInt64(point.Tokens, event.TotalTokens)
		point.USD += estimate.TotalUSD
		point.CNY = point.USD * cfg.USDToCNY
		if !estimate.Priced {
			key := event.Provider + "\x00" + displayModel(event)
			item := missing[key]
			if item == nil {
				item = &missingPriceStats{Provider: valueOrUnknown(event.Provider), Model: displayModel(event)}
				missing[key] = item
			}
			if newModelRequest {
				item.Requests++
			}
			item.Tokens = saturatingAddInt64(item.Tokens, event.TotalTokens)
		}
		return nil
	})
	if err != nil {
		return reportResponse{}, err
	}
	if len(monitors) > 0 && monitors[0] != nil {
		for _, status := range monitors[0].snapshotStatus().Accounts {
			if authFilter != "" && authFilter != status.AuthID && authFilter != status.AuthIndex && authFilter != status.AuthName {
				continue
			}
			account := findAccountStats(accounts, status)
			if account == nil {
				email, plan := status.DisplayEmail, status.DisplayPlan
				if email == "" {
					email, plan = parseAuthDisplay(status.AuthName)
				}
				account = &accountStats{AuthID: status.AuthID, AuthIndex: status.AuthIndex, AuthType: status.Provider, DisplayEmail: email, DisplayPlan: plan, Status: status.Status}
				accounts[account.AuthID] = account
			}
			if status.Status != "" {
				account.Status = status.Status
			}
			account.StatusReason = status.StatusReason
			if account.AuthIndex == "" {
				account.AuthIndex = status.AuthIndex
			}
			if account.DisplayEmail == "" {
				account.DisplayEmail, account.DisplayPlan = status.DisplayEmail, status.DisplayPlan
			}
		}
	}
	finalizeUsage(&response.Totals)
	for _, account := range accounts {
		account.Providers = sortedSet(account.providers)
		account.Models = sortedSet(account.models)
		account.providers = nil
		account.models = nil
		finalizeUsage(&account.Usage)
		response.Accounts = append(response.Accounts, *account)
	}
	for _, model := range models {
		finalizeUsage(&model.Usage)
		response.Models = append(response.Models, *model)
	}
	for _, point := range series {
		response.Series = append(response.Series, *point)
	}
	for _, item := range missing {
		response.MissingPrices = append(response.MissingPrices, *item)
	}
	sortReport(&response)
	return response, nil
}

func findAccountStats(accounts map[string]*accountStats, status quotaAccountStatus) *accountStats {
	for _, account := range accounts {
		if authIdentifiersMatch(account.AuthID, status.AuthID) || (status.AuthIndex != "" && account.AuthIndex == status.AuthIndex) || authIdentifiersMatch(account.AuthID, status.AuthName) {
			return account
		}
	}
	return nil
}

func authIdentifiersMatch(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	left = left[strings.LastIndexAny(left, `/\\`)+1:]
	right = right[strings.LastIndexAny(right, `/\\`)+1:]
	return left == right
}

func parseAuthDisplay(authID string) (email string, plan string) {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return "", ""
	}
	base := authID
	if separator := strings.LastIndexAny(base, `/\`); separator >= 0 {
		base = base[separator+1:]
	}
	if len(base) <= len(".json") || !strings.EqualFold(base[len(base)-len(".json"):], ".json") {
		return "", ""
	}
	parts := strings.Split(base[:len(base)-len(".json")], "-")
	if len(parts) < 4 {
		return "", ""
	}
	email = strings.Join(parts[2:len(parts)-1], "-")
	plan = strings.TrimSpace(parts[len(parts)-1])
	if !strings.Contains(email, "@") || plan == "" {
		return "", ""
	}
	planRunes := []rune(plan)
	planRunes[0] = unicode.ToUpper(planRunes[0])
	return email, string(planRunes)
}

func parseReportRange(query url.Values, location *time.Location, now time.Time) (reportRange, error) {
	to := now.UTC()
	if rawTo := strings.TrimSpace(query.Get("to")); rawTo != "" {
		parsed, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			return reportRange{}, fmt.Errorf("to must be an RFC3339 time")
		}
		to = parsed.UTC()
	}
	if rawFrom := strings.TrimSpace(query.Get("from")); rawFrom != "" {
		from, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			return reportRange{}, fmt.Errorf("from must be an RFC3339 time")
		}
		if !from.Before(to) {
			return reportRange{}, fmt.Errorf("from must be earlier than to")
		}
		return reportRange{Name: "custom", From: from.UTC(), To: to}, nil
	}
	name := strings.ToLower(strings.TrimSpace(query.Get("range")))
	if name == "" {
		name = "7d"
	}
	window := reportRange{Name: name, To: to}
	switch name {
	case "24h":
		window.From = to.Add(-24 * time.Hour)
	case "7d":
		window.From = to.AddDate(0, 0, -7)
	case "30d":
		window.From = to.AddDate(0, 0, -30)
	case "month":
		local := to.In(location)
		window.From = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, location).UTC()
	case "all":
		window.From = time.Time{}
	default:
		return reportRange{}, fmt.Errorf("range must be 24h, 7d, 30d, month, or all")
	}
	return window, nil
}

type traceState struct {
	last   time.Time
	failed bool
	priced bool
}

func addUsage(total *usageTotals, event usageEvent, estimate costEstimate, usdToCNY float64) bool {
	total.Attempts++
	if event.Failed {
		total.FailedAttempts++
	}
	state, seen := total.traces[event.TraceID]
	if event.TraceID == "" {
		total.Uncorrelated++
	}
	newRequest := !seen || event.RequestedAt.Sub(state.last) > 10*time.Minute
	if newRequest {
		total.Requests++
		state.failed = event.Failed
		if state.failed {
			total.FailedRequests++
		}
	} else if state.failed && !event.Failed {
		state.failed = false
		total.FailedRequests--
	}
	if newRequest {
		state.priced = estimate.Priced
		if state.priced {
			total.PricedRequests++
		} else {
			total.UnpricedRequests++
		}
	} else if state.priced && !estimate.Priced {
		state.priced = false
		total.PricedRequests--
		total.UnpricedRequests++
	}
	if event.TraceID != "" {
		if total.traces == nil {
			total.traces = make(map[string]traceState)
		}
		state.last = event.RequestedAt
		total.traces[event.TraceID] = state
	}
	total.InputTokens = saturatingAddInt64(total.InputTokens, event.InputTokens)
	total.OutputTokens = saturatingAddInt64(total.OutputTokens, event.OutputTokens)
	total.ReasoningTokens = saturatingAddInt64(total.ReasoningTokens, event.ReasoningTokens)
	total.CachedTokens = saturatingAddInt64(total.CachedTokens, event.CachedTokens)
	total.CacheReadTokens = saturatingAddInt64(total.CacheReadTokens, event.CacheReadTokens)
	total.CacheCreationTokens = saturatingAddInt64(total.CacheCreationTokens, event.CacheCreationTokens)
	total.TotalTokens = saturatingAddInt64(total.TotalTokens, event.TotalTokens)
	total.latencyNS = saturatingAddInt64(total.latencyNS, int64(event.Latency))
	if event.TTFT > 0 {
		total.ttftNS = saturatingAddInt64(total.ttftNS, int64(event.TTFT))
		total.ttftRequests++
	}
	if estimate.Priced {
		total.PricedTokens = saturatingAddInt64(total.PricedTokens, event.TotalTokens)
	} else {
		total.UnpricedTokens = saturatingAddInt64(total.UnpricedTokens, event.TotalTokens)
	}
	total.InputUSD += estimate.InputUSD
	total.OutputUSD += estimate.OutputUSD
	total.CacheReadUSD += estimate.CacheReadUSD
	total.CacheCreationUSD += estimate.CacheCreationUSD
	total.TotalUSD += estimate.TotalUSD
	total.TotalCNY = total.TotalUSD * usdToCNY
	return newRequest
}

func finalizeUsage(total *usageTotals) {
	total.traces = nil
	if total.TotalTokens > 0 {
		total.PriceCoverage = float64(total.PricedTokens) / float64(total.TotalTokens)
	} else if total.Requests > 0 && total.UnpricedRequests == 0 {
		total.PriceCoverage = 1
	}
	if total.Attempts > 0 {
		total.AverageLatencyMS = float64(total.latencyNS) / float64(total.Attempts) / float64(time.Millisecond)
	}
	if total.ttftRequests > 0 {
		total.AverageTTFTMS = float64(total.ttftNS) / float64(total.ttftRequests) / float64(time.Millisecond)
	}
	if total.PriceCoverage > 1 {
		total.PriceCoverage = 1
	}
}

func usageAccountKey(event usageEvent) string {
	if value := strings.TrimSpace(event.AuthID); value != "" {
		return value
	}
	if value := strings.TrimSpace(event.AuthIndex); value != "" {
		return value
	}
	return "(no auth file)"
}

func displayModel(event usageEvent) string {
	if value := strings.TrimSpace(event.Model); value != "" {
		return value
	}
	if value := strings.TrimSpace(event.Alias); value != "" {
		return value
	}
	return "(unlabeled model)"
}

func valueOrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(unknown)"
	}
	return value
}

func sortedSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sortReport(response *reportResponse) {
	sort.Slice(response.Accounts, func(i, j int) bool {
		if response.Accounts[i].Usage.TotalUSD != response.Accounts[j].Usage.TotalUSD {
			return response.Accounts[i].Usage.TotalUSD > response.Accounts[j].Usage.TotalUSD
		}
		if response.Accounts[i].Usage.TotalTokens != response.Accounts[j].Usage.TotalTokens {
			return response.Accounts[i].Usage.TotalTokens > response.Accounts[j].Usage.TotalTokens
		}
		return response.Accounts[i].AuthID < response.Accounts[j].AuthID
	})
	sort.Slice(response.Models, func(i, j int) bool {
		if response.Models[i].Usage.TotalUSD != response.Models[j].Usage.TotalUSD {
			return response.Models[i].Usage.TotalUSD > response.Models[j].Usage.TotalUSD
		}
		if response.Models[i].Provider != response.Models[j].Provider {
			return response.Models[i].Provider < response.Models[j].Provider
		}
		return response.Models[i].Model < response.Models[j].Model
	})
	sort.Slice(response.Series, func(i, j int) bool { return response.Series[i].Date < response.Series[j].Date })
	sort.Slice(response.MissingPrices, func(i, j int) bool {
		if response.MissingPrices[i].Tokens != response.MissingPrices[j].Tokens {
			return response.MissingPrices[i].Tokens > response.MissingPrices[j].Tokens
		}
		return response.MissingPrices[i].Model < response.MissingPrices[j].Model
	})
}
