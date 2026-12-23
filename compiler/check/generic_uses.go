package check

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxUseBytes = 4096
const maxUseTokens = 1_000_000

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
	tokens := 0
	for _, root := range c.namedUses {
		if c.generics[root.owner] != nil || seen[root.typ] {
			continue
		}
		start := len(c.genericUses)
		var types []*checkedType
		todo := []*checkedType{root.typ}
		for len(todo) != 0 {
			i := len(todo) - 1
			t := todo[i]
			todo = todo[:i]
			if t == nil || seen[t] {
				continue
			}
			seen[t] = true
			types = append(types, t)
			if g := t.generic; g != nil {
				tokens += g.decl.tokens
				g.spelling = typeSpelling(t, maxUseBytes)
				if tokens > maxUseTokens || g.spelling == "" {
					return &Diagnostics{Diagnostic: lexer.Diagnostic{
						Position: root.at, Code: "E9001", Message: "generic uses exceed the token or name limit",
					}}
				}
				c.genericUses = append(c.genericUses, t)
				todo = append(todo, c.specializeMembers(t)...)
				for _, col := range g.columns {
					if c.useColumns == nil {
						c.useColumns = make(map[*checkedType]lexer.Position)
					}
					if c.useColumns[col].Line == 0 {
						c.useColumns[col] = root.at
					}
				}
			}
			for j := t.argumentCount() - 1; j >= 0; j-- {
				todo = append(todo, t.argument(j))
			}
		}
		var layoutError string
		for _, t := range types {
			c.layout(t)
			if msg := t.layoutError; msg != "" && (layoutError == "" || msg < layoutError) {
				layoutError = msg
			}
		}
		if layoutError != "" {
			return &Diagnostics{Diagnostic: lexer.Diagnostic{
				Position: root.at, Code: "E4012", Message: layoutError,
			}}
		}
		slices.SortFunc(c.genericUses[start:], func(a, b *checkedType) int {
			return cmp.Compare(a.generic.spelling, b.generic.spelling)
		})
		for i := start; i < len(c.genericUses); i++ {
			c.genericUses[i].generic.number = i + 1
		}
	}
	return nil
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
			prefix := t.spellingPrefix()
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
	case structKind:
		return t.record.Name.Text
	case unionKind:
		return t.union.Name.Text
	case distinctKind:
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
	case arenaKind:
		return "Arena"
	case stringKind:
		return "str"
	default:
		panic("unexpected type in a use")
	}
}
