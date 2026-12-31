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

// 只选择一次配置路径。每次调用重新读取该文件，缺失或无效时直接报错。
func launchStore(explicit, project string) (configStore, error) {
	if explicit == "" {
		exe, err := os.Executable()
		if err != nil {
			return configStore{}, errors.New("无法确定程序所在目录")
		}
		explicit = filepath.Join(filepath.Dir(exe), "connections.json")
	}
	return configStore{manifest: explicit, project: project}, nil
}

type connectionFile struct {
	Connections []connectionEntry `json:"connections"`
	// 兼容旧版模板里的 false，拒绝请求合并其他配置的旧文件。
	LegacyMerge bool `json:"include_user_connections,omitempty"`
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

func readConnections(path, project string) (sites, error) {
	const maxBytes = 1 << 20
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("未找到连接文件。请复制 connections.example.json 为 connections.json，填写并启用连接，或使用 -config 指定文件")
	}
	if err != nil {
		return nil, errors.New("无法读取指定的连接文件，请核对 -config 路径和权限")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("连接配置必须是小于 1 MiB 的普通文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, errors.New("连接文件过大或无法读取")
	}
	var doc connectionFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || doc.Connections == nil {
		return nil, errors.New("请检查 connections 数组和字段名")
	}
	if doc.LegacyMerge {
		return nil, errors.New("不再合并用户目录配置。请将连接移到 connections.json 的 connections 数组并移除 include_user_connections")
	}
	var result sites
	for i, item := range doc.Connections {
		if item.Password != "" && !privateFile(info) {
			return nil, errors.New("包含密码的连接文件仅允许本人读写，请将权限设为 0600")
		}
		if item.Disabled || (project != "" && normalize(item.projectName()) != normalize(project)) {
			continue
		}
		if item.PasswordEnv != "" {
			if item.Password != "" || !passwordVariable.MatchString(item.PasswordEnv) {
				return nil, fmt.Errorf("连接 %d 的 password_env 必须以 MYSQL_MCP_ 开头，且不能同时填写 password", i+1)
			}
			item.Password = os.Getenv(item.PasswordEnv)
			if item.Password == "" {
				return nil, fmt.Errorf("连接 %d 的密码环境变量未设置", i+1)
			}
		}
		if strings.TrimSpace(item.UTCOffset) == "" {
			item.UTCOffset = "+08:00"
		}
		if !siteID.MatchString(item.Site) {
			return nil, fmt.Errorf("连接 %d 的 site 无效", i+1)
		}
		if err := item.validate(); err != nil {
			return nil, fmt.Errorf("连接 %d，%w", i+1, err)
		}
		result = append(result, item.config)
	}
	return result, nil
}
