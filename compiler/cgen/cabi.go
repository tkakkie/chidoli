package cgen

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// cABI describes the types shared with separately compiled C (27.2, 27.6).
// Keep declarators independent of the typedefs used to lower Chidoli values.
type cABI struct {
	tree *ast.Program
	seen map[check.Type]bool
}

func (a cABI) tag(t check.Type) string {
	n := t.NameToken()
	if n.File != 0 {
		return a.tree.QualifiedName(n, "_")
	}
	s := n.Text
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	switch s {
	case "BUFSIZ", "EOF", "I", "INFINITY", "NAN", "NULL", "WEOF":
		return "struct_" + s
	}
	if len(s) > 1 && s[0] == 'E' && (upper(s[1]) || s[1] >= '0' && s[1] <= '9') ||
		len(s) > 3 && (s[:3] == "SIG" && upper(s[3]) ||
			(s[:3] == "PRI" || s[:3] == "SCN") && (s[3] == 'X' || s[3] >= 'a' && s[3] <= 'z')) {
		return "struct_" + s
	}
	return s
}

func abiName(s string) string {
	const reserved = " alignas alignof and_eq asm assert auto bitand bitor bool break case char compl complex const constexpr continue default do double else enum errno extern false float for fpclassify goto if imaginary inline int " +
		"isfinite isgreater isgreaterequal isinf isless islessequal islessgreater isnan isnormal isunordered kill_dependency linux long math_errhandling noreturn not_eq nullptr offsetof or_eq register restrict return " +
		"setjmp short signbit signed sizeof static static_assert stderr stdin stdout struct switch thread_local true typedef typeof typeof_unqual union unix unsigned va_arg va_copy va_end va_start void volatile while xor xor_eq "
	switch {
	case strings.HasPrefix(s, "atomic_"):
		return s + "__"
	case strings.HasSuffix(s, "_t") || strings.Contains(reserved, " "+s+" "):
		return s + "_"
	default:
		return s
	}
}

func primitiveCType(t check.Type) string {
	// exhaustiveness: omit UnknownKind StructKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.BoolKind:
		return "bool"
	case check.IntegerKind:
		prefix := ""
		if t.Unsigned() {
			prefix = "u"
		}
		return prefix + "int" + strconv.Itoa(t.Bits()) + "_t"
	case check.FloatKind:
		switch t.Bits() {
		case 32:
			return "float"
		case 64:
			return "double"
		default:
			panic("unexpected float width")
		}
	default:
		panic("expected C primitive")
	}
}

func (a cABI) declaration(t check.Type, name string, pointer, readOnly bool) string {
	if t == (check.Type{}) {
		if name != "" {
			return "void " + name
		}
		return "void"
	}
	var dims strings.Builder
	for t.Kind() == check.ArrayKind {
		fmt.Fprintf(&dims, "[%d]", t.Length())
		t = t.Elem()
	}
	t = t.Underlying()
	base := ""
	// exhaustiveness: omit UnknownKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind parameterKind
	switch t.Kind() {
	case check.StructKind, check.ResourceKind:
		base = "struct " + a.tag(t)
	case check.BoolKind, check.IntegerKind, check.FloatKind:
		base = primitiveCType(t)
	default:
		panic("unexpected ABI type")
	}
	if readOnly {
		base = "const " + base
	}
	if pointer {
		name = "*" + name
		if dims.Len() != 0 {
			name = "(" + name + ")"
		}
	}
	if name != "" {
		base += " " + name
	}
	return base + dims.String()
}

func (a cABI) parameter(t check.Type, name string, mode lexer.Kind) string {
	if t.Kind() == check.SliceKind || t.Kind() == check.StringKind {
		length := ""
		if name != "" {
			length = " " + name + "_len_"
		}
		return a.declaration(t.Elem(), abiName(name), true, mode == "ref") + ", int64_t" + length
	}
	return a.declaration(t, abiName(name), mode != "", mode == "ref")
}

