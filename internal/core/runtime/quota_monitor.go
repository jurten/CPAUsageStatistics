package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const claudeUsageURL = "https://api.anthropic.com/api/oauth/usage"
const codexUsageURL = "https://chatgpt.com/backend-api/wham/usage"

const (
	quotaFiveHourSeconds = int64(5 * 60 * 60)
	quotaWeeklySeconds   = int64(7 * 24 * 60 * 60)
)

type hostAuthFileEntry struct {
	ID          string `json:"id,omitempty"`
	AuthIndex   string `json:"auth_index,omitempty"`
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	RuntimeOnly bool   `json:"runtime_only,omitempty"`
}

type hostAuthListResponse struct {
	Files []hostAuthFileEntry `json:"files"`
}

type hostAuthGetResponse struct {
	AuthIndex string          `json:"auth_index"`
	Name      string          `json:"name,omitempty"`
	JSON      json.RawMessage `json:"json"`
}

type hostHTTPResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

type quotaMonitorStatus struct {
	Enabled             bool                 `json:"enabled"`
	Provider            string               `json:"provider"`
	PollIntervalSeconds int                  `json:"poll_interval_seconds"`
	LastPollAt          *time.Time           `json:"last_poll_at,omitempty"`
	LastSuccessAt       *time.Time           `json:"last_success_at,omitempty"`
	AccountsObserved    int                  `json:"accounts_observed"`
	LastError           string               `json:"last_error,omitempty"`
	Accounts            []quotaAccountStatus `json:"accounts,omitempty"`
}

type quotaAccountStatus struct {
	AuthID         string              `json:"auth_id"`
	AuthIndex      string              `json:"auth_index,omitempty"`
	AuthName       string              `json:"auth_name,omitempty"`
	Status         string              `json:"status"`
	StatusReason   string              `json:"status_reason,omitempty"`
	DisplayEmail   string              `json:"display_email,omitempty"`
	DisplayPlan    string              `json:"display_plan,omitempty"`
	Provider       string              `json:"provider,omitempty"`
	LastObservedAt *time.Time          `json:"last_observed_at,omitempty"`
	LastSuccessAt  *time.Time          `json:"last_success_at,omitempty"`
	UsedPercent    *float64            `json:"used_percent,omitempty"`
	SourceWindow   string              `json:"source_window,omitempty"`
	Windows        []quotaWindowStatus `json:"quota_windows,omitempty"`
	Error          string              `json:"error,omitempty"`
}

// quotaWindowStatus is the live, read-only snapshot of one independent provider
// quota window. The legacy top-level fields above remain populated from the
// primary window for older dashboard clients.
type quotaWindowStatus struct {
	ID            string     `json:"id"`
	Label         string     `json:"label"`
	UsedPercent   *float64   `json:"used_percent,omitempty"`
	ResetAt       *time.Time `json:"reset_at,omitempty"`
	WindowSeconds int64      `json:"window_seconds,omitempty"`
}

type quotaMonitor struct {
	client       hostRPCClient
	store        *usageStore
	pollInterval time.Duration
	stop         chan struct{}
	done         chan struct{}
	stopOnce     sync.Once
	pollMu       sync.Mutex
	statusMu     sync.RWMutex
	status       quotaMonitorStatus
}

func newQuotaMonitor(cfg pluginConfig, store *usageStore, client hostRPCClient) *quotaMonitor {
	interval := time.Duration(cfg.QuotaPollIntervalSec) * time.Second
	monitor := &quotaMonitor{
		client: client, store: store, pollInterval: interval, stop: make(chan struct{}), done: make(chan struct{}),
		status: quotaMonitorStatus{Enabled: cfg.CycleTrackingEnabled, Provider: "codex,claude", PollIntervalSeconds: cfg.QuotaPollIntervalSec},
	}
	if cfg.CycleTrackingEnabled {
		go monitor.loop()
	} else {
		close(monitor.done)
	}
	return monitor
}

