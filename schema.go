package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type tableListInput struct {
	Site   string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	Search string `json:"search,omitempty" jsonschema:"表名包含的文字，不使用通配符"`
	Offset int    `json:"offset,omitempty" jsonschema:"从 0 开始，每次最多返回 100 张表"`
}

type describeInput struct {
	Site  string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	Table string `json:"table" jsonschema:"list_tables 返回的表名，不含库名"`
}

type tableList struct {
	Project string   `json:"project"`
	Site    string   `json:"site"`
	Tables  []string `json:"tables"`
	HasMore bool     `json:"has_more"`
}

type column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Key      string `json:"key,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

type descriptionResult struct {
	Project string   `json:"project"`
	Site    string   `json:"site"`
	Table   string   `json:"table"`
	Columns []column `json:"columns"`
}

func quoteIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

var identifier = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]{0,63}$`)
var wordBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func normalizedName(name string) string {
	return strings.ToLower(wordBoundary.ReplaceAllString(name, "${1}_${2}"))
}

var secrets = regexp.MustCompile(`password|passwd|pwd|passphrase|secret|token|credential|privatekey|apikey|accesskey|appkey|signkey|authkey|keymaterial|encryptionkey|mnemonic|seedphrase|recoverycode|otpcode|verificationcode|sessionid|cookie|authorization|bearer|salt|webhook|authcode|securitycode|passcode|recoverykey|signingkey|encryptioniv|paymentlink|paymenturl|paylink|payurl|密码|密钥|令牌|私钥|验证码`)
var hiddenTables = regexp.MustCompile(`(^|_)(config|settings?|credentials?|secrets?|sessions?|tokens?|keystore|keys?|verification_codes?|auth|logs?|audit|outbox)(_|$)`)
var hiddenColumns = regexp.MustCompile(`(^|_)(pass|auth|key|signature|sign|seed|jwt|otp|totp|pin|hash|email|mail|phone|mobile|tel|ip|payload|request|response|headers?|body|raw|json|snapshot|config|data|extra|params|content|metadata|ext|code_verifier|id_card|real_name|bank_account)(_|$)|邮箱|手机号|身份证`)

func sensitive(name string) bool {
	return secrets.MatchString(strings.ReplaceAll(strings.ToLower(name), "_", ""))
}

func visibleTable(name string) bool {
	return identifier.MatchString(name) && !sensitive(name) && !hiddenTables.MatchString(normalizedName(name))
}

func visibleField(name string) bool {
	return identifier.MatchString(name) && !sensitive(name) && !hiddenColumns.MatchString(normalizedName(name))
}

func safeColumn(c column) bool {
	if !visibleField(c.Name) || sensitive(c.Comment) || hiddenColumns.MatchString(normalizedName(c.Comment)) {
		return false
	}
	switch strings.ToLower(c.Type) {
	case "json", "blob", "tinyblob", "mediumblob", "longblob", "binary", "varbinary", "geometry", "longtext", "mediumtext":
		return false
	}
	return true
}

// 仅查询当前库的基础表。INFORMATION_SCHEMA 使用固定 SQL，不对调用方开放。
const fromColumns = ` FROM information_schema.COLUMNS c
 JOIN information_schema.TABLES t ON t.TABLE_SCHEMA=c.TABLE_SCHEMA AND t.TABLE_NAME=c.TABLE_NAME
 WHERE c.TABLE_SCHEMA=DATABASE() AND t.TABLE_TYPE='BASE TABLE'
 AND LOWER(c.TABLE_SCHEMA) NOT IN ('information_schema','performance_schema','mysql','sys')
 AND FIND_IN_SET('select',LOWER(c.PRIVILEGES))>0`

func listTables(ctx context.Context, c config, in tableListInput) (tableList, error) {
	out := tableList{Project: c.projectName(), Site: c.Site, Tables: []string{}}
	if in.Offset < 0 || in.Offset > 10000 || len(in.Search) > 256 {
		return out, errors.New("表名搜索过长或偏移量超过 10000")
	}
	err := withReader(ctx, c, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT c.TABLE_NAME"+fromColumns+" AND LOCATE(LOWER(?),LOWER(c.TABLE_NAME))>0 ORDER BY c.TABLE_NAME LIMIT 20001", in.Search)
		if err != nil {
			return dbError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return dbError(err)
			}
			if !visibleTable(name) {
				continue
			}
			if in.Offset > 0 {
				in.Offset--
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

var noTable = errors.New("该表不存在、没有可读字段或受到保护，请用 list_tables 核对当前连接的权限")

// 描述和实际查询在同一规则下选列。只信任服务器返回的精确表名，不做模糊匹配。
func readSchema(ctx context.Context, tx *sql.Tx, names []string) (map[string][]column, error) {
	if len(names) == 0 {
		return nil, noTable
	}
	args := make([]any, len(names))
	for i, n := range names {
		if !visibleTable(n) {
			return nil, noTable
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
	out := map[string][]column{}
	for i := 0; rows.Next(); i++ {
		if i >= 4096 {
			return nil, errors.New("涉及字段过多，请缩小查询范围")
		}
		var name, nullable string
		var col column
		if err := rows.Scan(&name, &col.Name, &col.Type, &nullable, &col.Key, &col.Comment); err != nil {
			return nil, dbError(err)
		}
		col.Nullable = nullable == "YES"
		if safeColumn(col) {
			out[name] = append(out[name], col)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, dbError(err)
	}
	for _, n := range names {
		if len(out[n]) == 0 {
			return nil, fmt.Errorf("%s，%w", n, noTable)
		}
	}
	return out, nil
}

func describeTable(ctx context.Context, c config, name string) (descriptionResult, error) {
	out := descriptionResult{Project: c.projectName(), Site: c.Site, Table: name}
	if !visibleTable(name) {
		return out, noTable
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
