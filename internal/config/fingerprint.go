package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

var ErrFingerprint = errors.New("需要来自 MySQL 服务器证书的 SHA-256 指纹，可粘贴 openssl 输出的整行")

// 同时接受连续的 64 个十六进制字符和 OpenSSL 的 SHA256 Fingerprint=AA:BB:...。
func NormalizeFingerprint(input string) (string, error) {
	value := strings.TrimSpace(input)
	if label, body, ok := strings.Cut(value, "="); ok {
		if !strings.EqualFold(strings.TrimSpace(label), "sha256 fingerprint") {
			return "", ErrFingerprint
		}
		value = strings.TrimSpace(body)
	}
	if strings.Contains(value, ":") {
		parts := strings.Split(value, ":")
		if len(parts) != sha256.Size {
			return "", ErrFingerprint
		}
		for _, part := range parts {
			if len(part) != 2 {
				return "", ErrFingerprint
			}
		}
		value = strings.Join(parts, "")
	}
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != sha256.Size {
		return "", ErrFingerprint
	}
	return hex.EncodeToString(raw), nil
}