func (m *quotaMonitor) loop() {
	defer close(m.done)
	m.poll("", time.Now().UTC())
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.poll("", time.Now().UTC())
		case <-m.stop:
			return
		}
	}
}

func (m *quotaMonitor) poll(hostCallbackID string, now time.Time, authFilter ...string) error {
	if m == nil || m.client == nil || m.store == nil {
		return errors.New("quota cycle monitor is not initialized yet")
	}
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	var authList hostAuthListResponse
	if err := m.client.Call(methodHostAuthList, map[string]any{}, &authList); err != nil {
		m.updateStatus(now, 0, err)
		return errors.New("quota inventory unavailable")
	}
	filter := ""
	if len(authFilter) > 0 {
		filter = strings.TrimSpace(authFilter[0])
	}
	observed := 0
	var pollErrors []error
	known := make(map[string]struct{})
	for _, auth := range authList.Files {
		identity := m.store.quotaAccountStatusFromAuth(auth, now)
		for _, key := range quotaStatusKeys(identity) {
			known[key] = struct{}{}
		}
		provider := identity.Provider
		if auth.RuntimeOnly {
			continue
		}
		accountStatus := identity
		if filter != "" && filter != accountStatus.AuthID && filter != accountStatus.AuthIndex && filter != accountStatus.AuthName {
			continue
		}
		if auth.Disabled {
			accountStatus.Status = "disabled"
			accountStatus.StatusReason = "Auth file is disabled"
			m.updateAccountStatus(accountStatus)
			continue
		}
		if strings.TrimSpace(auth.AuthIndex) == "" {
			accountStatus.Error = "Auth file has no auth_index; cannot check quota"
			m.updateAccountStatus(accountStatus)
			pollErrors = append(pollErrors, errors.New(accountStatus.Error))
			continue
		}
		if provider != "codex" && provider != "claude" {
			accountStatus.Status = "enabled"
			accountStatus.StatusReason = "This auth file type does not support quota checks yet"
			m.updateAccountStatus(accountStatus)
			continue
		}
		account, snapshot, err := m.fetchQuotaSnapshot(auth, identity, hostCallbackID, now)
		if err != nil {
			accountStatus.Error = "quota lookup failed"
			m.updateAccountStatus(accountStatus)
			pollErrors = append(pollErrors, errors.New(accountStatus.Error))
			continue
		}
		accountStatus.UsedPercent, accountStatus.SourceWindow = quotaUsagePercent(snapshot)
		accountStatus.Windows = quotaWindowStatuses(snapshot)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = m.store.recordQuotaObservation(ctx, account, snapshot, m.pollInterval)
		cancel()
		if err != nil {
			accountStatus.Error = "quota persistence failed"
			m.updateAccountStatus(accountStatus)
			pollErrors = append(pollErrors, errors.New(accountStatus.Error))
			continue
		}
		observed++
		accountStatus.LastSuccessAt = timePointer(now)
		m.updateAccountStatus(accountStatus)
	}
	if filter == "" {
		m.markMissingAccountsDeleted(known)
		m.syncHistoricalDeletedStatuses()
	}
	err := errors.Join(pollErrors...)
	m.updateStatus(now, observed, err)
	// Errors are recorded per account so a failed account never interrupts the
	// remaining queue or makes a partial poll look like a global failure.
	return nil
}

// syncAuthStatuses refreshes only the CPA authentication-file inventory. It is
// intentionally separate from quota polling so disabled cycle tracking can
// still expose enabled/disabled/deleted tabs without making quota requests.
func (m *quotaMonitor) syncAuthStatuses(now time.Time) error {
	if m == nil || m.client == nil {
		return errors.New("quota cycle monitor is not initialized yet")
	}
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	var authList hostAuthListResponse
	if err := m.client.Call(methodHostAuthList, map[string]any{}, &authList); err != nil {
		return err
	}
	known := make(map[string]struct{})
	for _, auth := range authList.Files {
		if auth.RuntimeOnly {
			continue
		}
		status := m.store.quotaAccountStatusFromAuth(auth, now)
		if auth.Disabled {
			status.Status = "disabled"
			status.StatusReason = "Auth file is disabled"
		}
		for _, key := range quotaStatusKeys(status) {
			known[key] = struct{}{}
		}
		m.updateAccountStatus(status)
	}
	m.markMissingAccountsDeleted(known)
	m.syncHistoricalDeletedStatuses()
	return nil
}

