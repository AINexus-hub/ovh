package db

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/ovh-buy/server/internal/types"
)

// queueRow 是表结构的一一对应（snake_case 列名 + JSON 列做 string）
type queueRow struct {
	Duration           string  `db:"duration"`
	ID                 string  `db:"id"`
	AccountID          string  `db:"account_id"`
	PlanCode           string  `db:"plan_code"`
	Datacenter         string  `db:"datacenter"`
	OptionsJSON        string  `db:"options"`
	Status             string  `db:"status"`
	CreatedAt          string  `db:"created_at"`
	UpdatedAt          string  `db:"updated_at"`
	RetryInterval      int     `db:"retry_interval"`
	RetryCount         int     `db:"retry_count"`
	FailureCount       int     `db:"failure_count"`
	MaxRetries         int     `db:"max_retries"`
	LastCheckTime      float64 `db:"last_check_time"`
	QuickOrder         int     `db:"quick_order"`
	Priority           int     `db:"priority"`
	FromTelegram       int     `db:"from_telegram"`
	ConfigSniperTaskID string  `db:"config_sniper_task_id"`
	AutoPay            int     `db:"auto_pay"`
	Preorder           int     `db:"preorder"`
	PreorderWaitStock  int     `db:"preorder_wait_stock"`
	Coupon             string  `db:"coupon"`
	OrderGroup         string  `db:"order_group"`
	GroupLimit         int     `db:"group_limit"`
	StopReason         string  `db:"stop_reason"`
}

func rowToQueueItem(r queueRow) (types.QueueItem, error) {
	var opts []string
	if r.OptionsJSON != "" {
		if err := json.Unmarshal([]byte(r.OptionsJSON), &opts); err != nil {
			return types.QueueItem{}, fmt.Errorf("queue %s options: %w", r.ID, err)
		}
	}
	if opts == nil {
		opts = []string{}
	}
	return types.QueueItem{
		ID:                 r.ID,
		AccountID:          r.AccountID,
		Duration:           r.Duration,
		PlanCode:           r.PlanCode,
		Datacenter:         r.Datacenter,
		Options:            opts,
		Status:             r.Status,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
		RetryInterval:      r.RetryInterval,
		RetryCount:         r.RetryCount,
		FailureCount:       r.FailureCount,
		MaxRetries:         r.MaxRetries,
		LastCheckTime:      r.LastCheckTime,
		QuickOrder:         r.QuickOrder == 1,
		Priority:           r.Priority,
		FromTelegram:       r.FromTelegram == 1,
		ConfigSniperTaskID: r.ConfigSniperTaskID,
		AutoPay:            r.AutoPay == 1,
		Preorder:           r.Preorder == 1,
		PreorderWaitStock:  r.Preorder == 1 && r.PreorderWaitStock == 1,
		Coupon:             r.Coupon,
		OrderGroup:         r.OrderGroup,
		GroupLimit:         r.GroupLimit,
		StopReason:         r.StopReason,
	}, nil
}

func queueItemToRow(q types.QueueItem) (queueRow, error) {
	if q.Options == nil {
		q.Options = []string{}
	}
	optsJSON, err := json.Marshal(q.Options)
	if err != nil {
		return queueRow{}, err
	}
	bi := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	return queueRow{
		ID:                 q.ID,
		AccountID:          q.AccountID,
		Duration:           q.Duration,
		PlanCode:           q.PlanCode,
		Datacenter:         q.Datacenter,
		OptionsJSON:        string(optsJSON),
		Status:             q.Status,
		CreatedAt:          q.CreatedAt,
		UpdatedAt:          q.UpdatedAt,
		RetryInterval:      q.RetryInterval,
		RetryCount:         q.RetryCount,
		FailureCount:       q.FailureCount,
		MaxRetries:         q.MaxRetries,
		LastCheckTime:      q.LastCheckTime,
		QuickOrder:         bi(q.QuickOrder),
		Priority:           q.Priority,
		FromTelegram:       bi(q.FromTelegram),
		ConfigSniperTaskID: q.ConfigSniperTaskID,
		AutoPay:            bi(q.AutoPay),
		Preorder:           bi(q.Preorder),
		PreorderWaitStock:  bi(q.Preorder && q.PreorderWaitStock),
		Coupon:             q.Coupon,
		OrderGroup:         q.OrderGroup,
		GroupLimit:         q.GroupLimit,
		StopReason:         q.StopReason,
	}, nil
}

// ListQueue 取全部队列任务
func (db *DB) ListQueue() ([]types.QueueItem, error) {
	var rows []queueRow
	if err := db.Select(&rows, `SELECT * FROM queue ORDER BY created_at`); err != nil {
		return nil, fmt.Errorf("list queue: %w", err)
	}
	out := make([]types.QueueItem, 0, len(rows))
	for _, r := range rows {
		item, err := rowToQueueItem(r)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

var queueTable = newSnapshotTable("queue", func(r queueRow) string { return r.ID }, "id")

func (db *DB) ReplaceQueue(items []types.QueueItem) error {
	rows, err := encodeRows(items, queueItemToRow)
	if err != nil {
		return err
	}
	return queueTable.replace(db, rows)
}

// InsertQueue 只插入本次新任务；已有 ID 必须使整批失败，不能覆盖原任务。
func (db *DB) InsertQueue(items []types.QueueItem) (resultErr error) {
	started := time.Now()
	defer func() { db.rowWriteMetrics.observe(started, resultErr) }()
	rows, err := encodeRows(items, queueItemToRow)
	if err != nil {
		return err
	}
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = execRows(tx, queueTable.insertSQL, rows); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) UpsertQueueItem(item types.QueueItem) (resultErr error) {
	started := time.Now()
	defer func() { db.rowWriteMetrics.observe(started, resultErr) }()
	r, err := queueItemToRow(item)
	if err != nil {
		return err
	}
	_, err = db.NamedExec(queueTable.upsertSQL, r)
	return err
}

// DeleteQueueItem 按 id 删除单条
func (db *DB) DeleteQueueItem(id string) (resultErr error) {
	started := time.Now()
	defer func() { db.rowWriteMetrics.observe(started, resultErr) }()
	_, err := db.Exec(`DELETE FROM queue WHERE id = ?`, id)
	return err
}

// ClearQueue 清空队列，返回删了多少条
func (db *DB) ClearQueue() (int64, error) {
	res, err := db.Exec(`DELETE FROM queue`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
