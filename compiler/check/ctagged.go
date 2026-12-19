package check

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (t *checkedType) caseCount() int {
	if t.kind == unionKind {
		return len(t.cases)
	}
	return 2
}

// Tags are declaration indices, including cases without storage (5.5).
func (g *cGenerator) payload(t *checkedType, tag int) *checkedType {
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind
	switch t.kind {
	case unionKind:
		return g.program.types[t.cases[tag].Payload]
	case optionKind:
		if tag == 0 {
			return nil
		}
		return t.elem
	case resultKind:
		if tag == 0 {
			return t.elem
		}
		return t.errType
	default:
		panic("unexpected tagged type")
	}
}

func (t *checkedType) caseTag(name string) int {
	if t.kind == unionKind {
		return t.caseByName[name]
	}
	switch name {
	case "None", "Ok":
		return 0
	case "Some", "Err":
		return 1
	default:
		panic("unexpected case")
	}
}

func (g *cGenerator) taggedType(t *checkedType) string {
	if g.code != nil {
		panic("missing tagged typedef")
	}
	var name string
	if t.kind == unionKind {
		name = user(t.union.Name.Text)
	} else {
		prefix := "opt"
		if t.kind == resultKind {
			prefix = "res"
		}
		name = fmt.Sprintf("chd_%s_%d", prefix, g.taggedCount)
		g.taggedCount++
	}
	g.types.WriteString("typedef struct { uint32_t tag;")
	hasPayload := false
	for tag := range t.caseCount() {
		if p := g.payload(t, tag); p != nil {
			if !hasPayload {
				g.types.WriteString(" union {\n")
				hasPayload = true
			}
			fmt.Fprintf(&g.types, "%s e%d;\n", g.typeNames[p], tag)
		}
	}
	if hasPayload {
		g.types.WriteString("} u;")
	}
	fmt.Fprintf(&g.types, " } %s;\n", name)
	return name
}

func (g *cGenerator) caseCode(at lexer.Position, t *checkedType, name, value string) string {
	r := g.storage(at, t, "")
	tag := t.caseTag(name)
	g.emit(at, "%s.tag = %d;", r, tag)
	if value != "" {
		g.emit(at, "%s.u.e%d = %s;", r, tag, value)
	}
	return r
}

// Put the dispatch and arm exits after their targets so the C compiler
// has only two forward jumps pending across the arm scopes. The arms stay
// outside the switch so break still targets the enclosing loop.
func (g *cGenerator) matchCode(n *ast.Match) {
	x := g.expression(n.Value)
	t := g.info(n.Value).typ
	dispatch, exit, end := g.temp(), g.temp(), g.temp()
	close := n.Arms[len(n.Arms)-1].Body.Close
	labels := make([]string, len(n.Arms))
	g.emit(n.Position(), "goto %s;", dispatch)
	g.emit(n.Position(), "%s: goto %s;", exit, end)
	for i, arm := range n.Arms {
		labels[i] = g.temp()
		g.emit(arm.Position(), "%s: {", labels[i])
		if p := g.program.bodyInfo.payloads[arm.Body]; p != nil {
			g.emit(arm.Binding.Position, "const %s %s = %s.u.e%d;", g.cType(p), user(arm.Binding.Text), x, t.caseTag(arm.Case.Text))
		}
		g.blockCode(arm.Body, "")
		g.emit(arm.Body.Close, "goto %s; }", exit)
	}
	g.emit(n.Position(), "%s: switch (%s.tag) {", dispatch, x)
	for i, arm := range n.Arms {
		if i == len(n.Arms)-1 {
			g.emit(arm.Position(), "default: goto %s;", labels[i])
		} else {
			g.emit(arm.Position(), "case %d: goto %s;", t.caseTag(arm.Case.Text), labels[i])
		}
	}
	g.emit(close, "}")
	g.emit(close, "%s: ;", end)
}
