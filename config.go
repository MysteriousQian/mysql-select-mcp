package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

type config struct {
	Project        string `json:"project,omitempty"`
	Disabled       bool   `json:"disabled,omitempty"`
	path           string
	version        string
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

func readConfig(path string) (config, error) {
	c, err := decodeConfig(path)
	if err != nil {
		return config{}, err
	}
	return c, c.validate()
}

func decodeConfig(path string) (config, error) {
	var c config
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, missingConfig
	}
	if err != nil {
		return c, errors.New("无法读取本机数据库配置文件")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !privateFile(info) || info.Size() > 16384 {
		return c, errors.New("配置必须是仅当前用户可读的普通文件（chmod 600），最大 16 KiB")
	}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF {
		return config{}, errors.New("配置 JSON 格式或字段错误")
	}
	return c, nil
}

// 只能由用户在终端运行。MCP 只允许从已配置的连接中选择。
func (s configStore) setup(site, aliases string, pin bool) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("请在交互式终端中运行 -setup")
	}
	r := bufio.NewReader(os.Stdin)
	ask := func(label, fallback string) string {
		fmt.Fprintf(os.Stderr, "%s [%s] ", label, fallback)
		line, _ := r.ReadString('\n')
		if v := strings.TrimSpace(line); v != "" {
			return v
		}
		return fallback
	}
	if site == "" {
		site = ask("连接名", "")
	}
	c := config{Site: strings.TrimSpace(site), Project: s.project}
	if aliases != "" {
		for _, a := range strings.Split(strings.ReplaceAll(aliases, "，", ","), ",") {
			c.Aliases = append(c.Aliases, strings.TrimSpace(a))
		}
	}
	if _, err := s.newPath(c); err != nil {
		return err
	}
	c.Address = ask("MySQL 地址或 socket（非回环 TCP 强制验证 TLS）", "127.0.0.1:3306")
	c.Database = ask("数据库名", "")
	c.User = ask("只读账号", "reader")
	c.UTCOffset = ask("统计时区", "+08:00")

	if pin {
		value := ask("请粘贴从数据库服务器或容器内取得的证书 SHA-256 指纹（不要用未验证的网络连接取值）", "")
		sum, err := normalizeFingerprint(value)
		if err != nil {
			return err
		}
		c.TLSFingerprint = sum
	}

	return s.finishSetup(c)
}

// 预填参数与正式配置分开，禁止从模板导入密码。必须在终端确认目标并输入密码。
func (s configStore) setupFrom(file string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("请在交互式终端中运行 -setup-from")
	}
	c, err := decodeConfig(file)
	if err != nil {
		return err
	}
	if c.Project == "" {
		c.Project = s.project
	}
	if c.Password != "" {
		return errors.New("预填文件中不应包含密码")
	}
	if _, err := s.newPath(c); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "请核对连接 %q  地址 %q  数据库 %q  账号 %q  时区 %q\n", c.Site, c.Address, c.Database, c.User, c.UTCOffset)
	if c.TLSFingerprint != "" {
		fmt.Fprintf(os.Stderr, "服务器证书 SHA-256  %q\n", c.TLSFingerprint)
	}
	return s.finishSetup(c)
}

func (s configStore) finishSetup(c config) error {
	if err := c.validateTarget(); err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "只读密码（隐藏输入，仅保存在本机 0600 配置文件中） ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return errors.New("无法读取密码")
	}
	c.Password = string(password)
	if err := c.validate(); err != nil {
		return err
	}
	if err := check(context.Background(), c); err != nil {
		return err
	}
	path, err := s.save(c)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "已验证并保存到", path)
	return nil
}
