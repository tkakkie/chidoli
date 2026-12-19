package check

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (g *cGenerator) expression(e ast.Expr) string {
	e = ungroup(e)
	info := g.info(e)
	t := info.typ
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
		return g.caseCode(at, t, n.Case.Text, payload)
	case *ast.Name:
		if n.Token.Text == "None" {
			return g.caseCode(at, t, "None", "")
		}
		return g.storage(at, t, g.nameAccess(n))
	case *ast.Index, *ast.Field:
		live := g.live
		value := g.postfix(n, "")
		g.live = live // The load is now in a temporary.
		return value
	case *ast.Literal:
		return g.literal(at, t, n.Token, info.number)
	case *ast.Unary:
		if foldedLiteral(n) != nil {
			return g.storage(at, t, g.scalar(t, info.number))
		}
		a := g.expression(n.Value)
		switch n.Op.Kind {
		case "not":
			return g.storage(at, t, "!"+a)
		case "~":
			return g.storage(at, t, fmt.Sprintf("(%s)(~(uint64_t)%s)", g.cType(t), a))
		case "-":
			if g.program.checks[at]&overflowCheck != 0 {
				return g.checkedArithmetic(t, at, "sub", "0", a)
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
			left = ungroup(n.Left)
			child, ok := left.(*ast.Binary)
			if !ok {
				break
			}
			n = child
		}
		a := g.expression(left)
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
			g.emit(elem.Position(), "%s.e[%d] = %s;", r, i, g.expression(elem))
		}
		return r
	case *ast.StructLiteral:
		r := g.storage(at, t, "")
		for _, field := range n.Fields {
			g.emit(field.Position(), "%s.%s = %s;", r, user(field.Name.Text), g.expression(field.Value))
		}
		return r
	default:
		panic("unexpected expression syntax")
	}
}

func (g *cGenerator) binaryExprCode(n *ast.Binary, a string) string {
	if n.Op.Kind == "and" || n.Op.Kind == "or" {
		at := n.Op.Position
		r := g.storage(at, g.info(n).typ, a)
		test, end := r, g.temp()
		if n.Op.Kind == "and" {
			test = "!" + test
		}
		g.emit(at, "if (%s) goto %s;", test, end)
		g.emit(at, "%s = %s;", r, g.expression(n.Right))
		g.emit(at, "%s: ;", end)
		return r
	}
	b := g.expression(n.Right)
	return g.binaryCode(n.Op, g.info(n.Left).typ, a, b)
}

func (g *cGenerator) literal(at lexer.Position, t *checkedType, token lexer.Token, bits uint64) string {
	switch token.Kind {
	case "true", "false":
		return g.storage(at, t, token.Text)
	case lexer.Integer, lexer.Float:
		return g.storage(at, t, g.scalar(t, bits))
	case lexer.String:
		data := "NULL"
		if len(token.Value) != 0 {
			data = g.temp()
			g.emit(at, "static const uint8_t %s[%d] = %s;", data, len(token.Value), cString(string(token.Value)))
		}
		return g.viewHeader(at, t, data, strconv.Itoa(len(token.Value)))
	default:
		panic("unexpected literal token")
	}
}

// access emits a C designator. Each index is evaluated and checked once.
// When the receiver is already a place, forming the designator reads no value.
// The caller restores g.live only after emitting the last use of the designator.
func (g *cGenerator) access(e ast.Expr, mode lexer.Kind) string {
	e = ungroup(e)
	if n, ok := e.(*ast.Name); ok {
		return g.nameAccess(n)
	}
	return g.postfix(e, mode)
}

func (g *cGenerator) nameAccess(n *ast.Name) string {
	if access := g.paramAccess[n.Token.Text]; access != "" {
		return access
	}
	return user(n.Token.Text)
}

