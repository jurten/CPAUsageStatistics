package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Oniokey/CPAUsageStatistics/internal/core/domain"
	bolt "go.etcd.io/bbolt"
)

type UsageEvent = domain.UsageEvent

var (
	usageEventsBucket = []byte("usage_events_v1")
	usageCyclesBucket = []byte("usage_cycles_v1")
	quotaStatesBucket = []byte("quota_states_v1")
)

type usageEvent = domain.UsageEvent
type usageStore struct {
	salt          [32]byte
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
		return nil, fmt.Errorf("failed to create usage data directory: %w", err)
	}
	db, err := bolt.Open(cfg.DataFile, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("failed to open usage database: %w", err)
	}
	var salt [32]byte
	if err = db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte("private_usage_v1"))
		if meta == nil {
			if first, _ := tx.Cursor().First(); first != nil {
				return errors.New("legacy usage database may contain credentials; configure a new data_file")
			}
			meta, err := tx.CreateBucket([]byte("private_usage_v1"))
			if err != nil {
				return err
			}
			if _, err := rand.Read(salt[:]); err != nil {
				return err
			}
			if err := meta.Put([]byte("salt"), salt[:]); err != nil {
				return err
			}
		} else {
			stored := meta.Get([]byte("salt"))
			if len(stored) != len(salt) {
				return errors.New("invalid usage database salt")
			}
			copy(salt[:], stored)
		}
		for _, name := range [][]byte{usageEventsBucket, usageCyclesBucket, quotaStatesBucket} {
			if _, createErr := tx.CreateBucketIfNotExists(name); createErr != nil {
				return createErr
			}
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to initialize usage database: %w", err)
	}
	store := &usageStore{
		salt:          salt,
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

func (s *usageStore) pseudonym(kind, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, s.salt[:])
	mac.Write([]byte(kind + "\x00" + value))
	return kind + "-" + hex.EncodeToString(mac.Sum(nil)[:16])
}

func (s *usageStore) eventFromUsage(record usageRecord) usageEvent {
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
		Provider: cleanDimension(record.Provider), ExecutorType: cleanDimension(record.ExecutorType),
		Model: cleanDimension(record.Model), Alias: cleanDimension(record.Alias),
		AuthID: s.pseudonym("acct", record.AuthID), AuthIndex: s.pseudonym("idx", record.AuthIndex),
		TraceID: s.pseudonym("trace", record.TraceID), AuthType: cleanDimension(record.AuthType),
		ReasoningEffort: cleanDimension(record.ReasoningEffort), ServiceTier: cleanDimension(record.ServiceTier),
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
		s.setError("usage write queue is full; record dropped")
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
			return errors.New("usage data bucket does not exist")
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
		return fmt.Errorf("failed to batch write usage: %w", err)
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
		return errors.New("usage database is not initialized")
	}
	reply := make(chan error, 1)
	select {
	case s.flushRequests <- reply:
	case <-s.stop:
		return errors.New("usage database is closed")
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
		return errors.New("usage database is not initialized")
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
