package check

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Translate checks program and, on success, writes its standalone C translation.
// The returned costs are keyed by the C symbols checked against -fstack-usage.
// Zero denotes an external wrapper with a fixed frame limit (19.2).
func Translate(program *ast.Program, path string, virtualClock bool, out io.Writer) (map[string]int64, *Diagnostics, error) {
	return Recording{}.Translate(program, path, virtualClock, out)
}

func (trace Recording) Translate(program *ast.Program, path string, virtualClock bool, out io.Writer) (map[string]int64, *Diagnostics, error) {
	checked, diagnostic := analyzeForTranslation(program)
	if diagnostic != nil {
		return nil, diagnostic, nil
	}
	costs, err := trace.generateC(checked, path, virtualClock, out)
	return costs, nil, err
}

func (trace Recording) generateC(checked checkedProgram, path string, virtualClock bool, out io.Writer) (map[string]int64, error) {
	g := cGenerator{
		program: checked, path: cString(path), Recording: trace,
		typeNames:   make(map[*checkedType]string),
		constants:   make(map[*value]string),
		callSlots:   make(map[string]*parameterSlots),
		staticBytes: staticBytesPerToken * checked.tokenCount,
	}
	costs := make(map[string]int64)
	for _, decl := range checked.decls {
		switch n := decl.(type) {
		case *ast.Extern:
			costs[user(n.Name.Text)] = 0
			g.externalDecl(n)
		case *ast.Struct, *ast.Union, *ast.Distinct:
			g.cType(checked.records[n])
		case *ast.Binding:
			g.emitGlobal(n)
		case *ast.Function:
			costs[user(n.Name.Text)] = checked.bodyInfo.frameCosts[n]
			g.functionDecl(n)
		default:
			panic("unexpected declaration")
		}
	}
	// Register composite types constructed in function bodies in
	// construction order so their typedefs precede all function bodies.
	for _, t := range checked.bodyInfo.compositeTypes {
		g.cType(t)
	}
	g.cType(checked.byteSlice)
	_, err := fmt.Fprintf(out, "#define CHD_BUDGET %d\n#define CHD_MAIN_COST %d\n#define CHD_VIRTUAL_CLOCK %d\nstatic const char chd_path[] = %s;\n",
		stackBudget, costs["chdu_main"], boolNumber(virtualClock), g.path)
	if err != nil {
		return costs, err
	}
	runtime, entry := g.runtime()
	for _, part := range []string{runtime, g.types.String(), g.declarations.String(), g.initializers.String(),
		"static void chd_init_globals(void) {\n", g.globalInit.String(), "}\n"} {
		if _, err := io.WriteString(out, part); err != nil {
			return costs, err
		}
	}
	g.types.Reset()
	g.declarations.Reset()
	g.initializers.Reset()
	g.globalInit.Reset()
	g.code = bufio.NewWriterSize(out, 32<<10)
	var body functionBuffer
	buffered := bufio.NewWriter(&body)
	for _, decl := range checked.decls {
		if fn, ok := decl.(*ast.Function); ok {
			g.emit(fn.Position(), "%s {", g.signature(fn))
			// Buffer one body to learn the peak number of live addresses
			// and parameter structs.
			output, line, next := g.code, g.nextSourceLine, g.next
			g.code, g.peak = buffered, placeSlots{}
			g.functionBody(fn)
			overflow := buffered.Flush() != nil
			end := g.nextSourceLine
			g.code, g.nextSourceLine = output, line
			if g.peak.mut != 0 {
				g.emit(fn.Position(), "void *volatile chd_mut[%d];", g.peak.mut)
			}
			if g.peak.ref != 0 {
				g.emit(fn.Position(), "const void *volatile chd_ref[%d];", g.peak.ref)
			}
			for _, callee := range slices.Sorted(maps.Keys(g.callSlots)) {
				for _, slot := range g.callSlots[callee].names {
					g.emit(fn.Position(), "%s %s;", paramsType(callee), slot)
				}
			}
			if overflow {
				// Stream large bodies now that their storage is declared.
				buffered.Reset(&body)
				g.next = next
				g.functionBody(fn)
			} else {
				g.code.Write(body.Bytes())
				g.nextSourceLine = end
			}
			body.Reset()
		}
	}
	if err := g.code.Flush(); err != nil {
		return costs, err
	}
	_, err = io.WriteString(out, entry)
	return costs, err
}

