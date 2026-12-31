package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"mysql-readonly-mcp/internal/config"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func writeTestConnections(t *testing.T, path string, c config.Connection) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"connections": []config.Connection{c}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPWithoutCredentials(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "connections.json")
	ct, st := mcp.NewInMemoryTransports()
	store, err := config.NewStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	ss, err := New(store, "1").Connect(ctx, st, nil)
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
	if !strings.Contains(call("list_sites", true), "connections.json") {
		t.Fatal("无配置时应返回文件配置引导")
	}
	if !strings.Contains(call("check_connection", true), "connections.json") {
		t.Error("缺少配置引导")
	}

	// 同一个会话内更新配置，无需重启。只读目录不访问数据库。
	c := config.Connection{Site: "test", Address: "db.example.invalid:3306", Database: "demo", User: "reader", Password: "only-for-test", UTCOffset: "+08:00"}
	writeTestConnections(t, path, c)
	raw := call("list_sites", false)
	if strings.Contains(raw, c.Password) || strings.Contains(raw, c.Address) || json.Unmarshal([]byte(raw), &listed) != nil || len(listed.Sites) != 1 || listed.Sites[0].Site != c.Site {
		t.Error("list_sites 未正确返回脱敏连接目录")
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = store.List(); err == nil {
			t.Error("允许了其他用户可读的文件")
		}
	}
}

func TestGenericServer(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "connections.json")
	store, err := config.NewStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := New(store, "1").Connect(ctx, st, nil)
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
	c := config.Connection{Project: "CRM", Site: "test", Database: "demo", Address: "example.invalid:3306", User: "reader", Password: "no-echo", UTCOffset: "+00:00"}
	writeTestConnections(t, path, c)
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
