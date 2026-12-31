package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 默认从统一配置目录读取连接。显式 -config 只开放指定文件。
type configStore struct {
	manifest string
	file     string
	dir      string
	project  string
}

func localStore(home, file string) configStore {
	if file != "" {
		return configStore{file: file}
	}
	root := filepath.Join(home, ".config", "mysql-readonly-mcp")
	return configStore{file: filepath.Join(root, "config.json"), dir: filepath.Join(root, "sites")}
}

type sites []config

// 仅输出公开的连接标识和时间，避免将连接信息交给 MCP 客户端。
type siteInfo struct {
	Project   string   `json:"project"`
	Ref       string   `json:"ref"`
	Site      string   `json:"site"`
	Aliases   []string `json:"aliases,omitempty"`
	UTCOffset string   `json:"utc_offset"`
	Now       string   `json:"now"`
}

func (all sites) describe() []siteInfo {
	now := time.Now()
	out := make([]siteInfo, 0, len(all))
	for _, c := range all {
		out = append(out, siteInfo{Project: c.projectName(), Ref: c.ref(), Site: c.Site, Aliases: c.Aliases, UTCOffset: c.UTCOffset, Now: now.In(c.location()).Format(time.RFC3339)})
	}
	return out
}

func normalize(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

var projectID = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,63}$`)

func (c config) projectName() string {
	if c.Project == "" {
		return "默认"
	}
	return c.Project
}

func (c config) ref() string { return c.projectName() + "/" + c.Site }

func (all sites) validateNames() error {
	seen := map[string]bool{}
	for _, c := range all {
		if !projectID.MatchString(c.projectName()) || c.Project != strings.TrimSpace(c.Project) {
			return errors.New("项目名需以文字或数字开头，仅允许文字、数字、空格及 . _ -，最多 64 字")
		}
		for _, name := range append([]string{c.Site}, c.Aliases...) {
			key := normalize(c.projectName()) + "/" + normalize(name)
			if normalize(name) == "" || strings.ContainsAny(name, "/\r\n\t") {
				return errors.New("连接名和别名不能为空或含斜线、换行、制表符")
			}
			if seen[key] {
				return fmt.Errorf("连接名或别名 %q 重复，请确保项目内所有名称唯一（忽略大小写）", name)
			}
			seen[key] = true
		}
	}
	return nil
}

// 配置文件的实际路径只在本机管理器内部使用，不使用来自客户端的路径。
func (s configStore) all() (sites, error) {
	var all sites
	read := func(path string) error {
		c, err := readConfig(path)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return errors.New("读取配置状态失败")
		}
		c.path = path
		c.version = strconv.FormatInt(info.ModTime().UnixNano(), 10)
		all = append(all, c)
		return nil
	}
	if err := read(s.file); err != nil && !errors.Is(err, missingConfig) {
		return nil, err
	}
	if s.dir != "" {
		entries, err := os.ReadDir(s.dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("无法读取本机连接目录")
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if !entry.Type().IsRegular() {
				return nil, errors.New("连接目录内的 JSON 必须是普通文件")
			}
			if err := read(filepath.Join(s.dir, entry.Name())); err != nil {
				return nil, fmt.Errorf("连接配置 %s 加载失败，%w", entry.Name(), err)
			}
		}
	}
	if err := all.validateNames(); err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b config) int { return strings.Compare(a.ref(), b.ref()) })
	return all, nil
}

func (s configStore) load() (sites, error) {
	var all sites
	includeUser := true
	var err error
	if s.manifest != "" {
		all, includeUser, err = readConnections(s.manifest, s.project)
		if err != nil {
			return nil, err
		}
	}
	if includeUser {
		base, err := s.all()
		if err != nil {
			return nil, err
		}
		all = append(all, base...)
	}
	if err := all.validateNames(); err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b config) int { return strings.Compare(a.ref(), b.ref()) })
	return slices.DeleteFunc(all, func(c config) bool {
		return c.Disabled || (s.project != "" && normalize(c.projectName()) != normalize(s.project))
	}), nil
}

func (s configStore) resolve(name string) (config, error) {
	all, err := s.load()
	if err != nil {
		return config{}, err
	}
	if len(all) == 0 {
		return config{}, missingConfig
	}
	if name == "" && len(all) == 1 {
		return all[0], nil
	}
	key := normalize(name)
	if key == "" {
		return config{}, errors.New("请用 list_sites 查看连接并指定 site")
	}
	project, short, qualified := strings.Cut(key, "/")
	if qualified {
		key = normalize(short)
	}
	var found *config
	for i, c := range all {
		if qualified && normalize(c.projectName()) != normalize(project) {
			continue
		}
		if normalize(c.Site) == key || slices.ContainsFunc(c.Aliases, func(a string) bool { return normalize(a) == key }) {
			if found != nil {
				return config{}, errors.New("多个项目存在同名连接，请用 list_sites 返回的 ref 指定 项目/连接")
			}
			found = &all[i]
		}
	}
	if found == nil {
		return config{}, errors.New("连接未找到或已停用，请用 list_sites 核对项目与连接名")
	}
	return *found, nil
}

var siteID = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.-]{0,63}$`)

func (s configStore) newPath(c config) (string, error) {
	if !siteID.MatchString(c.Site) {
		return "", errors.New("连接名限 1 到 64 个字母、汉字、数字、点、下划线或连字符，开头需为字母、汉字或数字")
	}
	all, err := s.all()
	if err != nil {
		return "", err
	}
	if err := append(all, c).validateNames(); err != nil {
		return "", err
	}
	path := s.file
	if s.dir != "" {
		name := c.Site
		if c.Project != "" {
			name = c.Project + "@" + name
		}
		path = filepath.Join(s.dir, name+".json")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		// 改名保持旧文件路径，避免其他客户端的 -config 失效。旧名称可重新分配。
		if s.dir != "" && err == nil && slices.ContainsFunc(all, func(other config) bool { return other.path == path && normalize(other.ref()) != normalize(c.ref()) }) {
			return filepath.Join(s.dir, fmt.Sprintf("connection-%d.json", time.Now().UnixNano())), nil
		}
		return "", errors.New("配置已存在或无法检查，未覆盖原文件")
	}
	return path, nil
}

// 临时文件不以 .json 结尾。完整关闭后才对读取方可见，且不覆盖既有文件。
func (s configStore) save(c config) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	path, err := s.newPath(c)
	if err != nil {
		return "", err
	}
	return writeProfile(path, c, false)
}

func writeProfile(path string, c config, replace bool) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".setup-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	writeErr := enc.Encode(c)
	if err := f.Close(); err != nil || writeErr != nil {
		return "", errors.New("无法保存只读配置")
	}
	if info, err := os.Stat(f.Name()); err != nil || info.Size() > 16384 {
		return "", errors.New("配置文件超过 16 KiB")
	}
	if replace {
		if err := os.Rename(f.Name(), path); err != nil {
			return "", errors.New("无法更新本机配置")
		}
		return path, nil
	}
	if err := os.Link(f.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}
