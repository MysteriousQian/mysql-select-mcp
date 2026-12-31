package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 配置由启动参数或程序所在目录确定，不根据连接名或查询内容拼接文件路径。
type Store struct {
	manifest string
	project  string
}

// NewStore 只选择一次配置路径。每次调用重新读取该文件，缺失或无效时直接报错。
func NewStore(explicit, project string) (Store, error) {
	if explicit == "" {
		exe, err := os.Executable()
		if err != nil {
			return Store{}, errors.New("无法确定程序所在目录")
		}
		explicit = filepath.Join(filepath.Dir(exe), "connections.json")
	}
	return Store{manifest: explicit, project: project}, nil
}

type sites []Connection

// 仅输出公开的连接标识和时间，避免将连接信息交给 MCP 客户端。
type SiteInfo struct {
	Project   string   `json:"project"`
	Ref       string   `json:"ref"`
	Site      string   `json:"site"`
	Aliases   []string `json:"aliases,omitempty"`
	UTCOffset string   `json:"utc_offset"`
	Now       string   `json:"now"`
}

// List 只返回客户端可见的元数据，不暴露地址、库名或凭据。
func (s Store) List() ([]SiteInfo, error) {
	all, err := s.load()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]SiteInfo, 0, len(all))
	for _, c := range all {
		out = append(out, SiteInfo{Project: c.ProjectName(), Ref: c.Ref(), Site: c.Site, Aliases: c.Aliases, UTCOffset: c.UTCOffset, Now: now.In(c.location()).Format(time.RFC3339)})
	}
	return out, nil
}

func normalize(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

var projectID = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,63}$`)

func ValidProjectName(name string) bool {
	return projectID.MatchString(name) && name == strings.TrimSpace(name)
}

func (all sites) validateNames() error {
	seen := map[string]bool{}
	for _, c := range all {
		if !ValidProjectName(c.ProjectName()) {
			return errors.New("项目名需以文字或数字开头，仅允许文字、数字、空格及 . _ -，最多 64 字")
		}
		for _, name := range append([]string{c.Site}, c.Aliases...) {
			key := normalize(c.ProjectName()) + "/" + normalize(name)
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

func (s Store) load() (sites, error) {
	all, err := readConnections(s.manifest, s.project)
	if err != nil {
		return nil, err
	}
	if err := all.validateNames(); err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b Connection) int { return strings.Compare(a.Ref(), b.Ref()) })
	return all, nil
}

// Resolve 按项目、连接名或别名精确匹配，拒绝有歧义的选择。
func (s Store) Resolve(name string) (Connection, error) {
	all, err := s.load()
	if err != nil {
		return Connection{}, err
	}
	if len(all) == 0 {
		return Connection{}, ErrNoConnections
	}
	if name == "" && len(all) == 1 {
		return all[0], nil
	}
	key := normalize(name)
	if key == "" {
		return Connection{}, errors.New("请用 list_sites 查看连接并指定 site")
	}
	project, short, qualified := strings.Cut(key, "/")
	if qualified {
		key = normalize(short)
	}
	var found *Connection
	for i, c := range all {
		if qualified && normalize(c.ProjectName()) != normalize(project) {
			continue
		}
		if normalize(c.Site) == key || slices.ContainsFunc(c.Aliases, func(a string) bool { return normalize(a) == key }) {
			if found != nil {
				return Connection{}, errors.New("多个项目存在同名连接，请用 list_sites 返回的 ref 指定 项目/连接")
			}
			found = &all[i]
		}
	}
	if found == nil {
		return Connection{}, errors.New("连接未找到或已停用，请用 list_sites 核对项目与连接名")
	}
	return *found, nil
}

var siteID = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.-]{0,63}$`)
