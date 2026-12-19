package app

import (
	"testing"

	"github.com/ovh-buy/server/internal/types"
)

func TestQueueDeletionAndRecreationKeepsLatestState(t *testing.T) {
	s := newTestState(t)
	if err := s.EnqueueItems([]types.QueueItem{{ID: "a", Status: "running"}, {ID: "b", Status: "running"}}, false); err != nil {
		t.Fatal(err)
	}
	s.QueueMu.Lock()
	s.Queue = s.Queue[1:]
	s.QueueMu.Unlock()
	if err := s.SaveQueueDeletion("a"); err != nil {
		t.Fatal(err)
	}
	items, err := s.DB.ListQueue()
	if err != nil || len(items) != 1 || items[0].ID != "b" {
		t.Fatalf("delete: %+v %v", items, err)
	}
	if err := s.EnqueueItems([]types.QueueItem{{ID: "a", Status: "paused"}}, false); err != nil {
		t.Fatal(err)
	}
	// A delayed deletion must preserve the current in-memory incarnation.
	if err := s.SaveQueueDeletion("a"); err != nil {
		t.Fatal(err)
	}
	items, err = s.DB.ListQueue()
	if err != nil || len(items) != 2 {
		t.Fatalf("recreate: %+v %v", items, err)
	}
	found := false
	for _, item := range items {
		if item.ID == "a" && item.Status == "paused" {
			found = true
		}
	}
	if !found {
		t.Fatal("recreated item not persisted")
	}
}
