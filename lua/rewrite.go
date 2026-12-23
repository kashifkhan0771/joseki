package lua

import (
	"fmt"

	"github.com/yuin/gopher-lua/ast"
)

// Some Lua operations can use a lot of memory in one instruction, like
// s .. s with a long s, or t[50000000] = 1, which fills the table up to there.
// The Lua library has no way to check them. So before a script is compiled,
// these are replaced by calls to our own functions, which ask the meter first.
//
// The functions have names a script can't write, so it can't replace them.
const (
	concatName = "\x00concat"   // a .. b .. c
	setName    = "\x00set"      // t[key] = value
	keyName    = "\x00key"      // the key in {[key] = value}
	tableName  = "\x00newtable" // {...}
)

// maxSourceDepth is how deep blocks and expressions can be inside each other.
// Compiling uses the stack for each level, and Go can't recover when it runs out.
const maxSourceDepth = 200

// maxJoined is how many values one call to concat gets.
// Lua has room for about 200 values in one function.
const maxJoined = 50

type rewriter struct {
	depth  int
	failed error
}

func rewrite(chunk []ast.Stmt) ([]ast.Stmt, error) {
	r := &rewriter{}
	chunk = r.statements(chunk)
	return chunk, r.failed
}

// goDeeper counts one level. The caller must lower depth again when it is done.
func (r *rewriter) goDeeper(line int) bool {
	r.depth++
	if r.depth > maxSourceDepth && r.failed == nil {
		r.failed = fmt.Errorf("line %d: more than %d levels inside each other", line, maxSourceDepth)
	}
	return r.failed == nil
}

func (r *rewriter) statements(list []ast.Stmt) []ast.Stmt {
	for i, statement := range list {
		list[i] = r.statement(statement)
	}
	return list
}

func (r *rewriter) statement(statement ast.Stmt) ast.Stmt {
	defer func() { r.depth-- }()
	if !r.goDeeper(statement.Line()) {
		return statement
	}

	switch s := statement.(type) {
	case *ast.AssignStmt:
		r.expressions(s.Lhs)
		r.expressions(s.Rhs)
		return assignment(s)
	case *ast.LocalAssignStmt:
		r.expressions(s.Exprs)
	case *ast.FuncCallStmt:
		s.Expr = r.expression(s.Expr)
	case *ast.DoBlockStmt:
		r.statements(s.Stmts)
	case *ast.WhileStmt:
		s.Condition = r.expression(s.Condition)
		r.statements(s.Stmts)
	case *ast.RepeatStmt:
		s.Condition = r.expression(s.Condition)
		r.statements(s.Stmts)
	case *ast.IfStmt:
		s.Condition = r.expression(s.Condition)
		r.statements(s.Then)
		r.statements(s.Else)
	case *ast.NumberForStmt:
		s.Init, s.Limit = r.expression(s.Init), r.expression(s.Limit)
		if s.Step != nil {
			s.Step = r.expression(s.Step)
		}
		r.statements(s.Stmts)
	case *ast.GenericForStmt:
		r.expressions(s.Exprs)
		r.statements(s.Stmts)
	case *ast.FuncDefStmt:
		// the name is made of fixed names, like filters.shout, so it is fine
		r.statements(s.Func.Stmts)
	case *ast.ReturnStmt:
		r.expressions(s.Exprs)
	case *ast.BreakStmt, *ast.LabelStmt, *ast.GotoStmt:
	default:
		r.unknown(statement.Line(), statement)
	}
	return statement
}

// unknown refuses code this file does not know. Letting it through could
// leave something unchecked.
func (r *rewriter) unknown(line int, part any) {
	if r.failed == nil {
		r.failed = fmt.Errorf("line %d: %T is not supported", line, part)
	}
}

func (r *rewriter) expressions(list []ast.Expr) {
	for i, expression := range list {
		list[i] = r.expression(expression)
	}
}

func (r *rewriter) expression(expression ast.Expr) ast.Expr {
	defer func() { r.depth-- }()
	if !r.goDeeper(expression.Line()) {
		return expression
	}

	switch e := expression.(type) {
	case *ast.TrueExpr, *ast.FalseExpr, *ast.NilExpr, *ast.NumberExpr, *ast.StringExpr,
		*ast.Comma3Expr, *ast.IdentExpr:
	case *ast.AttrGetExpr:
		e.Object, e.Key = r.expression(e.Object), r.expression(e.Key)
	case *ast.TableExpr:
		for _, field := range e.Fields {
			field.Value = r.expression(field.Value)
			if field.Key == nil {
				continue
			}
			field.Key = r.expression(field.Key)
			if !isFixedText(field.Key) {
				field.Key = call(field.Key, keyName, field.Key)
			}
		}
		return call(e, tableName, e)
	case *ast.FuncCallExpr:
		if e.Func != nil {
			e.Func = r.expression(e.Func)
		}
		if e.Receiver != nil {
			e.Receiver = r.expression(e.Receiver)
		}
		r.expressions(e.Args)
	case *ast.LogicalOpExpr:
		e.Lhs, e.Rhs = r.expression(e.Lhs), r.expression(e.Rhs)
	case *ast.RelationalOpExpr:
		e.Lhs, e.Rhs = r.expression(e.Lhs), r.expression(e.Rhs)
	case *ast.ArithmeticOpExpr:
		e.Lhs, e.Rhs = r.expression(e.Lhs), r.expression(e.Rhs)
	case *ast.UnaryMinusOpExpr:
		e.Expr = r.expression(e.Expr)
	case *ast.UnaryNotOpExpr:
		e.Expr = r.expression(e.Expr)
	case *ast.UnaryLenOpExpr:
		e.Expr = r.expression(e.Expr)
	case *ast.FunctionExpr:
		r.statements(e.Stmts)
	case *ast.StringConcatOpExpr:
		return r.concat(e)
	default:
		r.unknown(expression.Line(), expression)
	}
	return expression
}

