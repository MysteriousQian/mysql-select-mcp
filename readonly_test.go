package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReadSQLRejectsUnsafeSyntax(t *testing.T) {
	for _, input := range []string{
		"", "not sql", "SELECT 1", "SHOW GRANTS", "USE other", "SET @x=1",
		"INSERT INTO orders VALUES (1)", "DROP TABLE orders", "DELETE FROM orders", "UPDATE orders SET id=0",
		"SELECT id FROM orders; DELETE FROM orders", "SELECT id FROM orders; SELECT id FROM orders",
		"SELECT * FROM orders", "SELECT o.* FROM orders o", "SELECT id FROM mysql.user", "SELECT id FROM other.orders",
		"SELECT @@version FROM orders", "SELECT @v:=id FROM orders", "SELECT id INTO @v FROM orders",
		"SELECT id FROM orders FOR UPDATE", "SELECT id FROM orders LOCK IN SHARE MODE",
		"SELECT id INTO OUTFILE '/tmp/output' FROM orders", "SELECT id FROM orders INTO DUMPFILE '/tmp/output'",
		"SELECT /*+ MAX_EXECUTION_TIME(0) */ id FROM orders", "SELECT id FROM orders /*! FOR UPDATE */",
		"SELECT load_file('/tmp/test') FROM orders", "SELECT get_lock('test',1) FROM orders",
		"SELECT sleep(1) FROM orders", "SELECT db.lower(code) FROM orders", "SELECT customFunc(id) FROM orders",
		"SELECT id FROM orders WHERE id IN (SELECT id FROM other.orders)", "SELECT (SELECT access_token FROM orders) FROM orders",
		"SELECT id FROM orders WHERE EXISTS (SELECT id FROM orders FOR UPDATE)",
		"SELECT id FROM orders WHERE id=?", "SELECT id FROM orders UNION SELECT id FROM customers",
		"SELECT access_token AS x FROM orders", "SELECT CONCAT('a',aPiKeY) AS x FROM orders",
		"SELECT count(*) FROM orders WHERE email IS NOT NULL", "SELECT status FROM orders ORDER BY password",
		"SELECT id FROM system_config", "SELECT id FROM orders LIMIT 0", "SELECT id FROM orders LIMIT 101",
		"SELECT id FROM orders LIMIT 2 OFFSET 10001", "SELECT id FROM orders LIMIT ?", "SELECT id FROM orders NATURAL JOIN users",
	} {
		if _, err := parseSelect(input); err == nil {
			t.Errorf("应拒绝 %s", input)
		}
	}
}

func TestSchemaProjectionAndBinding(t *testing.T) {
	schema := map[string][]column{
		"orders": {{Name: "id"}, {Name: "status"}, {Name: "uid"}, {Name: "created_at"}},
		"users":  {{Name: "id"}, {Name: "code"}},
	}
	for _, tc := range []struct {
		input string
		limit int
		args  []any
	}{
		{"SELECT id FROM orders ORDER BY created_at DESC, id DESC LIMIT 10", 10, nil},
		{"SELECT o.id, u.code FROM orders o LEFT JOIN users u ON u.id=o.uid WHERE o.status='pending' AND u.code='a''b' ORDER BY o.id LIMIT 5 OFFSET 1", 5, []any{"pending", "a'b"}},
		{"SELECT status,COUNT(*) AS total FROM orders GROUP BY status HAVING COUNT(*)>1", 100, nil},
		{"SELECT DATE_FORMAT(FROM_UNIXTIME(created_at),'%Y-%m-%d') AS d, SUM(CASE WHEN status='paid' THEN 1 ELSE 0 END) AS n FROM orders GROUP BY d", 100, []any{"%Y-%m-%d", "paid"}},
		{"SELECT id FROM orders WHERE uid IN (SELECT id FROM users WHERE code='blue') AND status LIKE 'p%'", 100, []any{"blue", "p%"}},
		{"SELECT id FROM orders WHERE status='hello; world';", 100, []any{"hello; world"}},
	} {
		plan, err := parseSelect(tc.input)
		if err != nil {
			t.Errorf("%s %v", tc.input, err)
			continue
		}
		s, err := plan.statement(schema)
		if err != nil || s.limit != tc.limit || !slices.Equal(s.args, tc.args) || strings.Count(s.sql, "?") != len(tc.args) ||
			!strings.Contains(s.sql, "FROM (SELECT") || strings.Contains(s.sql, "pending") || strings.Contains(s.sql, "hello; world") {
			t.Errorf("%s 生成结果 %+v %v", tc.input, s, err)
		}
	}
	plan, err := parseSelect("select id from orders")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plan.statement(nil); !errors.Is(err, noTable) {
		t.Error("缺少表权限时应拒绝")
	}
}

func TestColumnPolicy(t *testing.T) {
	for _, c := range []column{
		{Name: "access_token"}, {Name: "PrivateKey"}, {Name: "app_key"}, {Name: "pay_url"}, {Name: "authorization"},
		{Name: "password_hash"}, {Name: "payload"}, {Name: "email"}, {Name: "userEmail"}, {Name: "loginPassword"}, {Name: "contact", Comment: "用户手机号"},
		{Name: "opaque", Type: "json"}, {Name: "contents", Type: "blob"}, {Name: "remark", Comment: "签名密钥"},
	} {
		if safeColumn(c) {
			t.Error("敏感列未过滤", c.Name)
		}
	}
	for _, name := range []string{"id", "created_at", "status", "amount", "title", "category", "quantity"} {
		if !safeColumn(column{Name: name}) {
			t.Error("正常字段被拒绝", name)
		}
	}
}

func TestQueryValidationBeforeConnection(t *testing.T) {
	c := config{Site: "example", Address: "unused.invalid:3306", UTCOffset: "+08:00"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := executeSQL(ctx, c, "DELETE FROM orders"); !errors.Is(err, invalidSQL) {
		t.Fatal(err)
	}
	if _, err := describeTable(ctx, c, "mysql.user"); !errors.Is(err, noTable) {
		t.Fatal(err)
	}
}
