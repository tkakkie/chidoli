package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type builtinParam struct {
	mode      lexer.Kind
	typ       *checkedType
	utf8Bytes bool
}

type builtin struct {
	constructor  typeKind
	arity        int
	noResult     bool
	constant     bool
	valueContext bool     // Preserve the expected type when defaulting a value.
	viewContext  typeKind // Required result kind of an allocation.
	borrowString bool     // Borrow string arguments and pass other arguments by value.
	reuseArgSlot bool     // The argument's temporary also holds the result.
	params       []builtinParam
}

var builtins = map[string]builtin{
	"Some":           {constructor: optionKind, arity: 1, constant: true},
	"Ok":             {constructor: resultKind, arity: 1, constant: true},
	"Err":            {constructor: resultKind, arity: 1, constant: true},
	"ok_or":          {constructor: resultKind, arity: 2},
	"checked_add":    {arity: 2},
	"checked_sub":    {arity: 2},
	"checked_mul":    {arity: 2},
	"checked_div":    {arity: 2},
	"checked_rem":    {arity: 2},
	"saturating_add": {arity: 2},
	"saturating_sub": {arity: 2},
	"saturating_mul": {arity: 2},
	"print":          {arity: 1, noResult: true, borrowString: true},
	"assert":         {arity: 1, noResult: true},
	"select":         {arity: 3},
	"copy":           {arity: 1, constant: true, reuseArgSlot: true},
	"zeroed":         {constant: true, valueContext: true},
	"filled":         {arity: 1, constant: true, valueContext: true},
	"clock_ns":       {},
	"wrapping_add":   {arity: 2},
	"wrapping_sub":   {arity: 2},
	"wrapping_mul":   {arity: 2},
	"wrapping_neg":   {arity: 1},
	"wrapping_shl":   {arity: 2},
	"alloc_zeroed":   {arity: 2, viewContext: sliceKind, params: []builtinParam{{mode: "mut", typ: arenaType}}},
	"alloc_filled":   {arity: 3, viewContext: sliceKind, params: []builtinParam{{mode: "mut", typ: arenaType}}},
	"alloc_list":     {arity: 2, viewContext: listKind, params: []builtinParam{{mode: "mut", typ: arenaType}}},
	"alloc_pool":     {arity: 2, viewContext: poolKind, params: []builtinParam{{mode: "mut", typ: arenaType}}},
	"insert":         {arity: 2, params: []builtinParam{{mode: "mut", typ: anyPool}}},
	"get":            {arity: 2, params: []builtinParam{{mode: "ref", typ: anyPool}}},
	"set":            {arity: 3, params: []builtinParam{{mode: "mut", typ: anyPool}}},
	"remove":         {arity: 2, params: []builtinParam{{mode: "mut", typ: anyPool}}},
	"handle_at":      {arity: 2, params: []builtinParam{{mode: "ref", typ: anyPool}}},
	"append":         {arity: 2, noResult: true, params: []builtinParam{{mode: "mut", typ: anyList}}},
	"clear":          {arity: 1, noResult: true, params: []builtinParam{{mode: "mut", typ: anyList}}},
	"copy_string":    {arity: 2, params: []builtinParam{{mode: "mut", typ: arenaType}, {mode: "ref", utf8Bytes: true}}},
	"is_utf8":        {arity: 1, params: []builtinParam{{mode: "ref", utf8Bytes: true}}},
}

func (c *checker) byteSliceType() *checkedType {
	return c.sliceType(primitives["u8"])
}

func (c *checker) sliceType(elem *checkedType) *checkedType {
	return c.internComposite(checkedType{kind: sliceKind, elem: elem, size: 16})
}

func (b builtin) param(i int) builtinParam {
	if i >= len(b.params) {
		return builtinParam{}
	}
	return b.params[i]
}

