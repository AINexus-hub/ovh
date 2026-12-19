package db

import (
	"os"
	"sync/atomic"
	"time"
)

// Fixed buckets bound memory and make collection safe on the checkout path.
var latencyBounds = [...]time.Duration{time.Millisecond / 10, time.Millisecond, 2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, time.Second, 5 * time.Second}

type operationMetrics struct {
	count      atomic.Uint64
	failures   atomic.Uint64
	totalNanos atomic.Uint64
	maxNanos   atomic.Uint64
	buckets    [len(latencyBounds) + 1]atomic.Uint64
}

func (m *operationMetrics) observe(start time.Time, err error) {
	ns := uint64(time.Since(start))
	m.count.Add(1)
	m.totalNanos.Add(ns)
	if err != nil {
		m.failures.Add(1)
	}
	for old := m.maxNanos.Load(); ns > old; old = m.maxNanos.Load() {
		if m.maxNanos.CompareAndSwap(old, ns) {
			break
		}
	}
	i := 0
	for i < len(latencyBounds) && ns > uint64(latencyBounds[i]) {
		i++
	}
	m.buckets[i].Add(1)
}

type OperationStats struct {
	Count       uint64 `json:"count"`
	Failures    uint64 `json:"failures"`
	TotalMicros uint64 `json:"totalMicros"`
	MaxMicros   uint64 `json:"maxMicros"`
	// Each bucket is exclusive, the last represents values above 5 seconds.
	Buckets []uint64 `json:"buckets"`
}

func (m *operationMetrics) snapshot() OperationStats {
	out := OperationStats{
		Count: m.count.Load(), Failures: m.failures.Load(),
		TotalMicros: m.totalNanos.Load() / 1000, MaxMicros: m.maxNanos.Load() / 1000,
		Buckets: make([]uint64, len(m.buckets)),
	}
	for i := range m.buckets {
		out.Buckets[i] = m.buckets[i].Load()
	}
	return out
}

type Metrics struct {
	Checkout            OperationStats `json:"checkoutClaim"`
	Snapshots           OperationStats `json:"snapshotSync"`
	RowWrites           OperationStats `json:"rowWrite"`
	CheckoutBusyErrors  uint64         `json:"checkoutBusyErrors"`
	CheckoutRejected    uint64         `json:"checkoutRejected"`
	SnapshotBusyRetries uint64         `json:"snapshotBusyRetries"`
	SnapshotRetryMicros uint64         `json:"snapshotRetryMicros"`
	BucketUpperMicros   []uint64       `json:"bucketUpperMicros"`
	PoolWaitCount       int64          `json:"poolWaitCount"`
	PoolWaitMicros      int64          `json:"poolWaitMicros"`
	WALBytes            int64          `json:"walBytes"`
	WALAvailable        bool           `json:"walAvailable"`
}

func (db *DB) Metrics() Metrics {
	pool := db.Stats()
	out := Metrics{
		Checkout:            db.checkoutMetrics.snapshot(),
		Snapshots:           db.snapshotMetrics.snapshot(),
		RowWrites:           db.rowWriteMetrics.snapshot(),
		CheckoutBusyErrors:  db.checkoutBusyErrors.Load(),
		CheckoutRejected:    db.checkoutRejected.Load(),
		SnapshotBusyRetries: db.snapshotBusyRetries.Load(),
		SnapshotRetryMicros: db.snapshotRetryNanos.Load() / 1000,
		PoolWaitCount:       pool.WaitCount, PoolWaitMicros: pool.WaitDuration.Microseconds(),
	}
	for _, b := range latencyBounds {
		out.BucketUpperMicros = append(out.BucketUpperMicros, uint64(b/time.Microsecond))
	}
	if info, err := os.Stat(db.Path + "-wal"); err == nil {
		out.WALBytes = info.Size()
		out.WALAvailable = true
	} else if os.IsNotExist(err) {
		out.WALAvailable = true
	}
	return out
}
