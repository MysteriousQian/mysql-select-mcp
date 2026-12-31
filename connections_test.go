package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExampleIsInert(t *testing.T) {
	data, err := os.ReadFile("connections.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc connectionFile
	if json.Unmarshal(data, &doc) != nil || doc.IncludeUserConnections || len(doc.Connections) == 0 {
		t.Fatal("必须提供默认隔离的配置示例")
	}
	for _, c := range doc.Connections {
		if c.Password != "" || !c.Disabled || c.TLSFingerprint != "" {
			t.Fatal("示例连接必须停用且不含真实密码或指纹")
		}
		if err := c.validateTarget(); err != nil {
			t.Fatal(err)
		}
	}
	all, merge, err := readConnections("connections.example.json", "")
	if err != nil || merge || len(all) > 0 {
		t.Fatal("示例不应启用任何数据库", err)
	}
}

func TestPortableConfig(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	old := localStore(home, "")
	if _, err := old.save(config{Site: "local", Project: "Existing", Database: "demo", Address: "127.0.0.1:3306", User: "reader", Password: "mock", UTCOffset: "+08:00"}); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "binary")
	file := filepath.Join(dir, "connections.json")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	load := func(path string) configStore {
		t.Helper()
		s, err := launchStore(home, path, exe)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if _, err := load("").resolve("local"); err != nil {
		t.Fatal("无便携配置时应保留用户连接", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "connections.example.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	s := load("")
	if _, err := s.resolve("local"); err == nil {
		t.Fatal("不能从未配置的发布包回退到其他项目")
	}
	const item = `{"site":"qa","project":"Demo","aliases":["测试"],"address":"127.0.0.1:3306","database":"demo","user":"reader","password_env":"MYSQL_MCP_TEST_PASSWORD"}`
	doc := `{"connections":[` + item + `,{"disabled":true}]}`
	write(doc)
	t.Setenv("MYSQL_MCP_TEST_PASSWORD", "test-value")
	got, err := s.resolve("Demo/测试")
	if err != nil || got.Password != "test-value" || got.UTCOffset != "+08:00" {
		t.Fatal("读取模板或密码环境变量失败", err)
	}
	if _, err := s.resolve("local"); err == nil {
		t.Fatal("默认应隔离用户目录")
	}
	write(strings.Replace(doc, "{", `{"include_user_connections":true,`, 1))
	if _, err := s.resolve("local"); err != nil {
		t.Fatal("显式合并失败", err)
	}
	s.project = "Existing"
	if _, err := s.resolve("qa"); err == nil {
		t.Fatal("跨项目读取")
	}
	s.project = ""
	write(`{"connections":[` + item + "," + item + "]}")
	if _, err := s.load(); err == nil {
		t.Fatal("重复连接应报错")
	}
	write(strings.Replace(doc, "MYSQL_MCP_TEST_PASSWORD", "HOME", 1))
	if _, err := s.load(); err == nil {
		t.Fatal("错误的环境变量名应被拒绝")
	}
	write(strings.Replace(doc, `"password_env":"MYSQL_MCP_TEST_PASSWORD"`, `"password":"not-a-real-password"`, 1))
	if _, err := s.resolve("qa"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := s.load(); err == nil || strings.Contains(err.Error(), "not-a-real-password") {
			t.Fatal("应拒绝其他人可读取的明文密码文件并脱敏")
		}
	}
	if _, err := load(filepath.Join(old.dir, "Existing@local.json")).resolve("local"); err != nil {
		t.Fatal("-config 必须优先于同目录配置并兼容单连接文件", err)
	}
	if _, err := load(filepath.Join(dir, "missing.json")).resolve("local"); err == nil {
		t.Fatal("显式配置缺失时不应回退")
	}
}

// 项目隔离、别名和热加载只依赖连接文件。
func TestProjectScopedSelection(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "connections.json")
	store, err := launchStore(home, path, "")
	if err != nil {
		t.Fatal(err)
	}
	doc := connectionFile{}
	for _, name := range []string{"Warehouse", "CRM"} {
		doc.Connections = append(doc.Connections, connectionEntry{config: config{
			Project: name, Site: "test", Aliases: []string{"测试环境"}, Address: "127.0.0.1:3306",
			Database: strings.ToLower(name), User: "reader", Password: "only-for-test", UTCOffset: "+08:00",
		}})
	}
	save := func() {
		t.Helper()
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	for _, name := range []string{"", "test", "测试环境"} {
		if _, err := store.resolve(name); err == nil {
			t.Fatalf("不应自动选择 %q", name)
		}
	}
	for name, db := range map[string]string{"crm/测试环境": "crm", "Warehouse/Test": "warehouse"} {
		if got, err := store.resolve(name); err != nil || got.Database != db {
			t.Errorf("连接 %q 选择失败 %v", name, err)
		}
	}
	store.project = "CRM"
	if got, err := store.resolve("test"); err != nil || got.Database != "crm" {
		t.Fatal("项目筛选失败", err)
	}
	if _, err := store.resolve("Warehouse/test"); err == nil {
		t.Fatal("不应允许跨项目选库")
	}
	doc.Connections[1].Disabled = true
	save()
	if _, err := store.resolve("test"); err == nil {
		t.Fatal("停用后仍能选择该连接")
	}
	doc.Connections[1].Disabled = false
	doc.Connections[1].Aliases = []string{"联调"}
	save()
	if got, err := store.resolve("联调"); err != nil || got.Database != "crm" {
		t.Fatal("连接修改后未生效", err)
	}
	if _, err := store.resolve("测试环境"); err == nil {
		t.Fatal("仍沿用了旧别名")
	}
}
