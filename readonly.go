package main

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pingcap/tidb/pkg/parser"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/format"
	_ "github.com/pingcap/tidb/pkg/parser/test_driver"
)

// 仅由校验后的 SELECT 语法树生成。
type statement struct {
	sql   string
	args  []any
	limit int
}

type sqlInput struct {
	Site string `json:"site,omitempty" jsonschema:"list_sites 中的 ref（项目/连接）或唯一别名，多连接时必填"`
	SQL  string `json:"sql" jsonschema:"单条 MySQL SELECT，显式列出字段，使用当前库表名。支持关联、分组、筛选、排序和 LIMIT 1 到 100。禁止 SELECT *、跨库、变量、锁、文件操作和敏感字段。"`
}

var invalidSQL = errors.New("仅支持一条当前连接的 SELECT 查询，请检查语法，移除注释、提示、变量、锁或不支持的语句")
var invalidLimit = errors.New("LIMIT 须为 1 到 100 的整数，OFFSET 为 0 到 10000，默认仅返回 100 行")
var scalar = regexp.MustCompile(`^(abs|ceil|ceiling|floor|round|truncate|mod|pow|power|sqrt|greatest|least|coalesce|if|ifnull|nullif|lower|upper|length|char_length|substring|left|right|concat|concat_ws|date|time|year|month|day|dayofmonth|dayofweek|hour|minute|second|date_format|datediff|now|curdate|current_date|current_timestamp|unix_timestamp|from_unixtime)$`)
var aggregate = regexp.MustCompile(`^(count|sum|avg|min|max|stddev|stddev_pop|stddev_samp|variance|var_pop|var_samp)$`)

// 字符串常量按还原顺序绑定，SQL 中不拼接输入文本，不依赖服务器的转义模式。
type stringParam struct {
	ast.ValueExpr
	args *[]any
}

func (s *stringParam) Restore(ctx *format.RestoreCtx) error {
	ctx.WritePlain("?")
	*s.args = append(*s.args, s.GetValue())
	return nil
}

type selectPlan struct {
	root    *ast.SelectStmt
	sources map[*ast.TableSource]string
	args    []any
	limit   int
	nodes   int
	err     error
}

func limitNumber(n ast.ExprNode) (uint64, bool) {
	if _, ok := n.(ast.ParamMarkerExpr); ok {
		return 0, false
	}
	value, ok := n.(ast.ValueExpr)
	if !ok {
		return 0, false
	}
	switch x := value.GetValue().(type) {
	case uint64:
		return x, true
	case int64:
		return uint64(x), x >= 0
	default:
		return 0, false
	}
}

func parseSelect(input string) (*selectPlan, error) {
	if len(input) == 0 || len(input) > 16384 || !utf8.ValidString(input) || strings.Contains(input, "/*") || strings.ContainsRune(input, 0) {
		return nil, invalidSQL
	}
	stmts, warns, err := parser.New().ParseSQL(input)
	if err != nil || len(stmts) != 1 || len(warns) != 0 {
		return nil, invalidSQL
	}
	root, ok := stmts[0].(*ast.SelectStmt)
	if !ok {
		return nil, invalidSQL
	}
	p := &selectPlan{root: root, sources: map[*ast.TableSource]string{}, limit: 100}
	if _, ok := root.Accept(p); !ok || p.err != nil {
		if p.err != nil {
			return nil, p.err
		}
		return nil, invalidSQL
	}
	if len(p.sources) == 0 || len(p.sources) > 8 {
		return nil, errors.New("查询必须引用 1 到 8 个当前库的基础表")
	}
	if root.Limit == nil {
		root.Limit = &ast.Limit{}
	}
	// 多取一行判断是否还有记录，但永远不会把这一行交给客户端。
	root.Limit.Count = ast.NewValueExpr(int64(p.limit+1), "", "")
	return p, nil
}

