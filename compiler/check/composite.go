package check

import (
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (c *checker) call(n *ast.Call, want *checkedType) expression {
	name := n.Callee.Unqualified()
	if !c.constantContext() {
		e := c.bodyCall(n, want, false)
		if e.typ.owns() && c.lookup(n.Callee) != nil {
			c.transfer(n.Close, false)
		}
		return e
	}
	if name == "None" {
		c.wrongName(n.Callee)
		return invalid()
	}
	if n.Callee.Qualifier != "" {
		if c.hidden(n.Callee) {
			c.uncheckedArguments(n)
			return invalid()
		}
		if _, found := c.importTarget(n.Callee); !found {
			return invalid()
		}
		if _, distinct := c.lookup(n.Callee).(*ast.Distinct); !distinct {
			return c.forbidden(n.Callee.Position)
		}
		if !c.available(n.Callee) {
			return invalid()
		}
	}
	b := builtin.Lookup(name)
	t := c.conversionType(n.Callee)
	if !b.Constant && t == nil {
		return c.forbidden(n.Callee.Position)
	}
	if c.hidden(n.Callee) {
		c.uncheckedArguments(n)
		return invalid()
	}
	if t != nil {
		return c.conversionCall(n, t)
	}
	if !c.arity(n, int(b.Arity)) {
		return invalid()
	}
	return c.constantBuiltinCall(n, b, want)
}

func (c *checker) arity(n *ast.Call, count int) bool {
	if len(n.Args) == count {
		return true
	}
	c.error(n.Callee.Position, "E4007", "wrong number of arguments", "")
	c.uncheckedArguments(n)
	return false
}

func (c *checker) conversionType(name ast.Reference) *checkedType {
	if d, ok := c.lookup(name).(*ast.Distinct); ok {
		return c.records[d]
	}
	return primitives[name.Unqualified()]
}

func (c *checker) conversionCall(n *ast.Call, t *checkedType) expression {
	if !c.arity(n, 1) {
		return invalid()
	}
	if t == unknown {
		c.unmarkedArgument(n.Args[0], unknown, false)
		return invalid()
	}
	arg := c.unmarkedArgument(n.Args[0], t.base, false)
	if !arg.known() {
		return invalid()
	}
	if t.kind == distinctKind || arg.typ.base == t {
		return computed(t, []expression{arg}, func(v []*value) *value { return v[0] })
	}
	if !t.numeric() || !arg.typ.numeric() || arg.typ == t {
		c.error(n.Callee.Position, "E4014", "invalid conversion", "")
		return invalid()
	}
	return computed(t, []expression{arg}, func(v []*value) *value {
		return convert(v[0], arg.typ, t, n.Callee.Position)
	})
}

func (c *checker) constantBuiltinCall(n *ast.Call, b builtin.Function, want *checkedType) expression {
	name := n.Callee.Text
	switch b.Op {
	case builtin.Tagged:
		return c.constructor(n.Callee, n.Args, b, want)
	case builtin.Copy:
		arg := c.builtinArgument(n, b, 0, nil, false)
		if !arg.known() {
			return invalid()
		}
		if !arg.place() {
			if c.constantContext() {
				return c.forbidden(anchor(n.Args[0].Value))
			}
			c.error(n.Callee.Position, "E6002", "unnecessary copy", "")
			return invalid()
		}
		switch c.copyClass(arg.typ) {
		case copyForbidden:
			c.forbidCopy(n.Args[0].Value, arg.typ)
			return invalid()
		case copyExplicit:
			at := n.Callee.Position
			copies := &c.declarationCopies
			if c.body != nil && c.body.contains(at) {
				copies = &c.body.copies
			}
			if *copies == nil {
				*copies = make(map[lexer.Position]*checkedType)
			}
			(*copies)[at] = arg.typ
			return computed(arg.typ, []expression{arg}, func(v []*value) *value { return v[0] })
		case copyUnknown:
			return expression{typ: unknown}
		case copyOrdinary:
			c.error(n.Callee.Position, "E6002", "unnecessary copy", "")
			return invalid()
		default:
			panic("unexpected copy classification")
		}
	case builtin.Zeroed, builtin.Filled:
		if want == selectConditionType || want == assertConditionType {
			want = primitives["bool"]
		}
		if want == nil {
			c.error(n.Callee.Position, "E4009", "cannot determine type", "")
			c.uncheckedArguments(n)
			return invalid()
		} else if b.Op == builtin.Filled && want != unknown && !want.array() && !want.lanes() {
			c.error(n.Callee.Position, "E4001", "filled requires an array type", "")
			c.uncheckedArguments(n)
			return invalid()
		} else if b.Op == builtin.Zeroed && !want.valueOrUnknown() {
			c.error(n.Callee.Position, "E4001", "zeroed requires a value type", "")
			want = unknown
		}
		if b.Op == builtin.Zeroed {
			if c.storesParameter(want) {
				c.error(n.Callee.Position, "E4020", "zeroed type has a type parameter", genericZeroHelp)
				return invalid()
			}
			return immediate(want, zero(want))
		}
		elem := unknown
		if want.array() || want.lanes() {
			elem = want.elem
		}
		return computed(want, []expression{c.builtinArgument(n, b, 0, elem, true)}, func(v []*value) *value {
			if want.length == 0 || v[0].isZero() {
				return &value{}
			}
			return &value{repeated: v[0]}
		})
	default:
		panic("unexpected constant builtin call: " + name)
	}
}

func (c *checker) arrayLiteral(n *ast.ArrayLiteral, want *checkedType) expression {
	length := int64(len(n.Elems))
	var elem *checkedType
	switch {
	case want == unknown:
		elem = unknown
	case want == nil && length == 0:
		c.error(n.Position(), "E4009", "cannot determine type of empty array", "")
		return invalid()
	case want == nil:
	case !want.array() || want.columns:
		c.error(n.Position(), "E4001", "array literal requires an array type", "")
		want, elem = unknown, unknown
	case want.length >= 0 && want.length != length:
		c.error(n.Position(), "E4018", "array literal length mismatch", "")
		want, elem = unknown, unknown
	default:
		elem = want.elem
	}
	args := make([]expression, 0, length)
	for _, node := range n.Elems {
		e := c.expr(node, elem)
		if elem == nil {
			switch {
			case !e.known():
				want, elem = unknown, unknown
			case !e.typ.valueOrUnknown():
				c.error(n.Position(), "E4020", "array elements must have a value type", "")
				want, elem = unknown, unknown
			case c.genericBody() && !c.givenLayouts(n.Position(), e.typ):
				want, elem = unknown, unknown
			default:
				elem = e.typ
				if c.lengthLiteral != nil && *c.lengthLiteral {
					want = &checkedType{kind: arrayKind, elem: elem, length: length}
				} else {
					want = c.array(n.Position(), length, elem)
					if want.layoutFailed() {
						want, elem = unknown, unknown
					}
				}
			}
		}
		args = append(args, c.checkCopy(node, e, elem))
	}
	return composite(want, args)
}

func (c *checker) structLiteral(n *ast.StructLiteral, expected *checkedType) expression {
	t := unknown
	var inspection *checkedType
	var fields []*ast.Member
	var record *ast.Struct
	if c.available(n.Name) {
		if predeclared := namedBuiltinTypes[n.Name.Unqualified()]; predeclared.vector() {
			record, t = predeclared.record, predeclared
		} else if declared, ok := c.lookup(n.Name).(*ast.Struct); ok {
			record, t = declared, c.records[declared]
		} else {
			c.wrongName(n.Name)
		}
	}
	if record != nil {
		fields = c.fields[record]
		if t.poolStruct && n != c.initializer {
			c.error(n.Position(), "E4030", "pool struct literal must initialize a local directly", "")
		}
		match := len(fields) == len(n.Fields)
		for i := 0; match && i < len(fields); i++ {
			match = fields[i].Name.Text == n.Fields[i].Name.Text
		}
		if !match {
			c.error(n.Name.Position, "E4008", "struct literal must list all fields in declaration order", "")
			t = unknown
		}
	}
	if c.lengthLiteral != nil && !t.vector() {
		// A struct literal cannot contribute to an integer constant length.
		// Keep its type for the enclosing checks without sizing it or its fields.
		*c.lengthLiteral = true
		for _, field := range n.Fields {
			c.useValue(field.Value, unknown)
		}
		return expression{typ: t}
	}
	if g := c.generics[record]; g != nil && t != unknown {
		t = unknown
		if !c.cyclic[record] {
			t, inspection = c.genericExpectation(g, expected, n.Name)
		}
		if t == nil {
			values := make([]inferenceArgument, len(fields))
			for i, f := range fields {
				values[i] = inferenceArgument{n.Fields[i].Value, c.types[f.Type]}
			}
			t, args := c.inferType(g, n.Name, values)
			return composite(t, args)
		}
	}
	args := make([]expression, 0, len(n.Fields))
	for i, field := range n.Fields {
		want := unknown
		if t != unknown && (t.generic == nil || !c.bodyLimited) {
			want = c.fieldType(t, i)
		}
		args = append(args, c.useValue(field.Value, want))
	}
	if inspection != nil && !c.lookInto(inspection, n.Name.Position) && t != unknown {
		return invalid()
	}
	return composite(t, args)
}

func composite(t *checkedType, args []expression) expression {
	return taggedValue(t, 0, args...)
}

func (c *checker) caseValue(n *ast.CaseValue, expected *checkedType) expression {
	var u *ast.Union
	var ok bool
	if c.available(n.Union) {
		u, ok = c.lookup(n.Union).(*ast.Union)
		if !ok {
			c.wrongName(n.Union)
		}
	}
	t := unknown
	var inspection *checkedType
	payload := unknown
	tag := 0
	if ok {
		t = c.records[u]
		tag, ok = t.caseByName[n.Case.Text]
		if !ok {
			c.error(n.Case.Position, "E4005", "unknown case "+n.Case.Text, "")
			t = unknown
		} else {
			p := t.cases[tag].Payload
			if p == nil && n.Open.Line != 0 || p != nil && len(n.Args) != 1 {
				c.error(n.Case.Position, "E4007", "wrong case payload", "")
				t = unknown
			} else if c.lengthLiteral == nil {
				if g := c.generics[u]; g != nil {
					t = unknown
					if !c.cyclic[u] {
						t, inspection = c.genericExpectation(g, expected, n.Union)
					}
					if t == nil {
						var values []inferenceArgument
						if p != nil {
							values = []inferenceArgument{{n.Args[0], c.types[p]}}
						}
						t, args := c.inferType(g, n.Union, values)
						e := taggedValue(t, tag, args...)
						e.member = tag
						return e
					}
				}
				if t != unknown {
					payload = c.payloadType(t, tag)
				}
			}
		}
	}
	// As for struct literals, check the operands without resolving their
	// expected types. The case's union type is enough for enclosing checks.
	if c.lengthLiteral != nil {
		*c.lengthLiteral = true
		for _, arg := range n.Args {
			c.useValue(arg, unknown)
		}
		return expression{typ: t}
	}
	var args []expression
	for _, arg := range n.Args {
		args = append(args, c.useValue(arg, payload))
	}
	if inspection != nil && !c.lookInto(inspection, n.Union.Position) && t != unknown {
		return invalid()
	}
	e := taggedValue(t, tag, args...)
	e.member = tag
	return e
}

func taggedValue(t *checkedType, tag int, args ...expression) expression {
	return computed(t, args, func(v []*value) *value {
		// Clone stored operands because execute reuses their backing slice.
		if tag == 0 {
			// Preserve implicit storage initialization even when the source
			// builds a zero value through several layers of composites.
			for _, child := range v {
				if !child.isZero() {
					return &value{elements: slices.Clone(v)}
				}
			}
			return &value{}
		}
		return &value{tag: tag, elements: slices.Clone(v)}
	})
}

// Arity is checked by the caller. Only Some and ok_or infer bracket types.
func (c *checker) constructor(name ast.Reference, args []ast.Argument, b builtin.Function, want *checkedType) expression {
	kind := resultKind
	if b.Option {
		kind = optionKind
	}
	if want == nil && !(b.Option && len(args) != 0 || b.Op == builtin.OptionOr) {
		c.error(name.Position, "E4009", "cannot determine constructor type", "")
		want = unknown
	} else if want != nil && want != unknown && want.kind != kind {
		c.error(name.Position, "E4001", "constructor does not match expected type", "")
		want = unknown
	}
	if want == unknown {
		for _, a := range args {
			c.uncheckedArgument(a)
		}
		return invalid()
	}
	first := func(t *checkedType, copyValue bool) expression {
		if name.Text != "Err" && moving(args[0].Value) {
			return c.expr(args[0].Value, t)
		}
		return c.unmarkedArgument(args[0], t, copyValue)
	}
	if want != nil {
		switch b.Op {
		case builtin.Tagged:
			if len(args) == 0 {
				return taggedValue(want, int(b.Tag))
			}
			payload := want.elem
			if kind == resultKind && b.Tag == 1 {
				payload = want.errType
			}
			return taggedValue(want, int(b.Tag), first(payload, true))
		case builtin.OptionOr:
			o := first(c.tagged(name.Position, want.elem, nil), true)
			e := c.unmarkedArgument(args[1], want.errType, true)
			if !o.known() || !e.known() {
				return invalid()
			}
			return expression{typ: want}
		default:
			panic("unexpected constructor")
		}
	}
	var elem *checkedType
	if b.Op == builtin.OptionOr {
		o := first(nil, false)
		if o.known() && o.typ.kind != optionKind {
			c.error(anchor(args[0].Value), "E4001", "expected an Option", "")
		} else if c.checkCopy(args[0].Value, o, nil).known() {
			elem = o.typ.elem
		}
	}
	arg := args[len(args)-1]
	var x expression
	if b.Option {
		x = first(nil, false)
	} else {
		x = c.unmarkedArgument(arg, nil, false)
	}
	if !x.known() {
		return invalid()
	}
	if !x.typ.valueOrUnknown() && !(b.Option && x.typ.kind == resourceKind) {
		c.error(name.Position, "E4020", "payload must have a value type", "")
		return invalid()
	}
	x = c.checkCopy(arg.Value, x, nil)
	if !x.known() {
		return invalid()
	}
	if b.Option {
		if c.genericBody() && !c.givenLayouts(name.Position, x.typ) {
			return invalid()
		}
		t := c.tagged(name.Position, x.typ, nil)
		if t.layoutFailed() && c.lengthLiteral == nil {
			return invalid()
		}
		return taggedValue(t, int(b.Tag), x)
	}
	if elem == nil {
		return invalid()
	}
	if c.genericBody() && !c.givenLayouts(name.Position, elem, x.typ) {
		return invalid()
	}
	t := c.tagged(name.Position, elem, x.typ)
	if t.layoutFailed() {
		return invalid()
	}
	return expression{typ: t}
}
