package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// 独立包只在可执行文件所在目录查找配置。MCP 客户端的工作目录可能来自未受信任的仓库。
func launchStore(home, explicit, executable string) (configStore, error) {
	s := localStore(home, "")
	if explicit != "" {
		s.manifest = explicit
		return s, nil
	}
	dir := filepath.Dir(executable)
	path := filepath.Join(dir, "connections.json")
	if _, err := os.Lstat(path); err == nil {
		s.manifest = path
	} else if !errors.Is(err, os.ErrNotExist) {
		return configStore{}, errors.New("无法检查程序旁的 connections.json")
	} else if _, err := os.Lstat(filepath.Join(dir, "connections.example.json")); err == nil {
		// 刚解压的独立包尚未配置，避免误用本机其他项目的连接。
		s.manifest = path
	}
	return s, nil
}

type connectionFile struct {
	IncludeUserConnections bool              `json:"include_user_connections,omitempty"`
	Connections            []connectionEntry `json:"connections"`
}

type connectionEntry struct {
	config
	PasswordEnv string `json:"password_env,omitempty"`
}

var passwordVariable = regexp.MustCompile(`^MYSQL_MCP_[A-Za-z0-9_]{1,120}$`)

func privateFile(info os.FileInfo) bool {
	// Windows 使用目录和文件的 ACL，Go 的 Unix 权限位在该平台无法表示 ACL。
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func readConnections(path, project string) (sites, bool, error) {
	const maxBytes = 1 << 20
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, errors.New("未找到连接文件。请复制 connections.example.json 为 connections.json，填写并启用连接，或使用 -config 指定文件")
	}
	if err != nil {
		return nil, false, errors.New("无法读取指定的连接文件，请核对 -config 路径和权限")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, false, errors.New("连接配置必须是小于 1 MiB 的普通文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, false, errors.New("连接文件过大或无法读取")
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(data, &keys) != nil || keys == nil {
		return nil, false, errors.New("连接文件必须是 JSON 对象")
	}
	if _, ok := keys["connections"]; !ok {
		// -config 仍支持原有的单连接文件，绝不合并其他连接。
		c, err := readConfig(path)
		if err != nil {
			return nil, false, err
		}
		return sites{c}, false, nil
	}
	var doc connectionFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil || doc.Connections == nil {
		return nil, false, errors.New("请检查 connections 数组和字段名")
	}
	var result sites
	for i, item := range doc.Connections {
		if item.Password != "" && !privateFile(info) {
			return nil, false, errors.New("包含密码的连接文件仅允许本人读写，请将权限设为 0600")
		}
		if item.Disabled || (project != "" && normalize(item.projectName()) != normalize(project)) {
			continue
		}
		if item.PasswordEnv != "" {
			if item.Password != "" || !passwordVariable.MatchString(item.PasswordEnv) {
				return nil, false, fmt.Errorf("连接 %d 的 password_env 必须以 MYSQL_MCP_ 开头，且不能同时填写 password", i+1)
			}
			item.Password = os.Getenv(item.PasswordEnv)
			if item.Password == "" {
				return nil, false, fmt.Errorf("连接 %d 的密码环境变量未设置", i+1)
			}
		}
		if strings.TrimSpace(item.UTCOffset) == "" {
			item.UTCOffset = "+08:00"
		}
		if !siteID.MatchString(item.Site) {
			return nil, false, fmt.Errorf("连接 %d 的 site 无效", i+1)
		}
		if err := item.validate(); err != nil {
			return nil, false, fmt.Errorf("连接 %d，%w", i+1, err)
		}
		result = append(result, item.config)
	}
	return result, doc.IncludeUserConnections, nil
}