// 白名单检查每个节点，子查询也必须通过相同检查。未知节点默认拒绝。
func (p *selectPlan) Enter(node ast.Node) (ast.Node, bool) {
	p.nodes++
	if p.nodes > 1000 {
		p.err = errors.New("SQL 过于复杂，请拆分查询")
		return node, true
	}
	switch n := node.(type) {
	case *ast.SelectStmt:
		if n.Kind != ast.SelectStmtKindSelect || n.With != nil || n.SelectIntoOpt != nil || n.LockInfo != nil ||
			len(n.TableHints) > 0 || n.SelectStmtOpts == nil || n.CalcFoundRows || n.Priority != 0 || n.StraightJoin || n.SQLBigResult || n.SQLSmallResult || n.SQLBufferResult ||
			n.Fields == nil || len(n.Fields.Fields) > 48 {
			p.err = invalidSQL
		}
	case *ast.SelectField:
		if n.WildCard != nil || n.Expr == nil {
			p.err = errors.New("请用 describe_table 选择具体字段，不支持 SELECT *")
		}
		if n.AsName.O != "" && !identifier.MatchString(n.AsName.O) {
			p.err = invalidSQL
		}
	case *ast.TableSource:
		if n.AsName.O != "" && !identifier.MatchString(n.AsName.O) {
			p.err = invalidSQL
		}
		switch src := n.Source.(type) {
		case *ast.TableName:
			p.sources[n] = src.Name.O
		case *ast.SelectStmt:
		default:
			p.err = invalidSQL
		}
	case *ast.TableName:
		if n.Schema.O != "" || !visibleTable(n.Name.O) || len(n.IndexHints) > 0 || len(n.PartitionNames) > 0 || n.AsOf != nil || n.TableSample != nil {
			p.err = noTable
		}
	case *ast.Join:
		if n.NaturalJoin || n.StraightJoin || len(n.Using) > 0 || (n.Right != nil && n.On == nil) {
			p.err = errors.New("多表查询请使用显式 JOIN ... ON")
		}
	case *ast.ColumnName:
		if n.Schema.O != "" || !visibleField(n.Name.O) || (n.Table.O != "" && !identifier.MatchString(n.Table.O)) {
			p.err = errors.New("不允许跨库或引用受保护字段，请查看 describe_table")
		}
	case *ast.FuncCallExpr:
		if n.Schema.O != "" || !scalar.MatchString(n.FnName.L) {
			p.err = errors.New("仅允许受支持的内置计算、文本和日期函数")
		}
		n.FnName = ast.NewCIStr(n.FnName.L)
		n.Tp = ast.FuncCallExprTypeKeyword
	case *ast.AggregateFuncExpr:
		if !aggregate.MatchString(strings.ToLower(n.F)) || n.Order != nil {
			p.err = invalidSQL
		}
	case *ast.Limit:
		count, ok := limitNumber(n.Count)
		if !ok || count == 0 || count > 100 {
			p.err = invalidLimit
		}
		if n.Offset != nil {
			if off, ok := limitNumber(n.Offset); !ok || off > 10000 {
				p.err = invalidLimit
			}
		}
		if n == p.root.Limit {
			p.limit = int(count)
		}
	case ast.ParamMarkerExpr:
		p.err = invalidSQL
	case ast.ValueExpr:
		if _, ok := n.GetValue().(string); ok {
			return &stringParam{ValueExpr: n, args: &p.args}, true
		}
	case *ast.PatternLikeOrIlikeExpr:
		if !n.IsLike || n.Escape != '\\' {
			p.err = invalidSQL
		}
	case *ast.FieldList, *ast.TableRefsClause, *ast.OnCondition, *ast.ColumnNameExpr,
		*ast.OrderByClause, *ast.ByItem, *ast.GroupByClause, *ast.HavingClause,
		*ast.BinaryOperationExpr, *ast.UnaryOperationExpr, *ast.ParenthesesExpr,
		*ast.CaseExpr, *ast.WhenClause, *ast.BetweenExpr, *ast.PatternInExpr,
		*ast.IsNullExpr, *ast.IsTruthExpr, *ast.PositionExpr, *ast.SubqueryExpr,
		*ast.ExistsSubqueryExpr, *ast.CompareSubqueryExpr:
	default:
		p.err = invalidSQL
	}
	return node, p.err != nil
}

func (p *selectPlan) Leave(n ast.Node) (ast.Node, bool) { return n, p.err == nil }

// 将每个基础表替换成仅含有权读取的非敏感列的派生表，连 WHERE 和
// JOIN 也无法触及被排除的列。只还原经过校验的 AST，不执行原始 SQL。
func (p *selectPlan) statement(schema map[string][]column) (statement, error) {
	for source, name := range p.sources {
		cols := schema[name]
		if len(cols) == 0 {
			return statement{}, noTable
		}
		fields := make([]string, len(cols))
		for i, c := range cols {
			if !safeColumn(c) {
				return statement{}, noTable
			}
			fields[i] = quoteIdentifier(c.Name)
		}
		stmt, err := parser.New().ParseOneStmt("SELECT "+strings.Join(fields, ",")+" FROM "+quoteIdentifier(name), "", "")
		if err != nil {
			return statement{}, invalidSQL
		}
		source.Source = stmt.(*ast.SelectStmt)
		if source.AsName.O == "" {
			source.AsName = ast.NewCIStr(name)
		}
	}
	p.args = nil
	var b strings.Builder
	flags := format.DefaultRestoreFlags | format.RestoreSpacesAroundBinaryOperation | format.RestoreBracketAroundBinaryOperation | format.RestoreBracketAroundBetweenExpr
	if err := p.root.Restore(format.NewRestoreCtx(flags, &b)); err != nil {
		return statement{}, invalidSQL
	}
	return statement{sql: b.String(), args: p.args, limit: p.limit}, nil
}

func executeSQL(ctx context.Context, c config, input string) (result, error) {
	p, err := parseSelect(input)
	if err != nil {
		return result{}, err
	}
	names := slices.Compact(slices.Sorted(maps.Values(p.sources)))
	out := result{Project: c.projectName(), Site: c.Site, UTCOffset: c.UTCOffset, Dataset: strings.Join(names, ","), Rows: []map[string]any{}}
	err = withReader(ctx, c, func(ctx context.Context, tx *sql.Tx) error {
		schema, err := readSchema(ctx, tx, names)
		if err != nil {
			return err
		}
		stmt, err := p.statement(schema)
		if err != nil {
			return err
		}
		return collect(ctx, tx, stmt, &out)
	})
	if err != nil {
		return result{}, err
	}
	return out, nil
}