type cGenerator struct {
	program checkedProgram
	Recording
	nextSourceLine                                int
	path                                          string
	next                                          int
	calls                                         int
	userCalls                                     int
	live, peak                                    placeSlots
	callSlots                                     map[string]*parameterSlots
	typeNames                                     map[*checkedType]string
	arrayCount, viewCount, taggedCount            int
	constants                                     map[*value]string
	staticBytes                                   int
	paramAccess                                   map[string]string
	blocks                                        []exitBlock
	destination, returnValue                      string
	loopDepth                                     int
	types, declarations, initializers, globalInit strings.Builder
	code                                          *bufio.Writer
}

const userPrefix = "chdu_"

func user(name string) string { return userPrefix + name }

func cString(s string) string {
	var result strings.Builder
	result.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\\' || ch == '"':
			result.WriteByte('\\')
			result.WriteByte(ch)
		case ch == '?' || ch < 0x20 || ch > 0x7e:
			fmt.Fprintf(&result, "\\%03o", ch)
		default:
			result.WriteByte(ch)
		}
	}
	result.WriteByte('"')
	return result.String()
}

// emit writes one C line and tracks the preprocessor's next logical line.
func (g *cGenerator) emit(at lexer.Position, format string, args ...any) {
	line := g.code.AvailableBuffer()
	if g.nextSourceLine == 0 {
		line = fmt.Appendf(line, "#line %d %s\n", at.Line, g.path)
	} else if g.nextSourceLine != at.Line {
		line = append(line, "#line "...)
		line = strconv.AppendInt(line, int64(at.Line), 10)
		line = append(line, '\n')
	}
	line = fmt.Appendf(line, format, args...)
	g.code.Write(append(line, '\n')) // Flush returns the first write error.
	g.nextSourceLine = at.Line + 1
}

func primitiveName(t *checkedType) string {
	// exhaustiveness: omit unknownKind structKind arrayKind stringKind sliceKind listKind arenaKind unionKind distinctKind optionKind resultKind
	switch t.kind {
	case boolKind:
		return "bool"
	case floatKind:
		return fmt.Sprintf("f%d", t.bits)
	case integerKind:
		if t.unsigned {
			return fmt.Sprintf("u%d", t.bits)
		}
		return fmt.Sprintf("i%d", t.bits)
	default:
		panic("expected a primitive type")
	}
}

func (g *cGenerator) cType(t *checkedType) string {
	if t == nil {
		return "void"
	}
	if name := g.typeNames[t]; name != "" {
		return name
	}
	// Emit each typedef after its dependencies, visiting fields in order.
	type frame struct {
		typ  *checkedType
		next int
	}
	var inline [8]frame
	stack := append(inline[:0], frame{typ: t})
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		var child *checkedType
		// exhaustiveness: omit unknownKind
		switch f.typ.kind {
		case unionKind, optionKind, resultKind:
			for f.next < f.typ.caseCount() {
				child = g.payload(f.typ, f.next)
				if child != nil {
					break
				}
				f.next++
			}
		case distinctKind:
			if f.next == 0 {
				child = f.typ.base
			}
		case structKind:
			fields := g.program.fields[f.typ.record]
			if f.next < len(fields) {
				child = g.program.types[fields[f.next].Type]
			}
		case arrayKind, stringKind, sliceKind, listKind:
			if f.next == 0 {
				child = f.typ.elem
			}
		case boolKind, integerKind, floatKind, arenaKind:
		default:
			panic("unexpected C type dependency")
		}
		if child != nil {
			f.next++
			if g.typeNames[child] == "" {
				stack = append(stack, frame{typ: child})
			}
			continue
		}
		g.emitType(f.typ)
		stack = stack[:i]
	}
	return g.typeNames[t]
}

