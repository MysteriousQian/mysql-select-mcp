package config

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

func TestSiteTLSFingerprint(t *testing.T) {
	raw := strings.Repeat("ac", sha256.Size)
	line := "sha256 Fingerprint=" + strings.Repeat("AC:", sha256.Size-1) + "AC"
	for _, input := range []string{line, "  " + raw + "  ", strings.ToUpper(raw)} {
		if value, err := NormalizeFingerprint(input); err != nil || value != raw {
			t.Error("应接受完整的 SHA-256 指纹", err)
		}
	}
	for _, input := range []string{"", raw[:len(raw)-1], raw + "00", raw + ":", "MD5 Fingerprint=" + raw, "SHA256 Fingerprint=xx"} {
		if _, err := NormalizeFingerprint(input); !errors.Is(err, ErrFingerprint) {
			t.Error("应拒绝缺失、畸形或非 SHA-256 指纹")
		}
	}
	c := Connection{Site: "demo", Address: "/tmp/local.sock", Database: "demo", User: "reader", Password: "fake", UTCOffset: "+00:00", TLSFingerprint: line}
	if c.validate() == nil {
		t.Error("Unix socket 不可配置 TLS 指纹")
	}
}
