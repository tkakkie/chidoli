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
		return g.resolve(t.cases[tag].Payload)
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

// Only the dispatch is inside the switch so break still targets the loop.
func (g *cGenerator) matchCode(n *ast.Match) {
	x := g.expression(n.Value)
	t := g.info(n.Value).typ
	end := g.temp()
	labels := make([]string, len(n.Arms))
	g.emit(n.Position(), "switch (%s.tag) {", x)
	for i, arm := range n.Arms {
		labels[i] = g.temp()
		if i == len(n.Arms)-1 {
			g.emit(arm.Position(), "default: goto %s;", labels[i])
		} else {
			g.emit(arm.Position(), "case %d: goto %s;", t.caseTag(arm.Case.Text), labels[i])
		}
	}
	g.emit(n.Position(), "}")
	for i, arm := range n.Arms {
		g.emit(arm.Position(), "%s: {", labels[i])
		if p := g.bodyInfo.payloads[arm.Body]; p != nil {
			g.emit(arm.Binding.Position, "const %s %s = %s.u.e%d;", g.cType(p), user(arm.Binding.Text), x, t.caseTag(arm.Case.Text))
		}
		g.blockCode(arm.Body, "")
		g.emit(arm.Body.Close, "goto %s; }", end)
	}
	g.emit(n.Arms[len(n.Arms)-1].Body.Close, "%s: ;", end)
}
