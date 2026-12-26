package cgen

import (
	"maps"
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
)

// Rule 11.8, item 3. Only a small function can be marked at multiple call sites.
const (
	inlineMaxPlaces = 2
	inlineMaxTokens = 100
)

type inlineGraph map[string]*inlineFunction

type inlineFunction struct {
	name       string
	cost, need int64
	tokens     int
	places     int
	firstCall  *ast.Call
	distinct   bool
	unmarked   int // Distinct callees that have yet to earn the mark.
	callers    []inlineCaller
}

type inlineCaller struct {
	fn     *inlineFunction
	places int
}

type inlineCall struct {
	symbol string
	source *ast.Call
}

func (graph inlineGraph) function(name string) *inlineFunction {
	fn := graph[name]
	if fn == nil {
		fn = &inlineFunction{name: name}
		graph[name] = fn
	}
	return fn
}

func (graph inlineGraph) add(name string, tokens int, cost int64, calls []inlineCall) {
	fn := graph.function(name)
	fn.cost, fn.need, fn.tokens = cost, cost, min(tokens, inlineMaxTokens+1)
	for _, call := range calls {
		callee := graph.function(call.symbol)
		if callee.places == 0 {
			callee.firstCall = call.source
		} else if callee.places == 1 {
			callee.distinct = callee.firstCall != call.source
		}
		callee.places++
		n := len(callee.callers)
		if n != 0 && callee.callers[n-1].fn == fn {
			callee.callers[n-1].places++
		} else {
			callee.callers = append(callee.callers, inlineCaller{fn: fn, places: 1})
			fn.unmarked++
		}
	}
}

func (graph inlineGraph) mark(marked map[string]bool) {
	// Start with leaves in symbol order. Marking a function makes its
	// callers eligible in emission order as their last unmarked callee clears.
	var ready []*inlineFunction
	for _, name := range slices.Sorted(maps.Keys(graph)) {
		fn := graph[name]
		if fn.unmarked == 0 && fn.places != 0 {
			ready = append(ready, fn)
		}
	}
	for i := 0; i < len(ready); i++ {
		fn := ready[i]
		// Marking both copies of one call in a doubled loop slowed particles_columns.
		if fn.name == mainSymbol || fn.places > inlineMaxPlaces ||
			(fn.places > 1 && (!fn.distinct || fn.tokens > inlineMaxTokens)) {
			continue
		}
		if slices.ContainsFunc(fn.callers, func(caller inlineCaller) bool {
			return caller.fn.need+fn.need > 2*caller.fn.cost
		}) {
			continue
		}
		marked[fn.name] = true
		for _, caller := range fn.callers {
			g := caller.fn
			// Frame storage can be reused across sites. The expanded token
			// count includes a copy for each site, even in the same caller.
			g.need += fn.need
			g.tokens = min(g.tokens+caller.places*fn.tokens, inlineMaxTokens+1)
			g.unmarked--
			if g.unmarked == 0 && g.places != 0 {
				ready = append(ready, g)
			}
		}
	}
}
