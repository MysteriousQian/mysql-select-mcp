package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/readonly"
)

type Result struct {
	Project   string           `json:"project"`
	Site      string           `json:"site"`
	Dataset   string           `json:"dataset"`
	UTCOffset string           `json:"utc_offset"`
	Rows      []map[string]any `json:"rows"`
	HasMore   bool             `json:"has_more"`
}

// Execute 先校验 SQL，再按当前事务可见的元数据生成并执行查询。
func Execute(ctx context.Context, c config.Connection, input string) (Result, error) {
	p, err := readonly.Parse(input)
	if err != nil {
		return Result{}, err
	}
	names := p.Tables()
	out := Result{Project: c.ProjectName(), Site: c.Site, UTCOffset: c.UTCOffset, Dataset: strings.Join(names, ","), Rows: []map[string]any{}}
	err = withReader(ctx, c, func(ctx context.Context, tx *sql.Tx) error {
		schema, err := readSchema(ctx, tx, names)
		if err != nil {
			return err
		}
		stmt, err := p.Statement(schema)
		if err != nil {
			return err
		}
		return collect(ctx, tx, stmt, &out)
	})
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

func collect(ctx context.Context, tx *sql.Tx, s readonly.Statement, out *Result) error {
	rows, err := tx.QueryContext(ctx, s.SQL, s.Args...)
	if err != nil {
		return dbError(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return dbError(err)
	}
	seen := map[string]bool{}
	for _, name := range cols {
		if seen[name] {
			return errors.New("返回列名重复，请使用 AS 指定不同别名")
		}
		seen[name] = true
	}
	size := 0
	// 十进制金额、大整数和 ID 保留原始精度，NULL 也不转成空字符串。
	values := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range cols {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if len(out.Rows) == s.Limit {
			out.HasMore = true
			break
		}
		if err := rows.Scan(dest...); err != nil {
			return dbError(err)
		}
		row := map[string]any{}
		for i, k := range cols {
			size += len(k) + len(values[i].String)
			if len(values[i].String) > 16384 || size > 256*1024 {
				return errors.New("结果过大，请减少字段或行数，单值最多 16 KiB，整页最多 256 KiB")
			}
			row[k] = nil
			if values[i].Valid {
				row[k] = values[i].String
			}
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return dbError(err)
	}
	return nil
}
