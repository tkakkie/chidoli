package check

import "github.com/tkakkie/chidoli/compiler/ast"

var builtinArity = map[string]int{
	"print": 1, "assert": 1, "select": 3, "copy": 1,
	"zeroed": 0, "filled": 1, "clock_ns": 0,
	"wrapping_add": 2, "wrapping_sub": 2, "wrapping_mul": 2,
	"wrapping_neg": 1, "wrapping_shl": 2,
}

func (c *checker) bodyCall(n *ast.Call, want *valueType, statement bool) expression {
	name := n.Callee.Text
	fn, userFunction := c.names[name].(*ast.Function)
	count, builtin := builtinArity[name]
	conversion := primitives[name] != nil
	if !userFunction && !builtin && !conversion {
		c.wrongName(n.Callee)
		for _, arg := range n.Args {
			c.expr(arg.Value, unknown)
		}
		return invalid()
	}

	noResult := userFunction && fn.Result == nil || name == "print" || name == "assert"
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
			if arg := c.useValue(node.Value, c.resolveParam(fn.Params[i])); !arg.known() {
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

func (c *checker) builtinCall(n *ast.Call, want *valueType) expression {
	switch n.Callee.Text {
	case "print":
		arg := c.expr(n.Args[0].Value, nil)
		if arg.known() && !arg.typ.numeric() && arg.typ != primitives["bool"] && arg.typ != stringType {
			c.error(anchor(n.Args[0].Value), "E4001", "print requires a primitive value or string", "")
		}
	case "assert":
		c.expr(n.Args[0].Value, primitives["bool"])
	case "clock_ns":
		return expression{typ: primitives["i64"]}
	case "select":
		if want != nil && want.view() {
			c.error(n.Callee.Position, "E4001", "select requires a value type", "")
			for _, arg := range n.Args {
				c.expr(arg.Value, unknown)
			}
			return invalid()
		}
		cond := c.expr(n.Args[0].Value, primitives["bool"])
		a, b := c.pair(n.Args[1].Value, n.Args[2].Value, want, true)
		if want == nil && a.known() && b.known() && a.typ.view() {
			c.error(anchor(n.Args[1].Value), "E4001", "select requires a value type", "")
			return invalid()
		}
		if cond.known() && a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case "wrapping_add", "wrapping_sub", "wrapping_mul":
		a, b := c.pair(n.Args[0].Value, n.Args[1].Value, want, false)
		if a.known() && b.known() {
			return c.integerArgument(n.Args[0].Value, a)
		}
	case "wrapping_neg":
		return c.integerArgument(n.Args[0].Value, c.expr(n.Args[0].Value, want))
	case "wrapping_shl":
		a := c.expr(n.Args[0].Value, want)
		b := c.shiftAmount(n.Callee, n.Args[1].Value)
		a = c.integerArgument(n.Args[0].Value, a)
		if a.known() && b.known() {
			return expression{typ: a.typ}
		}
	default:
		panic("unexpected builtin call")
	}
	return invalid()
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