func (m *quotaMonitor) syncHistoricalDeletedStatuses() {
	if m == nil || m.store == nil {
		return
	}
	historical := make(map[string]quotaAccountStatus)
	_ = m.store.query(context.Background(), time.Time{}, time.Time{}, func(event usageEvent) error {
		if strings.EqualFold(event.AuthType, "apikey") || strings.EqualFold(event.AuthType, "api_key") {
			return nil
		}
		authID := strings.TrimSpace(event.AuthID)
		if authID == "" {
			authID = strings.TrimSpace(event.AuthIndex)
		}
		if authID == "" {
			return nil
		}
		if _, exists := historical[authID]; !exists {
			email, plan := parseAuthDisplay(authID)
			historical[authID] = quotaAccountStatus{AuthID: authID, AuthIndex: event.AuthIndex, DisplayEmail: email, DisplayPlan: plan, Provider: event.Provider, Status: "deleted", StatusReason: "Auth file was removed from the CPA auth file list"}
		}
		return nil
	})
	for _, status := range historical {
		m.statusMu.RLock()
		currentFound := false
		currentActive := false
		for _, current := range m.status.Accounts {
			if quotaStatusMatches(current, status) {
				currentFound = true
				currentActive = current.Status != "deleted"
				break
			}
		}
		m.statusMu.RUnlock()
		if !currentFound {
			m.updateAccountStatus(status)
		} else if !currentActive {
			m.updateAccountStatus(status)
		}
	}
	cycles, err := m.store.listCycles()
	if err != nil {
		return
	}
	for _, cycle := range cycles {
		status := quotaAccountStatus{
			AuthID: cycle.AuthID, AuthIndex: cycle.AuthIndex, AuthName: cycle.AuthName,
			Provider: cycle.Provider, Status: "deleted", StatusReason: "Auth file was removed from the CPA auth file list",
		}
		if status.AuthID == "" {
			continue
		}
		m.statusMu.RLock()
		matched := false
		for _, current := range m.status.Accounts {
			if quotaStatusMatches(current, status) {
				matched = current.Status != "deleted"
				break
			}
		}
		m.statusMu.RUnlock()
		if !matched {
			m.updateAccountStatus(status)
		}
	}
}

func (s *usageStore) quotaAccountStatusFromAuth(auth hostAuthFileEntry, now time.Time) quotaAccountStatus {
	authID := strings.TrimSpace(auth.ID)
	name := strings.TrimSpace(auth.Name)
	if authID == "" {
		authID = name
	}
	provider := strings.ToLower(strings.TrimSpace(auth.Provider))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(auth.Type))
	}
	return quotaAccountStatus{
		AuthID: s.pseudonym("acct", authID), AuthIndex: s.pseudonym("idx", auth.AuthIndex),
		Status: "enabled", Provider: provider, LastObservedAt: timePointer(now),
	}
}

func quotaStatusKeys(status quotaAccountStatus) []string {
	keys := make([]string, 0, 3)
	for _, value := range []string{status.AuthID, status.AuthIndex, status.AuthName} {
		value = strings.TrimSpace(value)
		if value != "" {
			keys = append(keys, value)
			base := filepath.Base(value)
			if separator := strings.LastIndexAny(value, `/\\`); separator >= 0 {
				base = value[separator+1:]
			}
			if base != value {
				keys = append(keys, base)
			}
		}
	}
	return keys
}