// Each step either extends a designator or loads a value from it. Keep the
// designator in a builder so extending a deep place does not copy its prefix.
func (g *cGenerator) postfix(e ast.Expr, mode lexer.Kind) string {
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
descend:
	for {
		e = ungroup(e)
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
				designator.WriteString(g.nameAccess(n.(*ast.Name)))
			}
			break descend
		default:
			panic("unexpected expression syntax")
		}
		stack = append(stack, step{e, load})
		e, load = base, !g.info(base).place
	}
	for i := len(stack) - 1; i >= 0; i-- {
		step := stack[i]
		var at lexer.Position
		// exhaustiveness: omit *ArrayLiteral *Binary *Call *Group *Literal *Name
		// exhaustiveness: omit *StructLiteral *Unary
		// exhaustiveness: omit *CaseValue *Propagate
		switch n := step.node.(type) {
		case *ast.Field:
			at = n.Dot
			base := g.info(n.Base).typ
			// exhaustiveness: omit unknownKind boolKind integerKind floatKind arenaKind unionKind distinctKind optionKind resultKind
			switch base.kind {
			case arrayKind:
				designator.Reset()
				fmt.Fprintf(&designator, "(int64_t)%d", base.length)
			case stringKind, sliceKind, listKind:
				designator.WriteString(".len")
			case structKind:
				designator.WriteString(".")
				designator.WriteString(user(n.Name.Text))
			default:
				panic("unexpected field receiver type")
			}
		case *ast.Index:
			at = n.Open
			calls := g.calls
			g.indexCode(n, &designator)
			// After the first call, fold each later index into the same pointer.
			if !step.load && i > lastIndex && (calls != g.calls || address != "") {
				g.indexAddress(n, mode, &designator, &address)
			}
		default:
			panic("unexpected postfix syntax")
		}
		if step.load {
			temp := g.storage(at, g.info(step.node).typ, designator.String())
			if i == 0 {
				return temp
			}
			designator.Reset()
			designator.WriteString(temp)
		}
	}
	return designator.String()
}

// Keep only the address of the checked element across the next index.
// Taking its address reads no element, even through a ref or a list.
func (g *cGenerator) indexAddress(n *ast.Index, mode lexer.Kind, d *strings.Builder, address *string) {
	typ := g.paramType(mode, g.info(n).typ)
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
	g.emit(n.Open, "%s = &%s;", *address, d.String())
	d.Reset()
	fmt.Fprintf(d, "(*(%s)%s)", typ, *address)
}

func (g *cGenerator) indexCode(n *ast.Index, designator *strings.Builder) {
	i := g.expression(n.Index)
	base := g.info(n.Base).typ
	check := g.program.checks[n.Open]&boundsCheck != 0
	if check && base.array() && base.length == 0 {
		g.stop("R0201", n.Open, "index out of bounds")
		// Supply a designator for subsequent dead C without accessing a
		// member absent from the zero-length representation.
		designator.Reset()
		fmt.Fprintf(designator, "(*(%s *)0)", g.cType(g.info(n).typ))
		return
	}
	if check && !g.info(n.Index).typ.unsigned {
		g.guard(i+" < 0", "R0201", n.Open, "index out of bounds")
	}
	var length, elements string
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arenaKind unionKind distinctKind optionKind resultKind
	switch base.kind {
	case arrayKind:
		length, elements = strconv.FormatInt(base.length, 10), ".e["
	case stringKind, sliceKind, listKind:
		elements = ".p["
		if check {
			length = "(uint64_t)" + designator.String() + ".len"
		}
	default:
		panic("unexpected index receiver type")
	}
	if check {
		g.guard(fmt.Sprintf("(uint64_t)%s >= %s", i, length), "R0201", n.Open, "index out of bounds")
	}
	designator.WriteString(elements)
	designator.WriteString(i)
	designator.WriteByte(']')
}

func (g *cGenerator) checkedArithmetic(t *checkedType, at lexer.Position, op, a, b string) string {
	r := g.storage(at, t, "")
	g.guard(fmt.Sprintf("__builtin_%s_overflow(%s, %s, &%s)", op, a, b, r),
		"R0101", at, "integer overflow")
	return r
}

