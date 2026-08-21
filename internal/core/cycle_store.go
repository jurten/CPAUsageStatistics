package core

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	cycleStartedInitial  = "initial_observation"
	cycleStartedBaseline = "historical_baseline"
	cycleResetScheduled  = "scheduled_reset"
	cycleResetEarly      = "early_reset_observed"
)

type quotaAccount struct {
	AuthID    string `json:"auth_id"`
	AuthIndex string `json:"auth_index,omitempty"`
	Name      string `json:"name,omitempty"`
	Provider  string `json:"provider,omitempty"`
}

type quotaWindowSnapshot struct {
	ID            string    `json:"id"`
	UsedPercent   *float64  `json:"used_percent,omitempty"`
	ResetAt       time.Time `json:"reset_at"`
	WindowSeconds int64     `json:"window_seconds,omitempty"`
}

type quotaSnapshot struct {
	ObservedAt time.Time             `json:"observed_at"`
	Windows    []quotaWindowSnapshot `json:"windows"`
}

type persistedQuotaState struct {
	Account  quotaAccount  `json:"account"`
	Snapshot quotaSnapshot `json:"snapshot"`
}

type quotaResetBoundary struct {
	At       time.Time
	Source   string
	Windows  []string
	Detected time.Time
}

type usageCycleRecord struct {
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

func (s *usageStore) recordQuotaObservation(ctx context.Context, account quotaAccount, snapshot quotaSnapshot, pollInterval time.Duration) error {
	if s == nil {
		return errors.New("用量数据库未初始化")
	}
	account.AuthID = strings.TrimSpace(account.AuthID)
	if account.AuthID == "" {
		account.AuthID = strings.TrimSpace(account.Name)
	}
	if account.AuthID == "" {
		return errors.New("额度观测缺少认证文件标识")
	}
	snapshot.ObservedAt = snapshot.ObservedAt.UTC()
	if snapshot.ObservedAt.IsZero() {
		snapshot.ObservedAt = time.Now().UTC()
	}
	s.cycleMu.Lock()
	defer s.cycleMu.Unlock()
	if err := s.flush(ctx); err != nil {
		return err
	}
	previous, found, err := s.loadQuotaState(account.AuthID)
	if err != nil {
		return err
	}
	if !found {
		if err = s.initializeCycles(ctx, account, snapshot); err != nil {
			return err
		}
		return s.saveQuotaState(persistedQuotaState{Account: account, Snapshot: snapshot})
	}
	boundaries := detectQuotaResetBoundaries(previous.Snapshot, snapshot, pollInterval)
	if len(boundaries) > 0 {
		if err = s.applyResetBoundaries(account, previous.Snapshot.ObservedAt, boundaries, pollInterval); err != nil {
			return err
		}
	}
	return s.saveQuotaState(persistedQuotaState{Account: account, Snapshot: snapshot})
}

func (s *usageStore) initializeCycles(ctx context.Context, account quotaAccount, snapshot quotaSnapshot) error {
	start := inferQuotaCycleStart(snapshot)
	if start.IsZero() || start.After(snapshot.ObservedAt) {
		start = snapshot.ObservedAt
	}
	earliest, found, err := s.earliestAccountUsage(ctx, account)
	if err != nil {
		return err
	}
	if found && earliest.Before(start) {
		baseline := newUsageCycle(account, earliest, cycleStartedBaseline)
		baseline.EndedAt = start
		baseline.EndedBy = cycleStartedInitial
		baseline.ResetDetectedAt = snapshot.ObservedAt
		baseline.Partial = true
		if err = s.putCycle(&baseline); err != nil {
			return err
		}
	}
	active, err := s.activeCycle(account.AuthID)
	if err != nil {
		return err
	}
	if active != nil {
		return nil
	}
	cycle := newUsageCycle(account, start, cycleStartedInitial)
	return s.putCycle(&cycle)
}

func (s *usageStore) applyResetBoundaries(account quotaAccount, fallbackStart time.Time, boundaries []quotaResetBoundary, pollInterval time.Duration) error {
	active, err := s.activeCycle(account.AuthID)
	if err != nil {
		return err
	}
	if active == nil {
		cycle := newUsageCycle(account, fallbackStart, cycleStartedInitial)
		if cycle.StartedAt.IsZero() {
			cycle.StartedAt = boundaries[0].At
		}
		if err = s.putCycle(&cycle); err != nil {
			return err
		}
		active = &cycle
	}
	earlyResetGap := 2 * pollInterval
	if earlyResetGap < 2*time.Minute {
		earlyResetGap = 2 * time.Minute
	}
	for _, boundary := range boundaries {
		boundary.At = boundary.At.UTC()
		if boundary.At.IsZero() || !boundary.At.After(active.StartedAt.Add(time.Second)) {
			continue
		}
		if boundary.Source == cycleResetEarly && boundary.At.Before(active.StartedAt.Add(earlyResetGap)) {
			continue
		}
		active.EndedAt = boundary.At
		active.EndedBy = boundary.Source
		active.ResetDetectedAt = boundary.Detected.UTC()
		active.TriggerWindows = append([]string(nil), boundary.Windows...)
		if err = s.putCycle(active); err != nil {
			return err
		}
		next := newUsageCycle(account, boundary.At, boundary.Source)
		if err = s.putCycle(&next); err != nil {
			return err
		}
		active = &next
	}
	return nil
}

func newUsageCycle(account quotaAccount, startedAt time.Time, startedBy string) usageCycleRecord {
	return usageCycleRecord{
		AuthID: account.AuthID, AuthIndex: account.AuthIndex, AuthName: account.Name, Provider: account.Provider,
		StartedAt: startedAt.UTC(), StartedBy: startedBy,
	}
}

func (s *usageStore) putCycle(cycle *usageCycleRecord) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(usageCyclesBucket)
		if bucket == nil {
			return errors.New("用量周期 bucket 不存在")
		}
		var key []byte
		if cycle.ID == "" {
			sequence, err := bucket.NextSequence()
			if err != nil {
				return err
			}
			key = makeEventKey(cycle.StartedAt, sequence)
			cycle.ID = hex.EncodeToString(key)
		} else {
			decoded, err := hex.DecodeString(cycle.ID)
			if err != nil {
				return err
			}
			key = decoded
		}
		value, err := json.Marshal(cycle)
		if err != nil {
			return err
		}
		return bucket.Put(key, value)
	})
}

