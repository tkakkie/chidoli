package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	checker "github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// These macros add no C block or function call on the successful path.
// The only repeated operand is the already evaluated, side-effect-free index.
// CHD_INDEX keeps the explicit negative check for signed indices from rule 14.5.
const operationMacros = `
static const char chd_oob[] __attribute__((unused)) = "index out of bounds";
#define CHD_INDEX(i, n, sign, line, col) if (((sign) && (int64_t)(i) < 0) || (uint64_t)(i) >= (uint64_t)(n)) chd_stop("R0201", (line), (col), chd_oob)
static const char chd_ovf[] __attribute__((unused)) = "integer overflow";
#define CHD_ADD(a, b, r, line, col) if (__builtin_add_overflow((a), (b), &(r))) chd_stop("R0101", (line), (col), chd_ovf)
#define CHD_SUB(a, b, r, line, col) if (__builtin_sub_overflow((a), (b), &(r))) chd_stop("R0101", (line), (col), chd_ovf)
#define CHD_MUL(a, b, r, line, col) if (__builtin_mul_overflow((a), (b), &(r))) chd_stop("R0101", (line), (col), chd_ovf)
`

// These operands have no effects and retain their type at the use site.
// C can fold global scalar constants like literals, so they share the same policy.
// Callers that need an address use expression to materialize the value.
func (g *generator) operand(e ast.Expr, inlineLiteral bool) string {
	e = checker.Ungroup(e)
	if n, ok := e.(*ast.Name); ok {
		info := g.body.Expression(n)
		name, global := g.body.Name(n)
		kind := info.Type.Underlying().Kind()
		if info.Stable && (kind == checker.IntegerKind || kind == checker.FloatKind || kind == checker.BoolKind) &&
			g.paramAccess[name.Position] == "" && (inlineLiteral || global == nil) {
			return g.nameAccess(n).load()
		}
	}
	if inlineLiteral {
		if n, ok := e.(*ast.Literal); ok {
			switch n.Token.Kind {
			case lexer.Integer, lexer.Float, lexer.Byte:
				info := g.body.Expression(n)
				return g.scalar(info.Type, info.Number)
			case "true", "false":
				return "(bool)" + n.Token.Text
			case lexer.String:
				// The string needs a view header.
			default:
				panic("unexpected literal token")
			}
		}
		if n, ok := e.(*ast.Unary); ok && checker.FoldedLiteral(n) {
			info := g.body.Expression(n)
			return g.scalar(info.Type, info.Number)
		}
	}
	return g.expression(e)
}

func inlineBinaryLiteral(op lexer.Kind) bool {
	switch op {
	case "+", "-", "*", "==", "!=", "<", "<=", ">", ">=":
		return true
	default:
		// Keep literal division, remainder and shift operands in storage
		// so C sees an ordinary expression after the Chidoli checks.
		return false
	}
}

func (g *generator) expression(e ast.Expr) string {
	e = checker.Ungroup(e)
	info := g.body.Expression(e)
	t := info.Type
	at := e.Position()
	// exhaustiveness: omit *Group
	switch n := e.(type) {
	case *ast.Propagate:
		return g.propagate(n)
	case *ast.CaseValue:
		var payload string
		if len(n.Args) != 0 {
			payload = g.expression(n.Args[0])
		}
		return g.caseCode(at, t, info.Member, payload)
	case *ast.Name:
		if name, _ := g.body.Name(n); name.Text == "" {
			return g.caseCode(at, t, 0, "")
		}
		return g.loadPlace(at, t, g.nameAccess(n))
	case *ast.Index, *ast.Field:
		live := g.live
		value := g.postfix(n, "")
		g.live = live // The load is now in a temporary.
		return value.load()
	case *ast.Literal:
		return g.literal(at, t, n.Token, info.Number)
	case *ast.Unary:
		if checker.FoldedLiteral(n) {
			return g.storage(at, t, g.scalar(t, info.Number))
		}
		a := g.operand(n.Value, false)
		if t.Kind() == checker.LaneKind {
			return g.laneOperator(n.Op, t, a, "")
		}
		switch n.Op.Kind {
		case "not":
			return g.storage(at, t, "!"+a)
		case "~":
			return g.storage(at, t, fmt.Sprintf("(%s)(~(uint64_t)%s)", g.cType(t), a))
		case "-":
			if t.VectorWidth() != 0 {
				return g.vectorOperator(n.Op, t, a, "", true, false)
			}
			if t.Underlying().Kind() == checker.IntegerKind && g.body.Checks(n.Op.Position)&checker.OverflowCheck != 0 {
				return g.checkedArithmetic(t, at, "SUB", "0", a)
			}
			return g.storage(at, t, "-"+a)
		default:
			panic("unexpected unary operator")
		}
	case *ast.Binary:
		var inline [8]*ast.Binary
		stack := inline[:0]
		var left ast.Expr
		for {
			stack = append(stack, n)
			left = checker.Ungroup(n.Left)
			child, ok := left.(*ast.Binary)
			if !ok {
				break
			}
			n = child
		}
		a := g.binaryOperand(n, left)
		for i := len(stack) - 1; i >= 0; i-- {
			a = g.binaryExprCode(stack[i], a)
		}
		return a
	case *ast.Call:
		return g.callCode(n, t)
	case *ast.ArrayLiteral:
		if len(n.Elems) == 0 {
			return g.zeroed(at, t)
		}
		r := g.storage(at, t, "")
		for i, elem := range n.Elems {
			dest := g.elementPlace(fmt.Sprintf("%s.e[%d]", r, i), t.Elem())
			g.emit(elem.Position(), "%s", dest.copyFrom(cLvalue(g.expression(elem))))
		}
		return r
	case *ast.StructLiteral:
		r := g.storage(at, t, "")
		g.structFields(n, r)
		return r
	default:
		panic("unexpected expression syntax")
	}
}

