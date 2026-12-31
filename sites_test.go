package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSiteSelection(t *testing.T) {
	home := t.TempDir()
	store := localStore(home, "")
	if _, err := store.resolve(""); !errors.Is(err, missingConfig) {
		t.Fatal(err)
	}

	// 单文件配置仍可使用。随后添加独立连接，不能自动选中先前使用的库。
	single := config{Site: "alpha", Address: "127.0.0.1:3306", Database: "alpha_db", User: "reader_a", Password: "fake-a", UTCOffset: "+08:00"}
	first := localStore(home, store.file)
	if _, err := first.save(single); err != nil {
		t.Fatal(err)
	}
	if c, err := store.resolve(""); err != nil || c.ref() != "默认/alpha" {
		t.Fatal(err)
	}
	if _, err := store.resolve("beta"); err == nil {
		t.Fatal("单连接时也不能忽略错误连接名")
	}

	beta := config{Site: "Beta", Aliases: []string{"国际站", "B.example"}, Address: "127.0.0.1:3307", Database: "beta_db", User: "reader_b", Password: "fake-b", UTCOffset: "-05:00"}
	path, err := store.save(beta)
	if err != nil || path != filepath.Join(store.dir, "Beta.json") {
		t.Fatal(path, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("新连接配置权限不正确")
	}
	for _, name := range []string{"beta", "  国际站 ", "B.EXAMPLE"} {
		got, err := store.resolve(name)
		if err != nil || got.Site != "Beta" || got.Database != beta.Database || got.Password != beta.Password || got.UTCOffset != beta.UTCOffset {
			t.Errorf("%s 选站错误 %v", name, err)
		}
	}
	if c, err := store.resolve("ALPHA"); err != nil || c.Database != single.Database || c.UTCOffset != single.UTCOffset {
		t.Error("切换时沿用了上次的连接")
	}
	for _, bad := range []string{"", " ", "Be", "未知", "../Beta.json", "*"} {
		if _, err := store.resolve(bad); err == nil {
			t.Errorf("错误选中连接 %q", bad)
		}
	}
	if _, err := first.resolve("beta"); err == nil {
		t.Fatal("-config 不应暴露其他连接")
	}
	all, err := store.load()
	if err != nil || len(all) != 2 {
		t.Fatal("未发现两个连接", err)
	}
	public, _ := json.Marshal(all.describe())
	for _, s := range []string{beta.Password, beta.User, beta.Database, beta.Address, single.Password} {
		if strings.Contains(string(public), s) {
			t.Fatal("目录泄露连接信息")
		}
	}
}

func TestSiteConflicts(t *testing.T) {
	s := localStore(t.TempDir(), "")
	a := config{Site: "a", Aliases: []string{"主站"}, Address: "127.0.0.1:3306", Database: "first", User: "reader", Password: "fake", UTCOffset: "+00:00"}
	path, err := s.save(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "A", "主站", "../foo"} {
		b := a
		b.Site, b.Database, b.Aliases = name, "other", nil
		if _, err := s.save(b); err == nil {
			t.Fatalf("重名或不合法的连接 %q 未被拒绝", name)
		}
	}
	b := a
	b.Site = "other"
	if _, err = s.save(b); err == nil {
		t.Fatal("重复别名未被拒绝")
	}
	if c, err := readConfig(path); err != nil || c.Database != "first" {
		t.Fatal("原配置被覆盖")
	}
	// 即使用户手动放入了重名文件，加载时仍须拒绝歧义。
	raw, _ := json.Marshal(b)
	if err = os.WriteFile(filepath.Join(s.dir, "other.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.resolve("主站"); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Error("别名冲突未被发现")
	}
}

func TestOnlyConfiguredSourcesAreLoaded(t *testing.T) {
	home := t.TempDir()
	other := config{Site: "demo", Address: "127.0.0.1:3306", Database: "example_db", User: "reader", Password: "fake", UTCOffset: "+00:00"}
	otherFile := filepath.Join(home, ".config", "unrelated", "sites", "demo.json")
	if _, err := writeProfile(otherFile, other, false); err != nil {
		t.Fatal(err)
	}
	if all, err := localStore(home, "").all(); err != nil || len(all) != 0 {
		t.Fatal("不应扫描其他目录", err)
	}
	if got, err := localStore(home, otherFile).resolve("demo"); err != nil || got.ref() != "默认/demo" {
		t.Fatal("显式指定文件未生效", err)
	}
}
