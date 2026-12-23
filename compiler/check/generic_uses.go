package check

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxUseBytes = 4096
const maxUseTokens = 1_000_000

type useBudget int

func (b *useBudget) add(t *checkedType, limit int) bool {
	*b += useBudget(t.generic.decl.tokens)
	if *b > useBudget(limit) {
		return false
	}
	g := t.generic
	if g.spelling == "" && !g.nameTooLong {
		g.spelling = typeSpelling(t, maxUseBytes)
		g.nameTooLong = g.spelling == ""
	}
	return !g.nameTooLong
}

// Visit origins in program order and close each one before taking the next.
// Exhausting the budget at an origin takes precedence over its layout errors.
func (c *checker) collectUses() *Diagnostics {
	slices.SortStableFunc(c.namedUses, func(a, b genericUse) int {
		switch {
		case a.at.Before(b.at):
			return -1
		case b.at.Before(a.at):
			return 1
		default:
			return 0
		}
	})
	seen := make(map[*checkedType]bool)
	var budget useBudget
	reachable := c.usedGenericDeclarations()
	unused := make(map[*checkedType]bool)
	var unusedBudget useBudget
	for _, root := range c.namedUses {
		if owner := c.generics[root.owner]; owner != nil {
			// The types written or given in an unused declaration share
			// a separate budget. A call contributes only its signature.
			if !reachable[owner] && !root.typ.functionUse() && !unused[root.typ] &&
				!c.walkUses(root.typ, unused, nil, &unusedBudget, true) {
				return useLimit(root.at)
			}
			continue
		}
		if seen[root.typ] {
			continue
		}
		var types []*checkedType
		var uses []*checkedType
		var functions []*checkedType
		if !c.walkUses(root.typ, seen, func(t *checkedType) {
			if t.functionUse() {
				functions = append(functions, t)
				uses = append(uses, t)
				return
			}
			types = append(types, t)
			if g := t.generic; g != nil {
				uses = append(uses, t)
				for _, col := range g.columns {
					c.useColumn(col, root.at)
				}
			}
		}, &budget, false) {
			return useLimit(root.at)
		}
		var layoutError string
		// Early layout order can differ from origin order. The entire
		// closure now fits and its generic members are already specialized.
		for _, t := range types {
			if t.layoutLimited {
				t.layoutLimited = false
			}
		}
		for _, t := range types {
			c.layout(t)
			if msg := t.layoutError; msg != "" && (layoutError == "" || msg < layoutError) {
				layoutError = msg
			}
		}
		frameError := false
		for _, fn := range functions {
			msg, over := c.layoutFunction(fn, root.at)
			if msg != "" && (layoutError == "" || msg < layoutError) {
				layoutError = msg
			}
			frameError = frameError || over
		}
		if layoutError != "" {
			return &Diagnostics{Diagnostic: lexer.Diagnostic{
				Position: root.at, Code: "E4012", Message: layoutError,
			}}
		}
		if frameError {
			return &Diagnostics{Diagnostic: lexer.Diagnostic{
				Position: root.at, Code: "E4019", Message: "function frame cost exceeds the stack budget",
			}}
		}
		slices.SortFunc(uses, func(a, b *checkedType) int {
			return cmp.Compare(a.generic.spelling, b.generic.spelling)
		})
		for _, t := range uses {
			t.generic.number = len(c.genericUses) + len(c.functionUses) + 1
			if t.functionUse() {
				c.functionUses = append(c.functionUses, t)
			} else {
				c.genericUses = append(c.genericUses, t)
			}
		}
	}
	return nil
}

func (c *checker) useColumn(t *checkedType, at lexer.Position) {
	if c.useColumns == nil {
		c.useColumns = make(map[*checkedType]lexer.Position)
	}
	if c.useColumns[t].Line == 0 {
		c.useColumns[t] = at
	}
}

func useLimit(at lexer.Position) *Diagnostics {
	return &Diagnostics{Diagnostic: lexer.Diagnostic{
		Position: at, Code: "E9001", Message: "generic uses exceed the token or name limit",
	}}
}