func (g *generator) structFields(n *ast.StructLiteral, dest string) {
	t := g.body.Expression(n).Type
	for i, field := range n.Fields {
		name, ft := g.program.Field(t, i)
		place := g.elementPlace(dest+"."+g.fieldName(t, name), ft)
		g.emit(field.Position(), "%s", place.copyFrom(cLvalue(g.expression(field.Value))))
	}
}

func (g *generator) binaryOperand(n *ast.Binary, e ast.Expr) string {
	if g.body.Expression(n).Type.VectorWidth() != 0 {
		return g.expression(e)
	}
	return g.operand(e, inlineBinaryLiteral(n.Op.Kind))
}

func (g *generator) binaryExprCode(n *ast.Binary, a string) string {
	if n.Op.Kind == "and" || n.Op.Kind == "or" {
		at := n.Op.Position
		r := g.storage(at, g.body.Expression(n).Type, a)
		test, end := r, g.temp()
		if n.Op.Kind == "and" {
			test = "!" + test
		}
		g.emit(at, "if (%s) goto %s;", test, end)
		g.emit(at, "%s", cLvalue(r).store(g.expression(n.Right)))
		g.emit(at, "%s: ;", end)
		return r
	}
	b := g.binaryOperand(n, n.Right)
	return g.binaryCode(n.Op, g.body.Expression(n.Left).Type, g.body.Expression(n.Right).Type, a, b)
}

func (g *generator) literal(at lexer.Position, t checker.Type, token lexer.Token, bits uint64) string {
	switch token.Kind {
	case "true", "false":
		return g.storage(at, t, token.Text)
	case lexer.Integer, lexer.Float, lexer.Byte:
		return g.storage(at, t, g.scalar(t, bits))
	case lexer.String:
		data := "0"
		if len(token.Value) != 0 {
			data = g.temp()
			g.emit(at, "static const uint8_t %s[%d] = %s;", data, len(token.Value), cString(string(token.Value)))
		}
		return g.viewHeader(at, t, data, strconv.Itoa(len(token.Value)))
	default:
		panic("unexpected literal token")
	}
}

// access lowers a checked place. Each index is evaluated and checked once.
// When the receiver is already a place, forming the designator reads no value.
// The caller restores g.live only after emitting the last use of the designator.
func (g *generator) access(e ast.Expr, mode lexer.Kind) cPlace {
	e = checker.Ungroup(e)
	kind := g.body.Expression(e).Place
	if !kind.IsPlace() {
		panic("expected a checked place")
	}
	if n, ok := e.(*ast.Name); ok {
		return g.nameAccess(n)
	}
	return g.postfix(e, mode)
}

func (g *generator) nameAccess(n *ast.Name) cPlace {
	name, global := g.body.Name(n)
	if global != nil {
		return cLvalue(g.topName(name))
	}
	if access := g.paramAccess[name.Position]; access != "" {
		if strings.HasPrefix(access, "(*") {
			return g.elementPlace(access, g.body.Expression(n).Type)
		}
		return cLvalue(access)
	}
	return cLvalue(user(name.Text))
}