func (g *cGenerator) emitType(t *checkedType) {
	var name string
	assertLayout := func(align int64) {
		fmt.Fprintf(&g.types, "_Static_assert(sizeof(%s) == %d && _Alignof(%s) == %d, \"layout of %s\");\n",
			name, t.size, name, align, name)
	}
	// exhaustiveness: omit unknownKind
	switch t.kind {
	case distinctKind:
		name = g.typeNames[t.base]
		assertLayout(t.align)
	case unionKind, optionKind, resultKind:
		name = g.taggedType(t)
		assertLayout(t.align)
	case stringKind:
		name = "chd_str" // Defined and checked by the runtime.
	case arenaKind:
		name = "chd_arena"
	case sliceKind, listKind:
		elem := g.typeNames[t.elem]
		if g.code != nil {
			panic("missing C view typedef")
		}
		kind, capacity := "slice", ""
		if t.kind == listKind {
			kind, capacity = "list", " int64_t cap;"
		}
		name = fmt.Sprintf("chd_%s_%d", kind, g.viewCount)
		g.viewCount++
		fmt.Fprintf(&g.types, "typedef struct { %s *p; int64_t len;%s } %s;\n", elem, capacity, name)
		assertLayout(8)
	case structKind:
		if g.code != nil {
			panic("missing C record typedef")
		}
		name = user(t.record.Name.Text)
		fields := g.program.fields[t.record]
		fmt.Fprintf(&g.types, "typedef struct %s {\n", name)
		for _, field := range fields {
			fmt.Fprintf(&g.types, "%s %s;\n", g.typeNames[g.program.types[field.Type]], user(field.Name.Text))
		}
		fmt.Fprintf(&g.types, "} %s;\n", name)
		assertLayout(t.align)
	case arrayKind:
		if g.code != nil {
			panic("missing C array typedef")
		}
		name = fmt.Sprintf("chd_arr_%d", g.arrayCount)
		g.arrayCount++
		if t.length == 0 {
			fmt.Fprintf(&g.types, "typedef struct { char unused; } %s;\n", name)
		} else {
			fmt.Fprintf(&g.types, "typedef struct { %s e[%d]; } %s;\n", g.typeNames[t.elem], t.length, name)
		}
		assertLayout(t.align)
	case integerKind:
		prefix := ""
		if t.unsigned {
			prefix = "u"
		}
		name = fmt.Sprintf("%sint%d_t", prefix, t.bits)
	case boolKind:
		name = "bool"
	case floatKind:
		switch t.bits {
		case 32:
			name = "float"
		case 64:
			name = "double"
		default:
			panic("unexpected float width")
		}
	default:
		panic("unexpected checked type")
	}
	g.typeNames[t] = name
}

func (t *checkedType) scalarConstant() bool {
	// exhaustiveness: omit unknownKind stringKind sliceKind listKind arenaKind distinctKind
	switch t.underlying().kind {
	case boolKind, integerKind, floatKind:
		return true
	case structKind, arrayKind, unionKind, optionKind, resultKind:
		return false
	default:
		panic("unexpected constant type")
	}
}

func (g *cGenerator) formatScalarConstant(t *checkedType, v *value) string {
	t = t.underlying()
	// exhaustiveness: omit unknownKind structKind arrayKind stringKind sliceKind listKind arenaKind unionKind distinctKind optionKind resultKind
	switch t.kind {
	case integerKind:
		if t.unsigned {
			return g.scalar(t, v.integer.Uint64())
		}
		return g.scalar(t, uint64(v.integer.Int64()))
	case floatKind:
		return g.scalar(t, math.Float64bits(v.float))
	case boolKind:
		return strconv.FormatBool(v.boolean)
	default:
		panic("expected scalar constant")
	}
}

func (g *cGenerator) scalar(t *checkedType, bits uint64) string {
	t = t.underlying()
	// exhaustiveness: omit unknownKind boolKind structKind arrayKind stringKind sliceKind listKind arenaKind unionKind distinctKind optionKind resultKind
	switch t.kind {
	case integerKind:
		if t.unsigned {
			return fmt.Sprintf("(%s)UINT64_C(%d)", g.cType(t), bits)
		}
		n := int64(bits)
		if n == math.MinInt64 {
			return "INT64_MIN"
		}
		if n < 0 {
			return fmt.Sprintf("(%s)(-INT64_C(%d))", g.cType(t), -n)
		}
		return fmt.Sprintf("(%s)INT64_C(%d)", g.cType(t), n)
	case floatKind:
		f := math.Float64frombits(bits)
		switch {
		case math.IsNaN(f):
			return "NAN"
		case math.IsInf(f, 1):
			return "INFINITY"
		case math.IsInf(f, -1):
			return "-INFINITY"
		}
		s := strconv.FormatFloat(f, 'x', -1, t.bits)
		if t.bits == 32 {
			s += "f"
		}
		return s
	default:
		panic("expected numeric scalar")
	}
}

