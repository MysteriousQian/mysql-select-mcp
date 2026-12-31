//go:build !windows && !standalone

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectsAndEditor(t *testing.T) {
	home := t.TempDir()
	store := localStore(home, "")
	first := config{Project: "Inventory", Site: "test", Aliases: []string{"测试环境"}, Address: "127.0.0.1:3306", Database: "inventory", User: "reader", Password: "never-echo", UTCOffset: "+08:00"}
	path := filepath.Join(store.dir, "Inventory@test.json")
	if _, err := writeProfile(path, first, false); err != nil {
		t.Fatal(err)
	}
	if got, err := store.resolve("测试环境"); err != nil || got.ref() != "Inventory/test" {
		t.Fatal("连接标识错误", err)
	}
	newDB := first
	newDB.Project = "CRM"
	newDB.Database = "crm"
	var verified int
	verify := func(ctx context.Context, c config) error {
		verified++
		if c.Password != "never-echo" {
			return errors.New("登录失败")
		}
		return nil
	}
	create := manageRequest{Action: "test", Profile: newDB}
	if err := store.manage(create, verify); err != nil {
		t.Fatal(err)
	}
	if all, _ := store.all(); len(all) != 1 {
		t.Fatal("测试操作写入了配置")
	}
	create.Action = "save"
	if err := store.manage(create, verify); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "test", "测试环境"} {
		if _, err := store.resolve(name); err == nil {
			t.Errorf("有歧义的连接 %q 不应自动选中", name)
		}
	}
	for ref, want := range map[string]string{"crm/测试环境": "crm", "inventory/Test": "inventory"} {
		if got, err := store.resolve(ref); err != nil || got.Database != want {
			t.Errorf("选库失败 %s %v", ref, err)
		}
	}
	scoped := store
	scoped.project = "crm"
	if got, err := scoped.resolve("test"); err != nil || got.Database != "crm" {
		t.Fatal("限定项目失败", err)
	}
	if _, err := scoped.resolve("Inventory/test"); err == nil {
		t.Fatal("跨项目选择不应成功")
	}
	var output bytes.Buffer
	if err := runManager(store, strings.NewReader(`{"action":"list"}`), &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "never-echo") || strings.Contains(output.String(), "password") {
		t.Fatal("凭据出现在管理器响应中")
	}
	c, err := scoped.resolve("test")
	if err != nil {
		t.Fatal(err)
	}
	c.Password = ""
	c.Aliases = []string{"甲"}
	update := manageRequest{Original: c.ref(), Version: c.version, Action: "save", Profile: c}
	update.Profile.Address = "example.invalid:3306"
	if err := store.manage(update, verify); err == nil || verified != 2 {
		t.Fatal("不能把旧密码发到新地址")
	}
	update.Profile = c
	update.Profile.Password = "wrong"
	if err := store.manage(update, verify); err == nil {
		t.Fatal("不应保存验证失败的凭据")
	}
	update.Profile.Password = ""
	if err := store.manage(update, verify); err != nil {
		t.Fatal(err)
	}
	if got, err := scoped.resolve("甲"); err != nil || got.Password != first.Password {
		t.Fatal("未保留密码", err)
	}
	update.Version = "out-of-date"
	if err := store.manage(update, verify); err == nil {
		t.Fatal("过期的更新不应成功")
	}
	c, _ = scoped.resolve("甲")
	update.Version = c.version
	update.Profile.Disabled = true
	if err := store.manage(update, verify); err != nil {
		t.Fatal(err)
	}
	if _, err := scoped.resolve("test"); err == nil {
		t.Fatal("停用后仍可读取")
	}
	all, err := store.all()
	if err != nil || len(all) != 2 {
		t.Fatal(err)
	}
	for _, item := range all {
		if item.Project == "CRM" {
			update.Version = item.version
		}
	}
	update.Profile.Disabled = false
	if err := store.manage(update, verify); err != nil {
		t.Fatal(err)
	}
	c, err = scoped.resolve("test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.manage(manageRequest{Action: "remove", Original: c.ref(), Version: c.version}, verify); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(c.path + ".*.removed")
	if len(backups) != 1 {
		t.Fatal("移除时需保留配置备份")
	}
	if info, err := os.Stat(backups[0]); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("配置备份权限错误")
	}
}
