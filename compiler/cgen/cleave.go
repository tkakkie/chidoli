package cgen

import (
	"slices"
	"strconv"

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

type activeMatch struct {
	key   matchCopy
	depth int // Index of the current arm's block.
}

type matchCopy struct {
	node      *ast.Match
	unchecked bool
}

type matchExit struct {
	label, target string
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
				g.emit(at, "%s", cLvalue(g.returnValue).store(value))
			}
			g.restore(at, mark)
			target := slices.Index(destinations[:], kind)
			if b.labels[target] == "" {
				b.labels[target] = g.temp()
			}
			label := g.throughMatches(i, b.calls[len(b.calls)-1].label)
			g.emit(at, "%s goto %s;", cLvalue(g.destination).store(strconv.Itoa(target)), label)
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

// Build the chain from its destination backwards, so execution goes from
// the innermost match out. The first body pass records the labels needed
// before each match's arms, and the second emits them there.
func (g *generator) throughMatches(targetBlock int, target string) string {
	for _, match := range g.matches {
		if match.depth <= targetBlock {
			continue
		}
		// Every shared exit reaches the same first registered call outside the match.
		if exit, ok := g.matchExits[match.key]; ok {
			if exit.target != target {
				panic("unexpected second shared exit target for match")
			}
			target = exit.label
			continue
		}
		// A capital letter keeps these apart from numbered temporaries (base 36, lower
		// case), so planning does not change their numbering.
		g.nextMatchExit++
		label := "chdt_M" + strconv.FormatInt(int64(g.nextMatchExit), 36)
		if g.matchExits == nil {
			g.matchExits = make(map[matchCopy]matchExit)
		}
		g.matchExits[match.key] = matchExit{label: label, target: target}
		target = label
	}
	return target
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
	if g.body.Expression(n.Value).Type.Kind() == check.ResultKind {
		tag = 0 // Ok
	}
	g.emit(at, "if (%s.tag == %d) goto %s;", x, tag, success)
	result := cLvalue(g.returnValue)
	source := cLvalue(x)
	g.emit(at, "%s", result.member("tag").store(strconv.Itoa(1-tag)))
	if tag == 0 {
		g.emit(at, "%s", result.member("u.e1").store(source.member("u.e1").load()))
	}
	g.leave(at, "return", g.returnValue)
	g.emit(at, "%s: ;", success)
	return g.storage(at, g.body.Expression(n).Type, source.member("u.e"+strconv.Itoa(tag)).load())
}
