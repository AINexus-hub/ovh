package db

import (
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/ovh-buy/server/internal/types"
)

// TestHistoryClaimContention uses temporary databases and deliberately overlaps
// the writer transaction with checkout registration. Opt in with OVH_CONTENTION_TEST=1.
func TestHistoryClaimContention(t *testing.T) {
	if os.Getenv("OVH_CONTENTION_TEST") != "1" {
		t.Skip("set OVH_CONTENTION_TEST=1")
	}
	const samples = 101
	for _, n := range []int{1000, 5000} {
		for _, mode := range []string{"uncontended", "legacy_rewrite", "incremental", "concurrent_upsert"} {
			t.Run(fmt.Sprintf("%s/%d", mode, n), func(t *testing.T) {
				d, err := Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				history := make([]types.PurchaseHistoryEntry, n)
				for i := range history {
					history[i] = types.PurchaseHistoryEntry{ID: fmt.Sprint(i), Status: "success", PlanCode: "plan", TaskID: fmt.Sprint(i)}
				}
				if err := d.ReplaceHistory(history); err != nil {
					t.Fatal(err)
				}
				durations := make([]time.Duration, 0, samples)
				for i := 0; i < samples; i++ {
					item := types.QueueItem{ID: fmt.Sprintf("q-%d", i), Status: "running"}
					if err := d.InsertQueue([]types.QueueItem{item}); err != nil {
						t.Fatal(err)
					}
					if mode == "uncontended" || mode == "concurrent_upsert" {
						// Actual autocommit path. Synchronize starts only; unlike the
						// held-lock cases the claim may legitimately win the race.
						var saved chan error
						if mode == "concurrent_upsert" {
							ready := make(chan struct{})
							saved = make(chan error, 1)
							entry := history[0]
							entry.AttemptCount = i + 1
							go func() {
								close(ready)
								saved <- d.UpsertHistory(entry)
							}()
							<-ready
						}
						start := time.Now()
						won, err := d.ClaimQueueOrder(item)
						durations = append(durations, time.Since(start))
						if saved != nil {
							if saveErr := <-saved; saveErr != nil {
								t.Fatal(saveErr)
							}
						}
						if err != nil || !won {
							t.Fatalf("claim: %v %v", won, err)
						}
						continue
					}
					tx, err := d.Beginx()
					if err != nil {
						t.Fatal(err)
					}
					// The first write obtains the SQLite write lock before the claim starts.
					if mode == "legacy_rewrite" {
						_, err = tx.Exec(`DELETE FROM history`)
					} else {
						entry := history[0]
						entry.AttemptCount = i + 1
						row, rowErr := historyToRow(entry)
						if rowErr != nil {
							t.Fatal(rowErr)
						}
						_, err = tx.NamedExec(historyTable.upsertSQL, row)
					}
					if err != nil {
						t.Fatal(err)
					}
					started := make(chan struct{})
					result := make(chan error, 1)
					elapsed := make(chan time.Duration, 1)
					go func() {
						close(started)
						start := time.Now()
						won, err := d.ClaimQueueOrder(item)
						elapsed <- time.Since(start)
						if err == nil && !won {
							err = fmt.Errorf("claim rejected")
						}
						result <- err
					}()
					<-started
					// Hold the lock for a fixed interval in both cases to increase overlap.
					// This synthetic delay is part of the measured claim latency.
					time.Sleep(time.Millisecond)
					if mode == "legacy_rewrite" {
						for _, entry := range history {
							row, err := historyToRow(entry)
							if err != nil {
								t.Fatal(err)
							}
							if _, err = tx.NamedExec(historyTable.insertSQL, row); err != nil {
								t.Fatal(err)
							}
						}
					}
					if err := tx.Commit(); err != nil {
						t.Fatal(err)
					}
					durations = append(durations, <-elapsed)
					if err := <-result; err != nil {
						t.Fatal(err)
					}
				}
				if mode == "concurrent_upsert" {
					var attempts int
					if err := d.Get(&attempts, `SELECT attempt_count FROM history WHERE id='0'`); err != nil || attempts != samples {
						t.Fatalf("last upsert: %d, %v", attempts, err)
					}
				}
				var claims int
				if err := d.Get(&claims, `SELECT count(*) FROM kv WHERE key LIKE 'queue-checkout:%'`); err != nil || claims != samples {
					t.Fatalf("persisted claims: %d, %v", claims, err)
				}
				sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
				t.Logf("n=%d p50=%s p95=%s p99=%s max=%s failures=0", samples, durations[(samples-1)/2], durations[(95*samples+99)/100-1], durations[(99*samples+99)/100-1], durations[samples-1])
			})
		}
	}
}
