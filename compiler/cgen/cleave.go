package cgen

import (
	"fmt"
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type deferredCall struct {
	call  *ast.Call
	label string
}

type exitBlock struct {
	mark   string
	calls  []deferredCall
	labels [len(destinations)]string
}

// The same destination number applies in every block left by a jump.
// Zero means normal completion of just the current block.
var destinations = [...]lexer.Kind{"", "return", "break", "continue"}

// leave stops at the first block with registered calls (14.15). Until then
// the outermost arena mark restores both counters for all arenas crossed.
func (g *generator) leave(at lexer.Position, kind lexer.Kind, value string) {
	var depth int
	switch kind {
	case "":
		depth = len(g.blocks) - 1
	case "return":
		depth = 0
	case "break", "continue":
		depth = g.loopDepth
	default:
		panic("unexpected jump keyword")
	}
	var mark string
	for i := len(g.blocks) - 1; i >= depth; i-- {
		b := &g.blocks[i]
		if len(b.calls) != 0 {
			if value != "" && value != g.returnValue {
				g.emit(at, "%s = %s;", g.returnValue, value)
			}
			g.restore(at, mark)
			target := slices.Index(destinations[:], kind)
			if b.labels[target] == "" {
				b.labels[target] = g.temp()
			}
			g.emit(at, "%s = %d; goto %s;", g.destination, target, b.calls[len(b.calls)-1].label)
			return
		}
		if b.mark != "" {
			mark = b.mark
		}
	}
	g.restore(at, mark)
	if kind != "" {
		if value != "" {
			value = " " + value
		}
		g.emit(at, "%s%s;", kind, value)
	}
}

func (g *generator) restore(at lexer.Position, mark string) {
	if mark != "" {
		g.emit(at, "chd_open = %s.chd_open; chd_top = %s.chd_top;", mark, mark)
	}
}

func (g *generator) finishBlock(at lexer.Position) {
	last := len(g.blocks) - 1
	b := g.blocks[last]
	g.blocks = g.blocks[:last]
	if len(b.calls) == 0 {
		return
	}
	for i := len(b.calls) - 1; i >= 0; i-- {
		d := b.calls[i]
		g.emit(d.call.Position(), "%s: ;", d.label)
		g.callCode(d.call, check.Type{})
	}
	g.restore(at, b.mark)
	if !slices.ContainsFunc(b.labels[1:], func(label string) bool { return label != "" }) {
		return
	}
	g.emit(at, "switch (%s) {", g.destination)
	for i, label := range b.labels {
		if i != 0 && label != "" {
			g.emit(at, "case %d: goto %s;", i, label)
		}
	}
	g.emit(at, "default: goto %s; }", b.labels[0])
	// Resume outside the switch so break and continue belong to the loop.
	for i, label := range b.labels {
		if i != 0 && label != "" {
			g.emit(at, "%s: ;", label)
			var value string
			if destinations[i] == "return" {
				value = g.returnValue
			}
			g.leave(at, destinations[i], value)
		}
	}
	g.emit(at, "%s: ;", b.labels[0])
}

func (g *generator) propagate(n *ast.Propagate) string {
	x := g.expression(n.Value)
	at, success := n.Question, g.temp()
	tag := 1 // Some
	if g.program.Expression(n.Value).Type.Kind() == check.ResultKind {
		tag = 0 // Ok
	}
	g.emit(at, "if (%s.tag == %d) goto %s;", x, tag, success)
	g.emit(at, "%s.tag = %d;", g.returnValue, 1-tag)
	if tag == 0 {
		g.emit(at, "%s.u.e1 = %s.u.e1;", g.returnValue, x)
	}
	g.leave(at, "return", g.returnValue)
	g.emit(at, "%s: ;", success)
	return g.storage(at, g.program.Expression(n).Type, fmt.Sprintf("%s.u.e%d", x, tag))
}
