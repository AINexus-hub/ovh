package db

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// snapshotTable 保留 Replace 的集合语义(含删除、拒绝重复键和原子提交)。
// 只比较数据库行的标量字段；JSON 已在事务外编码，避免在持写锁时序列化。
type snapshotTable[R comparable, K comparable] struct {
	name, selectSQL, insertSQL, upsertSQL, deleteSQL string
	key                                              func(R) K
}

// 标识符仅来自包内常量和行结构的 db 标签。新增持久化字段时 INSERT 和 UPDATE 同步生效。
func newSnapshotTable[R comparable, K comparable](name string, key func(R) K, pk ...string) snapshotTable[R, K] {
	var cols, values, updates, where []string
	t := reflect.TypeFor[R]()
	for i := 0; i < t.NumField(); i++ {
		col := t.Field(i).Tag.Get("db")
		cols = append(cols, col)
		values = append(values, ":"+col)
		if !slices.Contains(pk, col) {
			updates = append(updates, col+"=excluded."+col)
		}
	}
	for _, col := range pk {
		where = append(where, col+"=:"+col)
	}
	columns := strings.Join(cols, ",")
	insert := "INSERT INTO " + name + " (" + columns + ") VALUES (" + strings.Join(values, ",") + ")"
	return snapshotTable[R, K]{name: name, key: key,
		selectSQL: "SELECT " + columns + " FROM " + name,
		insertSQL: insert,
		upsertSQL: insert + " ON CONFLICT(" + strings.Join(pk, ",") + ") DO UPDATE SET " + strings.Join(updates, ","),
		deleteSQL: "DELETE FROM " + name + " WHERE " + strings.Join(where, " AND "),
	}
}

func encodeRows[T, R any](items []T, encode func(T) (R, error)) ([]R, error) {
	rows := make([]R, len(items))
	for i, item := range items {
		r, err := encode(item)
		if err != nil {
			return nil, err
		}
		rows[i] = r
	}
	return rows, nil
}

func execRows[R any](tx *sqlx.Tx, query string, rows []R) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareNamed(query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range rows {
		if _, err = stmt.Exec(&rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// WAL 下读事务不挡结账登记；若读后有其它写提交，升级写事务会返回
// SQLITE_BUSY_SNAPSHOT，必须回滚并重新比较，而不是重放旧差集。
func (s snapshotTable[R, K]) replace(db *DB, rows []R) (resultErr error) {
	started := time.Now()
	defer func() { db.snapshotMetrics.observe(started, resultErr) }()
	wanted := make(map[K]int, len(rows))
	for i, r := range rows {
		key := s.key(r)
		if _, dup := wanted[key]; dup {
			return fmt.Errorf("%s: duplicate key %v", s.name, key)
		}
		wanted[key] = i
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := s.syncOnce(db, rows, wanted)
		if err == nil {
			return nil
		}
		if !sqliteBusy(err) || time.Now().After(deadline) {
			return fmt.Errorf("sync %s: %w", s.name, err)
		}
		db.snapshotBusyRetries.Add(1)
		retryStart := time.Now()
		time.Sleep(time.Millisecond)
		db.snapshotRetryNanos.Add(uint64(time.Since(retryStart)))
	}
}

func (s snapshotTable[R, K]) syncOnce(db *DB, rows []R, wanted map[K]int) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old []R
	if err = tx.Select(&old, s.selectSQL); err != nil {
		return err
	}
	unchanged := make([]bool, len(rows))
	var deleted, changed []R
	for _, prev := range old {
		if i, ok := wanted[s.key(prev)]; ok {
			unchanged[i] = prev == rows[i]
		} else {
			deleted = append(deleted, prev)
		}
	}
	for i, r := range rows {
		if !unchanged[i] {
			changed = append(changed, r)
		}
	}
	if err = execRows(tx, s.deleteSQL, deleted); err != nil {
		return err
	}
	if err = execRows(tx, s.upsertSQL, changed); err != nil {
		return err
	}
	return tx.Commit()
}
