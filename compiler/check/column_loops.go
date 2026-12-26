package check

import (
	"maps"
	"slices"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// ColumnLoop is the rule 21.9 plan. Indices identifies the accesses
// covered by the range guard. Body.Checks supplies the checked copy.
type ColumnLoop struct {
	Slices   []*ast.Name
	Indices  map[lexer.Position]bool
	Function *LoopFunction
}

// LoopFunction lists the inputs beyond the two range bounds.
type LoopFunction struct {
	Names   []*ast.Name
	Length  bool
	Columns []int
}

func (b *Body) ColumnLoop(loop *ast.For) ColumnLoop { return b.columnLoops[loop] }

type columnRange struct {
	loop    *ast.For
	calls   int // Length of Body.calls before the loop body.
	values  int // Counted parts of the loop body other than calls.
	nested  bool
	slices  []*ast.Name
	seen    map[*local]bool
	indices []*ast.Index
}

func (r *columnRange) countValues(n int) {
	if r != nil {
		r.values += n
	}
}

// wideIndex reports whether the place has an index of 64 bits.
func (c *checker) wideIndex(e ast.Expr) bool {
	for {
		if index, ok := e.(*ast.Index); ok {
			if t := c.runtimeType(index.Index).underlying(); t.integer() && t.bits == 64 {
				return true
			}
			e = index.Base
		} else if field, ok := e.(*ast.Field); ok {
			e = field.Base
		} else if group, ok := e.(*ast.Group); ok {
			e = group.Value
		} else {
			return false
		}
	}
}

func (c *checker) recordColumnIndex(n *ast.Index, base, index expression) {
	r := c.columnLoop
	if r == nil || r.nested || base.typ.kind != sliceKind || !base.typ.columns ||
		base.local == nil || !base.local.name.Position.Before(r.loop.Position()) ||
		index.local == nil || index.local.name != &r.loop.Counter {
		return
	}
	name, named := ungroup(n.Base).(*ast.Name)
	_, counter := ungroup(n.Index).(*ast.Name)
	if !named || !counter {
		return
	}
	// A column slice cannot be assigned as a whole (21.4).
	if !r.seen[base.local] {
		if r.seen == nil {
			r.seen = make(map[*local]bool)
		}
		r.seen[base.local] = true
		r.slices = append(r.slices, name)
	}
	r.indices = append(r.indices, n)
}

// Without optimization each copy of a body has its own storage for temporary
// values, while the cost of 11.3 counts the source once. The last build of 11.8
// therefore has each loop only once in a function that does not pass. This budget,
// which all doubled loops of a function share, keeps most frames small, so that
// few programs need that build; it need not count everything.
// A user or external call counts once plus once per parameter, and a swizzle
// counts once. A compound assignment counts three times for a lanes or mask
// value and once more if its target has no 64-bit index. A 64-bit index
// contributes more to the frame cost of 11.3. Loops that fit are selected in
// source order.
const maxColumnLoopValues = 16

func (c *checker) finishColumnRange(r *columnRange) {
	if r == nil || r.nested || !slices.ContainsFunc(r.indices, func(n *ast.Index) bool {
		return c.body.checks[n.Open]&boundsCheck != 0
	}) {
		return
	}
	values := c.body.columnValues + r.values
	for _, call := range c.body.calls[r.calls:] {
		if fn, ok := call.Decl.(*ast.Function); ok {
			values += 1 + len(fn.Params)
		} else if ext, ok := call.Decl.(*ast.Extern); ok {
			values += 1 + len(ext.Params)
		}
	}
	if values > maxColumnLoopValues {
		return
	}
	c.body.columnValues = values
	plan := ColumnLoop{Slices: r.slices, Indices: make(map[lexer.Position]bool, len(r.indices))}
	for _, n := range r.indices {
		plan.Indices[n.Open] = true
	}
	if len(plan.Slices) == 1 && c.plainColumnType(c.runtimeType(plan.Slices[0]).elem) {
		plan.Function = c.planLoopFunction(r.loop, plan.Slices[0], plan.Indices)
	}
	if c.body.columnLoops == nil {
		c.body.columnLoops = make(map[*ast.For]ColumnLoop)
	}
	c.body.columnLoops[r.loop] = plan
}

func (c *checker) plainColumnType(t *checkedType) bool {
	if t == nil || t.open {
		return false
	}
	switch t.kind {
	case integerKind, floatKind, boolKind:
		return true
	case distinctKind:
		return c.plainColumnType(t.base)
	case structKind:
		if t.vectorWidth != 0 {
			return true
		}
		if plain, visited := c.plainColumns[t]; visited {
			return plain
		}
		if c.plainColumns == nil {
			c.plainColumns = make(map[*checkedType]bool)
		}
		// A rejected recursive record may still reach body checking.
		c.plainColumns[t] = false
		for i := range c.fields[t.record] {
			if !c.plainColumnType(c.fieldType(t, i)) {
				return false
			}
		}
		c.plainColumns[t] = true
		return true
	case unknownKind, arrayKind, stringKind, sliceKind, listKind, mapKind, poolKind, handleKind, arenaKind, unionKind, resourceKind, optionKind, resultKind, parameterKind, laneKind:
		return false
	default:
		panic("unexpected column element type")
	}
}

type loopInputs struct {
	LoopFunction
	loop    *ast.For
	slice   lexer.Token
	indices map[lexer.Position]bool
	seen    map[lexer.Position]bool
	columns map[int]bool
	whole   bool
}

func (c *checker) planLoopFunction(loop *ast.For, slice *ast.Name, indices map[lexer.Position]bool) *LoopFunction {
	name, _ := c.body.Name(slice)
	in := loopInputs{
		loop: loop, slice: name, indices: indices,
		seen: make(map[lexer.Position]bool), columns: make(map[int]bool),
	}
	if !c.independentBlock(loop.Body, &in) {
		return nil
	}
	count := len(in.columns)
	if in.whole {
		count = len(c.fields[c.runtimeType(slice).elem.record])
	}
	parameters := 2 + len(in.Names) + count
	if in.Length {
		parameters++
	}
	if parameters > 32 {
		return nil
	}
	if in.whole {
		in.Columns = make([]int, count)
		for i := range in.Columns {
			in.Columns[i] = i
		}
	} else {
		in.Columns = slices.Sorted(maps.Keys(in.columns))
	}
	return &in.LoopFunction
}

func (c *checker) independentBlock(block *ast.Block, in *loopInputs) bool {
	read := func(e ast.Expr) bool { return c.independentExpression(e, in, false) }
	for _, stmt := range block.Stmts {
		switch n := stmt.(type) {
		case *ast.Binding:
			if n.Value != nil && !read(n.Value) {
				return false
			}
		case *ast.Assign:
			if c.body.checks[n.Op.Position] != 0 ||
				!c.independentExpression(n.Target, in, true) || !read(n.Value) {
				return false
			}
		case *ast.If:
			for branch := n; branch != nil; branch = branch.ElseIf {
				if !read(branch.Cond) || !c.independentBlock(branch.Then, in) ||
					branch.Else != nil && !c.independentBlock(branch.Else, in) {
					return false
				}
			}
		case *ast.CallStmt, *ast.For, *ast.Arena, *ast.Match, *ast.Defer, *ast.Jump:
			return false
		default:
			panic("unexpected statement syntax")
		}
	}
	return true
}

func (c *checker) independentExpression(e ast.Expr, in *loopInputs, write bool) bool {
	type operand struct {
		expr  ast.Expr
		write bool
	}
	var inline [8]operand
	pending := append(inline[:0], operand{e, write})
	for len(pending) != 0 {
		last := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		e, write := last.expr, last.write
		switch n := e.(type) {
		case *ast.Name:
			name, global := c.body.Name(n)
			t := c.runtimeType(n)
			if n.Move.Line != 0 || name.Text == "" || t == nil {
				return false
			}
			if global == nil && in.loop.Position().Before(name.Position) {
				continue
			}
			if write || !(t.numeric() || t.kind == boolKind || global == nil && t.vectorWidth != 0) {
				return false
			}
			if local := c.locals[name.Text]; global == nil && local != nil && local.indirect {
				return false
			}
			if global == nil && !in.seen[name.Position] {
				in.seen[name.Position] = true
				in.Names = append(in.Names, n)
			}
		case *ast.Field:
			if !write && n.Name.Text == "len" {
				if base, ok := ungroup(n.Base).(*ast.Name); ok {
					if name, _ := c.body.Name(base); name.Position == in.slice.Position {
						in.Length = true
						continue
					}
				}
			}
			if base, ok := ungroup(n.Base).(*ast.Index); ok && in.indices[base.Open] {
				info := c.body.expression(n)
				if info.token != nil {
					for _, component := range info.token.Text {
						in.columns[strings.IndexRune("xyzw", component)] = true
					}
				} else {
					in.columns[int(info.index)] = true
				}
				continue
			}
			pending = append(pending, operand{n.Base, write})
		case *ast.Index:
			if in.indices[n.Open] {
				in.whole = true
				continue
			}
			if c.body.checks[n.Open] != 0 {
				return false
			}
			pending = append(pending, operand{n.Base, write}, operand{n.Index, false})
		case *ast.Group:
			pending = append(pending, operand{n.Value, write})
		case *ast.Unary:
			if c.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Value, false})
		case *ast.Binary:
			if c.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Right, false}, operand{n.Left, false})
		case *ast.Call:
			if len(n.Args) != 1 || c.body.Call(n).Conversion.t == nil || c.body.checks[n.Callee.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Args[0].Value, false})
		case *ast.Literal:
			if n.Token.Kind == lexer.String {
				return false
			}
		case *ast.StructLiteral:
			for _, field := range n.Fields {
				pending = append(pending, operand{field.Value, false})
			}
		case *ast.ArrayLiteral, *ast.CaseValue, *ast.Propagate:
			return false
		default:
			panic("unexpected expression syntax")
		}
	}
	return true
}
