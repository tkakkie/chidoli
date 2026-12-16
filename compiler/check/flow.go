package check

import (
	"math/bits"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const stackBudget = 64 * 1024 * 1024

type bodyInfo struct {
	expressions   []bodyExpression
	bindings      map[*ast.Binding]bodyBinding
	counters      map[*ast.For]*valueType
	bindingCounts map[*ast.Function]int
	frameCosts    map[*ast.Function]int64
	arrayTypes    []*valueType
}

type bodyExpression struct {
	typ     *valueType
	binding *ast.Binding
	place   bool
}

type bodyBinding struct {
	typ *valueType
	id  int
}

func (c *checker) recordBodyExpr(node ast.Expr, e expression) expression {
	if c.bodyInfo != nil && !c.constantContext() {
		info := bodyExpression{typ: e.typ, place: e.place()}
		if e.local != nil {
			info.binding = e.local.binding
		}
		c.bodyInfo.expressions[node.ExprID()] = info
	}
	return e
}

type flowCheck struct {
	*bodyInfo
	first      *lexer.Diagnostic
	frameCost  int64
	setDepth   int
	localDepth []int
}

type flowPath struct {
	reachable bool
	definite  *initSet
	possible  *initSet // Only tracked for let declarations without an initializer.
}

type flowLoop struct {
	depth   int
	maySkip bool
	breaks  flowPath
}

func (c *checker) checkFlow(program *ast.Program) *lexer.Diagnostic {
	f := flowCheck{
		bodyInfo: c.bodyInfo,
	}
	for _, decl := range program.Decls {
		switch n := decl.(type) {
		case *ast.Function:
			count := f.bindingCounts[n]
			f.setDepth = bits.Len(uint(count))
			if cap(f.localDepth) < count {
				f.localDepth = make([]int, count, max(count, 2*cap(f.localDepth)))
			} else {
				f.localDepth = f.localDepth[:count]
				clear(f.localDepth)
			}
			f.frameCost = 256 + c.layout(c.resolve(n.Result))
			for _, p := range n.Params {
				f.frameCost += c.layout(c.resolve(p.Type))
			}
			end := f.block(n.Body, flowPath{reachable: true}, nil)
			f.frameCosts[n] = f.frameCost
			if n.Result != nil && end.reachable {
				f.error(n.Body.Close, "E5005", "function can reach the end without returning a value")
			}
			if f.frameCost > stackBudget {
				f.error(n.Name.Position, "E4019", "function frame cost exceeds the stack budget")
			}
		case *ast.Struct, *ast.Binding:
		default:
			panic("unexpected declaration")
		}
	}
	return f.first
}

func (f *flowCheck) error(at lexer.Position, code, message string) {
	d := f.first
	if d == nil || at.Line < d.Line ||
		at.Line == d.Line && (at.Column < d.Column || at.Column == d.Column && code < d.Code) {
		f.first = &lexer.Diagnostic{Position: at, Code: code, Message: message}
	}
}

func (f *flowCheck) join(a, b flowPath) flowPath {
	if !a.reachable {
		return b
	}
	if !b.reachable {
		return a
	}
	return flowPath{
		reachable: true,
		definite:  mergeInit(a.definite, b.definite, false),
		possible:  mergeInit(a.possible, b.possible, true),
	}
}

func (f *flowCheck) block(block *ast.Block, path flowPath, loop *flowLoop) flowPath {
	for _, stmt := range block.Stmts {
		path = f.statement(stmt, path, loop)
	}
	return path
}

func (f *flowCheck) statement(stmt ast.Stmt, path flowPath, loop *flowLoop) flowPath {
	// The frame cost and loop placement checks apply throughout the source.
	if !path.reachable {
		f.error(stmt.Position(), "E5006", "unreachable statement")
	}
	switch n := stmt.(type) {
	case *ast.Binding:
		b := f.bindings[n]
		f.frameCost += b.typ.size
		if loop != nil {
			f.localDepth[b.id] = loop.depth
		}
		if n.Value != nil {
			f.expr(n.Value, path, true, true)
			if path.reachable {
				path.definite = path.definite.add(b.id, f.setDepth)
			}
		}
	case *ast.Assign:
		path = f.assign(n, path, loop)
	case *ast.CallStmt:
		// A statement call has no result and adds only its arguments.
		for _, arg := range n.Call.Args {
			f.expr(arg.Value, path, true, true)
		}
	case *ast.If:
		var end flowPath
		for branch := n; branch != nil; branch = branch.ElseIf {
			f.expr(branch.Cond, path, true, true)
			end = f.join(end, f.block(branch.Then, path, loop))
			if branch.Else != nil {
				return f.join(end, f.block(branch.Else, path, loop))
			}
		}
		return f.join(end, path)
	case *ast.For:
		if n.Start != nil {
			f.frameCost += f.counters[n].size
			f.expr(n.Start, path, true, true)
			f.expr(n.End, path, true, true)
		} else if n.Cond != nil {
			f.expr(n.Cond, path, true, true)
		}
		inner := flowLoop{depth: 1, maySkip: n.Start != nil || n.Cond != nil}
		if loop != nil {
			inner.depth += loop.depth
		}
		// Later iterations can only improve initialization of outer locals.
		// Outer lets assigned in a loop already violate 8.4, and every inner
		// declaration starts fresh. The first iteration covers all checks.
		f.block(n.Body, path, &inner)
		if !inner.maySkip {
			return inner.breaks
		}
	case *ast.Jump:
		switch n.Keyword {
		case "return":
			if n.Value != nil {
				f.expr(n.Value, path, true, true)
			}
		case "break", "continue":
			if loop == nil {
				f.error(n.Position(), "E5007", string(n.Keyword)+" outside a loop")
			} else if n.Keyword == "break" && !loop.maySkip {
				loop.breaks = f.join(loop.breaks, path)
			}
		default:
			panic("unexpected jump keyword")
		}
		return flowPath{}
	case *ast.Arena:
		panic("arena statement reached compiler before implementation")
	default:
		panic("unexpected statement syntax")
	}
	return path
}

func (f *flowCheck) assign(n *ast.Assign, path flowPath, loop *flowLoop) flowPath {
	// The target itself adds no size. Its indices are value expressions.
	f.expr(n.Target, path, false, n.Op.Kind != "=")
	f.expr(n.Value, path, true, true)
	if !path.reachable {
		return path
	}
	binding := f.expressionInfo(n.Target).binding
	id := f.bindings[binding].id
	if _, simple := n.Target.(*ast.Name); !simple {
		if !path.definite.has(id, f.setDepth) {
			f.error(n.Position(), "E5004", "initialize the whole variable before assigning a field or element")
		}
		return path
	}
	if binding.Keyword == "let" {
		if path.possible.has(id, f.setDepth) || loop != nil && loop.depth > f.localDepth[id] {
			f.error(n.Position(), "E5002", "let may be assigned more than once")
		}
		path.possible = path.possible.add(id, f.setDepth)
	}
	path.definite = path.definite.add(id, f.setDepth)
	return path
}

func (f *flowCheck) expressionInfo(node ast.Expr) bodyExpression {
	info := f.expressions[ungroup(node).ExprID()]
	if info.typ == nil {
		panic("missing body type information for expression")
	}
	return info
}

// count and read apply to the expression itself or, for a place, its base.
// An index is always a separate value expression, including on a target.
func (f *flowCheck) expr(node ast.Expr, path flowPath, count, read bool) {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
		node = ungroup(node)
		info := f.expressionInfo(node)
		if count {
			f.frameCost += info.typ.size
		}
		// exhaustiveness: omit *Group
		switch n := node.(type) {
		case *ast.Name:
			if b := info.binding; read && path.reachable && b != nil &&
				!path.definite.has(f.bindings[b].id, f.setDepth) {
				f.error(n.Position(), "E5001", "possibly uninitialized read of "+n.Token.Text)
			}
		case *ast.Literal:
		case *ast.Unary:
			// Only a minus directly on a numeric token is folded (6.3).
			if _, literal := n.Value.(*ast.Literal); n.Op.Kind != "-" || !literal {
				f.expr(n.Value, path, true, true)
			}
		case *ast.Binary:
			stack = append(stack, n.Right)
			node, count, read = n.Left, true, true
			continue
		case *ast.Call:
			for _, arg := range n.Args {
				f.expr(arg.Value, path, n.Callee.Text != "copy", true)
			}
		case *ast.ArrayLiteral:
			for _, elem := range n.Elems {
				f.expr(elem, path, true, true)
			}
		case *ast.StructLiteral:
			for _, field := range n.Fields {
				f.expr(field.Value, path, true, true)
			}
		case *ast.Field:
			base := f.expressionInfo(n.Base)
			// Array length evaluates the receiver without reading its stored value.
			arrayLength := base.typ.elem != nil && n.Name.Text == "len"
			node, count, read = n.Base, count && !base.place, read && !arrayLength
			continue
		case *ast.Index:
			stack = append(stack, n.Index)
			node, count = n.Base, count && !f.expressionInfo(n.Base).place
			continue
		default:
			panic("unexpected expression syntax")
		}
		if len(stack) == 0 {
			return
		}
		i := len(stack) - 1
		node, count, read = stack[i], true, true
		stack = stack[:i]
	}
}