func (g *cGenerator) emitGlobal(n *ast.Binding) {
	global := g.program.globals[n]
	t, v, name := global.typ, global.value, user(n.Name.Text)
	if t.scalarConstant() {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", g.cType(t), name, g.formatScalarConstant(t, v))
		return
	}
	if data := g.staticConstant(t, v); data != "" {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", g.cType(t), name, data)
		return
	}
	// Composite globals have static zero initialization. Populate nonzero
	// values before entering user code, without expanding a filled array.
	fmt.Fprintf(&g.declarations, "static %s %s;\n", g.cType(t), name)
	g.initialize(t, v, name)
}

const (
	staticConstantEntries  = 16
	staticInitializerBytes = 1 << 10
	staticObjectBytes      = 4 << 10
	staticZeroPayloadDepth = 16
	// Each token occupies at least one source byte, except EOF and a
	// possible final synthetic line ending. This caps the combined size of
	// composite static objects and their initializer text at 12 bytes per
	// source byte plus 24.
	staticBytesPerToken = 12
)

func (g *cGenerator) staticConstant(t *checkedType, v *value) string {
	// Keep zeros in implicit storage and keep sparse objects from filling
	// the executable. C compilers can recurse through types even with flat
	// designators, so also bound type depth (14.5).
	limit := min(staticInitializerBytes, g.staticBytes-int(t.size))
	if v.isZero() || t.size > staticObjectBytes || t.depth > 256 || limit < 2 {
		return ""
	}
	var data, designator [staticInitializerBytes]byte
	out := append(data[:0], '{')
	limit-- // Leave room for the closing brace.
	entries := staticConstantEntries
	const assign, separator = " = ", ", "
	const entryOverhead = len(assign) + len(separator)
	// Check before extending a path. Flat designators avoid nesting C braces
	// but can otherwise expand both deeply nested values and repeated copies.
	extend := func(path []byte, prefix, suffix string) []byte {
		if len(path)+len(prefix)+len(suffix)+entryOverhead+1 > limit-len(out) {
			return nil
		}
		return append(append(path, prefix...), suffix...)
	}
	entry := func(path []byte, literal string) bool {
		if len(path)+entryOverhead+len(literal) > limit-len(out) {
			return false
		}
		out = append(out, path...)
		out = append(out, assign...)
		out = append(out, literal...)
		out = append(out, separator...)
		entries--
		return true
	}
	var walk func(*checkedType, *value, []byte) bool
	walk = func(t *checkedType, v *value, path []byte) bool {
		if path == nil || entries == 0 {
			return false
		}
		if t.scalarConstant() {
			return entry(path, g.formatScalarConstant(t, v))
		}
		if v.isZero() {
			// Only tagged payloads need an explicit zero initializer.
			return t.depth <= staticZeroPayloadDepth && entry(path, "{0}")
		}
		// Each child costs at least one entry, even when a fill shares it.
		// exhaustiveness: omit unknownKind boolKind integerKind floatKind stringKind sliceKind listKind arenaKind distinctKind
		switch t.kind {
		case structKind:
			if len(v.elements) > entries {
				return false
			}
			for i, child := range v.elements {
				if entries == 0 {
					return false
				}
				if child.isZero() {
					entries--
					continue
				}
				field := g.program.fields[t.record][i]
				if !walk(g.program.types[field.Type], child, extend(path, "."+userPrefix, field.Name.Text)) {
					return false
				}
			}
		case arrayKind:
			if t.length > int64(entries) {
				return false
			}
			for i := range int(t.length) {
				if entries == 0 {
					return false
				}
				child := v.repeated
				if child == nil {
					child = v.elements[i]
				}
				if child.isZero() {
					entries--
					continue
				}
				if !walk(t.elem, child, extend(path, ".e[", strconv.Itoa(i)+"]")) {
					return false
				}
			}
		case unionKind, optionKind, resultKind:
			tag := strconv.Itoa(v.tag)
			tagPath := extend(path, ".tag", "")
			if tagPath == nil || !entry(tagPath, tag) {
				return false
			}
			if len(v.elements) != 0 {
				return walk(g.payload(t, v.tag), v.elements[0], extend(path, ".u.e", tag))
			}
		default:
			panic("unexpected composite constant")
		}
		return true
	}
	if !walk(t, v, designator[:0]) {
		return ""
	}
	out = append(out, '}')
	// Only emitted objects and their initializers spend the program budget.
	g.staticBytes -= int(t.size) + len(out)
	return string(out)
}