// Each step either extends a designator or loads a value from it. Keep the
// designator in a builder so extending a deep place does not copy its prefix.
func (g *generator) postfix(e ast.Expr, mode lexer.Kind) cPlace {
	load := mode == ""
	if load {
		mode = "ref"
	}
	lastIndex := -1
	var address string
	type step struct {
		node ast.Expr
		load bool
	}
	var inline [8]step
	stack := inline[:0]
	var designator strings.Builder
	var place cPlace
	reset := func(next cPlace) {
		place = next
		designator.Reset()
		if next.kind == checker.OrdinaryPlace {
			designator.WriteString(next.designator)
		}
	}
descend:
	for {
		e = checker.Ungroup(e)
		var base ast.Expr
		// exhaustiveness: omit *Group
		switch n := e.(type) {
		case *ast.Field:
			base = n.Base
		case *ast.Index:
			if lastIndex < 0 {
				lastIndex = len(stack)
			}
			base = n.Base
		case *ast.Propagate, *ast.CaseValue, *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral:
			if load {
				designator.WriteString(g.expression(n))
			} else {
				reset(g.nameAccess(n.(*ast.Name)))
			}
			break descend
		default:
			panic("unexpected expression syntax")
		}
		stack = append(stack, step{e, load})
		e, load = base, !g.body.Expression(base).Place.IsPlace()
	}
	columnCalls := false
	for i := len(stack) - 1; i >= 0; i-- {
		step := stack[i]
		var at lexer.Position
		var pin bool
		// exhaustiveness: omit *ArrayLiteral *Binary *Call *Group *Literal *Name
		// exhaustiveness: omit *StructLiteral *Unary
		// exhaustiveness: omit *CaseValue *Propagate
		switch n := step.node.(type) {
		case *ast.Field:
			at = n.Dot
			baseInfo := g.body.Expression(n.Base)
			base := baseInfo.Type
			info := g.body.Expression(n)
			if info.Place == checker.RowsPlace {
				// Keep the owner designator until the next access or slice borrow.
				if step.load {
					panic("unexpected load of rows")
				}
				place = cPlace{kind: checker.RowsPlace, designator: designator.String()}
				if base.Kind() == checker.MapKind {
					place.rowMember = n.Name.Text
				}
				continue
			}
			if info.Swizzle != "" {
				if place.kind == checker.ColumnElementPlace {
					reset(cLvalue(g.swizzleColumns(at, place, info.Type, info.Swizzle)))
					continue
				}
				receiver := designator.String()
				if baseInfo.Place.IsPlace() {
					receiver = g.storage(at, base, receiver)
				}
				temp := g.swizzleCode(at, info.Type, receiver, info.Swizzle)
				reset(cLvalue(temp))
				continue
			}
			// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind ArenaKind UnionKind DistinctKind OptionKind ResultKind HandleKind PoolKind MapKind ResourceKind parameterKind LaneKind
			switch base.Kind() {
			case checker.ArrayKind:
				designator.Reset()
				fmt.Fprintf(&designator, "(int64_t)%d", base.Length())
				place.wrapper = ""
			case checker.StringKind, checker.SliceKind, checker.ListKind:
				if baseInfo.Place == checker.RowsPlace {
					_, length := place.rowsView()
					designator.Reset()
					designator.WriteString(length)
				} else {
					designator.WriteString(".len")
				}
			case checker.StructKind:
				if place.kind == checker.ColumnElementPlace {
					reset(g.columnMember(place, info.Member))
					pin = columnCalls || address != ""
				} else {
					designator.WriteString(".")
					name, _ := g.program.Field(base, info.Member)
					designator.WriteString(g.fieldName(base, name))
					place.wrapper = g.arrayWrapper(info.Type)
				}
			default:
				panic("unexpected field receiver type")
			}
		case *ast.Index:
			at = n.Open
			calls := g.calls
			if column := g.indexCode(n, &designator, place); column.kind == checker.ColumnElementPlace {
				reset(column)
				columnCalls = calls != g.calls
			} else {
				pin = calls != g.calls || address != ""
				place.wrapper = g.arrayWrapper(g.body.Expression(n).Type)
			}
		default:
			panic("unexpected postfix syntax")
		}
		// Fold later indexed accesses into the same pointer after the first call.
		// For columns this can only happen after a field has selected storage.
		if pin && !step.load && i > lastIndex && lastIndex >= 0 {
			g.indexAddress(step.node, at, mode, &designator, &address)
		}
		if place.kind == checker.ColumnElementPlace {
			if i == 0 {
				// The indices are already evaluated and the backing storage
				// is fixed. Read a volatile pinned address once for a helper;
				// for a small row, a variable for it can cost more than the row.
				if address != "" && place.sequence.Elem().Size() > maxInlineRow {
					place = g.holdColumnBase(at, place, mode)
				}
				if step.load {
					return cLvalue(g.loadColumnElement(at, place))
				}
				return place
			}
			continue
		}
		place.kind, place.designator = checker.OrdinaryPlace, designator.String()
		if step.load {
			info := g.body.Expression(step.node)
			reset(cLvalue(g.loadPlace(at, info.Type, place)))
		}
	}
	return place
}

// Keep only the address of the checked element across the next index.
// Taking its address reads no element, even through a ref or a list.
func (g *generator) indexAddress(n ast.Expr, at lexer.Position, mode lexer.Kind, d *strings.Builder, address *string) {
	typ := g.paramType(mode, g.body.Expression(n).Type)
	// Clang can defer even typed address calculations past calls, spilling
	// each small result in a full register slot (14.7). Reuse one volatile
	// slot per live place. The pointed-to data stays ordinary.
	if *address == "" {
		if mode == "ref" {
			*address = fmt.Sprintf("chd_ref[%d]", g.live.ref)
			g.live.ref++
			g.peak.ref = max(g.peak.ref, g.live.ref)
		} else {
			*address = fmt.Sprintf("chd_mut[%d]", g.live.mut)
			g.live.mut++
			g.peak.mut = max(g.peak.mut, g.live.mut)
		}
	}
	g.emit(at, "%s", cLvalue(*address).store(cLvalue(d.String()).address()))
	d.Reset()
	fmt.Fprintf(d, "(*(%s)%s)", typ, *address)
}

