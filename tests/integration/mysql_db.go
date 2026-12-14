//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// userTranslator 实现 dict.DBTranslator + DBBatchTranslator + DBContextTranslator，
// 用真实 SQL 验证 db 标签的三条路径（单点 / ctx / 批量）。
type userTranslator struct{ db *sql.DB }

func newUserTranslator(db *sql.DB) *userTranslator { return &userTranslator{db: db} }

func (u *userTranslator) Query(table, keyField, valueField string, key any) (string, error) {
	q := fmt.Sprintf("SELECT %s FROM %s WHERE %s = ?", valueField, table, keyField)
	var out string
	err := u.db.QueryRow(q, key).Scan(&out)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return out, err
}

func (u *userTranslator) QueryContext(ctx context.Context, table, keyField, valueField string, key any) (string, error) {
	q := fmt.Sprintf("SELECT %s FROM %s WHERE %s = ?", valueField, table, keyField)
	var out string
	err := u.db.QueryRowContext(ctx, q, key).Scan(&out)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return out, err
}

func (u *userTranslator) QueryBatch(ctx context.Context, table, keyField, valueField string, keys []string) (map[string]string, error) {
	if len(keys) == 0 {
		return map[string]string{}, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	q := fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IN (%s)", keyField, valueField, table, keyField, ph)
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := u.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}