// builtinArgument uses want and copyValue only for parameters without a mode.
func (c *checker) builtinArgument(n *ast.Call, b builtin, i int, want *checkedType, copyValue bool) expression {
	arg, p := n.Args[i], b.param(i)
	if p.utf8Bytes {
		p.typ = c.byteSliceType()
	}
	switch p.mode {
	case "":
		e := c.unmarkedArgument(arg, want, copyValue)
		if b.borrowString && e.typ.kind == stringKind {
			c.recordBorrow(arg)
		}
		return e
	case "ref":
		return c.borrowArgument(arg, p.typ, false, p.utf8Bytes)
	case "mut":
		return c.borrowArgument(arg, p.typ, true, false)
	default:
		panic("unexpected builtin parameter mode")
	}
}

func (c *checker) bodyCall(n *ast.Call, want *checkedType, statement bool) expression {
	name := n.Callee.Text
	if c.hidden(name) {
		c.uncheckedArguments(n)
		return invalid()
	}
	decl := c.names[name]
	fn, userFunction := decl.(*ast.Function)
	if ext, ok := decl.(*ast.Extern); ok {
		fn, userFunction = externalHead(ext), true
	}
	b, isBuiltin := builtins[name]
	conversion := c.conversionType(name)
	if !userFunction && !isBuiltin && conversion == nil {
		c.wrongName(n.Callee)
		c.uncheckedArguments(n)
		return invalid()
	}

	noResult := userFunction && fn.Result == nil || b.noResult
	if statement && !noResult {
		c.error(n.Callee.Position, "E4017", "call result cannot be discarded", "")
		return invalid()
	}
	if !statement && noResult {
		c.error(n.Callee.Position, "E4017", "call does not return a value", "")
	}

	if conversion != nil {
		return c.conversionCall(n, conversion)
	}
	if userFunction {
		if !c.arity(n, len(fn.Params)) {
			return invalid()
		}
		t := unknown
		if fn.Result != nil {
			t = c.resolveIn(fn.Result, resultType).valueContext()
		}
		for i, node := range n.Args {
			param := fn.Params[i]
			want := c.resolveParam(param).valueContext()
			var arg expression
			if param.Mode.Kind == "" {
				arg = c.unmarkedArgument(node, want, true)
			} else {
				arg = c.borrowArgument(node, want, param.Mode.Kind == "mut", false)
			}
			if arg.bad {
				t = unknown
			}
		}
		return expression{typ: t}
	}
	if !c.arity(n, b.arity) {
		return invalid()
	}
	if b.constant {
		return c.constantBuiltinCall(n, b, want)
	}
	return c.builtinCall(n, b, want)
}

func (c *checker) builtinCall(n *ast.Call, entry builtin, want *checkedType) expression {
	switch n.Callee.Text {
	case "ok_or":
		return c.constructor(n.Callee, n.Args, want)
	case "print":
		arg := c.builtinArgument(n, entry, 0, nil, false)
		if arg.known() && !arg.typ.numeric() && arg.typ.kind != boolKind && arg.typ.kind != stringKind {
			c.error(anchor(n.Args[0].Value), "E4001", "print requires a primitive value or string", "")
		}
	case "assert":
		c.builtinArgument(n, entry, 0, primitives["bool"], false)
	case "clock_ns":
		return expression{typ: primitives["i64"]}
	case "select":
		if want != nil && !want.valueOrUnknown() {
			c.error(n.Callee.Position, "E4001", "select requires a value type", "")
			c.uncheckedArguments(n)
			return invalid()
		}
		cond := c.builtinArgument(n, entry, 0, primitives["bool"], false)
		a, b := c.argumentPair(n.Args[1], n.Args[2], want, true)
		if want == nil && a.known() && b.known() && (a.typ.view() || a.typ.managed()) {
			c.error(anchor(n.Args[1].Value), "E4001", "select requires a value type", "")
			return invalid()
		}
		if cond.known() && a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case "saturating_add", "saturating_sub", "saturating_mul", "wrapping_add", "wrapping_sub", "wrapping_mul":
		return c.integerPair(n, want)
	case "checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem":
		if want != nil && want != unknown {
			if want.kind != optionKind {
				c.error(n.Position(), "E4001", "checked arithmetic requires an Option result", "")
				c.uncheckedArguments(n)
				return invalid()
			}
			want = want.elem
		}
		if value := c.integerPair(n, want); value.known() {
			return expression{typ: c.tagged(n.Position(), value.typ, nil)}
		}
	case "wrapping_neg":
		return c.integerArgument(n.Args[0].Value, c.builtinArgument(n, entry, 0, want, false))
	case "wrapping_shl":
		a := c.builtinArgument(n, entry, 0, want, false)
		b := invalid()
		if c.argumentMode(n.Args[1], false) {
			b = c.shiftAmount(n.Callee, n.Args[1].Value)
		}
		a = c.integerArgument(n.Args[0].Value, a)
		if a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case "alloc_zeroed", "alloc_filled", "alloc_list", "alloc_pool":
		return c.allocation(n, entry, want)
	case "insert", "get", "set", "remove", "handle_at":
		return c.poolCall(n, entry)
	case "append", "clear":
		list := c.builtinArgument(n, entry, 0, nil, false)
		if n.Callee.Text == "append" {
			elem := unknown
			if list.known() {
				elem = list.typ.elem
			}
			c.builtinArgument(n, entry, 1, elem, true)
		}
	case "copy_string":
		arena := c.builtinArgument(n, entry, 0, nil, false)
		bytes := c.builtinArgument(n, entry, 1, nil, false)
		if arena.known() && bytes.known() {
			return expression{typ: stringType}
		}
	case "is_utf8":
		if bytes := c.builtinArgument(n, entry, 0, nil, false); bytes.known() {
			return expression{typ: primitives["bool"]}
		}
	default:
		panic("unexpected builtin call: " + n.Callee.Text)
	}
	return invalid()
}

