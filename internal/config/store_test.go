package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestConnections(t *testing.T, path string, connections ...Connection) {
	t.Helper()
	doc := connectionFile{Connections: []connectionEntry{}}
	for _, c := range connections {
		doc.Connections = append(doc.Connections, connectionEntry{Connection: c})
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSiteSelection(t *testing.T) {
	store := Store{manifest: filepath.Join(t.TempDir(), "connections.json")}
	writeTestConnections(t, store.manifest)
	if _, err := store.Resolve(""); !errors.Is(err, ErrNoConnections) {
		t.Fatal(err)
	}
	single := Connection{Site: "alpha", Address: "127.0.0.1:3306", Database: "alpha_db", User: "reader_a", Password: "fake-a", UTCOffset: "+08:00"}
	writeTestConnections(t, store.manifest, single)
	if got, err := store.Resolve(""); err != nil || got.Ref() != "默认/alpha" {
		t.Fatal(err)
	}
	if _, err := store.Resolve("beta"); err == nil {
		t.Fatal("单连接时也不能忽略错误连接名")
	}
	beta := Connection{Site: "Beta", Aliases: []string{"国际站", "B.example"}, Address: "127.0.0.1:3307", Database: "beta_db", User: "reader_b", Password: "fake-b", UTCOffset: "-05:00"}
	writeTestConnections(t, store.manifest, single, beta)
	for _, name := range []string{"beta", "  国际站 ", "B.EXAMPLE"} {
		got, err := store.Resolve(name)
		if err != nil || got.Site != "Beta" || got.Database != beta.Database || got.Password != beta.Password || got.UTCOffset != beta.UTCOffset {
			t.Errorf("%s 选站错误 %v", name, err)
		}
	}
	if c, err := store.Resolve("ALPHA"); err != nil || c.Database != single.Database || c.UTCOffset != single.UTCOffset {
		t.Error("切换时沿用了上次的连接")
	}
	for _, bad := range []string{"", " ", "Be", "未知", "../Beta.json", "*"} {
		if _, err := store.Resolve(bad); err == nil {
			t.Errorf("错误选中连接 %q", bad)
		}
	}
	all, err := store.List()
	if err != nil || len(all) != 2 {
		t.Fatal("未发现两个连接", err)
	}
	public, _ := json.Marshal(all)
	for _, s := range []string{beta.Password, beta.User, beta.Database, beta.Address, single.Password} {
		if strings.Contains(string(public), s) {
			t.Fatal("目录泄露连接信息")
		}
	}
}

func TestSiteConflicts(t *testing.T) {
	store := Store{manifest: filepath.Join(t.TempDir(), "connections.json")}
	a := Connection{Site: "a", Aliases: []string{"主站"}, Address: "127.0.0.1:3306", Database: "first", User: "reader", Password: "fake", UTCOffset: "+00:00"}
	for _, name := range []string{"a", "A", "主站", "../foo"} {
		b := a
		b.Site, b.Database, b.Aliases = name, "other", nil
		writeTestConnections(t, store.manifest, a, b)
		if _, err := store.load(); err == nil {
			t.Fatalf("重名或不合法的连接 %q 未被拒绝", name)
		}
	}
	b := a
	b.Site = "other"
	writeTestConnections(t, store.manifest, a, b)
	if _, err := store.Resolve("主站"); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Error("别名冲突未被发现")
	}
}

func TestNoHomeFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	oldDir := filepath.Join(home, ".config", "mysql-readonly-mcp", "sites")
	if err := os.MkdirAll(oldDir, 0700); err != nil {
		t.Fatal(err)
	}
	// 旧目录中的有效单连接和格式错误的文件都不能影响加载。
	legacy := Connection{Site: "old", Database: "old", Address: "127.0.0.1:3306", User: "reader", Password: "mock", UTCOffset: "+00:00"}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(oldDir, "old.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "..", "config.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	def, err := NewStore("", "")
	if err != nil || def.manifest != filepath.Join(filepath.Dir(exe), "connections.json") {
		t.Fatal("默认配置应与可执行文件同目录", err)
	}
	path := filepath.Join(t.TempDir(), "connections.json")
	store, err := NewStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	writeTestConnections(t, path)
	if all, err := store.List(); err != nil || len(all) != 0 {
		t.Fatal("错误合并了用户配置", err)
	}
	for _, bad := range []string{"{}", `{"connections":null}`, `{"connections":[]}{}`, `{"connections":[],"include_user_connections":true}`} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.load(); err == nil {
			t.Fatalf("错误接受 %s", bad)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.load(); err == nil || !strings.Contains(err.Error(), "未找到连接文件") {
		t.Fatal("移除文件后不应回退到其他连接", err)
	}
}
