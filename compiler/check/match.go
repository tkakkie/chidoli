package check

import (
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func (c *checker) match(n *ast.Match) {
	e := c.expr(n.Value, nil)
	t := unknown
	if e.known() {
		if e.typ.kind == unionKind || e.typ.kind == optionKind || e.typ.kind == resultKind {
			t = e.typ
			c.checkCopy(n.Value, e, nil)
		} else {
			c.error(anchor(n.Value), "E4023", "match requires a union, Option or Result", "")
		}
	}

	// Charge the match once, before its arms. Even without payload types
	// the declaration still determines case names, arity and coverage.
	knownPayloads := t.generic == nil || c.lookInto(t, n.Position())
	// Work proportional to the written arms even for many incomplete
	// matches on the same large union. Expand only the reported help.
	seen := make(map[string]bool, len(n.Arms))
	coverage := t != unknown
	for i := range n.Arms {
		arm := &n.Arms[i]
		payload := unknown
		tag := 0
		var qualified *ast.Union
		validName := true
		if name := arm.Union; name.Qualifier != "" {
			validName = c.available(name)
			if validName {
				qualified, validName = c.lookup(name).(*ast.Union)
				if !validName {
					c.wrongName(name)
				}
			}
		}
		if !validName {
			coverage = false
		} else if t != unknown {
			var valid bool
			payload, tag, valid = c.pattern(t, arm.Pattern, qualified, knownPayloads)
			if !valid {
				coverage = false
			} else {
				if seen[arm.Case.Text] {
					c.error(arm.Position(), "E4025", "duplicate arm for "+arm.Case.Text, "")
				}
				seen[arm.Case.Text] = true
				if (payload != nil) != (arm.Binding.Text != "") {
					c.error(arm.Case.Position, "E4007", "wrong case payload", "")
					payload = unknown
				}
			}
		}
		mark := len(c.localNames)
		if arm.Binding.Text != "" {
			c.declareLocal(&arm.Binding, payload, nil)
		}
		c.body.arms[arm.Body] = matchArm{name: &arm.Binding, tag: tag, payload: payload}
		c.block(arm.Body)
		c.leaveScope(mark)
	}
	count := 2
	if t.kind == unionKind {
		count = len(t.cases)
	}
	if coverage && len(seen) < count {
		if c.missingHelp == nil {
			c.missingHelp = func() string { return missingCases(t, seen) }
		}
		c.error(n.Position(), "E4026", "missing match arms", "")
	}
}

// A nil payload denotes a recognized case without a payload.
func (c *checker) pattern(t *checkedType, p ast.Pattern, qualified *ast.Union, knownPayloads bool) (*checkedType, int, bool) {
	name := p.Case.Text
	help := ""
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind poolKind mapKind handleKind resourceKind parameterKind laneKind
	switch t.kind {
	case unionKind:
		if name == "" {
			break // A qualified union name alone does not specify a case.
		}
		tag, ok := t.caseByName[name]
		if qualified == t.union || qualified == nil && p.Union.Text == t.union.Name.Text && p.Union.File == t.union.Name.File {
			if !ok {
				c.error(p.Case.Position, "E4005", "unknown case "+name, "")
				return unknown, 0, false
			}
			if !knownPayloads && t.cases[tag].Payload != nil {
				return unknown, tag, true
			}
			return c.payloadType(t, tag), tag, true
		}
		if p.Union.Text != "" {
			break
		}
		if !ok {
			help = "Begin the pattern with the union name `" + t.declaredName + "` followed by a dot."
			break
		}
		pattern := t.declaredName + "." + name
		if t.cases[tag].Payload != nil {
			binding := p.Binding.Text
			if binding == "" {
				binding = "value"
			}
			pattern += "(" + binding + ")"
		}
		help = "Write the case as its value is written: `" + pattern + " {`."
	case optionKind:
		if p.Union.Text == "" {
			switch name {
			case "None":
				return nil, 0, true
			case "Some":
				return t.elem, 1, true
			}
		}
	case resultKind:
		if p.Union.Text == "" {
			switch name {
			case "Ok":
				return t.elem, 0, true
			case "Err":
				return t.errType, 1, true
			}
		}
	default:
		panic("unexpected match type")
	}
	c.error(p.Position(), "E4024", "pattern does not belong to the matched type", help)
	return unknown, 0, false
}

func missingCases(t *checkedType, seen map[string]bool) string {
	var missing []string
	add := func(name string) {
		if !seen[name] {
			missing = append(missing, "`"+name+"`")
		}
	}
	if t.kind == unionKind {
		for _, item := range t.cases {
			add(item.Name.Text)
		}
	} else if t.kind == optionKind {
		add("None")
		add("Some")
	} else {
		add("Ok")
		add("Err")
	}
	return "Write an arm for each missing case: " + strings.Join(missing, ", ") + "."
}
