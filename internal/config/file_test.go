package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExampleIsInert(t *testing.T) {
	path := filepath.Join("..", "..", "connections.example.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc connectionFile
	if json.Unmarshal(data, &doc) != nil || doc.LegacyMerge || len(doc.Connections) == 0 {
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
	all, err := readConnections(path, "")
	if err != nil || len(all) > 0 {
		t.Fatal("示例不应启用任何数据库", err)
	}
}

func TestPortableConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "connections.json")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewStore(file, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.load(); err == nil {
		t.Fatal("不存在的配置文件不应加载成功")
	}
	const item = `{"site":"qa","project":"Demo","aliases":["测试"],"address":"127.0.0.1:3306","database":"demo","user":"reader","password_env":"MYSQL_MCP_TEST_PASSWORD"}`
	doc := `{"connections":[` + item + `,{"disabled":true}]}`
	write(doc)
	t.Setenv("MYSQL_MCP_TEST_PASSWORD", "test-value")
	got, err := s.Resolve("Demo/测试")
	if err != nil || got.Password != "test-value" || got.UTCOffset != "+08:00" {
		t.Fatal("读取模板或密码环境变量失败", err)
	}
	write(strings.Replace(doc, "{", `{"include_user_connections":true,`, 1))
	if _, err := s.load(); err == nil || !strings.Contains(err.Error(), "include_user_connections") {
		t.Fatal("旧配置应提示迁移，不能回退至用户目录")
	}
	write(strings.Replace(doc, "{", `{"include_user_connections":false,`, 1))
	if _, err := s.Resolve("qa"); err != nil {
		t.Fatal("兼容旧版不合并配置", err)
	}
	s.project = "Existing"
	if _, err := s.Resolve("qa"); err == nil {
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
	if _, err := s.Resolve("qa"); err != nil {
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
}

// 项目隔离、别名和热加载只依赖连接文件。
func TestProjectScopedSelection(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "connections.json")
	store, err := NewStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	doc := connectionFile{}
	for _, name := range []string{"Warehouse", "CRM"} {
		doc.Connections = append(doc.Connections, connectionEntry{Connection: Connection{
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
		if _, err := store.Resolve(name); err == nil {
			t.Fatalf("不应自动选择 %q", name)
		}
	}
	for name, db := range map[string]string{"crm/测试环境": "crm", "Warehouse/Test": "warehouse"} {
		if got, err := store.Resolve(name); err != nil || got.Database != db {
			t.Errorf("连接 %q 选择失败 %v", name, err)
		}
	}
	store.project = "CRM"
	if got, err := store.Resolve("test"); err != nil || got.Database != "crm" {
		t.Fatal("项目筛选失败", err)
	}
	if _, err := store.Resolve("Warehouse/test"); err == nil {
		t.Fatal("不应允许跨项目选库")
	}
	doc.Connections[1].Disabled = true
	save()
	if _, err := store.Resolve("test"); err == nil {
		t.Fatal("停用后仍能选择该连接")
	}
	doc.Connections[1].Disabled = false
	doc.Connections[1].Aliases = []string{"联调"}
	save()
	if got, err := store.Resolve("联调"); err != nil || got.Database != "crm" {
		t.Fatal("连接修改后未生效", err)
	}
	if _, err := store.Resolve("测试环境"); err == nil {
		t.Fatal("仍沿用了旧别名")
	}
}

func TestRejectInvalidOffset(t *testing.T) {
	c := Connection{Site: "test", Address: "db.example.invalid:3306", Database: "demo", User: "reader", Password: "only-for-test", UTCOffset: "+00:00';"}
	if c.validate() == nil {
		t.Error("接受了非法时区")
	}
}
