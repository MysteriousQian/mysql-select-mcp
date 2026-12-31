// Package readonly 校验 SQL 语法树和字段可见性，不建立数据库连接。
package readonly

import (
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

// Statement 只包含重建的 SELECT、绑定参数和结果行数上限。
type Statement struct {
	SQL   string
	Args  []any
	Limit int
}

var ErrInvalidSQL = errors.New("仅支持一条当前连接的 SELECT 查询，请检查语法，移除注释、提示、变量、锁或不支持的语句")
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

type Plan struct {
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

// Parse 校验单条只读查询，返回的计划只用于本次请求。
func Parse(input string) (*Plan, error) {
	if len(input) == 0 || len(input) > 16384 || !utf8.ValidString(input) || strings.Contains(input, "/*") || strings.ContainsRune(input, 0) {
		return nil, ErrInvalidSQL
	}
	stmts, warns, err := parser.New().ParseSQL(input)
	if err != nil || len(stmts) != 1 || len(warns) != 0 {
		return nil, ErrInvalidSQL
	}
	root, ok := stmts[0].(*ast.SelectStmt)
	if !ok {
		return nil, ErrInvalidSQL
	}
	p := &Plan{root: root, sources: map[*ast.TableSource]string{}, limit: 100}
	if _, ok := root.Accept(p); !ok || p.err != nil {
		if p.err != nil {
			return nil, p.err
		}
		return nil, ErrInvalidSQL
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
func (p *Plan) Enter(node ast.Node) (ast.Node, bool) {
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
			p.err = ErrInvalidSQL
		}
	case *ast.SelectField:
		if n.WildCard != nil || n.Expr == nil {
			p.err = errors.New("请用 describe_table 选择具体字段，不支持 SELECT *")
		}
		if n.AsName.O != "" && !identifier.MatchString(n.AsName.O) {
			p.err = ErrInvalidSQL
		}
	case *ast.TableSource:
		if n.AsName.O != "" && !identifier.MatchString(n.AsName.O) {
			p.err = ErrInvalidSQL
		}
		switch src := n.Source.(type) {
		case *ast.TableName:
			p.sources[n] = src.Name.O
		case *ast.SelectStmt:
		default:
			p.err = ErrInvalidSQL
		}
	case *ast.TableName:
		if n.Schema.O != "" || !VisibleTable(n.Name.O) || len(n.IndexHints) > 0 || len(n.PartitionNames) > 0 || n.AsOf != nil || n.TableSample != nil {
			p.err = ErrNoTable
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
			p.err = ErrInvalidSQL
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
		p.err = ErrInvalidSQL
	case ast.ValueExpr:
		if _, ok := n.GetValue().(string); ok {
			return &stringParam{ValueExpr: n, args: &p.args}, true
		}
	case *ast.PatternLikeOrIlikeExpr:
		if !n.IsLike || n.Escape != '\\' {
			p.err = ErrInvalidSQL
		}
	case *ast.FieldList, *ast.TableRefsClause, *ast.OnCondition, *ast.ColumnNameExpr,
		*ast.OrderByClause, *ast.ByItem, *ast.GroupByClause, *ast.HavingClause,
		*ast.BinaryOperationExpr, *ast.UnaryOperationExpr, *ast.ParenthesesExpr,
		*ast.CaseExpr, *ast.WhenClause, *ast.BetweenExpr, *ast.PatternInExpr,
		*ast.IsNullExpr, *ast.IsTruthExpr, *ast.PositionExpr, *ast.SubqueryExpr,
		*ast.ExistsSubqueryExpr, *ast.CompareSubqueryExpr:
	default:
		p.err = ErrInvalidSQL
	}
	return node, p.err != nil
}

func (p *Plan) Leave(n ast.Node) (ast.Node, bool) { return n, p.err == nil }

// Tables 按固定顺序列出引用的基础表，供数据库层读取列权限。
func (p *Plan) Tables() []string {
	return slices.Compact(slices.Sorted(maps.Values(p.sources)))
}

// Statement 将每个基础表替换成仅含有权读取的非敏感列的派生表，连 WHERE 和
// JOIN 也无法触及被排除的列。只还原经过校验的 AST，不执行原始 SQL。
func (p *Plan) Statement(schema map[string][]Column) (Statement, error) {
	for source, name := range p.sources {
		cols := schema[name]
		if len(cols) == 0 {
			return Statement{}, ErrNoTable
		}
		fields := make([]string, len(cols))
		for i, c := range cols {
			if !SafeColumn(c) {
				return Statement{}, ErrNoTable
			}
			fields[i] = quoteIdentifier(c.Name)
		}
		stmt, err := parser.New().ParseOneStmt("SELECT "+strings.Join(fields, ",")+" FROM "+quoteIdentifier(name), "", "")
		if err != nil {
			return Statement{}, ErrInvalidSQL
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
		return Statement{}, ErrInvalidSQL
	}
	return Statement{SQL: b.String(), Args: p.args, Limit: p.limit}, nil
}