func (g *cGenerator) initialize(t *checkedType, v *value, place string) {
	type frame struct {
		typ  *checkedType
		val  *value
		next int
		body []byte
	}
	var inline [8]frame
	stack := inline[:0]
	// Reserve the name on entry and emit its definition after its children.
	add := func(t *checkedType, v *value, place string, out []byte) []byte {
		if t.scalarConstant() {
			return fmt.Appendf(out, "%s = %s;\n", place, g.formatScalarConstant(t, v))
		}
		if v.isZero() {
			return out
		}
		name := g.constants[v]
		if name == "" {
			name = fmt.Sprintf("chd_init_%d", len(g.constants))
			g.constants[v] = name
			f := frame{typ: t, val: v}
			if v.tag != 0 {
				f.body = fmt.Appendf(nil, "chd_out->tag = %d;\n", v.tag)
			}
			stack = append(stack, f)
		}
		return fmt.Appendf(out, "%s(&%s);\n", name, place)
	}
	g.globalInit.Write(add(t, v, place, nil))
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		t, v, next := f.typ, f.val, f.next
		f.next++
		switch {
		case v.repeated == nil && next == len(v.elements) || v.repeated != nil && next == 1:
			fmt.Fprintf(&g.initializers, "static void %s(%s *chd_out) {\n%s}\n", g.constants[v], g.cType(t), f.body)
			stack = stack[:i]
		case t.kind == structKind:
			field := g.program.fields[t.record][next]
			body := add(g.program.types[field.Type], v.elements[next], "chd_out->"+user(field.Name.Text), f.body)
			stack[i].body = body
		case t.kind == arrayKind && v.repeated != nil:
			body := add(t.elem, v.repeated, "chd_out->e[0]", f.body)
			stack[i].body = fmt.Appendf(body, "for (size_t chdt_0 = 1; chdt_0 < %d; ++chdt_0) chd_out->e[chdt_0] = chd_out->e[0];\n", t.length)
		case t.kind == arrayKind:
			body := add(t.elem, v.elements[next], fmt.Sprintf("chd_out->e[%d]", next), f.body)
			stack[i].body = body
		case t.kind == unionKind || t.kind == optionKind || t.kind == resultKind:
			body := add(g.payload(t, v.tag), v.elements[0], fmt.Sprintf("chd_out->u.e%d", v.tag), f.body)
			stack[i].body = body
		default:
			panic("unexpected composite constant")
		}
	}
}

func paramsType(name string) string    { return "chd_params_" + name }
func costName(fn *ast.Function) string { return "chd_cost_" + fn.Name.Text }

func pointerParam(mode lexer.Kind, t *checkedType) bool {
	switch t.kind {
	case sliceKind, stringKind:
		return false
	case unknownKind, boolKind, integerKind, floatKind, structKind, arrayKind, listKind, arenaKind, unionKind, distinctKind, optionKind, resultKind:
		return mode != ""
	default:
		panic("unexpected parameter type")
	}
}

func (g *cGenerator) paramType(mode lexer.Kind, t *checkedType) string {
	name := g.cType(t)
	if pointerParam(mode, t) {
		if mode == "ref" {
			name = "const " + name
		}
		name += " *"
	}
	return name
}

func (g *cGenerator) signature(fn *ast.Function) string {
	params := "void"
	if len(fn.Params) != 0 {
		params = "const " + paramsType(fn.Name.Text) + " *chd_args"
	}
	// Keep even uncalled static functions in the stack report.
	return fmt.Sprintf("static __attribute__((used)) __attribute__((noinline)) %s %s(%s)", g.cType(g.program.types[fn.Result]), user(fn.Name.Text), params)
}

func (g *cGenerator) parameterStruct(fn *ast.Function) {
	if len(fn.Params) != 0 {
		fmt.Fprintln(&g.declarations, "typedef struct {")
		for _, p := range fn.Params {
			fmt.Fprintf(&g.declarations, "%s %s;\n", g.paramType(p.Mode.Kind, g.program.types[p.Type]), user(p.Name.Text))
		}
		fmt.Fprintf(&g.declarations, "} %s;\n", paramsType(fn.Name.Text))
	}
}

func (g *cGenerator) functionDecl(fn *ast.Function) {
	g.parameterStruct(fn)
	fmt.Fprintf(&g.declarations, "enum { %s = %d };\n%s;\n", costName(fn), g.program.bodyInfo.frameCosts[fn], g.signature(fn))
}