func (s *usageStore) loadQuotaState(authID string) (persistedQuotaState, bool, error) {
	var state persistedQuotaState
	err := s.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(quotaStatesBucket)
		if bucket == nil {
			return nil
		}
		value := bucket.Get([]byte(authID))
		if value == nil {
			return nil
		}
		return json.Unmarshal(value, &state)
	})
	return state, !state.Snapshot.ObservedAt.IsZero(), err
}

func (s *usageStore) saveQuotaState(state persistedQuotaState) error {
	value, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(quotaStatesBucket)
		if bucket == nil {
			return errors.New("额度快照 bucket 不存在")
		}
		return bucket.Put([]byte(state.Account.AuthID), value)
	})
}

func (s *usageStore) listCycles() ([]usageCycleRecord, error) {
	cycles := make([]usageCycleRecord, 0)
	err := s.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(usageCyclesBucket)
		if bucket == nil {
			return nil
		}
		return bucket.ForEach(func(_, value []byte) error {
			var cycle usageCycleRecord
			if err := json.Unmarshal(value, &cycle); err == nil && cycle.AuthID != "" {
				cycles = append(cycles, cycle)
			}
			return nil
		})
	})
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].StartedAt.After(cycles[j].StartedAt) })
	return cycles, err
}

func (s *usageStore) activeCycle(authID string) (*usageCycleRecord, error) {
	cycles, err := s.listCycles()
	if err != nil {
		return nil, err
	}
	for index := range cycles {
		if cycles[index].AuthID == authID && cycles[index].EndedAt.IsZero() {
			cycle := cycles[index]
			return &cycle, nil
		}
	}
	return nil, nil
}

func (s *usageStore) earliestAccountUsage(ctx context.Context, account quotaAccount) (time.Time, bool, error) {
	var earliest time.Time
	err := s.query(ctx, time.Time{}, time.Time{}, func(event usageEvent) error {
		if eventMatchesQuotaAccount(event, account) && (earliest.IsZero() || event.RequestedAt.Before(earliest)) {
			earliest = event.RequestedAt.UTC()
		}
		return nil
	})
	return earliest, !earliest.IsZero(), err
}

func eventMatchesQuotaAccount(event usageEvent, account quotaAccount) bool {
	if account.AuthIndex != "" && event.AuthIndex == account.AuthIndex {
		return true
	}
	for _, value := range []string{event.AuthID, usageAccountKey(event)} {
		if value == account.AuthID || value == account.Name {
			return true
		}
		base := value
		if separator := strings.LastIndexAny(base, `/\\`); separator >= 0 {
			base = base[separator+1:]
		} else {
			base = filepath.Base(base)
		}
		if account.Name != "" && base == account.Name {
			return true
		}
	}
	return false
}

func inferQuotaCycleStart(snapshot quotaSnapshot) time.Time {
	var latest time.Time
	for _, window := range snapshot.Windows {
		if window.ResetAt.IsZero() || window.WindowSeconds <= 0 {
			continue
		}
		start := window.ResetAt.Add(-time.Duration(window.WindowSeconds) * time.Second)
		if start.After(snapshot.ObservedAt) || start.Before(snapshot.ObservedAt.AddDate(-1, 0, 0)) {
			continue
		}
		if latest.IsZero() || start.After(latest) {
			latest = start
		}
	}
	return latest.UTC()
}