func (g *generator) indexCode(n *ast.Index, designator *strings.Builder, place cPlace) cPlace {
	i := g.operand(n.Index, true)
	baseInfo := g.body.Expression(n.Base)
	base := baseInfo.Type
	check := g.body.Checks(n.Open)&checker.BoundsCheck != 0 && !g.uncheckedIndices[n.Open]
	if check && base.Kind() == checker.ArrayKind && base.Length() == 0 {
		g.emit(n.Open, "chd_stop(\"R0201\", %d, %d, chd_oob);", g.stopLine(n.Open), n.Open.Column)
		if base.Columns() {
			return cPlace{kind: checker.ColumnElementPlace, sequence: base, index: i}
		}
		// Supply a designator for subsequent dead C without accessing a
		// member absent from the zero-length representation.
		designator.Reset()
		fmt.Fprintf(designator, "(*(%s *)0)", g.elementType(g.body.Expression(n).Type))
		return cPlace{}
	}
	var length, elements string
	// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind StructKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind ResourceKind parameterKind
	switch base.Kind() {
	case checker.LaneKind:
		length, elements = strconv.FormatInt(base.Length(), 10), ".e["
	case checker.ArrayKind:
		length, elements = strconv.FormatInt(base.Length(), 10), ".e["
		if place.wrapper != "" {
			elements = "["
		}
	case checker.StringKind, checker.SliceKind, checker.ListKind:
		if check {
			length = designator.String() + ".len"
		}
		elements = ".p["
		if baseInfo.Place == checker.RowsPlace {
			data, _ := place.rowsView()
			designator.Reset()
			designator.WriteString(data)
			elements = "["
		}
	default:
		panic("unexpected index receiver type")
	}
	if check {
		sign := 1
		if g.body.Expression(n.Index).Type.Unsigned() {
			sign = 0
		}
		g.emit(n.Open, "CHD_INDEX(%s, %s, %d, %d, %d);", i, length, sign, g.stopLine(n.Open), n.Open.Column)
	}
	if base.Columns() {
		return cPlace{kind: checker.ColumnElementPlace, designator: designator.String(), sequence: base, index: i}
	}
	designator.WriteString(elements)
	designator.WriteString(i)
	designator.WriteByte(']')
	if base.Mask() {
		designator.WriteString(" != 0")
	}
	return cPlace{}
}

func (g *generator) checkedArithmetic(t checker.Type, at lexer.Position, op, a, b string) string {
	r := g.storage(at, t, "")
	g.emit(at, "CHD_%s(%s, %s, %s, %d, %d);", op, a, b, r, g.stopLine(at), at.Column)
	return r
}

func (g *generator) binaryCode(op lexer.Token, t, right checker.Type, a, b string) string {
	if t.Kind() == checker.LaneKind {
		return g.laneOperator(op, t, a, b)
	}
	if t.VectorWidth() != 0 {
		return g.vectorOperator(op, t, a, b, true, right.VectorWidth() != 0)
	}
	if right.VectorWidth() != 0 {
		return g.vectorOperator(op, right, a, b, false, true)
	}
	t = t.Underlying()
	at := op.Position
	switch op.Kind {
	case "+", "-", "*":
		if t.Kind() == checker.IntegerKind && g.body.Checks(at)&checker.OverflowCheck != 0 {
			arithmeticOp := map[lexer.Kind]string{"+": "ADD", "-": "SUB", "*": "MUL"}[op.Kind]
			return g.checkedArithmetic(t, at, arithmeticOp, a, b)
		}
	case "/", "%":
		if t.Kind() != checker.IntegerKind {
			break
		}
		checks := g.body.Checks(at)
		if checks&checker.ZeroCheck != 0 {
			g.guard(b+" == 0", "R0102", at, "division by zero")
		}
		if checks&checker.OverflowCheck != 0 {
			g.guardOverflow(fmt.Sprintf("%s == INT%d_MIN && %s == -1", a, t.Bits(), b), at)
		}
	case "<<", ">>":
		return g.shiftCode(t, at, a, b, op.Kind == ">>")
	case "&", "|", "^":
		return g.storage(at, t, fmt.Sprintf("(%s)(%s %s %s)", g.cType(t), a, op.Kind, b))
	case "==", "!=", "<", "<=", ">", ">=":
		if t.Kind() == checker.HandleKind {
			equal := fmt.Sprintf("chd_handle_equal(%s, %s)", a, b)
			if op.Kind == "!=" {
				equal = "!" + equal
			}
			return g.storage(at, checker.BoolType(), equal)
		}
		if a == b {
			// A direct self-comparison can trigger -Wtautological-compare.
			b = g.storage(at, t, b)
		}
		return g.storage(at, checker.BoolType(), fmt.Sprintf("%s %s %s", a, op.Kind, b))
	default:
		panic("unexpected binary operator")
	}
	return g.storage(at, t, fmt.Sprintf("%s %s %s", a, op.Kind, b))
}