func (m *quotaMonitor) markMissingAccountsDeleted(known map[string]struct{}) {
	if m == nil {
		return
	}
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	for index := range m.status.Accounts {
		account := &m.status.Accounts[index]
		found := false
		for _, key := range quotaStatusKeys(*account) {
			if _, ok := known[key]; ok {
				found = true
				break
			}
		}
		if !found {
			account.Status = "deleted"
			account.StatusReason = "Auth file was removed from the CPA auth file list"
		}
	}
}

func quotaUsagePercent(snapshot quotaSnapshot) (*float64, string) {
	for _, window := range quotaWindowStatuses(snapshot) {
		if window.UsedPercent != nil {
			value := *window.UsedPercent
			return &value, window.ID
		}
	}
	return nil, ""
}

func quotaWindowStatuses(snapshot quotaSnapshot) []quotaWindowStatus {
	selected := make(map[string]quotaWindowStatus, 2)
	selectedPriority := make(map[string]int, 2)
	for _, window := range snapshot.Windows {
		label := quotaWindowLabel(window.WindowSeconds)
		if label == "" {
			continue
		}
		item := quotaWindowStatus{ID: window.ID, Label: label, UsedPercent: window.UsedPercent, WindowSeconds: window.WindowSeconds}
		if !window.ResetAt.IsZero() {
			reset := window.ResetAt.UTC()
			item.ResetAt = &reset
		}
		priority, ok := quotaWindowSourcePriority(window.ID)
		if !ok {
			continue
		}
		if previous, ok := selected[label]; ok {
			previousPriority := selectedPriority[label]
			if priority > previousPriority || (priority == previousPriority && previous.UsedPercent != nil && item.UsedPercent == nil) {
				continue
			}
			if priority == previousPriority && previous.UsedPercent == nil && item.UsedPercent != nil {
				selected[label] = item
				continue
			}
			if priority == previousPriority && item.ID >= previous.ID {
				continue
			}
		}
		selected[label] = item
		selectedPriority[label] = priority
	}
	windows := make([]quotaWindowStatus, 0, len(selected))
	for _, item := range selected {
		windows = append(windows, item)
	}
	sort.Slice(windows, func(i, j int) bool {
		return quotaWindowOrder(windows[i]) < quotaWindowOrder(windows[j]) ||
			(quotaWindowOrder(windows[i]) == quotaWindowOrder(windows[j]) && windows[i].ID < windows[j].ID)
	})
	return windows
}

func quotaWindowLabel(seconds int64) string {
	switch seconds {
	case quotaFiveHourSeconds:
		return "5h"
	case quotaWeeklySeconds:
		return "Weekly"
	}
	return ""
}

func quotaWindowSourcePriority(id string) (int, bool) {
	switch {
	case strings.HasPrefix(id, "codex."), strings.HasPrefix(id, "claude."):
		return 0, true
	case strings.HasPrefix(id, "additional-"):
		return 1, true
	default:
		return 0, false
	}
}

func quotaWindowOrder(window quotaWindowStatus) int {
	if window.Label == "5h" {
		return 0
	}
	if window.Label == "Weekly" {
		return 1
	}
	return 2
}

func timePointer(value time.Time) *time.Time {
	value = value.UTC()
	return &value
}

func (m *quotaMonitor) updateAccountStatus(status quotaAccountStatus) {
	if m == nil || status.AuthID == "" {
		return
	}
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	for index := range m.status.Accounts {
		if quotaStatusMatches(m.status.Accounts[index], status) {
			previous := m.status.Accounts[index]
			if status.UsedPercent == nil {
				status.UsedPercent = previous.UsedPercent
				status.SourceWindow = previous.SourceWindow
			}
			if len(status.Windows) == 0 {
				status.Windows = append([]quotaWindowStatus(nil), previous.Windows...)
			}
			if status.LastSuccessAt == nil {
				status.LastSuccessAt = previous.LastSuccessAt
			}
			if status.DisplayEmail == "" {
				status.DisplayEmail = previous.DisplayEmail
			}
			if status.DisplayPlan == "" {
				status.DisplayPlan = previous.DisplayPlan
			}
			if status.Provider == "" {
				status.Provider = previous.Provider
			}
			if status.Status == "" {
				status.Status = previous.Status
			}
			m.status.Accounts[index] = status
			return
		}
	}
	m.status.Accounts = append(m.status.Accounts, status)
	sort.Slice(m.status.Accounts, func(i, j int) bool { return m.status.Accounts[i].AuthID < m.status.Accounts[j].AuthID })
}

