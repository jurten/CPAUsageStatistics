package runtime

import (
	"encoding/json"
	"errors"
	"time"
)

// Only account-wide windows define cycles. Model-specific seven_day_* limits
// reset independently and must not split the account's usage history.
func parseClaudeQuotaSnapshot(raw []byte, observed time.Time) (quotaSnapshot, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return quotaSnapshot{}, errors.New("invalid Claude quota response")
	}
	snapshot := quotaSnapshot{ObservedAt: observed.UTC()}
	for _, spec := range []struct {
		name    string
		seconds int64
	}{{"five_hour", quotaFiveHourSeconds}, {"seven_day", quotaWeeklySeconds}} {
		var window struct {
			Used    *float64  `json:"utilization"`
			Precise *float64  `json:"utilization_precise"`
			Reset   time.Time `json:"resets_at"`
		}
		if json.Unmarshal(payload[spec.name], &window) != nil {
			continue
		}
		used := window.Precise
		if used == nil {
			used = window.Used
		}
		if used == nil || *used < 0 || *used > 100 || !window.Reset.After(observed) || window.Reset.After(observed.Add(time.Duration(spec.seconds)*time.Second+time.Hour)) {
			continue
		}
		snapshot.Windows = append(snapshot.Windows, quotaWindowSnapshot{ID: "claude." + spec.name, WindowSeconds: spec.seconds, ResetAt: window.Reset.UTC(), UsedPercent: used})
	}
	if len(snapshot.Windows) == 0 {
		return quotaSnapshot{}, errors.New("Claude quota response has no usable windows")
	}
	return snapshot, nil
}