func (g *generator) shiftCode(t checker.Type, at lexer.Position, a, b string, right bool) string {
	t = t.Underlying()
	checks := g.body.Checks(at)
	if checks&checker.ShiftCheck != 0 {
		g.guard(fmt.Sprintf("%s >= %d", b, t.Bits()), "R0103", at, "shift amount out of range")
	}
	if right {
		return g.storage(at, t, fmt.Sprintf("%s >> (int)%s", a, b))
	}
	r := g.storage(at, t, fmt.Sprintf("(%s)((uint64_t)%s << (int)%s)", g.cType(t), a, b))
	if checks&checker.OverflowCheck != 0 {
		cond := fmt.Sprintf("(%s >> (int)%s) != %s", r, b, a)
		if t.Unsigned() {
			cond = fmt.Sprintf("%s > 0 && ((uint64_t)%s >> (%d - (int)%s)) != 0", b, a, t.Bits(), b)
		}
		g.guardOverflow(cond, at)
	}
	return r
}

func (g *generator) conversion(to, from checker.Type, at lexer.Position, a string) string {
	if to.Kind() != checker.IntegerKind || g.body.Checks(at)&checker.ConversionCheck == 0 {
		return g.storage(at, to, fmt.Sprintf("(%s)%s", g.cType(to), a))
	}
	if from.Kind() == checker.FloatKind {
		trunc := "trunc"
		if from.Bits() == 32 {
			trunc = "truncf"
		}
		a = g.storage(at, from, fmt.Sprintf("__builtin_%s(%s)", trunc, a))
		lo, hi := "0.0", fmt.Sprintf("0x1p%d", to.Bits())
		if !to.Unsigned() {
			hi = fmt.Sprintf("0x1p%d", to.Bits()-1)
			lo = "-" + hi
		}
		if from.Bits() == 32 {
			lo += "f"
			hi += "f"
		}
		g.guard(fmt.Sprintf("__builtin_isnan(%s) || !(%s <= %s && %s < %s)", a, lo, a, a, hi),
			"R0104", at, "conversion out of range")
	} else {
		low, high := checker.IntegerConversionLimits(to, from)
		if low && to.Unsigned() {
			g.guard(a+" < 0", "R0104", at, "conversion out of range")
		} else if low {
			g.guard(fmt.Sprintf("%s < INT%d_MIN", a, to.Bits()), "R0104", at, "conversion out of range")
		}
		if high {
			limit := fmt.Sprintf("INT%d_MAX", to.Bits())
			if to.Unsigned() {
				limit = fmt.Sprintf("UINT%d_MAX", to.Bits())
			}
			// Keep signed negative values on the signed side of the comparison
			// unless a preceding check has already ruled them out.
			lhs := a
			if from.Unsigned() || to.Unsigned() {
				lhs = "(uint64_t)" + a
			}
			g.guard(fmt.Sprintf("%s > %s", lhs, limit), "R0104", at, "conversion out of range")
		}
	}
	return g.storage(at, to, fmt.Sprintf("(%s)%s", g.cType(to), a))
}

