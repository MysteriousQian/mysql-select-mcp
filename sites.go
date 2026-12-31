package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 配置由启动参数或程序所在目录确定，不根据连接名或查询内容拼接文件路径。
type configStore struct {
	manifest string
	project  string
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

func (s configStore) load() (sites, error) {
	all, err := readConnections(s.manifest, s.project)
	if err != nil {
		return nil, err
	}
	if err := all.validateNames(); err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b config) int { return strings.Compare(a.ref(), b.ref()) })
	return all, nil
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