// initSet is a persistent set keyed by binding ID. Branches share unchanged
// subtrees, so joins inspect changes without copying all in-scope bindings.
// IDs are unique within a function, including in sibling scopes.
type initSet struct {
	left, right *initSet
}

var initLeaf = &initSet{}

func (s *initSet) has(id, depth int) bool {
	for s != nil && depth > 0 {
		depth--
		if id&(1<<depth) == 0 {
			s = s.left
		} else {
			s = s.right
		}
	}
	return s != nil
}

func (s *initSet) add(id, depth int) *initSet {
	if depth == 0 {
		return initLeaf
	}
	var next initSet
	if s != nil {
		next = *s
	}
	depth--
	if id&(1<<depth) == 0 {
		next.left = next.left.add(id, depth)
	} else {
		next.right = next.right.add(id, depth)
	}
	if s != nil && next == *s {
		return s
	}
	return &next
}

func mergeInit(a, b *initSet, union bool) *initSet {
	if a == b {
		return a
	}
	if a == nil || b == nil {
		if !union {
			return nil
		}
		if a == nil {
			return b
		}
		return a
	}
	next := initSet{
		left:  mergeInit(a.left, b.left, union),
		right: mergeInit(a.right, b.right, union),
	}
	if next == *a {
		return a
	}
	if next == *b {
		return b
	}
	if next.left == nil && next.right == nil {
		return nil
	}
	return &next
}