func (g *generator) callCode(n *ast.Call, t checker.Type) string {
	at, name := n.Callee.Position, n.Callee.Text
	target := g.body.Call(n)
	// exhaustiveness: omit *Binding *Struct *Union *Import *Resource
	switch d := target.Decl.(type) {
	case *ast.Function:
		body := target.SpecializedBody()
		if body == nil {
			body = g.program.Body(d)
		}
		return g.userCall(g.functionNames(d.Name, body.UseNumber()), d.Params, body.Resolve, t, at, n.Args, false)
	case *ast.Extern:
		return g.userCall(g.functionNames(d.Name, 0), d.Params, g.program.Resolve, t, at, n.Args, true)
	case nil, *ast.Distinct:
		// Builtin or conversion.
	default:
		panic("unexpected callee declaration")
	}
	b := target.Builtin
	args := make([]string, len(n.Args))
	for i, e := range n.Args {
		info := g.body.Expression(e.Value)
		mode, want := g.program.BuiltinParam(b, i, info.Type)
		if (mode != "") != info.Borrowed || (mode == "mut") != (e.Mut.Line != 0) {
			panic(fmt.Sprintf("%s argument %d: borrow does not match builtin parameter mode", name, i+1))
		}
		if mode == "" {
			switch b.Op {
			case builtin.Shift:
				args[i] = g.operand(e.Value, false)
			case builtin.Checked:
				args[i] = g.operand(e.Value, b.Operator != "div" && b.Operator != "rem")
			case builtin.Wrapping, builtin.Negate:
				// With two constant operands GCC folds the narrowed operation and
				// can warn about overflow: for products in either build mode, and
				// for sums and differences with --sanitize. wrapping_neg subtracts
				// from a constant 0 and follows the same rule.
				args[i] = g.operand(e.Value, i != 0)
			case builtin.Saturating, builtin.Print, builtin.Assert:
				args[i] = g.operand(e.Value, true)
			default:
				args[i] = g.expression(e.Value)
			}
			continue
		}
		args[i] = g.borrow(e.Value, mode, want)
	}
	if target.Conversion != (checker.Type{}) {
		from := g.body.Expression(n.Args[0].Value).Type
		if t.Kind() == checker.DistinctKind || from.Kind() == checker.DistinctKind {
			return args[0]
		}
		return g.conversion(t, from, at, args[0])
	}
	switch b.Op {
	case builtin.Dot:
		return g.dotCode(at, t, g.body.Expression(n.Args[0].Value).Type, args[0], args[1])
	case builtin.Cross:
		return g.crossCode(at, t, args[0], args[1])
	case builtin.Sqrt:
		if t.Kind() == checker.LaneKind {
			return g.laneResult(at, t, func(i string) string { return "__builtin_sqrtf(" + lane(args[0], i) + ")" })
		}
		name := "sqrt"
		if t.Bits() == 32 {
			name = "sqrtf"
		}
		return g.storage(at, t, fmt.Sprintf("__builtin_%s(%s)", name, args[0]))
	case builtin.Tagged:
		return g.caseCode(at, t, int(b.Tag), args[0])
	case builtin.OptionOr:
		r := g.storage(at, t, "")
		result := cLvalue(r)
		tag := result.member("tag")
		option := cLvalue(args[0])
		g.emit(at, "%s", tag.store("!"+option.member("tag").load()))
		g.emit(at, "if (%s) %s else %s", tag.load(), result.member("u.e1").store(args[1]),
			result.member("u.e0").store(option.member("u.e1").load()))
		return r
	case builtin.Checked:
		return g.checkedOption(at, t, b.Operator, args[0], args[1])
	case builtin.Saturating:
		return g.saturating(at, t.Underlying(), b.Operator, args[0], args[1])
	case builtin.Print:
		argType := g.body.Expression(n.Args[0].Value).Type
		if argType.Kind() == checker.StringKind {
			g.emit(at, "chd_print_str(%s);", args[0])
		} else {
			g.emit(at, "chd_print_%s(%s);", argType.PrimitiveName(), args[0])
		}
	case builtin.IsUTF8:
		return g.storage(at, t, fmt.Sprintf("chd_is_utf8(%s.p, %s.len)", args[0], args[0]))
	case builtin.AllocatePool, builtin.PoolElement, builtin.Get, builtin.PoolSet, builtin.Remove, builtin.PoolIndex:
		if g.body.Expression(n.Args[0].Value).Type.Kind() == checker.MapKind {
			return g.mapCall(n, b.Op, t, args)
		}
		return g.poolCall(n, b, t, args)
	case builtin.AllocateMap, builtin.MapPut:
		return g.mapCall(n, b.Op, t, args)
	case builtin.AllocateZeroed, builtin.AllocateFilled, builtin.AllocateList:
		return g.allocationCode(at, b, t, args)
	case builtin.CopyString:
		bytes := args[1]
		p := g.temp()
		g.emit(at, "uint8_t *%s = chd_copy_string(%s, %s.p, %s.len, %d, %d);",
			p, args[0], bytes, bytes, g.stopLine(at), at.Column)
		return g.viewHeader(at, t, p, bytes+".len")
	case builtin.Append:
		list := args[0]
		g.guard(fmt.Sprintf("%s->len == %s->cap", list, list), "R0504", at, "list is full")
		elem := g.body.Expression(n.Args[0].Value).Type.Elem()
		element := g.elementPlace(fmt.Sprintf("%s->p[%s->len]", list, list), elem)
		g.emit(at, "%s", element.copyFrom(cLvalue(args[1])))
		g.emit(at, "++%s->len;", list)
	case builtin.Clear:
		if g.body.Expression(n.Args[0].Value).Type.Kind() == checker.MapKind {
			return g.mapCall(n, b.Op, t, args)
		}
		g.emit(at, "%s", cLvalue(args[0]+"->len").store("0"))
	case builtin.Assert:
		g.guard("!"+args[0], "R0301", at, "assertion failed")
	case builtin.LaneLoad, builtin.LaneStore:
		index := g.body.Expression(n.Args[1].Value).Type
		return g.laneTransfer(at, b, index.Unsigned(), t, args)
	case builtin.MaskReduce:
		return g.maskReduce(at, t, g.body.Expression(n.Args[0].Value).Type.Length(), b.Operator, args[0])
	case builtin.Select:
		if g.body.Expression(n.Args[0].Value).Type.Mask() {
			return g.laneGroups(at, t, true, "", args[1], args[2], args[0])
		}
		return g.storage(at, t, fmt.Sprintf("%s ? %s : %s", args[0], args[1], args[2]))
	case builtin.Copy:
		// The operand's materialization is the copy's result temporary.
		return args[0]
	case builtin.Zeroed:
		return g.zeroed(at, t)
	case builtin.Filled:
		if t.Kind() == checker.LaneKind {
			value := args[0]
			if t.Mask() {
				value = "-(int32_t)" + value
			}
			return g.laneResult(at, t, func(string) string { return value })
		}
		if t.Length() == 0 {
			return g.zeroed(at, t)
		}
		r := g.storage(at, t, "")
		if t.Columns() {
			g.fillColumns(at, t, r, args[0])
			return r
		}
		i := g.temp()
		element := g.elementPlace(fmt.Sprintf("%s.e[%s]", r, i), t.Elem())
		g.emit(at, "for (uint64_t %s = 0; %s < %d; ++%s) %s", i, i, t.Length(), i, element.copyFrom(cLvalue(args[0])))
		return r
	case builtin.Clock:
		g.calls++
		if g.Hash != "" {
			return g.storage(at, t, fmt.Sprintf("chd_trace_clock(%d, %d)", g.stopLine(at), at.Column))
		}
		return g.storage(at, t, "chd_clock_ns()")
	case builtin.Negate:
		return g.storage(at, t, fmt.Sprintf("(%s)(UINT64_C(0) - (uint64_t)%s)", g.cType(t), args[0]))
	case builtin.Wrapping:
		return g.storage(at, t, fmt.Sprintf("(%s)((uint64_t)%s %s (uint64_t)%s)", g.cType(t), args[0], b.Operator, args[1]))
	case builtin.Shift:
		return g.shiftCode(t, at, args[0], args[1], false)
	default:
		panic("unexpected builtin: " + name)
	}
	return ""
}

