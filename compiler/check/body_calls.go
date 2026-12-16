package check

import "github.com/tkakkie/chidoli/compiler/ast"

var builtinArity = map[string]int{
	"print": 1, "assert": 1, "select": 3, "copy": 1,
	"zeroed": 0, "filled": 1, "clock_ns": 0,
	"wrapping_add": 2, "wrapping_sub": 2, "wrapping_mul": 2,
	"wrapping_neg": 1, "wrapping_shl": 2,
	"alloc_zeroed": 2, "alloc_filled": 3, "alloc_list": 2,
	"append": 2, "clear": 1, "copy_string": 2, "is_utf8": 1,
}

func (c *checker) bodyCall(n *ast.Call, want *checkedType, statement bool) expression {
	name := n.Callee.Text
	fn, userFunction := c.names[name].(*ast.Function)
	count, builtin := builtinArity[name]
	conversion := primitives[name] != nil
	if !userFunction && !builtin && !conversion {
		c.wrongName(n.Callee)
		c.uncheckedArguments(n)
		return invalid()
	}

	noResult := userFunction && fn.Result == nil ||
		name == "print" || name == "assert" || name == "append" || name == "clear"
	if statement && !noResult {
		c.error(n.Callee.Position, "E4017", "call result cannot be discarded", "")
		return invalid()
	}
	if !statement && noResult {
		c.error(n.Callee.Position, "E4017", "call does not return a value", "")
	}

	if conversion || name == "copy" || name == "zeroed" || name == "filled" {
		return c.sharedCall(n, want)
	}
	if userFunction {
		if !c.arity(n, len(fn.Params)) {
			return invalid()
		}
		t := unknown
		if fn.Result != nil {
			t = c.resolveIn(fn.Result, resultType)
		}
		for i, node := range n.Args {
			param := fn.Params[i]
			want := c.resolveParam(param)
			var arg expression
			if param.Mode.Kind == "" {
				arg = c.unmarkedArgument(node, want, true)
			} else {
				arg = c.borrowArgument(node, want, param.Mode.Kind == "mut")
			}
			if !arg.known() {
				t = unknown
			}
		}
		return expression{typ: t}
	}
	if !c.arity(n, count) {
		return invalid()
	}
	return c.builtinCall(n, want)
}

func (c *checker) builtinCall(n *ast.Call, want *checkedType) expression {
	switch n.Callee.Text {
	case "print":
		arg := c.unmarkedArgument(n.Args[0], nil, false)
		if arg.typ.kind == stringKind {
			c.recordBorrow(n.Args[0])
		}
		if arg.known() && !arg.typ.numeric() && arg.typ.kind != boolKind && arg.typ.kind != stringKind {
			c.error(anchor(n.Args[0].Value), "E4001", "print requires a primitive value or string", "")
		}
	case "assert":
		c.unmarkedArgument(n.Args[0], primitives["bool"], false)
	case "clock_ns":
		return expression{typ: primitives["i64"]}
	case "select":
		if want != nil && want.view() {
			c.error(n.Callee.Position, "E4001", "select requires a value type", "")
			c.uncheckedArguments(n)
			return invalid()
		}
		cond := c.unmarkedArgument(n.Args[0], primitives["bool"], false)
		a, b := c.argumentPair(n.Args[1], n.Args[2], want, true)
		if want == nil && a.known() && b.known() && a.typ.view() {
			c.error(anchor(n.Args[1].Value), "E4001", "select requires a value type", "")
			return invalid()
		}
		if cond.known() && a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		a, b := c.argumentPair(n.Args[0], n.Args[1], want, false)
		if a.known() && b.known() {
			return c.integerArgument(n.Args[0].Value, a)
		}
	case "wrapping_neg":
		return c.integerArgument(n.Args[0].Value, c.unmarkedArgument(n.Args[0], want, false))
	case "wrapping_shl":
		a := c.unmarkedArgument(n.Args[0], want, false)
		b := invalid()
		if c.argumentMode(n.Args[1], false) {
			b = c.shiftAmount(n.Callee, n.Args[1].Value)
		}
		a = c.integerArgument(n.Args[0].Value, a)
		if a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case "alloc_zeroed", "alloc_filled", "alloc_list":
		return c.allocation(n, want)
	case "append", "clear":
		list := c.borrowArgument(n.Args[0], anyList, true)
		if n.Callee.Text == "append" {
			elem := unknown
			if list.known() {
				elem = list.typ.elem
			}
			c.unmarkedArgument(n.Args[1], elem, true)
		}
	case "copy_string":
		arena := c.borrowArgument(n.Args[0], arenaType, true)
		bytes := c.borrowArgument(n.Args[1], byteSlice, false)
		if arena.known() && bytes.known() {
			return expression{typ: stringType}
		}
	case "is_utf8":
		if bytes := c.borrowArgument(n.Args[0], byteSlice, false); bytes.known() {
			return expression{typ: primitives["bool"]}
		}
	default:
		panic("unexpected builtin call")
	}
	return invalid()
}

func (c *checker) allocation(n *ast.Call, want *checkedType) expression {
	kind := sliceKind
	if n.Callee.Text == "alloc_list" {
		kind = listKind
	}
	if want == nil || want != unknown && want.kind != kind {
		if want == nil {
			c.error(n.Callee.Position, "E4009", "cannot determine allocation type", "")
		} else {
			c.error(n.Callee.Position, "E4001", "allocation requires a matching view type", "")
		}
		c.uncheckedArguments(n)
		return invalid()
	}
	arena := c.borrowArgument(n.Args[0], arenaType, true)
	count := c.unmarkedArgument(n.Args[1], primitives["i64"], false)
	valid := arena.known() && count.known()
	if n.Callee.Text == "alloc_filled" {
		elem := unknown
		if want != unknown {
			elem = want.elem
		}
		v := c.unmarkedArgument(n.Args[2], elem, true)
		valid = valid && v.known()
	}
	if !valid {
		return invalid()
	}
	return expression{typ: want}
}

func (c *checker) integerArgument(node ast.Expr, e expression) expression {
	if !e.known() {
		return invalid()
	}
	if !e.typ.integer() {
		c.error(anchor(node), "E4001", "argument must have an integer type", "")
		return invalid()
	}
	return expression{typ: e.typ}
}
