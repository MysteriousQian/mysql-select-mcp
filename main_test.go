package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGrantsAndConnection(t *testing.T) {
	for grant, want := range map[string]bool{
		"GRANT USAGE ON *.* TO 'r'@'localhost'":                           true,
		"GRANT SELECT ON db.* TO 'r'@'localhost'":                         true,
		"GRANT SELECT (`id`, `email`) ON db.customers TO 'r'@'localhost'": true,
		"GRANT SELECT, UPDATE ON db.* TO 'r'@'localhost'":                 false,
		"GRANT SELECT (id), INSERT (id) ON db.t TO 'r'@'localhost'":       false,
		"GRANT SELECT ON db.* TO 'r'@'localhost' WITH GRANT OPTION":       false,
		"GRANT 'role'@'%' TO 'r'@'localhost'":                             false,
		"GRANT ALL PRIVILEGES ON *.* TO 'r'@'localhost'":                  false,
	} {
		if allowedGrant(grant) != want {
			t.Error(grant)
		}
	}
	for address, tls := range map[string]string{"/tmp/mysql.sock": "", "127.0.0.1:3306": "", "[::1]:3306": "", "db.example.invalid:3306": "true"} {
		cfg := connection(config{Address: address})
		if cfg.TLSConfig != tls || cfg.AllowFallbackToPlaintext || cfg.MultiStatements || cfg.InterpolateParams {
			t.Error(address)
		}
	}
	for _, e := range []error{errors.New("sensitive"), &mysql.MySQLError{Number: 1045, Message: "sensitive"}} {
		if strings.Contains(dbError(e).Error(), "sensitive") {
			t.Fatal("错误信息未脱敏")
		}
	}
}

func TestMCPWithoutCredentials(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "config.json")
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server(configStore{file: path, dir: filepath.Join(filepath.Dir(path), "sites")}).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := cl.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name string, wantError bool) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || res.IsError != wantError {
			t.Fatalf("%s %v %v", name, res, err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	var listed siteList
	if err := json.Unmarshal([]byte(call("list_sites", false)), &listed); err != nil || len(listed.Sites) != 0 {
		t.Fatal("无配置时连接列表应为空", err)
	}
	if !strings.Contains(call("check_connection", true), "connections.json") {
		t.Error("缺少配置引导")
	}

	// 同一个会话内更新配置，无需重启。只读目录不访问数据库。
	c := config{Site: "test", Address: "db.example.invalid:3306", Database: "demo", User: "reader", Password: "only-for-test", UTCOffset: "+08:00"}
	data, _ := json.Marshal(c)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	raw := call("list_sites", false)
	if strings.Contains(raw, c.Password) || strings.Contains(raw, c.Address) || json.Unmarshal([]byte(raw), &listed) != nil || len(listed.Sites) != 1 || listed.Sites[0].Site != c.Site {
		t.Error("list_sites 未正确返回脱敏连接目录")
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = readConfig(path); err == nil {
			t.Error("允许了其他用户可读的文件")
		}
	}
	c.UTCOffset = "+00:00';"
	if c.validate() == nil {
		t.Error("接受了非法时区")
	}
}

func TestLoginFailureShowsSourceOnlyInCLI(t *testing.T) {
	for _, host := range []string{"192.0.2.19", "2001:db8::42", "host.example.org"} {
		msg := "Access denied for user 'private-user'@'" + host + "' (using password: YES)"
		err := dbError(&mysql.MySQLError{Number: 1045, Message: msg})
		if strings.Contains(err.Error(), host) || !strings.Contains(cliMessage(err), host) ||
			strings.Contains(cliMessage(err), "private-user") || !strings.Contains(err.Error(), "1045") {
			t.Fatal("登录错误应仅在本机显示来源地址，且不包含用户名")
		}
	}
	for _, msg := range []string{"sensitive", "Access denied for user 'u'@'sensitive\n' (using password: YES)", "Access denied for user 'u'@'host' (using password: YES) sensitive"} {
		err := dbError(&mysql.MySQLError{Number: 1045, Message: msg})
		if cliMessage(err) != err.Error() || strings.Contains(cliMessage(err), "sensitive") {
			t.Fatal("非标准消息应使用通用提示")
		}
	}
}

func TestGenericServer(t *testing.T) {
	ctx := t.Context()
	store := localStore(t.TempDir(), "")
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server(store).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Error(tool.Name)
		}
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"check_connection", "describe_table", "execute_query", "list_sites", "list_tables"}) {
		t.Fatal(names)
	}
	c := config{Project: "CRM", Site: "test", Database: "demo", Address: "example.invalid:3306", User: "reader", Password: "no-echo", UTCOffset: "+00:00"}
	if _, err := store.save(c); err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_sites", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatal(err)
	}
	var listed siteList
	text := res.Content[0].(*mcp.TextContent).Text
	if json.Unmarshal([]byte(text), &listed) != nil || len(listed.Sites) != 1 || listed.Sites[0].Ref != "CRM/test" || strings.Contains(text, c.Password) {
		t.Fatal("连接刷新或脱敏失败")
	}
}