func (g *generator) zeroed(at lexer.Position, t checker.Type) string {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind MapKind ResourceKind parameterKind
	switch t.Kind() {
	case checker.BoolKind:
		return g.storage(at, t, "false")
	case checker.FloatKind:
		return g.storage(at, t, "0.0")
	case checker.IntegerKind:
		return g.storage(at, t, "0")
	case checker.ArrayKind, checker.StructKind, checker.UnionKind, checker.OptionKind, checker.ResultKind, checker.HandleKind, checker.LaneKind:
		r := g.storage(at, t, "")
		g.emit(at, "__builtin_memset(%s, 0, sizeof %s);", cLvalue(r).address(), r)
		return r
	default:
		panic("unexpected zeroed type")
	}
}

// Construct headers by assignment so they fit even in the deepest block.
func (g *generator) viewHeader(at lexer.Position, t checker.Type, p, length string) string {
	r := g.storage(at, t, "")
	header := cLvalue(r)
	g.emit(at, "%s %s", header.member("p").store(p), header.member("len").store(length))
	return r
}

func (g *generator) allocationCode(at lexer.Position, b builtin.Function, t checker.Type, args []string) string {
	if t.Columns() {
		return g.allocateColumns(at, t, b.Op == builtin.AllocateZeroed, args)
	}
	g.cType(t.Elem())
	p, element, n := g.temp(), g.elementType(t.Elem()), args[1]
	alloc := "chd_alloc"
	if b.Op == builtin.AllocateZeroed {
		alloc = "chd_alloc_zeroed"
	}
	g.emit(at, "%s *%s = %s(%s, %s, sizeof(%s), _Alignof(%s), %d, %d);",
		element, p, alloc, args[0], n, element, element, g.stopLine(at), at.Column)
	switch b.Op {
	case builtin.AllocateList:
		r := g.viewHeader(at, t, p, "0")
		g.emit(at, "%s", cLvalue(r).member("cap").store(n))
		return r
	case builtin.AllocateFilled:
		// A successful allocation fits the arena budget. Keep the loop signed
		// and give C that narrower bound even if it lowers the loop to memset.
		i := g.temp()
		element := g.elementPlace(p+"["+i+"]", t.Elem())
		g.emit(at, "for (int32_t %s = 0; %s < (int32_t)%s; ++%s) %s", i, i, n, i, element.copyFrom(cLvalue(args[2])))
	case builtin.AllocateZeroed:
	default:
		panic("unexpected allocation builtin")
	}
	return g.viewHeader(at, t, p, n)
}

func (g *generator) borrow(e ast.Expr, mode lexer.Kind, want checker.Type) string {
	// All paths materialize the pointer or view before the next argument.
	live := g.live
	defer func() { g.live = live }()
	info := g.body.Expression(e)
	at := e.Position()
	if info.Place == checker.ColumnPlace {
		return g.borrowColumn(at, checker.Ungroup(e).(*ast.Field), info.Member, mode, want)
	}
	if info.Place == checker.RowsPlace {
		rows := g.access(e, mode)
		data, length := rows.rowsView()
		return g.viewHeader(at, want, data, length)
	}
	var base cPlace
	if info.Place.IsPlace() {
		base = g.access(e, mode)
	} else {
		base = cLvalue(g.expression(e))
	}
	switch {
	case pointerParam(mode, want):
		p := g.temp()
		typ := g.paramType(mode, want)
		arg := g.elementAddress(want, base, mode == "ref")
		g.emit(at, "%s %s = %s;", typ, p, arg)
		return p
	case want.Columns() && want.Kind() == checker.SliceKind && info.Type.Kind() == checker.ArrayKind:
		p := "0"
		if info.Type.Length() != 0 {
			p = "(unsigned char *)(void *)" + base.address()
		}
		return g.viewHeader(at, want, p, strconv.FormatInt(info.Type.Length(), 10))
	case want.Kind() == checker.SliceKind && info.Type.Kind() == checker.ArrayKind:
		p := "0"
		if info.Type.Length() != 0 {
			p = cLvalue(base.array().lvalue() + "[0]").address()
			if mode == "ref" {
				// A read-only slice can view an array that is const in C.
				p = fmt.Sprintf("(%s *)%s", g.elementType(want.Elem()), p)
			}
		}
		return g.viewHeader(at, want, p, strconv.FormatInt(info.Type.Length(), 10))
	case want.Kind() == checker.SliceKind && info.Type.Kind() == checker.ListKind:
		return g.viewHeader(at, want, base.member("p").load(), base.member("len").load())
	default:
		if info.Place.IsPlace() {
			return g.storage(at, want, base.load())
		}
		return base.load()
	}
}