func (g *cGenerator) binaryCode(op lexer.Token, t *checkedType, a, b string) string {
	t = t.underlying()
	at := op.Position
	switch op.Kind {
	case "+", "-", "*":
		if g.program.checks[at]&overflowCheck != 0 {
			arithmeticOp := map[lexer.Kind]string{"+": "add", "-": "sub", "*": "mul"}[op.Kind]
			return g.checkedArithmetic(t, at, arithmeticOp, a, b)
		}
	case "/", "%":
		checks := g.program.checks[at]
		if checks&zeroCheck != 0 {
			g.guard(b+" == 0", "R0102", at, "division by zero")
		}
		if checks&overflowCheck != 0 {
			g.guard(fmt.Sprintf("%s == INT%d_MIN && %s == -1", a, t.bits, b), "R0101", at, "integer overflow")
		}
	case "<<", ">>":
		return g.shiftCode(t, at, a, b, op.Kind == ">>")
	case "&", "|", "^":
		return g.storage(at, t, fmt.Sprintf("(%s)(%s %s %s)", g.cType(t), a, op.Kind, b))
	case "==", "!=", "<", "<=", ">", ">=":
		return g.storage(at, primitives["bool"], fmt.Sprintf("%s %s %s", a, op.Kind, b))
	default:
		panic("unexpected binary operator")
	}
	return g.storage(at, t, fmt.Sprintf("%s %s %s", a, op.Kind, b))
}

func (g *cGenerator) shiftCode(t *checkedType, at lexer.Position, a, b string, right bool) string {
	t = t.underlying()
	checks := g.program.checks[at]
	if checks&shiftCheck != 0 {
		g.guard(fmt.Sprintf("%s >= %d", b, t.bits), "R0103", at, "shift amount out of range")
	}
	if right {
		return g.storage(at, t, fmt.Sprintf("%s >> (int)%s", a, b))
	}
	r := g.storage(at, t, fmt.Sprintf("(%s)((uint64_t)%s << (int)%s)", g.cType(t), a, b))
	if checks&overflowCheck != 0 {
		cond := fmt.Sprintf("(%s >> (int)%s) != %s", r, b, a)
		if t.unsigned {
			cond = fmt.Sprintf("%s > 0 && ((uint64_t)%s >> (%d - (int)%s)) != 0", b, a, t.bits, b)
		}
		g.guard(cond, "R0101", at, "integer overflow")
	}
	return r
}

func (g *cGenerator) conversion(to, from *checkedType, at lexer.Position, a string) string {
	if g.program.checks[at]&conversionCheck == 0 {
		return g.storage(at, to, fmt.Sprintf("(%s)%s", g.cType(to), a))
	}
	if from.kind == floatKind {
		trunc := "trunc"
		if from.bits == 32 {
			trunc = "truncf"
		}
		a = g.storage(at, from, fmt.Sprintf("%s(%s)", trunc, a))
		lo, hi := "0.0", fmt.Sprintf("0x1p%d", to.bits)
		if !to.unsigned {
			hi = fmt.Sprintf("0x1p%d", to.bits-1)
			lo = "-" + hi
		}
		if from.bits == 32 {
			lo += "f"
			hi += "f"
		}
		g.guard(fmt.Sprintf("isnan(%s) || !(%s <= %s && %s < %s)", a, lo, a, a, hi),
			"R0104", at, "conversion out of range")
	} else {
		low, high := integerConversionLimits(to, from)
		if low && to.unsigned {
			g.guard(a+" < 0", "R0104", at, "conversion out of range")
		} else if low {
			g.guard(fmt.Sprintf("%s < INT%d_MIN", a, to.bits), "R0104", at, "conversion out of range")
		}
		if high {
			limit := fmt.Sprintf("INT%d_MAX", to.bits)
			if to.unsigned {
				limit = fmt.Sprintf("UINT%d_MAX", to.bits)
			}
			// Keep signed negative values on the signed side of the comparison
			// unless a preceding check has already ruled them out.
			lhs := a
			if from.unsigned || to.unsigned {
				lhs = "(uint64_t)" + a
			}
			g.guard(fmt.Sprintf("%s > %s", lhs, limit), "R0104", at, "conversion out of range")
		}
	}
	return g.storage(at, to, fmt.Sprintf("(%s)%s", g.cType(to), a))
}

