package main

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type siteList struct {
	Sites []siteInfo `json:"sites"`
}

func addReadTools(s *mcp.Server, store configStore) {
	mcp.AddTool(s, tool("list_sites", "列出可用的项目、连接、别名、时区和当前时间，不连接数据库。"),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, siteList, error) {
			all, err := store.load()
			if err != nil {
				return nil, siteList{}, err
			}
			return nil, siteList{Sites: all.describe()}, nil
		})
	mcp.AddTool(s, tool("list_tables", "查找当前连接有权查询的基础表。search 按表名包含匹配，has_more 时增加 offset。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in tableListInput) (*mcp.CallToolResult, tableList, error) {
			c, err := store.resolve(in.Site)
			if err != nil {
				return nil, tableList{}, err
			}
			out, err := listTables(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, tool("describe_table", "查看当前库指定表可查询的字段名、数据类型、索引标记和注释。隐藏敏感字段。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in describeInput) (*mcp.CallToolResult, descriptionResult, error) {
			c, err := store.resolve(in.Site)
			if err != nil {
				return nil, descriptionResult{}, err
			}
			out, err := describeTable(ctx, c, in.Table)
			return nil, out, err
		})
	mcp.AddTool(s, tool("execute_query", "只读查询当前库的表。先用 describe_table 核对字段，显式选列。支持 JOIN ON、子查询、分组、常见统计函数、日期函数、排序和分页。最多 100 行，OFFSET 最大 10000。结果值为字符串或 null。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in sqlInput) (*mcp.CallToolResult, result, error) {
			c, err := store.resolve(in.Site)
			if err != nil {
				return nil, result{}, err
			}
			out, err := executeSQL(ctx, c, in.SQL)
			return nil, out, err
		})
	mcp.AddTool(s, tool("check_connection", "验证指定连接的账号只读权限及当前库基础表可见性，不读取业务记录。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in siteInput) (*mcp.CallToolResult, status, error) {
			c, err := store.resolve(in.Site)
			if err != nil {
				return nil, status{}, err
			}
			if err = check(ctx, c); err != nil {
				return nil, status{}, err
			}
			return nil, status{Project: c.projectName(), Site: c.Site, UTCOffset: c.UTCOffset, ReadOnly: true}, nil
		})
}
