package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"strings"
)

var (
	errFingerprint  = errors.New("需要来自 MySQL 服务器证书的 SHA-256 指纹，可粘贴 openssl 输出的整行")
	errCertMismatch = errors.New("MySQL 服务器证书与当前连接保存的 SHA-256 指纹不符，连接已终止，请在服务器上核对证书或确认是否已轮换")
)

// 同时接受连续的 64 个十六进制字符和 OpenSSL 的 SHA256 Fingerprint=AA:BB:...。
func normalizeFingerprint(input string) (string, error) {
	value := strings.TrimSpace(input)
	if label, body, ok := strings.Cut(value, "="); ok {
		if !strings.EqualFold(strings.TrimSpace(label), "sha256 fingerprint") {
			return "", errFingerprint
		}
		value = strings.TrimSpace(body)
	}
	if strings.Contains(value, ":") {
		parts := strings.Split(value, ":")
		if len(parts) != sha256.Size {
			return "", errFingerprint
		}
		for _, part := range parts {
			if len(part) != 2 {
				return "", errFingerprint
			}
		}
		value = strings.Join(parts, "")
	}
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != sha256.Size {
		return "", errFingerprint
	}
	return hex.EncodeToString(raw), nil
}

// MySQL 自动生成的证书没有可校验的 DNS/IP 标识。仅在用户通过独立可信渠道
// 提供了完整证书指纹时，用精确匹配替代系统 CA 和主机名匹配，不从网络学习指纹。
func pinnedTLS(host, pin string) *tls.Config {
	return &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // 本模式由下面不可选的 VerifyConnection 完成身份校验。
		VerifyConnection: func(state tls.ConnectionState) error {
			expected, err := normalizeFingerprint(pin)
			if err != nil {
				return err
			}
			if len(state.PeerCertificates) == 0 {
				return errCertMismatch
			}
			leaf := state.PeerCertificates[0]
			sum := sha256.Sum256(leaf.Raw)
			if hex.EncodeToString(sum[:]) != expected {
				return errCertMismatch
			}
			// 只信任匹配的叶证书，仍检查证书有效期和服务器认证用途。
			roots := x509.NewCertPool()
			roots.AddCert(leaf)
			_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
			return err
		},
	}
}