func (g *cGenerator) callCode(n *ast.Call, t *checkedType) string {
	at, name := n.Callee.Position, n.Callee.Text
	if fn, ok := g.program.names[name].(*ast.Function); ok {
		return g.userCall(fn, t, at, n.Args, false)
	}
	if ext, ok := g.program.names[name].(*ast.Extern); ok {
		return g.userCall(externalHead(ext), t, at, n.Args, true)
	}
	b := builtins[name]
	args := make([]string, len(n.Args))
	for i, e := range n.Args {
		p := b.param(i)
		if p.utf8Bytes {
			p.typ = g.program.byteSlice
		}
		info := g.info(e.Value)
		if p.mode == "" && b.borrowString && info.typ.kind == stringKind {
			p = builtinParam{mode: "ref", typ: stringType}
		}
		if (p.mode != "") != info.borrowed || (p.mode == "mut") != (e.Mut.Line != 0) {
			panic(fmt.Sprintf("%s argument %d: borrow does not match builtin parameter mode", name, i+1))
		}
		if p.mode == "" {
			args[i] = g.expression(e.Value)
			continue
		}
		if p.typ == anyList {
			p.typ = info.typ
		}
		args[i] = g.borrow(e.Value, p.mode, p.typ)
	}
	if g.program.conversionType(name) != nil {
		from := g.info(n.Args[0].Value).typ
		if t.kind == distinctKind || from.kind == distinctKind {
			return args[0]
		}
		return g.conversion(t, from, at, args[0])
	}
	switch name {
	case "Some", "Ok", "Err":
		return g.caseCode(at, t, name, args[0])
	case "ok_or":
		r := g.storage(at, t, "")
		g.emit(at, "%s.tag = !%s.tag;", r, args[0])
		g.emit(at, "if (%s.tag) %s.u.e1 = %s; else %s.u.e0 = %s.u.e1;", r, r, args[1], r, args[0])
		return r
	case "checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem":
		return g.checkedOption(at, t, strings.TrimPrefix(name, "checked_"), args[0], args[1])
	case "saturating_add", "saturating_sub", "saturating_mul":
		return g.saturating(at, t.underlying(), strings.TrimPrefix(name, "saturating_"), args[0], args[1])
	case "print":
		argType := g.info(n.Args[0].Value).typ
		if argType.kind == stringKind {
			g.emit(at, "chd_print_str(%s);", args[0])
		} else {
			g.emit(at, "chd_print_%s(%s);", primitiveName(argType), args[0])
		}
	case "is_utf8":
		return g.storage(at, t, fmt.Sprintf("chd_is_utf8(%s.p, %s.len)", args[0], args[0]))
	case "alloc_zeroed", "alloc_filled", "alloc_list":
		return g.allocationCode(at, name, t, args)
	case "copy_string":
		bytes := args[1]
		g.guard(fmt.Sprintf("!chd_is_utf8(%s.p, %s.len)", bytes, bytes), "R0505", at, "invalid UTF-8")
		count := bytes + ".len"
		p := g.allocate(at, primitives["u8"], args[0], count)
		g.emit(at, "if (%s != 0) memcpy(%s, %s.p, (size_t)%s);", count, p, bytes, count)
		return g.viewHeader(at, t, p, count)
	case "append":
		list := args[0]
		g.guard(fmt.Sprintf("%s->len == %s->cap", list, list), "R0504", at, "list is full")
		g.emit(at, "%s->p[%s->len] = %s;", list, list, args[1])
		g.emit(at, "++%s->len;", list)
	case "clear":
		g.emit(at, "%s->len = 0;", args[0])
	case "assert":
		g.guard("!"+args[0], "R0301", at, "assertion failed")
	case "select":
		return g.storage(at, t, fmt.Sprintf("%s ? %s : %s", args[0], args[1], args[2]))
	case "copy":
		// The operand's materialization is the copy's result temporary.
		return args[0]
	case "zeroed":
		return g.zeroed(at, t)
	case "filled":
		if t.length == 0 {
			return g.zeroed(at, t)
		}
		r, i := g.storage(at, t, ""), g.temp()
		g.emit(at, "for (size_t %s = 0; %s < %d; ++%s) %s.e[%s] = %s;", i, i, t.length, i, r, i, args[0])
		return r
	case "clock_ns":
		g.calls++
		if g.Hash != "" {
			return g.storage(at, t, fmt.Sprintf("chd_trace_clock(%d, %d)", at.Line, at.Column))
		}
		return g.storage(at, t, "chd_clock_ns()")
	case "wrapping_neg":
		return g.storage(at, t, fmt.Sprintf("(%s)(UINT64_C(0) - (uint64_t)%s)", g.cType(t), args[0]))
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		op := map[string]string{"wrapping_add": "+", "wrapping_sub": "-", "wrapping_mul": "*"}[name]
		return g.storage(at, t, fmt.Sprintf("(%s)((uint64_t)%s %s (uint64_t)%s)", g.cType(t), args[0], op, args[1]))
	case "wrapping_shl":
		return g.shiftCode(t, at, args[0], args[1], false)
	default:
		panic("unexpected builtin: " + name)
	}
	return ""
}

