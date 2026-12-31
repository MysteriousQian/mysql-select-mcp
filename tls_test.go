package main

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
)

func TestSiteTLSFingerprint(t *testing.T) {
	raw := strings.Repeat("ac", sha256.Size)
	line := "sha256 Fingerprint=" + strings.Repeat("AC:", sha256.Size-1) + "AC"
	for _, input := range []string{line, "  " + raw + "  ", strings.ToUpper(raw)} {
		if value, err := normalizeFingerprint(input); err != nil || value != raw {
			t.Error("应接受完整的 SHA-256 指纹", err)
		}
	}
	for _, input := range []string{"", raw[:len(raw)-1], raw + "00", raw + ":", "MD5 Fingerprint=" + raw, "SHA256 Fingerprint=xx"} {
		if _, err := normalizeFingerprint(input); !errors.Is(err, errFingerprint) {
			t.Error("应拒绝缺失、畸形或非 SHA-256 指纹")
		}
	}
	c := config{Site: "demo", Address: "/tmp/local.sock", Database: "demo", User: "reader", Password: "fake", UTCOffset: "+00:00", TLSFingerprint: line}
	if c.validate() == nil {
		t.Error("Unix socket 不可配置 TLS 指纹")
	}
	c.Address = "127.0.0.1:3306"
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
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
	c := config{Address: "mysql.example.invalid:3306", TLSFingerprint: hex.EncodeToString(hash[:])}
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
