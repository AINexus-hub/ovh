package monitor

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ovh-buy/server/internal/app"
	"github.com/ovh-buy/server/internal/config"
	"github.com/ovh-buy/server/internal/db"
	"github.com/ovh-buy/server/internal/logger"
	"github.com/ovh-buy/server/internal/storage"
)

func TestDirtyStatusAndSaveRetry(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	state := app.NewState(storage.Paths{DataDir: dir}, config.New(database), logger.New(filepath.Join(dir, "log"), slog.New(slog.NewTextHandler(io.Discard, nil))), database)
	m := New(state)
	sub := &Subscription{PlanCode: "p", LastStatus: map[string]string{"x": "available"}}
	m.subscriptions = []*Subscription{sub}
	if sub.replaceLastStatus(map[string]string{"x": "available"}) {
		t.Fatal("unchanged status marked changed")
	}
	if !sub.replaceLastStatus(map[string]string{"x": "unavailable"}) {
		t.Fatal("changed status not detected")
	}
	m.dirty.Store(true)
	if _, err = database.Exec(`CREATE TRIGGER reject_monitor BEFORE INSERT ON monitor_subscriptions BEGIN SELECT RAISE(ABORT, 'reject'); END`); err != nil {
		t.Fatal(err)
	}
	m.flushChanges()
	if !m.dirty.Load() {
		t.Fatal("failed save lost retry marker")
	}
	if _, err = database.Exec(`DROP TRIGGER reject_monitor`); err != nil {
		t.Fatal(err)
	}
	m.flushChanges()
	if m.dirty.Load() {
		t.Fatal("successful retry stayed dirty")
	}
	subs, err := database.ListMonitorSubscriptions()
	if err != nil || len(subs) != 1 || subs[0].LastStatus["x"] != "unavailable" {
		t.Fatalf("retry not persisted: %+v %v", subs, err)
	}
}