func (g *cGenerator) zeroed(at lexer.Position, t *checkedType) string {
	t = t.underlying()
	// exhaustiveness: omit unknownKind stringKind sliceKind listKind arenaKind distinctKind
	switch t.kind {
	case boolKind:
		return g.storage(at, t, "false")
	case floatKind:
		return g.storage(at, t, "0.0")
	case integerKind:
		return g.storage(at, t, "0")
	case arrayKind, structKind, unionKind, optionKind, resultKind:
		r := g.storage(at, t, "")
		g.emit(at, "memset(&%s, 0, sizeof %s);", r, r)
		return r
	default:
		panic("unexpected zeroed type")
	}
}

// Construct headers by assignment so they fit even in the deepest block.
func (g *cGenerator) viewHeader(at lexer.Position, t *checkedType, p, length string) string {
	r := g.storage(at, t, "")
	g.emit(at, "%s.p = %s; %s.len = %s;", r, p, r, length)
	return r
}

func (g *cGenerator) allocate(at lexer.Position, elem *checkedType, arena, count string) string {
	p, element := g.temp(), g.cType(elem)
	g.emit(at, "%s *%s = chd_alloc(%s, %s, sizeof(%s), _Alignof(%s), %d, %d);",
		element, p, arena, count, element, element, at.Line, at.Column)
	return p
}

func (g *cGenerator) allocationCode(at lexer.Position, name string, t *checkedType, args []string) string {
	n := args[1]
	p := g.allocate(at, t.elem, args[0], n)
	switch name {
	case "alloc_list":
		r := g.viewHeader(at, t, p, "0")
		g.emit(at, "%s.cap = %s;", r, n)
		return r
	case "alloc_zeroed":
		g.emit(at, "if (%s != 0) memset(%s, 0, (size_t)%s * sizeof(*%s));", n, p, n, p)
	case "alloc_filled":
		i := g.temp()
		g.emit(at, "for (int64_t %s = 0; %s < %s; ++%s) %s[%s] = %s;", i, i, n, i, p, i, args[2])
	default:
		panic("unexpected allocation builtin")
	}
	return g.viewHeader(at, t, p, n)
}

func (g *cGenerator) borrow(e ast.Expr, mode lexer.Kind, want *checkedType) string {
	// All paths materialize the pointer or view before the next argument.
	live := g.live
	defer func() { g.live = live }()
	info := g.info(e)
	var base string
	if info.place {
		base = g.access(e, mode)
	} else {
		base = g.expression(e)
	}
	at := e.Position()
	switch {
	case pointerParam(mode, want):
		p := g.temp()
		g.emit(at, "%s %s = &%s;", g.paramType(mode, want), p, base)
		return p
	case want.kind == sliceKind && info.typ.array():
		p := "NULL"
		if info.typ.length != 0 {
			p = "&" + base + ".e[0]"
			if mode == "ref" {
				// A read-only slice can view an array that is const in C.
				p = fmt.Sprintf("(%s *)%s", g.cType(want.elem), p)
			}
		}
		return g.viewHeader(at, want, p, strconv.FormatInt(info.typ.length, 10))
	case want.kind == sliceKind && info.typ.kind == listKind:
		return g.viewHeader(at, want, base+".p", base+".len")
	default:
		if info.place {
			return g.storage(at, want, base)
		}
		return base
	}
}

