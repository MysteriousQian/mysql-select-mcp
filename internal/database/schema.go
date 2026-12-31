package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/readonly"
)

type TableList struct {
	Project string   `json:"project"`
	Site    string   `json:"site"`
	Tables  []string `json:"tables"`
	HasMore bool     `json:"has_more"`
}

type TableDescription struct {
	Project string            `json:"project"`
	Site    string            `json:"site"`
	Table   string            `json:"table"`
	Columns []readonly.Column `json:"columns"`
}

// 仅查询当前库的基础表。INFORMATION_SCHEMA 使用固定 SQL，不对调用方开放。
const fromColumns = ` FROM information_schema.COLUMNS c
 JOIN information_schema.TABLES t ON t.TABLE_SCHEMA=c.TABLE_SCHEMA AND t.TABLE_NAME=c.TABLE_NAME
 WHERE c.TABLE_SCHEMA=DATABASE() AND t.TABLE_TYPE='BASE TABLE'
 AND LOWER(c.TABLE_SCHEMA) NOT IN ('information_schema','performance_schema','mysql','sys')
 AND FIND_IN_SET('select',LOWER(c.PRIVILEGES))>0`

func ListTables(ctx context.Context, c config.Connection, search string, offset int) (TableList, error) {
	out := TableList{Project: c.ProjectName(), Site: c.Site, Tables: []string{}}
	if offset < 0 || offset > 10000 || len(search) > 256 {
		return out, errors.New("表名搜索过长或偏移量超过 10000")
	}
	err := withReader(ctx, c, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT c.TABLE_NAME"+fromColumns+" AND LOCATE(LOWER(?),LOWER(c.TABLE_NAME))>0 ORDER BY c.TABLE_NAME LIMIT 20001", search)
		if err != nil {
			return dbError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return dbError(err)
			}
			if !readonly.VisibleTable(name) {
				continue
			}
			if offset > 0 {
				offset--
				continue
			}
			if len(out.Tables) == 100 {
				out.HasMore = true
				break
			}
			out.Tables = append(out.Tables, name)
		}
		if err := rows.Err(); err != nil {
			return dbError(err)
		}
		return nil
	})
	return out, err
}

// 描述和实际查询在同一规则下选列。只信任服务器返回的精确表名，不做模糊匹配。
func readSchema(ctx context.Context, tx *sql.Tx, names []string) (map[string][]readonly.Column, error) {
	if len(names) == 0 {
		return nil, readonly.ErrNoTable
	}
	args := make([]any, len(names))
	for i, n := range names {
		if !readonly.VisibleTable(n) {
			return nil, readonly.ErrNoTable
		}
		args[i] = n
	}
	q := "SELECT c.TABLE_NAME,c.COLUMN_NAME,c.DATA_TYPE,c.IS_NULLABLE,c.COLUMN_KEY,LEFT(c.COLUMN_COMMENT,256)" + fromColumns +
		" AND c.TABLE_NAME IN (?" + strings.Repeat(",?", len(names)-1) + ") ORDER BY c.TABLE_NAME,c.ORDINAL_POSITION LIMIT 4097"
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, dbError(err)
	}
	defer rows.Close()
	out := map[string][]readonly.Column{}
	for i := 0; rows.Next(); i++ {
		if i >= 4096 {
			return nil, errors.New("涉及字段过多，请缩小查询范围")
		}
		var name, nullable string
		var col readonly.Column
		if err := rows.Scan(&name, &col.Name, &col.Type, &nullable, &col.Key, &col.Comment); err != nil {
			return nil, dbError(err)
		}
		col.Nullable = nullable == "YES"
		if readonly.SafeColumn(col) {
			out[name] = append(out[name], col)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, dbError(err)
	}
	for _, n := range names {
		if len(out[n]) == 0 {
			return nil, fmt.Errorf("%s，%w", n, readonly.ErrNoTable)
		}
	}
	return out, nil
}

func DescribeTable(ctx context.Context, c config.Connection, name string) (TableDescription, error) {
	out := TableDescription{Project: c.ProjectName(), Site: c.Site, Table: name}
	if !readonly.VisibleTable(name) {
		return out, readonly.ErrNoTable
	}
	err := withReader(ctx, c, func(ctx context.Context, tx *sql.Tx) error {
		cols, err := readSchema(ctx, tx, []string{name})
		if err != nil {
			return err
		}
		out.Columns = cols[name]
		return nil
	})
	return out, err
}