func quotaStatusMatches(left, right quotaAccountStatus) bool {
	for _, a := range quotaStatusKeys(left) {
		for _, b := range quotaStatusKeys(right) {
			if a == b {
				return true
			}
		}
	}
	return false
}

func (m *quotaMonitor) fetchQuotaSnapshot(auth hostAuthFileEntry, identity quotaAccountStatus, hostCallbackID string, now time.Time) (quotaAccount, quotaSnapshot, error) {
	var authFile hostAuthGetResponse
	if err := m.client.Call(methodHostAuthGet, map[string]any{"auth_index": auth.AuthIndex}, &authFile); err != nil {
		return quotaAccount{}, quotaSnapshot{}, err
	}
	var document map[string]any
	if err := json.Unmarshal(authFile.JSON, &document); err != nil {
		return quotaAccount{}, quotaSnapshot{}, fmt.Errorf("auth file JSON is invalid: %w", err)
	}
	accessToken := nestedString(document, "access_token")
	if accessToken == "" {
		accessToken = nestedString(document, "token_data", "access_token")
	}
	if accessToken == "" {
		return quotaAccount{}, quotaSnapshot{}, errors.New("auth file is missing access_token")
	}
	headers := http.Header{"Authorization": {"Bearer " + accessToken}, "Accept": {"application/json"}}
	var endpoint string
	var parse func([]byte, time.Time) (quotaSnapshot, error)
	switch identity.Provider {
	case "claude":
		if authFile.AuthIndex != auth.AuthIndex || (auth.Name != "" && authFile.Name != auth.Name) || nestedString(document, "type") != "claude" {
			return quotaAccount{}, quotaSnapshot{}, errors.New("Claude auth identity mismatch")
		}
		endpoint, parse = claudeUsageURL, parseClaudeQuotaSnapshot
		headers.Set("Anthropic-Beta", "oauth-2025-04-20")
	case "codex":
		endpoint, parse = codexUsageURL, parseCodexQuotaSnapshot
		accountID := nestedString(document, "account_id")
		if accountID == "" {
			accountID = nestedString(document, "token_data", "account_id")
		}
		if accountID == "" {
			accountID = accountIDFromJWT(nestedString(document, "id_token"))
		}
		headers.Set("Content-Type", "application/json")
		headers.Set("User-Agent", "codex_cli_rs/0.76.0 (Debian 13.0.0; x86_64) WindowsTerminal")
		if accountID != "" {
			headers.Set("Chatgpt-Account-Id", accountID)
		}
	default:
		return quotaAccount{}, quotaSnapshot{}, errors.New("unsupported quota provider")
	}
	request := map[string]any{
		"host_callback_id": hostCallbackID,
		"method":           http.MethodGet,
		"url":              endpoint,
		"headers":          headers,
	}
	var response hostHTTPResponse
	if err := m.client.Call(methodHostHTTPDo, request, &response); err != nil {
		return quotaAccount{}, quotaSnapshot{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return quotaAccount{}, quotaSnapshot{}, fmt.Errorf("%s quota endpoint returned HTTP %d", identity.Provider, response.StatusCode)
	}
	snapshot, err := parse(response.Body, now)
	if err != nil {
		return quotaAccount{}, quotaSnapshot{}, err
	}
	account := quotaAccount{AuthID: identity.AuthID, AuthIndex: identity.AuthIndex, Provider: identity.Provider}
	return account, snapshot, nil
}

func (m *quotaMonitor) updateStatus(now time.Time, observed int, err error) {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	lastPollAt := now.UTC()
	m.status.LastPollAt = &lastPollAt
	m.status.AccountsObserved = observed
	if observed > 0 {
		lastSuccessAt := now.UTC()
		m.status.LastSuccessAt = &lastSuccessAt
	}
	if err != nil {
		m.status.LastError = "quota synchronization failed"
	} else {
		m.status.LastError = ""
	}
}

func (m *quotaMonitor) snapshotStatus() quotaMonitorStatus {
	if m == nil {
		return quotaMonitorStatus{Provider: "codex,claude"}
	}
	m.statusMu.RLock()
	defer m.statusMu.RUnlock()
	status := m.status
	status.Accounts = append([]quotaAccountStatus(nil), m.status.Accounts...)
	return status
}

func (m *quotaMonitor) close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() { close(m.stop) })
	<-m.done
}