func (g *cGenerator) externalDecl(e *ast.Extern) {
	fn := externalHead(e)
	g.parameterStruct(fn)
	types, args := []string{}, []string{}
	for _, p := range fn.Params {
		types = append(types, g.cType(g.program.types[p.Type]))
		args = append(args, "chd_args->"+user(p.Name.Text))
	}
	if len(types) == 0 {
		types = append(types, "void")
	}
	result, params := g.cType(g.program.types[fn.Result]), strings.Join(types, ", ")
	symbol := string(e.Symbol.Value)
	out := &g.declarations
	if !g.Replay {
		fmt.Fprintf(out, "extern %s chdx_%s(%s) __asm__(chd_stringify(__USER_LABEL_PREFIX__) %q);\n", result, symbol, params, symbol)
		fmt.Fprintf(out, "static %s (*const chd_keep_%s)(%s) __attribute__((used)) = &chdx_%s;\n", result, symbol, params, symbol)
	}
	if g.Hash != "" {
		g.traceWrapper(fn, symbol, args)
		return
	}
	ret := ""
	if fn.Result != nil {
		ret = "return "
	}
	fmt.Fprintf(out, "%s { %schdx_%s(%s); }\n", g.signature(fn), ret, symbol, strings.Join(args, ", "))
}

// Keep generated C within a fixed memory budget even for a single huge
// expression. On overflow bufio stops writing, but generation continues
// to count the remaining live addresses and parameter structs.
type functionBuffer struct{ bytes.Buffer }

func (b *functionBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, io.ErrShortBuffer
	}
	return b.Buffer.Write(p)
}

type placeSlots struct{ ref, mut int }

type parameterSlots struct {
	names []string
	live  int
}

func (g *cGenerator) functionBody(fn *ast.Function) {
	g.userCalls = 0
	clear(g.callSlots)
	clear(g.paramAccess)
	if len(fn.Params) != 0 {
		g.copyParams(fn)
	}
	g.destination, g.returnValue = "", ""
	exits := g.program.bodyInfo.exits[fn]
	if exits.hasDefer {
		g.destination = g.temp()
		g.emit(fn.Position(), "int %s;", g.destination)
	}
	if fn.Result != nil && (exits.hasDefer || exits.propagates) {
		g.returnValue = g.storage(fn.Position(), g.program.types[fn.Result], "")
	}
	g.blockCode(fn.Body, "")
	if fn.Result != nil {
		// The checker has proved that control cannot reach this point.
		g.emit(fn.Body.Close, "__builtin_unreachable();")
	}
	g.emit(fn.Body.Close, "}")
}

func (g *cGenerator) copyParams(fn *ast.Function) {
	if g.paramAccess == nil {
		g.paramAccess = make(map[string]string)
	}
	copied := false
	for _, p := range fn.Params {
		t, name := g.program.types[p.Type], user(p.Name.Text)
		member := "chd_args->" + name
		// exhaustiveness: omit distinctKind
		switch t.underlying().kind {
		case boolKind, arrayKind, structKind, unionKind, optionKind, resultKind:
			if !pointerParam(p.Mode.Kind, t) {
				g.paramAccess[p.Name.Text] = member
				continue
			}
		case unknownKind, integerKind, floatKind, stringKind, sliceKind, listKind, arenaKind:
		default:
			panic("unexpected parameter type")
		}
		g.emit(p.Position(), "%s const %s = %s;", g.paramType(p.Mode.Kind, t), name, member)
		if pointerParam(p.Mode.Kind, t) {
			g.paramAccess[p.Name.Text] = "(*" + name + ")"
		}
		g.emit(p.Position(), "(void)%s;", name)
		copied = true
	}
	if !copied {
		g.emit(fn.Position(), "(void)chd_args;")
	}
}

func (g *cGenerator) temp() string {
	g.next++
	return fmt.Sprintf("chdt_%d", g.next)
}

func (g *cGenerator) storage(at lexer.Position, t *checkedType, init string) string {
	name := g.temp()
	if init != "" {
		init = " = " + init
	}
	g.emit(at, "%s %s%s;", g.cType(t), name, init)
	return name
}

func (g *cGenerator) stop(code string, at lexer.Position, message string) {
	g.emit(at, "chd_stop(\"%s\", %d, %d, %s);", code, at.Line, at.Column, cString(message))
}