// Keep the original frame layout for ordinary functions. Reuse parameter
// structs after the first calls to bound the cost of compiling long bodies.
const dedicatedParameterCalls = 64

func (g *generator) userCall(names functionNames, parameters []ast.Member, resolve func(ast.Type) checker.Type, t checker.Type, at lexer.Position, args []ast.Argument, external bool) string {
	g.calls++
	g.userCalls++
	// Decide before recursing into arguments, which count as calls too.
	shared := g.userCalls > dedicatedParameterCalls
	var slots *parameterSlots
	var arg string
	if len(args) != 0 {
		// Store each argument immediately so earlier results need no
		// spill slots alongside the parameter struct (14.7, 19.2).
		var params string
		if !shared {
			params = g.temp()
			g.emit(at, "%s %s;", names.params, params)
		}
		for i, a := range args {
			param := &parameters[i]
			var value string
			if param.Mode.Kind == "" || param.Mode.Kind == "move" || resolve(param.Type).Kind() == checker.ResourceKind {
				value = g.operand(a.Value, true)
			} else {
				value = g.borrow(a.Value, param.Mode.Kind, resolve(param.Type))
			}
			if shared && i == 0 {
				// The struct is live from its first store through the call.
				// A call in the first argument can still use this slot.
				// Propagation abandons the pending call before running defers.
				if g.callSlots == nil {
					g.callSlots = make(map[string]*parameterSlots)
				}
				slots = g.callSlots[names.params]
				if slots == nil {
					slots = &parameterSlots{}
					g.callSlots[names.params] = slots
				}
				if slots.live == len(slots.names) {
					slots.names = append(slots.names, g.temp())
				}
				params = slots.names[slots.live]
				slots.live++
			}
			g.emit(at, "%s", cLvalue(params).member(user(param.Name.Text)).store(value))
		}
		arg = cLvalue(params).address()
	}
	cost := names.cost
	if external && g.Replay {
		g.emit(at, "chd_location(%d, %d);", g.stopLine(at), at.Column)
	}
	counter := "chd_used"
	if !external {
		g.callees = append(g.callees, names.symbol)
		if shared {
			// At -O0 on ARM64, Clang can spill the global's address
			// once per call. The alias bounds those spills with one
			// local pointer, which optimization folds away.
			g.stackCounterAlias = true
			counter = "*chd_used_ptr"
		}
		g.guard(counter+" + "+cost+" > CHD_BUDGET", "R0401", at, "stack budget exceeded")
		g.emit(at, "%s += %s;", counter, cost)
	}
	call := fmt.Sprintf("%s(%s)", names.symbol, arg)
	var r string
	if t == (checker.Type{}) {
		g.emit(at, "%s;", call)
	} else {
		r = g.storage(at, t, call)
	}
	if slots != nil {
		slots.live--
	}
	if !external {
		g.emit(at, "%s -= %s;", counter, cost)
	}
	return r
}

// The destination width of the overflow builtin is the operand width,
// including for types that C would promote before the operation.
func (g *generator) checkedOption(at lexer.Position, option checker.Type, op, a, b string) string {
	t := option.Elem().Underlying()
	r := g.storage(at, option, "")
	tag := cLvalue(r).member("tag")
	var value string
	switch op {
	case "add", "sub", "mul":
		value = g.storage(at, t, "")
		test := fmt.Sprintf("!__builtin_%s_overflow(%s, %s, %s)", op, a, b, cLvalue(value).address())
		g.emit(at, "%s", tag.store(test))
	case "div", "rem":
		valid := b + " != 0"
		if !t.Unsigned() {
			valid += fmt.Sprintf(" && !(%s == INT%d_MIN && %s == -1)", a, t.Bits(), b)
		}
		g.emit(at, "%s", tag.store(valid))
		operator := "/"
		if op == "rem" {
			operator = "%"
		}
		value = a + " " + operator + " " + b
	default:
		panic("unexpected checked operation")
	}
	g.emit(at, "if (%s) %s", tag.load(), cLvalue(r).member("u.e1").store(value))
	return r
}

func (g *generator) saturating(at lexer.Position, t checker.Type, op, a, b string) string {
	r := g.storage(at, t, "")
	limit := "0"
	if !t.Unsigned() {
		negative := a + " < 0"
		if op == "mul" {
			negative = fmt.Sprintf("(%s < 0) != (%s < 0)", a, b)
		}
		limit = fmt.Sprintf("%s ? INT%d_MIN : INT%d_MAX", negative, t.Bits(), t.Bits())
	} else if op != "sub" {
		limit = fmt.Sprintf("UINT%d_MAX", t.Bits())
	}
	result := cLvalue(r)
	g.emit(at, "if (__builtin_%s_overflow(%s, %s, %s)) %s", op, a, b, result.address(), result.store(limit))
	return r
}