func parseCodexQuotaSnapshot(raw []byte, observedAt time.Time) (quotaSnapshot, error) {
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return quotaSnapshot{}, fmt.Errorf("failed to parse Codex quota response: %w", err)
	}
	snapshot := quotaSnapshot{ObservedAt: observedAt.UTC()}
	appendLimitWindows(&snapshot.Windows, "codex", firstMap(payload, "rate_limit", "rateLimit"), observedAt)
	appendLimitWindows(&snapshot.Windows, "code-review", firstMap(payload, "code_review_rate_limit", "codeReviewRateLimit"), observedAt)
	additional := firstSlice(payload, "additional_rate_limits", "additionalRateLimits")
	for index, item := range additional {
		record, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := firstString(record, "metered_feature", "meteredFeature", "limit_name", "limitName")
		if name == "" {
			name = fmt.Sprintf("additional-%d", index+1)
		}
		appendLimitWindows(&snapshot.Windows, "additional-"+normalizeQuotaID(name), firstMap(record, "rate_limit", "rateLimit"), observedAt)
	}
	if len(snapshot.Windows) == 0 {
		return quotaSnapshot{}, errors.New("Codex quota response has no observable reset_at window")
	}
	sort.Slice(snapshot.Windows, func(i, j int) bool { return snapshot.Windows[i].ID < snapshot.Windows[j].ID })
	return snapshot, nil
}

func appendLimitWindows(target *[]quotaWindowSnapshot, prefix string, limit map[string]any, observedAt time.Time) {
	if limit == nil {
		return
	}
	for _, item := range []struct {
		keys []string
		role string
	}{
		{[]string{"primary_window", "primaryWindow"}, "primary"},
		{[]string{"secondary_window", "secondaryWindow"}, "secondary"},
	} {
		window := firstMap(limit, item.keys...)
		if window == nil {
			continue
		}
		resetAt := quotaResetTime(window, observedAt)
		if resetAt.IsZero() {
			continue
		}
		used, hasUsed := firstFloat(window, "used_percent", "usedPercent")
		var usedPointer *float64
		if hasUsed {
			used = math.Max(0, math.Min(100, used))
			usedPointer = &used
		}
		seconds, hasSeconds := firstFloat(window, "limit_window_seconds", "limitWindowSeconds", "window_seconds", "windowSeconds")
		if !hasSeconds {
			if minutes, ok := firstFloat(window, "window_minutes", "windowMinutes"); ok {
				seconds = minutes * 60
			}
		}
		*target = append(*target, quotaWindowSnapshot{
			ID: prefix + "." + item.role, UsedPercent: usedPointer, ResetAt: resetAt.UTC(), WindowSeconds: int64(math.Round(seconds)),
		})
	}
}