func (c *checker) walkUses(root *checkedType, seen map[*checkedType]bool, visit func(*checkedType), budget *useBudget, unused bool) bool {
	todo := []*checkedType{root}
	for len(todo) != 0 {
		i := len(todo) - 1
		t := todo[i]
		todo = todo[:i]
		if t == nil || t.open && !unused || seen[t] {
			continue
		}
		seen[t] = true
		if t.generic != nil && !t.open {
			if c.useWalkSteps != nil {
				(*c.useWalkSteps)++
			}
			if !budget.add(t, maxUseTokens) {
				return false
			}
			var members []*checkedType
			if t.functionUse() {
				members = c.specializeNames(t.generic)
			} else {
				members = c.specializeMembers(t)
			}
			for j := len(members) - 1; j >= 0; j-- {
				todo = append(todo, members[j])
			}
		}
		if visit != nil {
			visit(t)
		}
		for j := t.argumentCount() - 1; j >= 0; j-- {
			todo = append(todo, t.argument(j))
		}
	}
	return true
}

// Declaration reachability needs no substitution. Every nested type argument
// counts, and a parameter can only carry an argument already visited.
func (c *checker) usedGenericDeclarations() map[*genericDecl]bool {
	used := make(map[*genericDecl]bool)
	var todo []*checkedType
	for _, root := range c.namedUses {
		if c.generics[root.owner] == nil {
			todo = append(todo, root.typ)
		}
	}
	seen := make(map[*checkedType]bool)
	for len(todo) != 0 {
		i := len(todo) - 1
		t := todo[i]
		todo = todo[:i]
		if t == nil || seen[t] {
			continue
		}
		seen[t] = true
		if t.generic != nil && !used[t.generic.decl] {
			g := t.generic.decl
			used[g] = true
			if t.functionUse() {
				todo = append(todo, g.named...)
			} else {
				c.recordTypes(g.decl, func(node ast.Type) { todo = append(todo, c.types[node]) })
			}
		}
		for j := t.argumentCount() - 1; j >= 0; j-- {
			todo = append(todo, t.argument(j))
		}
	}
	return used
}

// Spell the argument tree to a bounded buffer, without expanding a large
// shared type just to learn that its name exceeds the limit.
func typeSpelling(t *checkedType, limit int) string {
	type frame struct {
		typ  *checkedType
		next int
	}
	stack := []frame{{typ: t, next: -1}}
	var out strings.Builder
	for len(stack) != 0 && out.Len() <= limit {
		i := len(stack) - 1
		f := &stack[i]
		t := f.typ
		if f.next < 0 {
			if t.generic != nil && t.generic.spelling != "" {
				out.WriteString(t.generic.spelling)
				stack = stack[:i]
				continue
			}
			prefix := ""
			if t.generic != nil {
				prefix = t.generic.decl.spelling
			} else {
				prefix = t.spellingPrefix()
			}
			out.WriteString(prefix)
			if t.argumentCount() == 0 {
				stack = stack[:i]
				continue
			}
			f.next = 0
			if !t.array() && t.kind != sliceKind {
				out.WriteByte('[')
			}
		}
		if f.next == t.argumentCount() {
			if !t.array() && t.kind != sliceKind {
				out.WriteByte(']')
			}
			stack = stack[:i]
			continue
		}
		if f.next != 0 {
			out.WriteString(", ")
		}
		child := t.argument(f.next)
		f.next++
		stack = append(stack, frame{typ: child, next: -1})
	}
	if out.Len() > limit {
		return ""
	}
	return out.String()
}

func (t *checkedType) spellingPrefix() string {
	// exhaustiveness: omit unknownKind parameterKind
	switch t.kind {
	case structKind, unionKind, resourceKind, distinctKind:
		if t.vector() {
			return t.record.Name.Text
		}
		return t.declaredName
	case arrayKind, sliceKind:
		prefix, length := "", ""
		if t.columns {
			prefix = "soa "
		}
		if t.array() {
			length = strconv.FormatInt(t.length, 10)
		}
		return prefix + "[" + length + "]"
	case boolKind:
		return "bool"
	case integerKind, floatKind:
		letter := "i"
		if t.kind == floatKind {
			letter = "f"
		} else if t.unsigned {
			letter = "u"
		}
		return letter + strconv.Itoa(t.bits)
	case optionKind:
		return "Option"
	case resultKind:
		return "Result"
	case handleKind:
		return "Handle"
	case listKind:
		return "List"
	case poolKind:
		return "Pool"
	case mapKind:
		return "Map"
	case arenaKind:
		return "Arena"
	case stringKind:
		return "str"
	default:
		panic("unexpected type in a use")
	}
}
