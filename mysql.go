package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"
)

func connection(c config) *mysql.Config {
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

// 仅提取标准 1045 消息中的客户端来源。本机 CLI 可显示它，MCP 只收到 Error()。
var deniedHost = regexp.MustCompile(`^Access denied for user '[^'\r\n]*'@'([a-zA-Z0-9._:-]{1,255})' \(using password: (YES|NO)\)$`)

type loginDenied struct{ host string }

func (*loginDenied) Error() string {
	return "MySQL 错误 1045，登录失败，请核对只读用户名、密码和账号允许的来源地址"
}

func dbError(err error) error {
	var me *mysql.MySQLError
	var invalid x509.CertificateInvalidError
	var tlsErr *tls.CertificateVerificationError
	var op *net.OpError
	switch {
	case errors.Is(err, errCertMismatch):
		return errCertMismatch
	case errors.Is(err, errFingerprint):
		return errFingerprint
	case errors.Is(err, mysql.ErrNoTLS):
		return errors.New("目标 MySQL 不支持 TLS，请检查端口或使用可信 SSH 隧道")
	case errors.As(err, &invalid):
		if invalid.Reason == x509.Expired {
			return errors.New("MySQL 证书已过期或尚未生效，请核对时钟和证书有效期")
		}
		return errors.New("MySQL 证书不符合服务器认证要求，请核对证书用途和证书链")
	case errors.As(err, &tlsErr):
		return errors.New("MySQL TLS 证书不受信任或与连接地址不匹配。若使用自动生成的证书，请在服务器上核对 SHA-256 指纹并填写 connections.json 中的 tls_cert_sha256")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("目标拒绝连接，请核对 MySQL 监听端口或 SSH 隧道")
	case errors.As(err, &op) && op.Op == "dial":
		return errors.New("无法建立数据库连接，请核对地址、网络、访问白名单或 SSH 隧道")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return errors.New("查询已超时或取消，请缩小范围")
	case errors.As(err, &me):
		switch me.Number {
		case 1045:
			denied := &loginDenied{}
			if m := deniedHost.FindStringSubmatch(me.Message); m != nil {
				denied.host = m[1]
			}
			return denied
		case 1044:
			return errors.New("MySQL 错误 1044，当前账号无权访问指定数据库")
		case 1054:
			return errors.New("MySQL 错误 1054，字段不存在或已隐藏，请使用 describe_table 核对")
		case 1049:
			return errors.New("MySQL 错误 1049，未找到指定数据库，请核对库名")
		case 3024:
			return errors.New("查询超过 5 秒，请缩小范围")
		}
		return fmt.Errorf("MySQL 错误 %d，请在本机核对账号、列权限及表结构", me.Number)
	default:
		return errors.New("无法完成只读查询，请检查本机连接、隧道或 TLS 证书")
	}
}

// 每次调用按本机配置建立短连接，轮换密码或修改连接后不复用旧连接。
var slots = make(chan struct{}, 2)

func withReader(ctx context.Context, c config, fn func(context.Context, *sql.Tx) error) error {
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

func check(ctx context.Context, c config) error {
	tables, err := listTables(ctx, c, tableListInput{})
	if err != nil {
		return err
	}
	if len(tables.Tables) == 0 {
		return noTable
	}
	return nil
}

type result struct {
	Project   string           `json:"project"`
	Site      string           `json:"site"`
	Dataset   string           `json:"dataset"`
	UTCOffset string           `json:"utc_offset"`
	Rows      []map[string]any `json:"rows"`
	HasMore   bool             `json:"has_more"`
}

func collect(ctx context.Context, tx *sql.Tx, s statement, out *result) error {
	rows, err := tx.QueryContext(ctx, s.sql, s.args...)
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
		if len(out.Rows) == s.limit {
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