func (g *cGenerator) guard(cond, code string, at lexer.Position, message string) {
	g.emit(at, "if (%s) chd_stop(\"%s\", %d, %d, %s);", cond, code, at.Line, at.Column, cString(message))
}

func (g *cGenerator) info(e ast.Expr) bodyExpression {
	info := g.program.bodyInfo.expressions[ungroup(e).ExprID()]
	if info.typ == nil {
		panic("missing checked expression")
	}
	return info
}

func (g *cGenerator) blockCode(block *ast.Block, mark string) {
	depth := len(g.blocks)
	g.blocks = append(g.blocks, exitBlock{mark: mark})
	for _, stmt := range block.Stmts {
		at := stmt.Position()
		switch n := stmt.(type) {
		case *ast.Match:
			g.matchCode(n)
		case *ast.Binding:
			var init string
			if n.Value != nil {
				init = " = " + g.expression(n.Value)
			}
			g.emit(at, "%s %s%s;", g.cType(g.program.bodyInfo.bindings[n].typ), user(n.Name.Text), init)
		case *ast.Assign:
			live := g.live
			place := g.access(n.Target, "mut")
			right := g.expression(n.Value)
			if n.Op.Kind != "=" {
				t := g.info(n.Target).typ
				left := g.storage(n.Op.Position, t, place)
				op := n.Op
				op.Kind = lexer.Kind(strings.TrimSuffix(string(op.Kind), "="))
				right = g.binaryCode(op, t, left, right)
			}
			g.emit(at, "%s = %s;", place, right)
			g.live = live
		case *ast.CallStmt:
			g.callCode(n.Call, nil)
		case *ast.If:
			g.ifCode(n)
		case *ast.For:
			g.loopCode(n)
		case *ast.Defer:
			b := &g.blocks[depth]
			b.calls = append(b.calls, deferredCall{n.Call, g.temp()})
		case *ast.Jump:
			var value string
			if n.Value != nil {
				value = g.expression(n.Value)
			}
			g.leave(at, n.Keyword, value)
		case *ast.Arena:
			g.arenaCode(n)
		default:
			panic("unexpected statement syntax")
		}
	}
	g.leave(block.Close, "", "")
	g.finishBlock(block.Close)
}

func (g *cGenerator) arenaCode(n *ast.Arena) {
	at := n.Position()
	g.emit(at, "{")
	capacity := g.expression(n.Capacity)
	mark := g.temp()
	g.emit(at, "chd_arena_mark %s;", mark)
	g.emit(at, "%s.chd_open = chd_open; %s.chd_top = chd_top;", mark, mark)
	g.emit(at, "chd_arena %s = chd_begin_arena(%s, %d, %d);", user(n.Name.Text), capacity, at.Line, at.Column)
	g.blockCode(n.Body, mark)
	g.emit(n.Body.Close, "}")
}

func (g *cGenerator) ifCode(n *ast.If) {
	var end string
	if n.ElseIf != nil {
		end = g.temp()
	}
	for n.ElseIf != nil {
		cond := g.expression(n.Cond)
		g.emit(n.Position(), "if (%s) {", cond)
		g.blockCode(n.Then, "")
		g.emit(n.Then.Close, "goto %s;", end)
		g.emit(n.Then.Close, "}")
		n = n.ElseIf
	}
	cond := g.expression(n.Cond)
	g.emit(n.Position(), "if (%s) {", cond)
	g.blockCode(n.Then, "")
	close := n.Then.Close
	if n.Else != nil {
		g.emit(close, "} else {")
		g.blockCode(n.Else, "")
		close = n.Else.Close
	}
	g.emit(close, "}")
	if end != "" {
		g.emit(close, "%s: ;", end)
	}
}

func (g *cGenerator) loopCode(n *ast.For) {
	if n.Start != nil {
		start, end := g.expression(n.Start), g.expression(n.End)
		counter := user(n.Counter.Text)
		g.emit(n.Position(), "for (%s %s = %s; %s < %s; ++%s) {", g.cType(g.program.bodyInfo.counters[n]), counter, start, counter, end, counter)
	} else {
		g.emit(n.Position(), "for (;;) {")
		if n.Cond != nil {
			g.emit(n.Position(), "if (!%s) break;", g.expression(n.Cond))
		}
	}
	oldDepth := g.loopDepth
	g.loopDepth = len(g.blocks)
	g.blockCode(n.Body, "")
	g.loopDepth = oldDepth
	g.emit(n.Body.Close, "}")
}
