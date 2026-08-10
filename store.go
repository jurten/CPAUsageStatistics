package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	usageEventsBucket = []byte("usage_events_v1")
	usageCyclesBucket = []byte("usage_cycles_v1")
	quotaStatesBucket = []byte("quota_states_v1")
)

type usageEvent struct {
	Provider            string        `json:"provider,omitempty"`
	ExecutorType        string        `json:"executor_type,omitempty"`
	Model               string        `json:"model,omitempty"`
	Alias               string        `json:"alias,omitempty"`
	AuthID              string        `json:"auth_id,omitempty"`
	AuthIndex           string        `json:"auth_index,omitempty"`
	AuthType            string        `json:"auth_type,omitempty"`
	Source              string        `json:"source,omitempty"`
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

type usageStore struct {
	path          string
	db            *bolt.DB
	queue         chan usageEvent
	flushInterval time.Duration
	retentionDays int
	flushRequests chan chan error
	stop          chan struct{}
	done          chan struct{}
	closeOnce     sync.Once
	dropped       atomic.Uint64
	written       atomic.Uint64
	lastWriteUnix atomic.Int64
	errorMu       sync.RWMutex
	cycleMu       sync.Mutex
	lastError     string
}

type storeStatus struct {
	Path          string    `json:"path"`
	QueueLength   int       `json:"queue_length"`
	QueueCapacity int       `json:"queue_capacity"`
	Written       uint64    `json:"written"`
	Dropped       uint64    `json:"dropped"`
	LastWriteAt   time.Time `json:"last_write_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	SizeBytes     int64     `json:"size_bytes"`
}

func openUsageStore(cfg pluginConfig) (*usageStore, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.DataFile), 0o755); err != nil {
		return nil, fmt.Errorf("创建用量数据目录失败: %w", err)
	}
	db, err := bolt.Open(cfg.DataFile, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("打开用量数据库失败: %w", err)
	}
	if err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{usageEventsBucket, usageCyclesBucket, quotaStatesBucket} {
			if _, createErr := tx.CreateBucketIfNotExists(name); createErr != nil {
				return createErr
			}
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化用量数据库失败: %w", err)
	}
	store := &usageStore{
		path:          cfg.DataFile,
		db:            db,
		queue:         make(chan usageEvent, cfg.QueueSize),
		flushInterval: time.Duration(cfg.FlushIntervalSeconds) * time.Second,
		retentionDays: cfg.RetentionDays,
		flushRequests: make(chan chan error),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
	go store.writerLoop()
	return store, nil
}

func eventFromUsage(record usageRecord) usageEvent {
	requestedAt := record.RequestedAt.UTC()
	if requestedAt.IsZero() {
		requestedAt = time.Now().UTC()
	}
	detail := record.Detail
	detail.InputTokens = nonNegative(detail.InputTokens)
	detail.OutputTokens = nonNegative(detail.OutputTokens)
	detail.ReasoningTokens = nonNegative(detail.ReasoningTokens)
	detail.CachedTokens = nonNegative(detail.CachedTokens)
	detail.CacheReadTokens = nonNegative(detail.CacheReadTokens)
	detail.CacheCreationTokens = nonNegative(detail.CacheCreationTokens)
	detail.TotalTokens = nonNegative(detail.TotalTokens)
	if detail.TotalTokens == 0 {
		detail.TotalTokens = saturatingAddInt64(detail.InputTokens, detail.OutputTokens)
	}
	return usageEvent{
		Provider:            cleanDimension(record.Provider),
		ExecutorType:        cleanDimension(record.ExecutorType),
		Model:               cleanDimension(record.Model),
		Alias:               cleanDimension(record.Alias),
		AuthID:              cleanDimension(record.AuthID),
		AuthIndex:           cleanDimension(record.AuthIndex),
		AuthType:            cleanDimension(record.AuthType),
		Source:              cleanDimension(record.Source),
		ReasoningEffort:     cleanDimension(record.ReasoningEffort),
		ServiceTier:         cleanDimension(record.ServiceTier),
		Generate:            record.Generate,
		RequestedAt:         requestedAt,
		Latency:             maxDuration(record.Latency),
		TTFT:                maxDuration(record.TTFT),
		Failed:              record.Failed,
		FailureStatusCode:   record.Failure.StatusCode,
		InputTokens:         detail.InputTokens,
		OutputTokens:        detail.OutputTokens,
		ReasoningTokens:     detail.ReasoningTokens,
		CachedTokens:        detail.CachedTokens,
		CacheReadTokens:     detail.CacheReadTokens,
		CacheCreationTokens: detail.CacheCreationTokens,
		TotalTokens:         detail.TotalTokens,
	}
}

func (s *usageStore) enqueue(event usageEvent) bool {
	if s == nil {
		return false
	}
	select {
	case <-s.stop:
		s.dropped.Add(1)
		return false
	default:
	}
	select {
	case s.queue <- event:
		return true
	default:
		s.dropped.Add(1)
		s.setError("用量写入队列已满，记录被丢弃")
		return false
	}
}

func (s *usageStore) writerLoop() {
	defer close(s.done)
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()
	pruneTicker := time.NewTicker(6 * time.Hour)
	defer pruneTicker.Stop()
	pending := make([]usageEvent, 0, 256)
	flushPending := func() error {
		if len(pending) == 0 {
			return nil
		}
		batch := pending
		pending = make([]usageEvent, 0, 256)
		err := s.persistBatch(batch)
		if err != nil {
			s.setError(err.Error())
			return err
		}
		s.setError("")
		return nil
	}
	if err := s.pruneExpired(time.Now().UTC()); err != nil {
		s.setError(err.Error())
	}
	for {
		select {
		case event := <-s.queue:
			pending = append(pending, event)
			if len(pending) >= 256 {
				_ = flushPending()
			}
		case reply := <-s.flushRequests:
			draining := true
			for draining {
				select {
				case event := <-s.queue:
					pending = append(pending, event)
				default:
					draining = false
				}
			}
			reply <- flushPending()
		case <-ticker.C:
			_ = flushPending()
		case <-pruneTicker.C:
			_ = flushPending()
			if err := s.pruneExpired(time.Now().UTC()); err != nil {
				s.setError(err.Error())
			}
		case <-s.stop:
			for {
				select {
				case event := <-s.queue:
					pending = append(pending, event)
				default:
					_ = flushPending()
					_ = s.db.Close()
					return
				}
			}
		}
	}
}

func (s *usageStore) persistBatch(events []usageEvent) error {
	if s == nil || len(events) == 0 {
		return nil
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(usageEventsBucket)
		if bucket == nil {
			return errors.New("用量数据 bucket 不存在")
		}
		for _, event := range events {
			sequence, err := bucket.NextSequence()
			if err != nil {
				return err
			}
			key := makeEventKey(event.RequestedAt, sequence)
			value, err := json.Marshal(event)
			if err != nil {
				return err
			}
			if err = bucket.Put(key, value); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("批量写入用量失败: %w", err)
	}
	s.written.Add(uint64(len(events)))
	s.lastWriteUnix.Store(time.Now().UTC().UnixNano())
	return nil
}

func makeEventKey(requestedAt time.Time, sequence uint64) []byte {
	key := make([]byte, 16)
	binary.BigEndian.PutUint64(key[:8], uint64(requestedAt.UTC().UnixNano()))
	binary.BigEndian.PutUint64(key[8:], sequence)
	return key
}

func seekKey(at time.Time) []byte {
	key := make([]byte, 16)
	binary.BigEndian.PutUint64(key[:8], uint64(at.UTC().UnixNano()))
	return key
}

func (s *usageStore) flush(ctx context.Context) error {
	if s == nil {
		return errors.New("用量数据库未初始化")
	}
	reply := make(chan error, 1)
	select {
	case s.flushRequests <- reply:
	case <-s.stop:
		return errors.New("用量数据库已关闭")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *usageStore) query(ctx context.Context, from, to time.Time, visit func(usageEvent) error) error {
	if s == nil {
		return errors.New("用量数据库未初始化")
	}
	if err := s.flush(ctx); err != nil {
		return err
	}
	return s.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(usageEventsBucket)
		if bucket == nil {
			return nil
		}
		cursor := bucket.Cursor()
		var key, value []byte
		if from.IsZero() {
			key, value = cursor.First()
		} else {
			key, value = cursor.Seek(seekKey(from))
		}
		for ; key != nil; key, value = cursor.Next() {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			var event usageEvent
			if err := json.Unmarshal(value, &event); err != nil {
				continue
			}
			if !to.IsZero() && !event.RequestedAt.Before(to) {
				break
			}
			if err := visit(event); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *usageStore) pruneExpired(now time.Time) error {
	if s == nil || s.retentionDays == 0 {
		return nil
	}
	cutoff := now.AddDate(0, 0, -s.retentionDays)
	return s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(usageEventsBucket)
		if bucket == nil {
			return nil
		}
		cursor := bucket.Cursor()
		for key, _ := cursor.First(); key != nil && len(key) >= 8; key, _ = cursor.Next() {
			timestamp := int64(binary.BigEndian.Uint64(key[:8]))
			if timestamp >= cutoff.UnixNano() {
				break
			}
			if err := cursor.Delete(); err != nil {
				return err
			}
		}
		cycles := tx.Bucket(usageCyclesBucket)
		if cycles == nil {
			return nil
		}
		cycleCursor := cycles.Cursor()
		for key, value := cycleCursor.First(); key != nil; key, value = cycleCursor.Next() {
			var cycle usageCycleRecord
			if json.Unmarshal(value, &cycle) != nil || cycle.EndedAt.IsZero() || !cycle.EndedAt.Before(cutoff) {
				continue
			}
			if err := cycleCursor.Delete(); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *usageStore) status() storeStatus {
	status := storeStatus{
		Path:          s.path,
		QueueLength:   len(s.queue),
		QueueCapacity: cap(s.queue),
		Written:       s.written.Load(),
		Dropped:       s.dropped.Load(),
	}
	if timestamp := s.lastWriteUnix.Load(); timestamp > 0 {
		status.LastWriteAt = time.Unix(0, timestamp).UTC()
	}
	s.errorMu.RLock()
	status.LastError = s.lastError
	s.errorMu.RUnlock()
	if info, err := os.Stat(s.path); err == nil {
		status.SizeBytes = info.Size()
	}
	return status
}

func (s *usageStore) setError(message string) {
	s.errorMu.Lock()
	s.lastError = message
	s.errorMu.Unlock()
}

func (s *usageStore) close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		close(s.stop)
		<-s.done
	})
}

func nonNegative(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func maxDuration(value time.Duration) time.Duration {
	if value < 0 {
		return 0
	}
	return value
}

func saturatingAddInt64(left, right int64) int64 {
	if right > 0 && left > int64(^uint64(0)>>1)-right {
		return int64(^uint64(0) >> 1)
	}
	return left + right
}