func detectQuotaResetBoundaries(previous, current quotaSnapshot, pollInterval time.Duration) []quotaResetBoundary {
	previousWindows := make(map[string]quotaWindowSnapshot, len(previous.Windows))
	for _, window := range previous.Windows {
		previousWindows[window.ID] = window
	}
	tolerance := 2 * pollInterval
	if tolerance < 2*time.Minute {
		tolerance = 2 * time.Minute
	}
	type boundaryKey struct {
		at     int64
		source string
	}
	grouped := make(map[boundaryKey]*quotaResetBoundary)
	for _, next := range current.Windows {
		prior, ok := previousWindows[next.ID]
		if !ok || prior.ResetAt.IsZero() {
			continue
		}
		resetAdvanced := next.ResetAt.After(prior.ResetAt.Add(30 * time.Second))
		usageDropped := prior.UsedPercent != nil && next.UsedPercent != nil && *next.UsedPercent < *prior.UsedPercent-0.5
		if !resetAdvanced && !usageDropped {
			continue
		}
		source := cycleResetEarly
		boundaryAt := current.ObservedAt.UTC()
		if !current.ObservedAt.Before(prior.ResetAt.Add(-tolerance)) {
			source = cycleResetScheduled
			boundaryAt = prior.ResetAt.UTC()
		}
		key := boundaryKey{at: boundaryAt.Unix(), source: source}
		boundary := grouped[key]
		if boundary == nil {
			boundary = &quotaResetBoundary{At: boundaryAt, Source: source, Detected: current.ObservedAt.UTC()}
			grouped[key] = boundary
		}
		boundary.Windows = append(boundary.Windows, next.ID)
	}
	boundaries := make([]quotaResetBoundary, 0, len(grouped))
	for _, boundary := range grouped {
		sort.Strings(boundary.Windows)
		boundaries = append(boundaries, *boundary)
	}
	sort.Slice(boundaries, func(i, j int) bool { return boundaries[i].At.Before(boundaries[j].At) })
	return boundaries
}

func quotaResetTime(window map[string]any, observedAt time.Time) time.Time {
	if value, ok := firstFloat(window, "reset_at", "resetAt"); ok && value > 0 {
		return time.Unix(int64(value), 0).UTC()
	}
	for _, key := range []string{"reset_at", "resetAt"} {
		if raw, ok := window[key].(string); ok {
			if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(raw)); err == nil {
				return parsed.UTC()
			}
		}
	}
	if seconds, ok := firstFloat(window, "reset_after_seconds", "resetAfterSeconds"); ok && seconds >= 0 {
		return observedAt.Add(time.Duration(seconds) * time.Second).UTC()
	}
	return time.Time{}
}

func nestedString(document map[string]any, path ...string) string {
	var current any = document
	for _, key := range path {
		record, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = record[key]
	}
	value, _ := current.(string)
	return strings.TrimSpace(value)
}

func accountIDFromJWT(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	if value := firstString(claims, "chatgpt_account_id", "chatgptAccountId"); value != "" {
		return value
	}
	return firstString(firstMap(claims, "https://api.openai.com/auth"), "chatgpt_account_id", "chatgptAccountId")
}

func firstMap(record map[string]any, keys ...string) map[string]any {
	for _, key := range keys {
		if value, ok := record[key].(map[string]any); ok {
			return value
		}
	}
	return nil
}

func firstSlice(record map[string]any, keys ...string) []any {
	for _, key := range keys {
		if value, ok := record[key].([]any); ok {
			return value
		}
	}
	return nil
}

func firstString(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := record[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstFloat(record map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		switch value := record[key].(type) {
		case float64:
			if !math.IsNaN(value) && !math.IsInf(value, 0) {
				return value, true
			}
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				return parsed, true
			}
		}
	}
	return 0, false
}

func normalizeQuotaID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	dash := false
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= '0' && character <= '9' {
			builder.WriteRune(character)
			dash = false
		} else if builder.Len() > 0 && !dash {
			builder.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(builder.String(), "-")
}