// concat turns a .. b .. c into one call with all values,
// so the text is built once and not again for each "..".
func (r *rewriter) concat(e *ast.StringConcatOpExpr) ast.Expr {
	var parts []ast.Expr
	var rest ast.Expr = e
	for {
		join, isJoin := rest.(*ast.StringConcatOpExpr)
		if !isJoin {
			break
		}
		parts = append(parts, r.expression(join.Lhs))
		rest = join.Rhs
	}
	parts = append(parts, r.expression(rest))

	// join the last ones first, the same order as Lua
	for len(parts) > maxJoined {
		start := len(parts) - maxJoined
		parts = append(parts[:start:start], call(e, concatName, parts[start:]...))
	}
	return call(e, concatName, parts...)
}

// assignment replaces an assignment that writes to a table with a key that is
// not a fixed name.
//
//	t[i] = v              becomes  set(t, i, v)
//	t[i], t[j] = v, w     becomes  do local a, b, c, d = t, i, t, j
//	                                  local x, y = v, w
//	                                  set(a, b, x) set(c, d, y) end
//
// The second form works out everything before it writes, like Lua does.
func assignment(s *ast.AssignStmt) ast.Stmt {
	needed := false
	for _, target := range s.Lhs {
		if get, isGet := target.(*ast.AttrGetExpr); isGet && !isFixedText(get.Key) {
			needed = true
		}
	}
	if !needed {
		return s
	}
	if len(s.Lhs) == 1 && len(s.Rhs) == 1 {
		get := s.Lhs[0].(*ast.AttrGetExpr)
		return setStatement(s, get.Object, get.Key, s.Rhs[0])
	}

	targets := &ast.LocalAssignStmt{}
	values := &ast.LocalAssignStmt{Exprs: s.Rhs}
	var writes []ast.Stmt
	for i, target := range s.Lhs {
		valueName := fmt.Sprintf("\x00value%d", i)
		values.Names = append(values.Names, valueName)
		if get, isGet := target.(*ast.AttrGetExpr); isGet {
			objectName, keyName := fmt.Sprintf("\x00object%d", i), fmt.Sprintf("\x00key%d", i)
			targets.Names = append(targets.Names, objectName, keyName)
			targets.Exprs = append(targets.Exprs, one(get.Object), one(get.Key))
			writes = append(writes, setStatement(s, name(s, objectName), name(s, keyName), name(s, valueName)))
			continue
		}
		write := &ast.AssignStmt{Lhs: []ast.Expr{target}, Rhs: []ast.Expr{name(s, valueName)}}
		writes = append(writes, at(write, s))
	}
	block := &ast.DoBlockStmt{Stmts: append([]ast.Stmt{at(targets, s), at(values, s)}, writes...)}
	return at(block, s)
}

func setStatement(place ast.PositionHolder, object, key, value ast.Expr) ast.Stmt {
	return at(&ast.FuncCallStmt{Expr: call(place, setName, object, key, value)}, place)
}

func isFixedText(expression ast.Expr) bool {
	_, isText := expression.(*ast.StringExpr)
	return isText
}

// call makes a call to one of our functions. It gives exactly one value.
func call(place ast.PositionHolder, function string, arguments ...ast.Expr) ast.Expr {
	for i, argument := range arguments {
		arguments[i] = one(argument)
	}
	return at(&ast.FuncCallExpr{Func: name(place, function), Args: arguments, AdjustRet: true}, place)
}

// one makes sure an expression gives one value. As the last argument of a
// call, f() and ... would give all their values.
func one(expression ast.Expr) ast.Expr {
	switch e := expression.(type) {
	case *ast.FuncCallExpr:
		e.AdjustRet = true
	case *ast.Comma3Expr:
		e.AdjustRet = true
	}
	return expression
}

func name(place ast.PositionHolder, text string) ast.Expr {
	return at(&ast.IdentExpr{Value: text}, place)
}

// at gives new code the line of the code it replaces, for error messages.
func at[T ast.PositionHolder](part T, place ast.PositionHolder) T {
	part.SetLine(place.Line())
	part.SetLastLine(place.LastLine())
	return part
}
