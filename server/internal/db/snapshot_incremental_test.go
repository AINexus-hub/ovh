package db

import (
	"fmt"
	"sync"
	"testing"

	"github.com/ovh-buy/server/internal/types"
)

func TestSnapshotWritesOnlyChangesAndRollsBack(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, table := range []string{"queue", "history", "monitor_subscriptions", "vps_subscriptions", "servers"} {
		if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS audit (table_name TEXT, operation TEXT)`); err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			_, err = d.Exec(fmt.Sprintf(`CREATE TRIGGER audit_%s_%s AFTER %s ON %s BEGIN INSERT INTO audit VALUES ('%s','%s'); END`, table, op, op, table, table, op))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	queue := []types.QueueItem{{ID: "q1", Status: "running"}, {ID: "q2", Status: "running"}}
	history := []types.PurchaseHistoryEntry{{ID: "h1", TaskID: "q1"}, {ID: "h2", TaskID: "q1"}}
	monitor := []types.Subscription{{PlanCode: "p1"}, {PlanCode: "p2"}}
	vps := []types.VPSSubscription{{ID: "v1"}, {ID: "v2"}}
	plans := []types.ServerPlan{{PlanCode: "s1"}, {PlanCode: "s2"}}
	save := func() {
		t.Helper()
		for _, err := range []error{d.ReplaceQueue(queue), d.ReplaceHistory(history), d.ReplaceMonitorSubscriptions(monitor), d.ReplaceVPSSubscriptions(vps), d.ReplaceServers(plans)} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	save()
	if _, err := d.Exec(`DELETE FROM audit`); err != nil {
		t.Fatal(err)
	}
	save()
	var count int
	if err := d.Get(&count, `SELECT COUNT(*) FROM audit WHERE table_name <> 'servers'`); err != nil || count != 0 {
		t.Fatalf("unchanged snapshot wrote %d rows: %v", count, err)
	}
	if err := d.Get(&count, `SELECT COUNT(*) FROM audit WHERE table_name = 'servers'`); err != nil || count > 1 {
		t.Fatalf("server refresh wrote %d rows: %v", count, err)
	}
	if _, err := d.Exec(`DELETE FROM audit`); err != nil {
		t.Fatal(err)
	}
	queue[0].Status = "paused"
	history[0].Status = "success"
	monitor[0].ServerName = "changed"
	vps[0].Quantity = 3
	save()
	for _, table := range []string{"queue", "history", "monitor_subscriptions", "vps_subscriptions"} {
		if err := d.Get(&count, `SELECT COUNT(*) FROM audit WHERE table_name = ? AND operation = 'UPDATE'`, table); err != nil || count != 1 {
			t.Fatalf("%s updates %d: %v", table, count, err)
		}
	}
	if err := d.ReplaceQueue([]types.QueueItem{{ID: "q1"}, {ID: "q1"}}); err == nil {
		t.Fatal("duplicate key succeeded")
	}
	got, err := d.ListQueue()
	if err != nil || len(got) != 2 {
		t.Fatalf("duplicate lost queue: %v %v", got, err)
	}
	if _, err := d.Exec(`CREATE TRIGGER reject_queue BEFORE UPDATE ON queue BEGIN SELECT RAISE(ABORT, 'reject'); END`); err != nil {
		t.Fatal(err)
	}
	if err := d.ReplaceQueue([]types.QueueItem{{ID: "q1", Status: "other"}}); err == nil {
		t.Fatal("expected failure")
	}
	got, err = d.ListQueue()
	if err != nil || len(got) != 2 {
		t.Fatalf("failed transaction lost queue: %v %v", got, err)
	}
}

func TestSnapshotConcurrentClaim(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	queue := []types.QueueItem{{ID: "q1", Status: "running"}}
	if err := d.ReplaceQueue(queue); err != nil {
		t.Fatal(err)
	}
	history := make([]types.PurchaseHistoryEntry, 500)
	for i := range history {
		history[i] = types.PurchaseHistoryEntry{ID: fmt.Sprint(i)}
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			history[0].Status = fmt.Sprint(i)
			if err := d.ReplaceHistory(history); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	if _, err := d.ClaimQueueOrder(queue[0]); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	got, err := d.ListQueue()
	if err != nil || len(got) != 1 {
		t.Fatalf("claim lost: %v %v", got, err)
	}
}
