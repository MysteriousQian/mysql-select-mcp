package database

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mysql-readonly-mcp/internal/config"
)

func TestPinnedLoopback(t *testing.T) {
	c := config.Connection{Address: "127.0.0.1:3306", TLSFingerprint: strings.Repeat("ac", sha256.Size)}
	cfg := connection(c)
	if cfg.TLS == nil || cfg.TLS.VerifyConnection == nil || cfg.AllowFallbackToPlaintext {
		t.Fatal("显式配置了指纹的回环地址也必须验证 TLS")
	}
}

func TestVerifyPinnedLeaf(t *testing.T) {
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	cert := s.Certificate()
	hash := sha256.Sum256(cert.Raw)
	c := config.Connection{Address: "mysql.example.invalid:3306", TLSFingerprint: hex.EncodeToString(hash[:])}
	cfg := connection(c)
	if cfg.TLS == nil || cfg.TLS.VerifyConnection == nil || cfg.AllowFallbackToPlaintext {
		t.Fatal("未启用证书验证")
	}
	verify := cfg.TLS.VerifyConnection
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	if err := verify(state); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(verify(tls.ConnectionState{}), errCertMismatch) {
		t.Error("接受了空证书链")
	}
	c.TLSFingerprint = strings.Repeat("ab", 32)
	if !errors.Is(connection(c).TLS.VerifyConnection(state), errCertMismatch) {
		t.Fatal("接受了不同连接的指纹")
	}
	bad := *cert
	bad.NotAfter = time.Now().Add(-time.Hour)
	if err := verify(tls.ConnectionState{PeerCertificates: []*x509.Certificate{&bad}}); err == nil || !strings.Contains(dbError(err).Error(), "过期") {
		t.Fatal("应拒绝已过期证书")
	}
	bad = *cert
	bad.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if err := verify(tls.ConnectionState{PeerCertificates: []*x509.Certificate{&bad}}); err == nil {
		t.Fatal("应拒绝仅可用于客户端认证的证书")
	}
	if err := verify(state); err != nil {
		t.Fatal("连接间证书配置互相影响")
	}
}