func (c *checker) poolCall(n *ast.Call, b builtin) expression {
	p := c.builtinArgument(n, b, 0, nil, false)
	elem := unknown
	if p.known() {
		elem = p.typ.elem
	}
	h := c.handle(elem)
	switch n.Callee.Text {
	case "handle_at":
		arg := n.Args[1]
		if !c.argumentMode(arg, false) {
			return invalid()
		}
		i := c.defaultExpr(arg.Value, primitives["i64"])
		if i.known() && !i.typ.integer() {
			c.error(anchor(arg.Value), "E4001", "expected an integer index", "")
			return invalid()
		}
		if i.known() && p.known() {
			return expression{typ: h}
		}
	case "insert":
		if c.builtinArgument(n, b, 1, elem, true).known() && p.known() {
			return expression{typ: h}
		}
	case "get", "set", "remove":
		ok := c.builtinArgument(n, b, 1, h, true).known()
		if n.Callee.Text == "set" {
			ok = c.builtinArgument(n, b, 2, elem, true).known() && ok
		}
		if ok && p.known() {
			return expression{typ: c.tagged(n.Position(), elem, nil)}
		}
	default:
		panic("unexpected pool builtin")
	}
	return invalid()
}

func (c *checker) allocation(n *ast.Call, b builtin, want *checkedType) expression {
	if want == nil || want != unknown && want.kind != b.viewContext {
		if want == nil {
			c.error(n.Callee.Position, "E4009", "cannot determine allocation type", "")
		} else {
			c.error(n.Callee.Position, "E4001", "allocation requires a matching type", "")
		}
		c.uncheckedArguments(n)
		return invalid()
	}
	arena := c.builtinArgument(n, b, 0, nil, false)
	count := c.builtinArgument(n, b, 1, primitives["i64"], false)
	valid := arena.known() && count.known()
	if n.Callee.Text == "alloc_filled" {
		elem := unknown
		if want != unknown {
			elem = want.elem
		}
		v := c.builtinArgument(n, b, 2, elem, true)
		valid = valid && v.known()
	}
	if !valid {
		return invalid()
	}
	return expression{typ: want}
}

func (c *checker) integerPair(n *ast.Call, want *checkedType) expression {
	a, b := c.argumentPair(n.Args[0], n.Args[1], want, false)
	if !b.known() {
		return invalid()
	}
	return c.integerArgument(n.Args[0].Value, a)
}

func (c *checker) integerArgument(node ast.Expr, e expression) expression {
	if !e.known() {
		return invalid()
	}
	if !e.typ.underlying().integer() {
		c.error(anchor(node), "E4001", "argument must have an integer type", "")
		return invalid()
	}
	return expression{typ: e.typ}
}
