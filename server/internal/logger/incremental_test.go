package logger

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestFlushSkipsUnchangedAndRingPreservesOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.json")
	l := New(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for i := 0; i < maxLogs+10; i++ {
		l.Info(fmt.Sprint(i), "test")
	}
	entries := l.Snapshot()
	if len(entries) != maxLogs || entries[0].Message != "10" || entries[maxLogs-1].Message != fmt.Sprint(maxLogs+9) {
		t.Fatalf("ring order: length=%d", len(entries))
	}
	l.Flush()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Flush()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, after) {
		t.Fatal("unchanged flush replaced log file")
	}
	reloaded := New(path, slog.New(slog.NewTextHandler(io.Discard, nil))).Snapshot()
	if len(reloaded) != maxLogs || reloaded[0].Message != "10" {
		t.Fatal("persisted order differs")
	}
	l.Debug("not enabled", "test")
	if len(l.Snapshot()) != maxLogs || l.Snapshot()[maxLogs-1].Message != fmt.Sprint(maxLogs+9) {
		t.Fatal("disabled debug changed log")
	}
}

func TestFailedFlushRetries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "log.json")
	if err := os.WriteFile(filepath.Dir(path), []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	l := New(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	l.Info("retained", "test")
	l.Flush()
	if err := os.Remove(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	l.Flush()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("failed flush was not retried: %v", err)
	}
}
