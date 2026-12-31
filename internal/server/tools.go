package server

import (
	"context"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/database"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type siteInput struct {
	Site string `json:"site,omitempty" jsonschema:"list_sites 返回的 ref（项目/连接）、连接名或别名，多连接时必填"`
}

type status struct {
	Project   string `json:"project"`
	Site      string `json:"site"`
	UTCOffset string `json:"utc_offset"`
	ReadOnly  bool   `json:"read_only"`
}

type tableListInput struct {
	Site   string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	Search string `json:"search,omitempty" jsonschema:"表名包含的文字，不使用通配符"`
	Offset int    `json:"offset,omitempty" jsonschema:"从 0 开始，每次最多返回 100 张表"`
}

type describeInput struct {
	Site  string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	Table string `json:"table" jsonschema:"list_tables 返回的表名，不含库名"`
}

type sqlInput struct {
	Site string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	SQL  string `json:"sql" jsonschema:"单条 MySQL SELECT，显式列出字段，使用当前库表名。支持关联、分组、筛选、排序和 LIMIT 1 到 100。禁止 SELECT *、跨库、变量、锁、文件操作和敏感字段。"`
}

type siteList struct {
	Sites []config.SiteInfo `json:"sites"`
}

func addReadTools(s *mcp.Server, store config.Store) {
	mcp.AddTool(s, tool("list_sites", "列出可用的项目、连接、别名、时区和当前时间，不连接数据库。"),
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, siteList, error) {
			all, err := store.List()
			if err != nil {
				return nil, siteList{}, err
			}
			return nil, siteList{Sites: all}, nil
		})
	mcp.AddTool(s, tool("list_tables", "查找当前连接有权查询的基础表。search 按表名包含匹配，has_more 时增加 offset。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in tableListInput) (*mcp.CallToolResult, database.TableList, error) {
			c, err := store.Resolve(in.Site)
			if err != nil {
				return nil, database.TableList{}, err
			}
			out, err := database.ListTables(ctx, c, in.Search, in.Offset)
			return nil, out, err
		})
	mcp.AddTool(s, tool("describe_table", "查看当前库指定表可查询的字段名、数据类型、索引标记和注释。隐藏敏感字段。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in describeInput) (*mcp.CallToolResult, database.TableDescription, error) {
			c, err := store.Resolve(in.Site)
			if err != nil {
				return nil, database.TableDescription{}, err
			}
			out, err := database.DescribeTable(ctx, c, in.Table)
			return nil, out, err
		})
	mcp.AddTool(s, tool("execute_query", "只读查询当前库的表。先用 describe_table 核对字段，显式选列。支持 JOIN ON、子查询、分组、常见统计函数、日期函数、排序和分页。最多 100 行，OFFSET 最大 10000。结果值为字符串或 null。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in sqlInput) (*mcp.CallToolResult, database.Result, error) {
			c, err := store.Resolve(in.Site)
			if err != nil {
				return nil, database.Result{}, err
			}
			out, err := database.Execute(ctx, c, in.SQL)
			return nil, out, err
		})
	mcp.AddTool(s, tool("check_connection", "验证指定连接的账号只读权限及当前库基础表可见性，不读取业务记录。"),
		func(ctx context.Context, _ *mcp.CallToolRequest, in siteInput) (*mcp.CallToolResult, status, error) {
			c, err := store.Resolve(in.Site)
			if err != nil {
				return nil, status{}, err
			}
			if err = database.Check(ctx, c); err != nil {
				return nil, status{}, err
			}
			return nil, status{Project: c.ProjectName(), Site: c.Site, UTCOffset: c.UTCOffset, ReadOnly: true}, nil
		})
}
