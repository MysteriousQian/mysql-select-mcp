package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"regexp"
	"syscall"

	"mysql-readonly-mcp/internal/config"

	"github.com/go-sql-driver/mysql"
)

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
	case errors.Is(err, config.ErrFingerprint):
		return config.ErrFingerprint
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

// LocalMessage 只用于终端显示，MCP 响应必须使用脱敏的 Error()。
func LocalMessage(err error) string {
	var denied *loginDenied
	if errors.As(err, &denied) && denied.host != "" {
		return fmt.Sprintf("%s\nMySQL 看到的连接来源为 %q，请与该账号在 mysql.user 中的 Host 核对", err, denied.host)
	}
	return err.Error()
}
