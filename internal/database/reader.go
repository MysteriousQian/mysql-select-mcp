// Package database 在验证账号权限后，通过只读事务执行查询。
package database

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/readonly"

	"github.com/go-sql-driver/mysql"
)

func connection(c config.Connection) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.DBName = c.User, c.Password, c.Database
	cfg.Net, cfg.Addr = "tcp", c.Address
	if filepath.IsAbs(c.Address) {
		cfg.Net = "unix"
	} else {
		host, _, _ := net.SplitHostPort(c.Address)
		if c.TLSFingerprint != "" {
			cfg.TLS = pinnedTLS(host, c.TLSFingerprint)
		} else if !net.ParseIP(host).IsLoopback() {
			cfg.TLSConfig = "true"
		}
	}
	cfg.Timeout = 3 * time.Second
	cfg.ReadTimeout = 6 * time.Second
	cfg.WriteTimeout = 3 * time.Second
	cfg.Params = map[string]string{"time_zone": "'" + c.UTCOffset + "'", "max_execution_time": "5000"}
	cfg.Logger = log.New(io.Discard, "", 0)
	return cfg
}

// 新连接上只接受直接授予的 USAGE 和 SELECT（包括列级 SELECT）。
// 对角色、代理、授权选项和无法识别的格式一律拒绝，不推测其有效权限。
var readGrant = regexp.MustCompile(`^GRANT (USAGE|SELECT( \([^)]+\))?) ON .+ TO .+$`)
var unsafeGrant = errors.New("账号权限不符合要求，仅允许直接授予 USAGE 和 SELECT，不接受角色或授权选项")

func allowedGrant(g string) bool {
	return readGrant.MatchString(g) && !strings.Contains(g, " WITH GRANT OPTION")
}

func verifyGrants(ctx context.Context, tx *sql.Tx) error {
	var roles string
	if err := tx.QueryRowContext(ctx, "SELECT CURRENT_ROLE()").Scan(&roles); err != nil {
		return dbError(err)
	}
	if roles != "NONE" {
		return unsafeGrant
	}
	rows, err := tx.QueryContext(ctx, "SHOW GRANTS")
	if err != nil {
		return dbError(err)
	}
	defer rows.Close()
	hasSelect := false
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return unsafeGrant
		}
		if !allowedGrant(g) {
			return unsafeGrant
		}
		hasSelect = hasSelect || strings.HasPrefix(g, "GRANT SELECT")
	}
	if err := rows.Err(); err != nil {
		return dbError(err)
	}
	if !hasSelect {
		return unsafeGrant
	}
	return nil
}

// 每次调用按本机配置建立短连接，轮换密码或修改连接后不复用旧连接。
var slots = make(chan struct{}, 2)

func withReader(ctx context.Context, c config.Connection, fn func(context.Context, *sql.Tx) error) error {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return errors.New("已有两个进行中的查询，请稍后重试")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	connector, err := mysql.NewConnector(connection(c))
	if err != nil {
		return dbError(err)
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return dbError(err)
	}
	defer tx.Rollback()
	if err := verifyGrants(ctx, tx); err != nil {
		return err
	}
	return fn(ctx, tx)
}

// Check 验证连接和基础表可见性，不查询业务记录。
func Check(ctx context.Context, c config.Connection) error {
	tables, err := ListTables(ctx, c, "", 0)
	if err != nil {
		return err
	}
	if len(tables.Tables) == 0 {
		return readonly.ErrNoTable
	}
	return nil
}
