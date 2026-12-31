package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/readonly"

	"github.com/go-sql-driver/mysql"
)

func TestGrantsAndConnection(t *testing.T) {
	for grant, want := range map[string]bool{
		"GRANT USAGE ON *.* TO 'r'@'localhost'":                           true,
		"GRANT SELECT ON db.* TO 'r'@'localhost'":                         true,
		"GRANT SELECT (`id`, `email`) ON db.customers TO 'r'@'localhost'": true,
		"GRANT SELECT, UPDATE ON db.* TO 'r'@'localhost'":                 false,
		"GRANT SELECT (id), INSERT (id) ON db.t TO 'r'@'localhost'":       false,
		"GRANT SELECT ON db.* TO 'r'@'localhost' WITH GRANT OPTION":       false,
		"GRANT 'role'@'%' TO 'r'@'localhost'":                             false,
		"GRANT ALL PRIVILEGES ON *.* TO 'r'@'localhost'":                  false,
	} {
		if allowedGrant(grant) != want {
			t.Error(grant)
		}
	}
	for address, tls := range map[string]string{"/tmp/mysql.sock": "", "127.0.0.1:3306": "", "[::1]:3306": "", "db.example.invalid:3306": "true"} {
		cfg := connection(config.Connection{Address: address})
		if cfg.TLSConfig != tls || cfg.AllowFallbackToPlaintext || cfg.MultiStatements || cfg.InterpolateParams {
			t.Error(address)
		}
	}
	for _, e := range []error{errors.New("sensitive"), &mysql.MySQLError{Number: 1045, Message: "sensitive"}} {
		if strings.Contains(dbError(e).Error(), "sensitive") {
			t.Fatal("错误信息未脱敏")
		}
	}
}

func TestLoginFailureShowsSourceOnlyInCLI(t *testing.T) {
	for _, host := range []string{"192.0.2.19", "2001:db8::42", "host.example.org"} {
		msg := "Access denied for user 'private-user'@'" + host + "' (using password: YES)"
		err := dbError(&mysql.MySQLError{Number: 1045, Message: msg})
		if strings.Contains(err.Error(), host) || !strings.Contains(LocalMessage(err), host) ||
			strings.Contains(LocalMessage(err), "private-user") || !strings.Contains(err.Error(), "1045") {
			t.Fatal("登录错误应仅在本机显示来源地址，且不包含用户名")
		}
	}
	for _, msg := range []string{"sensitive", "Access denied for user 'u'@'sensitive\n' (using password: YES)", "Access denied for user 'u'@'host' (using password: YES) sensitive"} {
		err := dbError(&mysql.MySQLError{Number: 1045, Message: msg})
		if LocalMessage(err) != err.Error() || strings.Contains(LocalMessage(err), "sensitive") {
			t.Fatal("非标准消息应使用通用提示")
		}
	}
}

func TestQueryValidationBeforeConnection(t *testing.T) {
	c := config.Connection{Site: "example", Address: "unused.invalid:3306", UTCOffset: "+08:00"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Execute(ctx, c, "DELETE FROM orders"); !errors.Is(err, readonly.ErrInvalidSQL) {
		t.Fatal(err)
	}
	if _, err := DescribeTable(ctx, c, "mysql.user"); !errors.Is(err, readonly.ErrNoTable) {
		t.Fatal(err)
	}
}