func (g *generator) collectABI(t check.Type) {
	if t == (check.Type{}) || g.abi.seen[t] {
		return
	}
	// exhaustiveness: omit UnknownKind ListKind ArenaKind UnionKind ResultKind PoolKind MapKind HandleKind parameterKind
	switch t.Kind() {
	case check.ArrayKind, check.StructKind, check.ResourceKind:
		g.abi.seen[t] = true
	case check.SliceKind, check.OptionKind:
		g.collectABI(t.Elem())
		return
	case check.StringKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.DistinctKind:
		return
	default:
		panic("unexpected external value")
	}
	// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind parameterKind
	switch t.Kind() {
	case check.ArrayKind:
		g.collectABI(t.Elem())
	case check.ResourceKind:
		fmt.Fprintf(&g.resources, "struct %s;\n", g.abi.tag(t))
	case check.StructKind:
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			g.collectABI(field)
		}
		g.emitABIStruct(&g.resources, t)
		if t.VectorWidth() == 0 {
			fmt.Fprintf(&g.resources, "typedef struct %s %s;\n", g.abi.tag(t), g.topName(t.NameToken()))
		}
	default:
		panic("unexpected external composite")
	}
}

func (g *generator) emitABIStruct(out io.Writer, t check.Type) {
	tag := g.abi.tag(t)
	fmt.Fprintf(out, "struct %s {\n", tag)
	for i := range g.program.FieldCount(t) {
		name, field := g.program.Field(t, i)
		fmt.Fprintf(out, "    %s;\n", g.abi.declaration(field, abiName(name), false, false))
	}
	fmt.Fprintln(out, "};")
	fmt.Fprintf(out, "_Static_assert(sizeof(struct %[1]s) == %[2]d && _Alignof(struct %[1]s) == %[3]d, \"layout of %[1]s\");\n", tag, t.Size(), t.Align())
	for i := range g.program.FieldCount(t) {
		name, _ := g.program.Field(t, i)
		fmt.Fprintf(out, "_Static_assert(__builtin_offsetof(struct %s, %s) == %d, \"field offset\");\n",
			tag, abiName(name), g.program.FieldOffset(t, i))
	}
}

func (g *generator) prepareABI() {
	if len(g.program.Externals()) == 0 {
		return
	}
	g.abi = cABI{tree: g.tree, seen: make(map[check.Type]bool)}
	g.resources.WriteString("#define _POSIX_C_SOURCE 200809L\n#define _DEFAULT_SOURCE 1\n#define _DARWIN_C_SOURCE 1\n#include <stdbool.h>\n#include <stdint.h>\n#define chd_stringify_raw(x) #x\n#define chd_stringify(x) chd_stringify_raw(x)\n")
	for width := 2; width <= 4; width++ {
		t := check.VectorType(width)
		g.collectABI(t)
		fmt.Fprintf(&g.resources, "typedef struct %s chd_vec%d;\n", g.abi.tag(t), width)
	}
	for _, e := range g.program.Externals() {
		for _, p := range e.Params {
			g.collectABI(g.program.Resolve(p.Type))
		}
		g.collectABI(g.program.Resolve(e.Result))
	}
}

func (g *generator) nativeArray(t check.Type) bool {
	return g.abi.seen != nil && arrayStorage(t)
}

func (g *generator) arrayWrapper(t check.Type) string {
	if g.nativeArray(t) {
		return g.cType(t)
	}
	return ""
}

// elementType names the storage type of a field or a sequence element.
func (g *generator) elementType(t check.Type) string {
	name := g.typeNames[t]
	if g.nativeArray(t) {
		return name + "_data"
	}
	return name
}

// External programs use builtins before the runtime's system headers.
func (g *generator) systemName(name string) string {
	if g.abi.seen == nil {
		return name
	}
	switch name {
	case "NULL":
		return "0"
	case "NAN":
		return "__builtin_nanf(\"\")"
	case "INFINITY":
		return "__builtin_inff()"
	case "size_t":
		return "uint64_t"
	default:
		return "__builtin_" + name
	}
}
