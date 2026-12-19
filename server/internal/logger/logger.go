package logger

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ovh-buy/server/internal/storage"
	"github.com/ovh-buy/server/internal/types"
)

const maxLogs = 1000

// Logger 内存累积 + 批量刷盘 + 控制台输出
type Logger struct {
	flushMu  sync.Mutex
	mu       sync.Mutex
	entries  []types.LogEntry
	oldest   int // 环满后，下一个覆盖位置也是最老条目
	dirty    bool
	logsFile string
	stdlog   *slog.Logger
}

// New 创建 logger
func New(logsFile string, console *slog.Logger) *Logger {
	if console == nil {
		console = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	l := &Logger{
		logsFile: logsFile,
		stdlog:   console,
	}
	l.Load()
	return l
}

// Load 启动时读取已有日志（最多保留 maxLogs 条）
func (l *Logger) Load() {
	l.mu.Lock()
	defer l.mu.Unlock()

	var existing []types.LogEntry
	if err := storage.ReadJSON(l.logsFile, &existing); err != nil {
		l.stdlog.Warn("read logs file", "err", err)
		return
	}
	if len(existing) > maxLogs {
		existing = existing[len(existing)-maxLogs:]
	}
	l.entries = append(make([]types.LogEntry, 0, maxLogs), existing...)
	l.oldest = 0
}

// Add 添加一条日志
func (l *Logger) Add(level, message, source string) {
	if level == "DEBUG" && !l.stdlog.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	if source == "" {
		source = "system"
	}
	entry := types.LogEntry{
		ID:        uuid.NewString(),
		Timestamp: time.Now().Format(time.RFC3339Nano),
		Level:     level,
		Message:   message,
		Source:    source,
	}

	l.mu.Lock()
	if len(l.entries) < maxLogs {
		l.entries = append(l.entries, entry)
	} else {
		l.entries[l.oldest] = entry
		l.oldest = (l.oldest + 1) % maxLogs
	}
	l.dirty = true
	l.mu.Unlock()

	// 普通日志由后台定时合并；错误仍立即持久化。
	if level == "ERROR" {
		l.Flush()
	}

	// 控制台输出
	msg := fmt.Sprintf("[%s] %s", source, message)
	switch level {
	case "ERROR":
		l.stdlog.Error(msg)
	case "WARNING", "WARN":
		l.stdlog.Warn(msg)
	case "DEBUG":
		l.stdlog.Debug(msg)
	default:
		l.stdlog.Info(msg)
	}
}

// Info/Warn/Error/Debug 便捷方法
func (l *Logger) Info(msg, source string)  { l.Add("INFO", msg, source) }
func (l *Logger) Warn(msg, source string)  { l.Add("WARNING", msg, source) }
func (l *Logger) Error(msg, source string) { l.Add("ERROR", msg, source) }
func (l *Logger) Debug(msg, source string) { l.Add("DEBUG", msg, source) }

// Flush 仅在有新增日志时写快照。并发追加会重新置脏，失败也在下次重试。
func (l *Logger) Flush() {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.mu.Lock()
	if !l.dirty {
		l.mu.Unlock()
		return
	}
	snapshot := l.snapshotLocked()
	l.dirty = false
	l.mu.Unlock()
	if err := storage.WriteJSON(l.logsFile, snapshot); err != nil {
		l.stdlog.Error("write logs file", "err", err)
		l.mu.Lock()
		l.dirty = true
		l.mu.Unlock()
	}
}

// Snapshot 取当前内存中的日志副本
func (l *Logger) Snapshot() []types.LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.snapshotLocked()
}

func (l *Logger) snapshotLocked() []types.LogEntry {
	cp := make([]types.LogEntry, 0, len(l.entries))
	cp = append(cp, l.entries[l.oldest:]...)
	return append(cp, l.entries[:l.oldest]...)
}

// Clear 清空所有日志（含文件）
func (l *Logger) Clear() error {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := storage.WriteJSON(l.logsFile, []types.LogEntry{}); err != nil {
		return err
	}
	clear(l.entries)
	l.entries = l.entries[:0]
	l.oldest = 0
	l.dirty = false
	return nil
}

// MarshalEntries 调试用：序列化全部条目
func (l *Logger) MarshalEntries() string {
	b, _ := json.MarshalIndent(l.Snapshot(), "", "  ")
	return string(b)
}
