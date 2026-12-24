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
	tree    *ast.Program
	program *check.Program
	seen    map[check.Type]bool
}

func newCABI(tree *ast.Program, program *check.Program) cABI {
	return cABI{tree: tree, program: program, seen: make(map[check.Type]bool)}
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

func (a cABI) parameters(e *ast.Extern, named bool) string {
	if len(e.Params) == 0 {
		return "void"
	}
	params := make([]string, 0, len(e.Params))
	for _, p := range e.Params {
		name := ""
		if named {
			name = p.Name.Text
		}
		params = append(params, a.parameter(a.program.Resolve(p.Type), name, p.Mode.Kind))
	}
	return strings.Join(params, ", ")
}

func abiResult(t check.Type) (result check.Type, pointer bool) {
	if t != (check.Type{}) && t.Kind() == check.OptionKind {
		return t.Elem(), true
	}
	return t, false
}

func (a cABI) collectExternal(e *ast.Extern, emit func(check.Type)) {
	for _, p := range e.Params {
		a.collect(a.program.Resolve(p.Type), emit)
	}
	a.collect(a.program.Resolve(e.Result), emit)
}

// Visit each named type after its dependencies, in first-use order.
func (a cABI) collect(t check.Type, emit func(check.Type)) {
	if t == (check.Type{}) || a.seen[t] {
		return
	}
	a.seen[t] = true
	// exhaustiveness: omit UnknownKind ListKind ArenaKind UnionKind ResultKind PoolKind MapKind HandleKind parameterKind
	switch t.Kind() {
	case check.ArrayKind, check.SliceKind, check.OptionKind:
		a.collect(t.Elem(), emit)
	case check.ResourceKind:
		emit(t)
	case check.StructKind:
		for i := range a.program.FieldCount(t) {
			_, field := a.program.Field(t, i)
			a.collect(field, emit)
		}
		emit(t)
	case check.StringKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.DistinctKind:
	default:
		panic("unexpected external value")
	}
}

func (a cABI) emitType(out io.Writer, t check.Type) {
	tag := a.tag(t)
	if t.Kind() == check.ResourceKind {
		fmt.Fprintf(out, "struct %s;\n", tag)
		return
	}
	fmt.Fprintf(out, "struct %s {\n", tag)
	for i := range a.program.FieldCount(t) {
		name, field := a.program.Field(t, i)
		fmt.Fprintf(out, "    %s;\n", a.declaration(field, abiName(name), false, false))
	}
	fmt.Fprintln(out, "};")
}

func (g *generator) emitABIType(t check.Type) {
	out := &g.resources
	g.abi.emitType(out, t)
	if t.Kind() == check.ResourceKind {
		return
	}
	tag := g.abi.tag(t)
	fmt.Fprintf(out, "_Static_assert(sizeof(struct %[1]s) == %[2]d && _Alignof(struct %[1]s) == %[3]d, \"layout of %[1]s\");\n", tag, t.Size(), t.Align())
	for i := range g.program.FieldCount(t) {
		name, _ := g.program.Field(t, i)
		fmt.Fprintf(out, "_Static_assert(__builtin_offsetof(struct %s, %s) == %d, \"field offset\");\n",
			tag, abiName(name), g.program.FieldOffset(t, i))
	}
	if t.VectorWidth() == 0 {
		fmt.Fprintf(out, "typedef struct %s %s;\n", tag, g.topName(t.NameToken()))
	}
}

func (g *generator) prepareABI() {
	if len(g.program.Externals()) == 0 {
		return
	}
	g.abi = newCABI(g.tree, &g.program)
	g.resources.WriteString(strings.TrimPrefix(cFeatureMacros, "\n"))
	g.resources.WriteString("#include <stdbool.h>\n#include <stdint.h>\n#define chd_stringify_raw(x) #x\n#define chd_stringify(x) chd_stringify_raw(x)\n")
	for width := 2; width <= 4; width++ {
		t := check.VectorType(width)
		g.abi.collect(t, g.emitABIType)
		fmt.Fprintf(&g.resources, "typedef struct %s chd_vec%d;\n", g.abi.tag(t), width)
	}
	for _, e := range g.program.Externals() {
		g.abi.collectExternal(e, g.emitABIType)
	}
}

func arrayStorage(t check.Type) bool {
	return t.Kind() == check.ArrayKind && !t.Columns() && t.Length() > 0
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
	if g.abi.seen != nil {
		return g.arrayStorageType(t)
	}
	return g.typeNames[t]
}

// arrayStorageType names the C array form of 14.16. emitType writes it only
// if nativeArray or mapArrayStorage holds for the array.
func (g *generator) arrayStorageType(t check.Type) string {
	name := g.typeNames[t]
	if arrayStorage(t) {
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
