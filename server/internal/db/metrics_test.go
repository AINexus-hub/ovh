package db

import (
	"testing"

	"github.com/ovh-buy/server/internal/types"
)

func TestDatabaseMetrics(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.ReplaceQueue([]types.QueueItem{{ID: "a", Status: "running"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimQueueOrder(types.QueueItem{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if won, err := d.ClaimQueueOrder(types.QueueItem{ID: "a"}); err != nil || won {
		t.Fatalf("duplicate claim: %v %v", won, err)
	}
	if err := d.ReplaceQueue([]types.QueueItem{{ID: "a"}, {ID: "a"}}); err == nil {
		t.Fatal("expected duplicate error")
	}
	if err := d.UpsertHistory(types.PurchaseHistoryEntry{ID: "h"}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertQueueItem(types.QueueItem{ID: "a", Status: "paused"}); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteQueueItem("a"); err != nil {
		t.Fatal(err)
	}
	m := d.Metrics()
	if m.RowWrites.Count != 3 || m.RowWrites.Failures != 0 {
		t.Fatalf("unexpected row metrics: %+v", m.RowWrites)
	}
	if m.Checkout.Count != 2 || m.Checkout.Failures != 0 || m.CheckoutRejected != 1 || m.Snapshots.Count != 2 || m.Snapshots.Failures != 1 {
		t.Fatalf("unexpected metrics: %+v", m)
	}
	var total uint64
	for _, n := range m.Checkout.Buckets {
		total += n
	}
	if total != 2 {
		t.Fatalf("checkout histogram: %v", m.Checkout.Buckets)
	}
	if len(m.BucketUpperMicros)+1 != len(m.Checkout.Buckets) {
		t.Fatal("invalid histogram boundaries")
	}
}
