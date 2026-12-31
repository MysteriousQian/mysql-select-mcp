//go:build !windows && !standalone

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const managerEnabled = true

// 仅本机管理进程调用，从匿名管道接收凭据。这里的操作不注册为 MCP 工具。
type manageRequest struct {
	Action   string `json:"action"`
	Original string `json:"original"`
	Version  string `json:"version"`
	Profile  config `json:"profile"`
}

// 以独立的类型返回可编辑信息，不向界面序列化保存的密码。
type profileInfo struct {
	Project        string   `json:"project"`
	Site           string   `json:"site"`
	Aliases        []string `json:"aliases"`
	Address        string   `json:"address"`
	Database       string   `json:"database"`
	User           string   `json:"user"`
	UTCOffset      string   `json:"utc_offset"`
	TLSFingerprint string   `json:"tls_cert_sha256"`
	Disabled       bool     `json:"disabled"`
	Version        string   `json:"version"`
}

type manageReply struct {
	Items []profileInfo `json:"items"`
	Error string        `json:"error,omitempty"`
}

func runManager(store configStore, input io.Reader, output io.Writer) error {
	var req manageRequest
	decoder := json.NewDecoder(io.LimitReader(input, 32768))
	decoder.DisallowUnknownFields()
	reply := manageReply{Items: []profileInfo{}}
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		reply.Error = "无法解析连接配置"
	} else if err := store.manage(req, check); err != nil {
		reply.Error = cliMessage(err)
	} else if all, err := store.all(); err != nil {
		reply.Error = err.Error()
	} else {
		for _, c := range all {
			reply.Items = append(reply.Items, profileInfo{
				Project: c.projectName(), Site: c.Site, Aliases: append([]string{}, c.Aliases...),
				Address: c.Address, Database: c.Database, User: c.User, UTCOffset: c.UTCOffset,
				TLSFingerprint: c.TLSFingerprint, Disabled: c.Disabled, Version: c.version,
			})
		}
	}
	return json.NewEncoder(output).Encode(reply)
}

func (s configStore) manage(req manageRequest, verify func(context.Context, config) error) error {
	switch req.Action {
	case "list":
		return nil
	case "test", "save", "remove":
	default:
		return errors.New("未知管理操作")
	}
	if s.dir == "" {
		return errors.New("仅可管理本机连接目录")
	}
	// 序列化本机编辑，第二个窗口不可用过期表单覆盖新值。
	if req.Action != "test" {
		dir := filepath.Dir(s.dir)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		lock, err := os.OpenFile(filepath.Join(dir, ".edit.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return errors.New("另一窗口正在保存，请稍后重试")
		}
	}
	all, err := s.all()
	if err != nil {
		return err
	}
	var old config
	if req.Original != "" {
		index := slices.IndexFunc(all, func(c config) bool { return c.ref() == req.Original })
		if index < 0 || all[index].version != req.Version {
			return errors.New("连接已被其他窗口修改，请刷新后重试")
		}
		old = all[index]
		all = slices.Delete(all, index, index+1)
	}
	if req.Action == "remove" {
		if old.path == "" {
			return missingConfig
		}
		// 仅将配置移出扫描范围，不删除凭据，不连接或改动数据库。
		name := fmt.Sprintf("%s.%d.removed", old.path, time.Now().UnixNano())
		return os.Rename(old.path, name)
	}
	c := req.Profile
	c.Project = strings.TrimSpace(c.Project)
	c.Site = strings.TrimSpace(c.Site)
	if c.Project == "" || !siteID.MatchString(c.Site) {
		return errors.New("请填写项目和连接名。连接名限 1–64 个文字、数字、点、下划线或连字符，以文字或数字开头")
	}
	if err := append(all, c).validateNames(); err != nil {
		return err
	}
	if c.TLSFingerprint != "" {
		c.TLSFingerprint, err = normalizeFingerprint(c.TLSFingerprint)
		if err != nil {
			return err
		}
	}
	if c.Password == "" && old.path != "" {
		oldPin, _ := normalizeFingerprint(old.TLSFingerprint)
		if c.Address != old.Address || c.User != old.User || c.Database != old.Database || c.TLSFingerprint != oldPin {
			return errors.New("地址、数据库、账号或服务器证书已改变，请重新输入密码")
		}
		c.Password = old.Password
	}
	if err := c.validate(); err != nil {
		return err
	}
	if req.Action == "test" || !c.Disabled {
		if err := verify(context.Background(), c); err != nil {
			return err
		}
	}
	if req.Action == "test" {
		return nil
	}
	if old.path != "" {
		current, err := os.Lstat(old.path)
		if err != nil || !current.Mode().IsRegular() || fmt.Sprint(current.ModTime().UnixNano()) != old.version {
			return errors.New("配置文件已变化，请刷新后重试")
		}
		_, err = writeProfile(old.path, c, true)
	} else {
		_, err = s.save(c)
	}
	return err
}
