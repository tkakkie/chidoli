package cgen

import (
	"fmt"
	"strconv"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (g *generator) taggedType(t check.Type) string {
	if g.code != nil {
		panic("missing tagged typedef")
	}
	var name string
	if t.Kind() == check.UnionKind {
		name = user(t.Name())
	} else {
		prefix := "opt"
		if t.Kind() == check.ResultKind {
			prefix = "res"
		}
		name = fmt.Sprintf("chd_%s_%d", prefix, g.taggedCount)
		g.taggedCount++
	}
	g.types.WriteString("typedef struct { uint32_t tag;")
	hasPayload := false
	for tag := range t.CaseCount() {
		if p := g.program.Payload(t, tag); p != (check.Type{}) {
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

func (g *generator) caseCode(at lexer.Position, t check.Type, tag int, value string) string {
	r := g.storage(at, t, "")
	result := cLvalue(r)
	g.emit(at, "%s", result.member("tag").store(strconv.Itoa(tag)))
	if value != "" {
		g.emit(at, "%s", result.member("u.e"+strconv.Itoa(tag)).store(value))
	}
	return r
}

// The dispatch and normal exit leave two forward jumps pending across the
// arm scopes. A shared exit adds one if its target is later. The arms stay
// outside the switch so break still targets the enclosing loop.
func (g *generator) matchCode(n *ast.Match) {
	x := g.expression(n.Value)
	t := g.program.Expression(n.Value).Type
	dispatch, exit, end := g.temp(), g.temp(), g.temp()
	close := n.Arms[len(n.Arms)-1].Body.Close
	labels := make([]string, len(n.Arms))
	g.emit(n.Position(), "goto %s;", dispatch)
	g.emit(n.Position(), "%s: goto %s;", exit, end)
	if exit, ok := g.matchExits[n]; ok {
		g.emit(n.Position(), "%s: goto %s;", exit.label, exit.target)
	}
	g.matches = append(g.matches, activeMatch{n, len(g.blocks)})
	for i, arm := range n.Arms {
		labels[i] = g.temp()
		g.emit(arm.Position(), "%s: {", labels[i])
		if p := g.program.PayloadBinding(arm.Body); p != (check.Type{}) {
			value := cLvalue(x).member("u.e" + strconv.Itoa(t.CaseTag(arm.Case.Text))).load()
			g.emit(arm.Binding.Position, "const %s %s = %s;", g.cType(p), user(arm.Binding.Text), value)
		}
		g.blockCode(arm.Body, "")
		g.emit(arm.Body.Close, "goto %s; }", exit)
	}
	g.matches = g.matches[:len(g.matches)-1]
	g.emit(n.Position(), "%s: switch (%s.tag) {", dispatch, x)
	for i, arm := range n.Arms {
		if i == len(n.Arms)-1 {
			g.emit(arm.Position(), "default: goto %s;", labels[i])
		} else {
			g.emit(arm.Position(), "case %d: goto %s;", t.CaseTag(arm.Case.Text), labels[i])
		}
	}
	g.emit(close, "}")
	g.emit(close, "%s: ;", end)
}