// Keep the original frame layout for ordinary functions. Reuse parameter
// structs after the first calls to bound the cost of compiling long bodies.
const dedicatedParameterCalls = 64

func (g *cGenerator) userCall(fn *ast.Function, t *checkedType, at lexer.Position, args []ast.Argument, external bool) string {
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
			g.emit(at, "%s %s;", paramsType(fn.Name.Text), params)
		}
		for i, a := range args {
			p := fn.Params[i]
			var value string
			if p.Mode.Kind == "" {
				value = g.expression(a.Value)
			} else {
				value = g.borrow(a.Value, p.Mode.Kind, g.program.types[p.Type])
			}
			if shared && i == 0 {
				// The struct is live from its first store through the call.
				// A call in the first argument can still use this slot.
				// Propagation abandons the pending call before running defers.
				slots = g.callSlots[fn.Name.Text]
				if slots == nil {
					slots = &parameterSlots{}
					g.callSlots[fn.Name.Text] = slots
				}
				if slots.live == len(slots.names) {
					slots.names = append(slots.names, g.temp())
				}
				params = slots.names[slots.live]
				slots.live++
			}
			g.emit(at, "%s.%s = %s;", params, user(p.Name.Text), value)
		}
		arg = "&" + params
	}
	cost := costName(fn)
	if external && g.Replay {
		g.emit(at, "chd_location(%d, %d);", at.Line, at.Column)
	}
	if !external {
		g.guard("chd_used + "+cost+" > CHD_BUDGET", "R0401", at, "stack budget exceeded")
		g.emit(at, "chd_used += %s;", cost)
	}
	call := fmt.Sprintf("%s(%s)", user(fn.Name.Text), arg)
	var r string
	if t == nil {
		g.emit(at, "%s;", call)
	} else {
		r = g.storage(at, t, call)
	}
	if slots != nil {
		slots.live--
	}
	if !external {
		g.emit(at, "chd_used -= %s;", cost)
	}
	return r
}

// The destination width of the overflow builtin is the operand width,
// including for types that C would promote before the operation.
func (g *cGenerator) checkedOption(at lexer.Position, option *checkedType, op, a, b string) string {
	t := option.elem.underlying()
	r := g.storage(at, option, "")
	var value string
	switch op {
	case "add", "sub", "mul":
		value = g.storage(at, t, "")
		g.emit(at, "%s.tag = !__builtin_%s_overflow(%s, %s, &%s);", r, op, a, b, value)
	case "div", "rem":
		valid := b + " != 0"
		if !t.unsigned {
			valid += fmt.Sprintf(" && !(%s == INT%d_MIN && %s == -1)", a, t.bits, b)
		}
		g.emit(at, "%s.tag = %s;", r, valid)
		operator := "/"
		if op == "rem" {
			operator = "%"
		}
		value = a + " " + operator + " " + b
	default:
		panic("unexpected checked operation")
	}
	g.emit(at, "if (%s.tag) %s.u.e1 = %s;", r, r, value)
	return r
}

func (g *cGenerator) saturating(at lexer.Position, t *checkedType, op, a, b string) string {
	r := g.storage(at, t, "")
	limit := "0"
	if !t.unsigned {
		negative := a + " < 0"
		if op == "mul" {
			negative = fmt.Sprintf("(%s < 0) != (%s < 0)", a, b)
		}
		limit = fmt.Sprintf("%s ? INT%d_MIN : INT%d_MAX", negative, t.bits, t.bits)
	} else if op != "sub" {
		limit = fmt.Sprintf("UINT%d_MAX", t.bits)
	}
	g.emit(at, "if (__builtin_%s_overflow(%s, %s, &%s)) %s = %s;", op, a, b, r, r, limit)
	return r
}
