package main

import (
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type config struct {
	Project        string   `json:"project,omitempty"`
	Disabled       bool     `json:"disabled,omitempty"`
	Site           string   `json:"site"`
	Aliases        []string `json:"aliases,omitempty"`
	Address        string   `json:"address"`
	Database       string   `json:"database"`
	User           string   `json:"user"`
	Password       string   `json:"password"`
	UTCOffset      string   `json:"utc_offset"`
	TLSFingerprint string   `json:"tls_cert_sha256,omitempty"`
}

var missingConfig = errors.New("暂无启用的连接，请在 connections.json 中填写连接并设置 disabled 为 false。不要在聊天中发送密码")
var offsetPattern = regexp.MustCompile("^([+-](0[0-9]|1[0-2]):[0-5][0-9]|[+]13:[0-5][0-9]|[+]14:00)$")

func (c config) validate() error {
	if c.Password == "" {
		return errors.New("只读密码不能为空")
	}
	return c.validateTarget()
}

func (c config) validateTarget() error {
	if strings.TrimSpace(c.Site) == "" || c.Database == "" || c.User == "" || strings.EqualFold(c.User, "root") {
		return errors.New("请填写连接、数据库名和非 root 专用只读账号")
	}
	if !filepath.IsAbs(c.Address) {
		host, port, err := net.SplitHostPort(c.Address)
		n, portErr := strconv.Atoi(port)
		if err != nil || host == "" || strings.ContainsAny(host, " /@?#") || portErr != nil || n < 1 || n > 65535 {
			return errors.New("地址应为 host:port 或绝对路径的 Unix socket")
		}
	}
	if c.TLSFingerprint != "" {
		if filepath.IsAbs(c.Address) {
			return errors.New("证书指纹仅用于 TCP 地址")
		}
		if _, err := normalizeFingerprint(c.TLSFingerprint); err != nil {
			return err
		}
	}
	if !offsetPattern.MatchString(c.UTCOffset) || c.UTCOffset == "-00:00" {
		return errors.New("utc_offset 应为 MySQL 支持的固定时区偏移，如 +08:00 或 +00:00")
	}
	return nil
}

func (c config) location() *time.Location {
	t, _ := time.Parse("-07:00", c.UTCOffset)
	_, seconds := t.Zone()
	return time.FixedZone(c.UTCOffset, seconds)
}
