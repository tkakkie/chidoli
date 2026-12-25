package cgen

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
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// StackFrames describes the symbols in the generated C. A zero cost denotes
// an external wrapper with a fixed frame limit (19.2).
type StackFrames struct {
	Costs   map[string]int64
	Columns map[string]bool
	Runtime map[string]bool
	// Inline has the functions that the first compilation of rule 11.8 always inlines.
	Inline map[string]bool
}

// Translate checks program and, on success, writes its standalone C translation.
// The functions in singleLoops, by their C names, have each loop over column
// slices once: the last build of rule 11.8 does not optimize them, and there
// each copy would have its own storage for temporary values.
func (trace Recording) Translate(program *ast.Program, path string, virtualClock bool, singleLoops map[string]bool, out io.Writer) (StackFrames, *check.Diagnostics, error) {
	checked, diagnostic := check.AnalyzeForTranslation(program)
	if diagnostic != nil {
		return StackFrames{}, diagnostic, nil
	}
	frames, err := trace.generateC(program, checked, path, virtualClock, singleLoops, out)
	return frames, nil, err
}

func (trace Recording) generateC(tree *ast.Program, checked check.Program, path string, virtualClock bool, singleLoops map[string]bool, out io.Writer) (StackFrames, error) {
	frames := StackFrames{
		Costs:   make(map[string]int64),
		Columns: make(map[string]bool),
		Runtime: make(map[string]bool),
		Inline:  make(map[string]bool),
	}
	g := generator{
		program: checked, tree: tree, Recording: trace,
		runtimeSymbols: frames.Runtime,
		maxAlignment:   check.MaxAlignment,
		typeNames:      make(map[check.Type]string),
		constants:      make(map[check.Constant]string),
		externSymbols:  make(map[string]bool),
		staticBytes:    staticBytesPerToken * tree.TokenCount,
	}
	g.sourcePaths(path)
	g.prepareABI()
	costs := frames.Costs
	type function struct {
		fn   *ast.Function
		body *check.Body
	}
	var functions []function
	add := func(fn *ast.Function, body *check.Body) {
		names := g.functionNames(fn.Name, body.UseNumber())
		costs[names.symbol] = body.FrameCost()
		g.functionDecl(fn, body, names)
		functions = append(functions, function{fn, body})
	}
	for _, decl := range tree.Decls {
		switch n := decl.(type) {
		case *ast.Import:
		case *ast.Extern:
			names := g.functionNames(n.Name, 0)
			costs[names.symbol] = 0
			g.externalDecl(n, names)
		case *ast.Resource:
			// Introduce the C tag before any system header can define a macro for it.
			t := checked.DeclType(n)
			alias := resourceTag(g.topName(n.Name))
			tag := alias
			if g.abi.seen[t] {
				tag = g.abi.tag(t)
			}
			fmt.Fprintf(&g.resources, "typedef struct %s %s;\n", tag, alias)
			g.cType(t)
		case *ast.Struct, *ast.Union, *ast.Distinct:
			g.cType(checked.DeclType(n))
		case *ast.Binding:
			g.emitGlobal(n)
		case *ast.Function:
			if len(n.TypeParams) == 0 {
				add(n, checked.Body(n))
			}
		default:
			panic("unexpected declaration")
		}
	}
	for fn, body := range checked.FunctionUses() {
		add(fn, body)
	}
	for t := range checked.GenericUses() {
		g.cType(t)
	}
	// Register composite types constructed in function bodies in
	// construction order so their typedefs precede all function bodies.
	for i := range checked.CompositeCount() {
		g.cType(checked.Composite(i))
	}
	g.cType(checked.ByteSlice())
	clock := 0
	if virtualClock {
		clock = 1
	}
	g.bodyState = bodyState{code: bufio.NewWriterSize(out, 32<<10)}
	_, err := fmt.Fprintf(out, "#define CHD_BUDGET %d\n#define CHD_MAIN_COST %d\n#define CHD_VIRTUAL_CLOCK %d\nstatic const char chd_path[] = %s;\n",
		check.StackBudget, costs[mainSymbol], clock, g.paths[0])
	if err != nil {
		return frames, err
	}
	if err := g.writeSourceTable(out); err != nil {
		return frames, err
	}
	// Registration selects the optional runtime sections, which must
	// precede the streamed typedefs.
	runtime, entry := g.runtime()
	const initGlobals = "static void chd_init_globals(void) {\n"
	g.collectRuntimeSymbols(runtime, entry, initGlobals)
	for _, part := range []string{g.resources.String(), runtime, operationMacros} {
		if _, err := io.WriteString(out, part); err != nil {
			return frames, err
		}
	}
	g.types.Reset(out)
	for _, t := range g.typeOrder {
		g.emitType(t)
	}
	if err := g.types.Flush(); err != nil {
		return frames, err
	}
	g.typeOrder = nil
	for _, part := range []string{g.traceTypes.String(), g.declarations.String(), g.initializers.String(),
		initGlobals, g.globalInit.String(), "}\n"} {
		if _, err := io.WriteString(out, part); err != nil {
			return frames, err
		}
	}
	g.declarations.Reset()
	g.initializers.Reset()
	g.globalInit.Reset()
	var body functionBuffer
	var pass bodyState
	places := make(map[string]int)
	var leaves []string
	buffered := bufio.NewWriter(&body)
	for _, function := range functions {
		fn := function.fn
		g.body = function.body
		names := g.functionNames(fn.Name, g.body.UseNumber())
		g.singleLoops = singleLoops[names.symbol]
		// Buffer one body to learn which shared storage it needs.
		// The storage declarations use the signature's source line,
		// leaving the same starting position for either body pass.
		pass = g.functionBody(fn, buffered, pass, nil)
		overflow := buffered.Flush() != nil
		g.emitColumnHelpers(frames.Columns)
		g.emit(fn.Position(), "%s {", g.signature(fn, g.body.Resolve(fn.Result), names, false))
		g.endLine()
		if pass.peak.mut != 0 {
			g.emit(fn.Position(), "void *volatile chd_mut[%d];", pass.peak.mut)
		}
		if pass.peak.ref != 0 {
			g.emit(fn.Position(), "const void *volatile chd_ref[%d];", pass.peak.ref)
		}
		if pass.stackCounterAlias {
			g.emit(fn.Position(), "uint64_t *chd_used_ptr = &chd_used;")
		}
		for width, typ := range pass.vectorUpdates {
			if typ != "" {
				g.emit(fn.Position(), "%s chd_vec_update%d;", typ, width)
			}
		}
		for _, name := range laneFloatNames[:pass.laneFloats] {
			g.emit(fn.Position(), "float %s __attribute__((vector_size(16)));", name)
		}
		for _, name := range laneBitNames[:pass.laneBits] {
			g.emit(fn.Position(), "int32_t %s __attribute__((vector_size(16)));", name)
		}
		for _, callee := range slices.Sorted(maps.Keys(pass.callSlots)) {
			for _, slot := range pass.callSlots[callee].names {
				g.emit(fn.Position(), "%s %s;", callee, slot)
			}
		}
		g.endLine()
		if overflow || len(pass.matchExits) != 0 {
			// Stream now that storage and the exits needed before match
			// arms are known.
			buffered.Reset(&body)
			pass = g.functionBody(fn, g.code, pass, pass.matchExits)
		} else {
			g.code.Write(body.Bytes())
		}
		for _, callee := range pass.callees {
			places[callee]++
		}
		if len(pass.callees) == 0 && names.symbol != mainSymbol {
			leaves = append(leaves, names.symbol)
		}
		g.sourceLine = pass.sourceLine
		g.sourceFile = pass.sourceFile
		g.tempBase = pass.next
		body.Reset()
	}
	if err := g.code.Flush(); err != nil {
		return frames, err
	}
	for _, name := range leaves {
		if places[name] == 1 {
			frames.Inline[name] = true
		}
	}
	_, err = io.WriteString(out, entry)
	return frames, err
}

type generator struct {
	program check.Program
	tree    *ast.Program
	body    *check.Body
	Recording
	bodyState
	singleLoops    bool // The loops of the current function over column slices are not doubled.
	abi            cABI
	fragment       [cLineLimit]byte
	directive      [32]byte
	paths          []string
	stopBase       []int32
	externSymbols  map[string]bool
	runtimeSymbols map[string]bool
	runtimeMacros  map[string]runtimeMacro
	// Temporary names run across functions. Advance only after the final pass.
	tempBase                                          int
	maxAlignment                                      int64
	typeNames                                         map[check.Type]string
	arrayCount, viewCount, taggedCount                int
	poolCount                                         int
	mapCount                                          int
	columnSliceCount                                  int
	columnHelpers                                     map[columnHelper]bool
	columnTables                                      map[check.Type]bool
	columnLayouts                                     map[check.Type][]columnLayout
	pendingColumns                                    []columnHelper
	traceResources                                    bool
	traceLayouts                                      map[check.Type]string
	traceTypes                                        strings.Builder
	hasHandle                                         bool
	constants                                         map[check.Constant]string
	staticBytes                                       int
	typeOrder                                         []check.Type
	types                                             bufio.Writer
	resources, declarations, initializers, globalInit strings.Builder
}

type bodyState struct {
	sourceFile               lexer.FileIndex
	sourceLine               int32
	lineBytes                int
	code                     *bufio.Writer
	next                     int
	calls, userCalls         int
	callees                  []string // One for each place in the C that calls a Chidoli function.
	live, peak               placeSlots
	vectorUpdates            [5]string
	laneFloats, laneBits     int
	callSlots                map[string]*parameterSlots
	paramAccess              map[lexer.Position]string
	blocks                   []exitBlock
	matches                  []activeMatch
	matchExits               map[matchCopy]matchExit
	nextMatchExit            int
	destination, returnValue string
	loopDepth                int
	uncheckedIndices         map[lexer.Position]bool
	vectorizingLoop          bool

	stackCounterAlias bool
}

const userPrefix = "chdu_"
const mainSymbol = userPrefix + "main"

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

// Keep packed lines below C's minimum supported logical line length of
// 4095 bytes. A single fragment (such as a string literal) stays intact.
const cLineLimit = 4000

// emit appends a C fragment to its logical source line. Only these fragments
// are packed. Directives, runtime code and global declarations stay separate.
func (g *generator) emit(at lexer.Position, format string, args ...any) {
	g.emitFragment(at, fmt.Appendf(g.fragment[:0], format, args...))
}

func (g *generator) emitFragment(at lexer.Position, fragment []byte) {
	newFile := g.sourceFile != at.File
	if newFile || g.sourceLine != at.Line || g.lineBytes+1+len(fragment) > cLineLimit {
		g.endLine()
	}
	if g.sourceLine == 0 || newFile {
		fmt.Fprintf(g.code, "#line %d %s\n", at.Line, g.pathAt(at.File))
	} else if g.sourceLine != at.Line {
		directive := append(g.directive[:0], "#line "...)
		directive = strconv.AppendInt(directive, int64(at.Line), 10)
		directive = append(directive, '\n')
		gap := at.Line - g.sourceLine
		if gap > 0 && int(gap) < len(directive) {
			for range gap {
				g.code.WriteByte('\n')
			}
		} else {
			g.code.Write(directive)
		}
	}
	if g.lineBytes != 0 {
		g.code.WriteByte(' ')
		g.lineBytes++
	}
	g.code.Write(fragment) // Flush returns the first write error.
	g.sourceLine = at.Line
	g.sourceFile = at.File
	g.lineBytes += len(fragment)
}

func (g *generator) endLine() {
	if g.lineBytes != 0 {
		g.code.WriteByte('\n')
		g.sourceLine++
		g.lineBytes = 0
	}
}

func (g *generator) cType(t check.Type) string {
	if t == (check.Type{}) {
		return "void"
	}
	if name := g.typeNames[t]; name != "" {
		return name
	}
	// Register each typedef after its dependencies, visiting fields in order.
	type frame struct {
		typ  check.Type
		next int
	}
	var inline [8]frame
	stack := append(inline[:0], frame{typ: t})
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		var child check.Type
		// exhaustiveness: omit UnknownKind parameterKind
		switch f.typ.Kind() {
		case check.UnionKind, check.OptionKind, check.ResultKind:
			for f.next < f.typ.CaseCount() {
				child = g.program.Payload(f.typ, f.next)
				if child != (check.Type{}) {
					break
				}
				f.next++
			}
		case check.DistinctKind:
			if f.next == 0 {
				child = f.typ.Underlying()
			}
		case check.StructKind:
			if f.next < g.program.FieldCount(f.typ) {
				_, child = g.program.Field(f.typ, f.next)
			}
		case check.ArrayKind, check.StringKind, check.SliceKind, check.ListKind, check.PoolKind:
			if f.next == 0 {
				child = f.typ.Elem()
			}
		case check.MapKind:
			switch f.next {
			case 0:
				child = f.typ.Key()
			case 1:
				child = f.typ.Elem()
			}
		case check.ResourceKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.ArenaKind, check.HandleKind, check.LaneKind:
			// The handle layout does not depend on its element type.
		default:
			panic("unexpected C type dependency")
		}
		if child != (check.Type{}) {
			f.next++
			if g.typeNames[child] == "" {
				stack = append(stack, frame{typ: child})
			}
			continue
		}
		name := g.nameType(f.typ)
		// Builtins and ABI types can bypass the generated layout assertions.
		g.checkAlignment(name, f.typ.Align())
		g.typeNames[f.typ] = name
		if g.code == nil {
			g.typeOrder = append(g.typeOrder, f.typ)
		}
		stack = stack[:i]
	}
	return g.typeNames[t]
}

func (g *generator) checkAlignment(name string, align int64) {
	if align > g.maxAlignment {
		panic(fmt.Sprintf("unsupported C alignment %d for %s", align, name))
	}
}

func (g *generator) assertLayout(name string, size, align int64) {
	g.checkAlignment(name, align)
	fmt.Fprintf(&g.types, "_Static_assert(sizeof(%s) == %d && _Alignof(%s) == %d, \"layout of %s\");\n",
		name, size, name, align, name)
}

func (g *generator) nameType(t check.Type) string {
	if n := t.UseNumber(); n != 0 {
		return fmt.Sprintf("chdg_%d_%s", n, g.topName(t.NameToken()))
	}
	var name string
	// exhaustiveness: omit UnknownKind parameterKind
	switch t.Kind() {
	case check.LaneKind:
		name = "chd_" + t.LaneName()
		if g.code != nil {
			panic("missing C lane typedef")
		}
	case check.ResourceKind:
		name = g.topName(t.NameToken())
	case check.DistinctKind:
		if len(g.paths) > 1 && t.NameToken().File != 0 {
			name = g.topName(t.NameToken())
		} else {
			name = g.typeNames[t.Underlying()]
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		if g.code != nil {
			panic("missing tagged typedef")
		}
		if t.Kind() == check.UnionKind {
			name = g.topName(t.NameToken())
		} else {
			prefix := "opt"
			if t.Kind() == check.ResultKind {
				prefix = "res"
			}
			name = fmt.Sprintf("chd_%s_%d", prefix, g.taggedCount)
			g.taggedCount++
		}
	case check.StringKind:
		name = "chd_str" // Defined and checked by the runtime.
	case check.ArenaKind:
		name = "chd_arena"
	case check.HandleKind:
		if g.code != nil && !g.hasHandle && g.poolCount == 0 {
			panic("handle type first encountered during C body generation without the handle runtime")
		}
		name = "chd_handle" // Defined and checked by the runtime.
		g.hasHandle = true
	case check.PoolKind:
		if g.code != nil {
			panic("missing C pool typedef")
		}
		name = fmt.Sprintf("chd_pool_%d", g.poolCount)
		g.poolCount++
	case check.MapKind:
		if g.code != nil {
			panic("missing C map typedef")
		}
		name = fmt.Sprintf("chd_map_%d", g.mapCount)
		g.mapCount++
	case check.SliceKind, check.ListKind:
		if g.code != nil {
			panic("missing C view typedef")
		}
		if t.Columns() {
			name = fmt.Sprintf("chd_cols_%d", g.columnSliceCount)
			g.columnSliceCount++
		} else {
			kind := "slice"
			if t.Kind() == check.ListKind {
				kind = "list"
			}
			name = fmt.Sprintf("chd_%s_%d", kind, g.viewCount)
			g.viewCount++
		}
	case check.StructKind:
		if width := t.VectorWidth(); width != 0 {
			name = fmt.Sprintf("chd_vec%d", width)
			break
		}
		if g.code != nil {
			panic("missing C record typedef")
		}
		name = g.topName(t.NameToken())
	case check.ArrayKind:
		if g.code != nil {
			panic("missing C array typedef")
		}
		prefix := "arr"
		if t.Columns() {
			prefix = "soa"
		}
		name = fmt.Sprintf("chd_%s_%d", prefix, g.arrayCount)
		g.arrayCount++
	case check.IntegerKind, check.BoolKind, check.FloatKind:
		name = primitiveCType(t)
	default:
		panic("unexpected checked type")
	}
	return name
}

func (g *generator) emitType(t check.Type) {
	name := g.typeNames[t]
	// exhaustiveness: omit UnknownKind parameterKind
	switch t.Kind() {
	case check.LaneKind:
		elem := "float"
		if t.Mask() {
			elem = "int32_t"
		}
		fmt.Fprintf(&g.types, "typedef struct { %s e[%d]; } %s;\n", elem, t.Length(), name)
	case check.ResourceKind:
		base := resourceTag(name) + " *"
		if g.Replay {
			base = "uint64_t"
		}
		fmt.Fprintf(&g.types, "typedef %s %s;\n", base, name)
	case check.DistinctKind:
		if base := g.typeNames[t.Underlying()]; name != base {
			fmt.Fprintf(&g.types, "typedef %s %s;\n", base, name)
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		g.emitTaggedType(t, name)
	case check.PoolKind:
		g.emitRuntimeMacro("CHD_DEFINE_POOL", name, g.elementType(t.Elem()), g.typeNames[t.Elem()])
	case check.MapKind:
		g.emitMapType(t, name)
	case check.SliceKind, check.ListKind:
		elem, capacity := g.elementType(t.Elem()), ""
		if t.Columns() {
			elem = "unsigned char"
		} else if t.Kind() == check.ListKind {
			capacity = " int64_t cap;"
		}
		fmt.Fprintf(&g.types, "typedef struct { %s *p; int64_t len;%s } %s;\n", elem, capacity, name)
	case check.StructKind:
		if g.abi.seen[t] {
			return
		}
		tag := name
		if !strings.Contains(tag, "__") {
			tag = "chdu__" + strings.TrimPrefix(name, userPrefix)
		}
		fmt.Fprintf(&g.types, "typedef struct %s {\n", tag)
		for i := range g.program.FieldCount(t) {
			field, typ := g.program.Field(t, i)
			fmt.Fprintf(&g.types, "%s %s;\n", g.elementType(typ), user(field))
		}
		fmt.Fprintf(&g.types, "} %s;\n", name)
	case check.ArrayKind:
		if t.Columns() {
			g.emitColumnArrayType(t, name)
		} else if t.Length() == 0 {
			fmt.Fprintf(&g.types, "typedef struct { char unused; } %s;\n", name)
		} else {
			storage := g.elementType(t)
			fmt.Fprintf(&g.types, "typedef %s %s[%d];\n", g.elementType(t.Elem()), storage, t.Length())
			g.assertLayout(storage, t.Size(), t.Align())
			fmt.Fprintf(&g.types, "typedef struct { %s e; } %s;\n", storage, name)
		}
	case check.StringKind, check.ArenaKind, check.HandleKind, check.IntegerKind, check.BoolKind, check.FloatKind:
		return
	default:
		panic("unexpected checked type")
	}
	g.assertLayout(name, t.Size(), t.Align())
}

func scalarConstant(t check.Type) bool {
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind MapKind ResourceKind parameterKind
	switch t.Underlying().Kind() {
	case check.BoolKind, check.IntegerKind, check.FloatKind:
		return true
	case check.StructKind, check.ArrayKind, check.UnionKind, check.OptionKind, check.ResultKind, check.HandleKind, check.LaneKind:
		return false
	default:
		panic("unexpected constant type")
	}
}

func (g *generator) formatScalarConstant(t check.Type, v check.Constant) string {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind StructKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind ResourceKind parameterKind LaneKind
	switch t.Kind() {
	case check.IntegerKind:
		return g.scalar(t, v.IntegerBits())
	case check.FloatKind:
		return g.scalar(t, math.Float64bits(v.Float()))
	case check.BoolKind:
		return strconv.FormatBool(v.Bool())
	default:
		panic("expected scalar constant")
	}
}

func (g *generator) scalar(t check.Type, bits uint64) string {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind BoolKind StructKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind ResourceKind parameterKind LaneKind
	switch t.Kind() {
	case check.IntegerKind:
		if t.Unsigned() {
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
	case check.FloatKind:
		f := math.Float64frombits(bits)
		var special string
		switch {
		case math.IsNaN(f):
			special = `__builtin_nanf("")`
		case math.IsInf(f, 1):
			special = "__builtin_inff()"
		case math.IsInf(f, -1):
			special = "-__builtin_inff()"
		}
		if special != "" {
			if t.Bits() == 64 {
				return "(double)(" + special + ")"
			}
			return special
		}
		s := strconv.FormatFloat(f, 'x', -1, t.Bits())
		if t.Bits() == 32 {
			s += "f"
		}
		return s
	default:
		panic("expected numeric scalar")
	}
}

func (g *generator) emitGlobal(n *ast.Binding) {
	t, v := g.program.Global(n)
	name := g.topName(n.Name)
	if scalarConstant(t) {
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

func (g *generator) staticConstant(t check.Type, v check.Constant) string {
	// Keep zeros in implicit storage and keep sparse objects from filling
	// the executable. C compilers can recurse through types even with flat
	// designators, so also bound type depth (14.5).
	limit := min(staticInitializerBytes, g.staticBytes-int(t.Size()))
	if v.IsZero() || t.Size() > staticObjectBytes || t.Depth() > 256 || limit < 2 {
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
	var walk func(check.Type, check.Constant, []byte, bool) bool
	walk = func(t check.Type, v check.Constant, path []byte, element bool) bool {
		if path == nil || entries == 0 {
			return false
		}
		if scalarConstant(t) {
			return entry(path, g.formatScalarConstant(t, v))
		}
		if v.IsZero() {
			// Only tagged payloads need an explicit zero initializer.
			return t.Depth() <= staticZeroPayloadDepth && entry(path, "{0}")
		}
		// Each child costs at least one entry, even when a fill shares it.
		// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind MapKind HandleKind ResourceKind parameterKind
		switch t.Kind() {
		case check.LaneKind:
			if t.Length() > int64(entries) {
				return false
			}
			for i := range int(t.Length()) {
				member := extend(path, ".e[", strconv.Itoa(i)+"]")
				if member == nil || !entry(member, g.laneLiteral(t, v, i)) {
					return false
				}
			}
		case check.StructKind:
			if v.Len() > entries {
				return false
			}
			for i := range v.Len() {
				child := v.Element(i)
				if entries == 0 {
					return false
				}
				if child.IsZero() {
					entries--
					continue
				}
				field, typ := g.program.Field(t, i)
				if !walk(typ, child, extend(path, ".", g.fieldName(t, field)), true) {
					return false
				}
			}
		case check.ArrayKind:
			if t.Columns() {
				return false // The initializer helper fills each column in a loop.
			}
			if t.Length() > int64(entries) {
				return false
			}
			index := ".e["
			if element {
				index = "["
			}
			for i := range int(t.Length()) {
				if entries == 0 {
					return false
				}
				child := v.Repeated()
				if child == (check.Constant{}) {
					child = v.Element(i)
				}
				if child.IsZero() {
					entries--
					continue
				}
				if !walk(t.Elem(), child, extend(path, index, strconv.Itoa(i)+"]"), true) {
					return false
				}
			}
		case check.UnionKind, check.OptionKind, check.ResultKind:
			tag := strconv.Itoa(v.Tag())
			tagPath := extend(path, ".tag", "")
			if tagPath == nil || !entry(tagPath, tag) {
				return false
			}
			if v.Len() != 0 {
				return walk(g.program.Payload(t, v.Tag()), v.Element(0), extend(path, ".u.e", tag), false)
			}
		default:
			panic("unexpected composite constant")
		}
		return true
	}
	if !walk(t, v, designator[:0], false) {
		return ""
	}
	out = append(out, '}')
	// Only emitted objects and their initializers spend the program budget.
	g.staticBytes -= int(t.Size()) + len(out)
	return string(out)
}

func (g *generator) initialize(t check.Type, v check.Constant, place string) {
	type frame struct {
		typ  check.Type
		val  check.Constant
		next int
		body []byte
	}
	var inline [8]frame
	stack := inline[:0]
	// Reserve the name on entry and emit its definition after its children.
	add := func(t check.Type, v check.Constant, place cPlace, out []byte) []byte {
		if scalarConstant(t) {
			return fmt.Appendf(out, "%s\n", place.store(g.formatScalarConstant(t, v)))
		}
		if v.IsZero() {
			return out
		}
		if t.Kind() == check.LaneKind {
			for i := range int(t.Length()) {
				out = fmt.Appendf(out, "%s.e[%d] = %s;\n", place.lvalue(), i, g.laneLiteral(t, v, i))
			}
			return out
		}
		name := g.constants[v]
		if name == "" {
			name = fmt.Sprintf("chd_init_%d", len(g.constants))
			g.constants[v] = name
			f := frame{typ: t, val: v}
			if v.Tag() != 0 {
				f.body = fmt.Appendf(nil, "chd_out->tag = %d;\n", v.Tag())
			}
			stack = append(stack, f)
		}
		return fmt.Appendf(out, "%s(%s);\n", name, g.elementAddress(t, place, false))
	}
	g.globalInit.Write(add(t, v, cLvalue(place), nil))
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		t, v, next := f.typ, f.val, f.next
		f.next++
		count := v.Len()
		if t.Columns() {
			count = g.program.FieldCount(t.Elem())
		} else if v.Repeated() != (check.Constant{}) {
			count = 1
		}
		switch {
		case next == count:
			g.cType(t)
			g.runtimeSymbols[g.constants[v]] = true
			fmt.Fprintf(&g.initializers, "static void %s(%s *chd_out) {\n%s}\n", g.constants[v], g.elementType(t), f.body)
			stack = stack[:i]
		case t.Columns():
			field, ft := g.program.Field(t.Elem(), next)
			column := "chd_out->" + user(field)
			child := v.Repeated().Element(next)
			start := g.elementPlace(column+"[0]", ft)
			body := add(ft, child, start, f.body)
			store := g.elementPlace(column+"[chdt_0]", ft).copyFrom(start)
			stack[i].body = fmt.Appendf(body, "for (uint64_t chdt_0 = 1; chdt_0 < %d; ++chdt_0) %s\n", t.Length(), store)
		case t.Kind() == check.StructKind:
			field, typ := g.program.Field(t, next)
			body := add(typ, v.Element(next), g.elementPlace("chd_out->"+g.fieldName(t, field), typ), f.body)
			stack[i].body = body
		case t.Kind() == check.ArrayKind:
			const array = "(*chd_out)"
			if child := v.Repeated(); child != (check.Constant{}) {
				start := g.elementPlace(array+"[0]", t.Elem())
				body := add(t.Elem(), child, start, f.body)
				store := g.elementPlace(array+"[chdt_0]", t.Elem()).copyFrom(start)
				stack[i].body = fmt.Appendf(body, "for (uint64_t chdt_0 = 1; chdt_0 < %d; ++chdt_0) %s\n", t.Length(), store)
			} else {
				entry := g.elementPlace(fmt.Sprintf("%s[%d]", array, next), t.Elem())
				body := add(t.Elem(), v.Element(next), entry, f.body)
				stack[i].body = body
			}
		case t.Kind() == check.UnionKind || t.Kind() == check.OptionKind || t.Kind() == check.ResultKind:
			body := add(g.program.Payload(t, v.Tag()), v.Element(0), cLvalue(fmt.Sprintf("chd_out->u.e%d", v.Tag())), f.body)
			stack[i].body = body
		default:
			panic("unexpected composite constant")
		}
	}
}

type functionNames struct{ symbol, params, cost string }

func (g *generator) topName(name lexer.Token) string {
	return user(g.tree.QualifiedName(name, "__"))
}

func (g *generator) functionNames(token lexer.Token, use int) functionNames {
	name := g.tree.QualifiedName(token, "__")
	if use == 0 {
		return functionNames{user(name), "chd_params_" + name, "chd_cost_" + name}
	}
	symbol := fmt.Sprintf("chdg_%d_%s", use, user(name))
	return functionNames{symbol, "chd_gen_params_" + symbol, "chd_gen_cost_" + symbol}
}

func resourceTag(name string) string { return "chd_resource__" + name }

func pointerParam(mode lexer.Kind, t check.Type) bool {
	// exhaustiveness: omit parameterKind
	switch t.Kind() {
	case check.ResourceKind, check.SliceKind, check.StringKind:
		return false
	case check.UnknownKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.StructKind, check.ArrayKind, check.ListKind, check.ArenaKind, check.UnionKind, check.DistinctKind, check.OptionKind, check.ResultKind, check.PoolKind, check.HandleKind, check.MapKind, check.LaneKind:
		return mode != "" && mode != "move"
	default:
		panic("unexpected parameter type")
	}
}

func (g *generator) paramType(mode lexer.Kind, t check.Type) string {
	name := g.cType(t)
	if pointerParam(mode, t) {
		name = g.elementType(t)
		if mode == "ref" {
			name = "const " + name
		}
		name += " *"
	}
	return name
}

// Keep even uncalled static functions in the stack report.
const functionPrefix = "static __attribute__((used)) "
const noinlineAttribute = "__attribute__((noinline)) "
const noinlinePrefix = functionPrefix + noinlineAttribute
const inlinePrefix = functionPrefix + "__attribute__((always_inline)) inline "

// StackRetryDefinition returns the symbol and non-inline definition for a
// generated function, or an empty symbol if line is not a definition.
// Declarations end with a semicolon. The caller never marks wrappers of
// external functions.
func StackRetryDefinition(line string) (string, string) {
	name, tail := functionDefinition(line)
	if name == "" {
		return "", line
	}
	return name, noinlinePrefix + tail
}

// InlineDefinition is StackRetryDefinition for a definition that the C
// compiler always inlines.
func InlineDefinition(line string) (string, string) {
	name, tail := functionDefinition(line)
	if name == "" {
		return "", line
	}
	return name, inlinePrefix + tail
}

func functionDefinition(line string) (name, tail string) {
	tail, ok := strings.CutPrefix(line, functionPrefix)
	if !ok || !strings.HasSuffix(tail, ") {\n") {
		return "", ""
	}
	tail = strings.TrimPrefix(tail, noinlineAttribute)
	head, _, _ := strings.Cut(tail, "(")
	return head[strings.LastIndexByte(head, ' ')+1:], tail
}

func (g *generator) signature(fn *ast.Function, result check.Type, names functionNames, external bool) string {
	params := "void"
	if len(fn.Params) != 0 {
		params = "const " + names.params + " *chd_args"
	}
	prefix := functionPrefix
	if external || names.symbol == mainSymbol {
		prefix = noinlinePrefix
	}
	return fmt.Sprintf(prefix+"%s %s(%s)", g.cType(result), names.symbol, params)
}

func (g *generator) parameterStruct(fn *ast.Function, resolve func(ast.Type) check.Type, name string) {
	if len(fn.Params) != 0 {
		fmt.Fprintln(&g.declarations, "typedef struct {")
		for _, p := range fn.Params {
			fmt.Fprintf(&g.declarations, "%s %s;\n", g.paramType(p.Mode.Kind, resolve(p.Type)), user(p.Name.Text))
		}
		fmt.Fprintf(&g.declarations, "} %s;\n", name)
	}
}

func (g *generator) functionDecl(fn *ast.Function, body *check.Body, names functionNames) {
	g.parameterStruct(fn, body.Resolve, names.params)
	fmt.Fprintf(&g.declarations, "enum { %s = %d };\n%s;\n", names.cost, body.FrameCost(), g.signature(fn, body.Resolve(fn.Result), names, false))
}

func (g *generator) externalDecl(e *ast.Extern, names functionNames) {
	fn := e.Head()
	g.parameterStruct(fn, g.program.Resolve, names.params)
	var args []string
	for _, p := range fn.Params {
		t := g.program.Resolve(p.Type)
		arg := "chd_args->" + user(p.Name.Text)
		if t.Kind() == check.StringKind || t.Kind() == check.SliceKind {
			data := arg + ".p"
			if p.Mode.Kind == "ref" && arrayStorage(t.Elem()) {
				data = "(const " + g.elementType(t.Elem()) + " *)" + data
			}
			args = append(args, data, arg+".len")
			continue
		}
		args = append(args, arg)
	}
	resultType := g.program.Resolve(fn.Result)
	cResult, opening := abiResult(resultType)
	symbol := string(e.Symbol.Value)
	out := &g.declarations
	if !g.Replay && !g.externSymbols[symbol] {
		g.externSymbols[symbol] = true
		params := g.abi.parameters(e, false)
		prototype := g.abi.declaration(cResult, "chdx_"+symbol+"("+params+")", opening, false)
		fmt.Fprintf(&g.resources, "extern %s __asm__(chd_stringify(__USER_LABEL_PREFIX__) %q);\n", prototype, symbol)
		keep := g.abi.declaration(cResult, "(*const chd_keep_"+symbol+")("+params+")", opening, false)
		fmt.Fprintf(&g.resources, "static %s __attribute__((used)) = &chdx_%s;\n", keep, symbol)
	}
	if g.Hash != "" {
		g.traceWrapper(fn, names, symbol, args)
		return
	}
	if opening {
		fmt.Fprintf(out, "%s { %s p = chdx_%s(%s); return (%s){ .tag = p != 0, .u.e1 = p }; }\n", g.signature(fn, resultType, names, true), g.cType(cResult), symbol, strings.Join(args, ", "), g.cType(resultType))
		return
	}
	ret := ""
	if fn.Result != nil {
		ret = "return "
	}
	fmt.Fprintf(out, "%s { %schdx_%s(%s); }\n", g.signature(fn, resultType, names, true), ret, symbol, strings.Join(args, ", "))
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

// The next pass reuses the parameter and call-slot maps and the block and
// match stacks from prev. A second pass also takes the first pass's match exits.
func (g *generator) functionBody(fn *ast.Function, code *bufio.Writer, prev bodyState, matchExits map[matchCopy]matchExit) bodyState {
	program := g.bodyState
	clear(prev.paramAccess)
	clear(prev.callSlots)
	g.bodyState = bodyState{
		code: code, sourceFile: fn.Position().File, sourceLine: fn.Position().Line + 1, next: g.tempBase,
		paramAccess: prev.paramAccess, callSlots: prev.callSlots, blocks: prev.blocks[:0],
		matches: prev.matches[:0], matchExits: matchExits, callees: prev.callees[:0],
	}
	if len(fn.Params) != 0 {
		g.copyParams(fn)
	}
	hasDefer, propagates := g.body.Exits()
	if hasDefer {
		g.destination = g.temp()
		g.emit(fn.Position(), "int %s;", g.destination)
	}
	if fn.Result != nil && (hasDefer || propagates) {
		g.returnValue = g.storage(fn.Position(), g.body.Resolve(fn.Result), "")
	}
	g.blockCode(fn.Body, "")
	if fn.Result != nil {
		// The checker has proved that control cannot reach this point.
		g.emit(fn.Body.Close, "__builtin_unreachable();")
	}
	g.emit(fn.Body.Close, "}")
	g.endLine()
	pass := g.bodyState
	g.bodyState = program
	return pass
}

func (g *generator) copyParams(fn *ast.Function) {
	if g.paramAccess == nil {
		g.paramAccess = make(map[lexer.Position]string)
	}
	copied := false
	for _, p := range fn.Params {
		t, name := g.body.Resolve(p.Type), user(p.Name.Text)
		member := "chd_args->" + name
		// exhaustiveness: omit DistinctKind parameterKind
		switch t.Underlying().Kind() {
		case check.ResourceKind, check.BoolKind, check.ArrayKind, check.StructKind, check.UnionKind, check.OptionKind, check.ResultKind, check.HandleKind, check.LaneKind:
			if !pointerParam(p.Mode.Kind, t) {
				g.paramAccess[p.Name.Position] = member
				continue
			}
		case check.UnknownKind, check.IntegerKind, check.FloatKind, check.StringKind, check.SliceKind, check.ListKind, check.ArenaKind, check.PoolKind, check.MapKind:
		default:
			panic("unexpected parameter type")
		}
		g.emit(p.Position(), "%s const %s = %s;", g.paramType(p.Mode.Kind, t), name, member)
		if pointerParam(p.Mode.Kind, t) {
			g.paramAccess[p.Name.Position] = "(*" + name + ")"
		}
		g.emit(p.Position(), "(void)%s;", name)
		copied = true
	}
	if !copied {
		g.emit(fn.Position(), "(void)chd_args;")
	}
}

func (g *generator) temp() string {
	g.next++
	return "chdt_" + strconv.FormatInt(int64(g.next), 36)
}

func (g *generator) storage(at lexer.Position, t check.Type, init string) string {
	name := g.temp()
	typ := g.cType(t)
	fragment := append(g.fragment[:0], typ...)
	fragment = append(fragment, ' ')
	fragment = append(fragment, name...)
	if init != "" {
		fragment = append(fragment, " = "...)
		fragment = append(fragment, init...)
	}
	g.emitFragment(at, append(fragment, ';'))
	return name
}

func (g *generator) guard(cond, code string, at lexer.Position, message string) {
	g.emit(at, "if (%s) chd_stop(\"%s\", %d, %d, %s);", cond, code, g.stopLine(at), at.Column, cString(message))
}

func (g *generator) guardOverflow(cond string, at lexer.Position) {
	g.emit(at, "if (%s) chd_stop(\"R0101\", %d, %d, chd_ovf);", cond, g.stopLine(at), at.Column)
}

func (g *generator) blockCode(block *ast.Block, mark string) {
	depth := len(g.blocks)
	g.blocks = append(g.blocks, exitBlock{mark: mark})
	for _, stmt := range block.Stmts {
		at := stmt.Position()
		switch n := stmt.(type) {
		case *ast.Match:
			g.matchCode(n)
		case *ast.Binding:
			t, name := g.body.Binding(n), user(n.Name.Text)
			if t.IsPoolStruct() && n.Value != nil {
				literal, ok := check.Ungroup(n.Value).(*ast.StructLiteral)
				if !ok {
					panic("expected a struct literal initializer for a binding whose type contains a pool")
				}
				g.emit(at, "%s %s;", g.cType(t), name)
				g.structFields(literal, name)
				continue
			}
			var init string
			if n.Value != nil {
				init = " = " + g.expression(n.Value)
			}
			g.emit(at, "%s %s%s;", g.cType(t), name, init)
		case *ast.Assign:
			live := g.live
			place := g.access(n.Target, "mut")
			op := n.BinaryOp()
			t := g.body.Expression(n.Target).Type
			right := g.operand(n.Value, t.VectorWidth() == 0 && (n.Op.Kind == "=" || inlineBinaryLiteral(op.Kind)))
			if n.Op.Kind != "=" {
				rightType := g.body.Expression(n.Value).Type
				if width := t.VectorWidth(); width != 0 {
					// The snapshot is live only after the RHS is evaluated
					// and each component needs only its own old value.
					update := fmt.Sprintf("chd_vec_update%d", width)
					if g.vectorizingLoop {
						update = g.storage(n.Op.Position, t, "")
					} else {
						g.vectorUpdates[width] = g.cType(t)
					}
					if place.kind == check.ColumnElementPlace {
						g.transferColumnElement(n.Op.Position, place, update, columnRead)
					} else {
						g.emit(n.Op.Position, "%s", cLvalue(update).store(place.load()))
					}
					g.vectorComponents(op, t, update, update, right, true, rightType.VectorWidth() != 0)
					right = update
				} else {
					left := g.storage(n.Op.Position, t, place.load())
					right = g.binaryCode(op, t, rightType, left, right)
				}
			}
			if place.kind == check.ColumnElementPlace {
				// The RHS is already materialized, including every field.
				g.transferColumnElement(at, place, right, columnWrite)
			} else {
				g.emit(at, "%s", place.copyFrom(cLvalue(right)))
			}
			g.live = live
		case *ast.CallStmt:
			g.callCode(n.Call, check.Type{})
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

func (g *generator) arenaCode(n *ast.Arena) {
	at := n.Position()
	g.emit(at, "{")
	capacity := g.expression(n.Capacity)
	mark := g.temp()
	g.emit(at, "chd_arena_mark %s;", mark)
	g.emit(at, "%s.chd_open = chd_open; %s.chd_top = chd_top;", mark, mark)
	g.emit(at, "chd_arena %s = chd_begin_arena(%s, %d, %d);", user(n.Name.Text), capacity, g.stopLine(at), at.Column)
	g.blockCode(n.Body, mark)
	g.emit(n.Body.Close, "}")
}

func (g *generator) ifCode(n *ast.If) {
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

func (g *generator) loopCode(n *ast.For) {
	at := n.Position()
	if n.Start != nil {
		start, end := g.expression(n.Start), g.expression(n.End)
		counter := user(n.Counter.Text)
		t := g.body.Counter(n)
		header := fmt.Sprintf("for (%s %s = %s; %s < %s; ++%s) {", g.cType(t), counter, start, counter, end, counter)
		plan := g.body.ColumnLoop(n)
		if len(plan.Slices) != 0 && !g.singleLoops {
			g.columnRangeCode(n, t, plan, start, end, header)
			return
		}
		g.emit(at, "%s", header)
	} else {
		g.emit(at, "for (;;) {")
		if n.Cond != nil {
			g.emit(at, "if (!%s) break;", g.expression(n.Cond))
		}
	}
	g.loopBody(n)
}

func (g *generator) columnRangeCode(n *ast.For, t check.Type, plan check.ColumnLoop, start, end, header string) {
	at := n.Position()
	g.emit(at, "if (")
	cast := "int64_t"
	if t.Unsigned() {
		cast = "uint64_t"
	} else {
		g.emit(at, "%s >= 0 &&", start)
	}
	for i, slice := range plan.Slices {
		if i != 0 {
			g.emit(at, "&&")
		}
		g.emit(at, "(%s)%s <= (%s)%s.len", cast, end, cast, g.nameAccess(slice).load())
	}
	// Each loop is one substatement, keeping the C brace depth within 14.5.
	g.emit(at, ")")
	if plan.Pragma {
		g.endLine()
		// Keep the pragma adjacent to the loop and its line mapped to the
		// source header. A very early loop needs the directive after #endif.
		if at.Line > 3 {
			fmt.Fprintf(g.code, "#line %d\n", at.Line-3)
		}
		g.code.WriteString("#ifdef __clang__\n#pragma clang loop vectorize(assume_safety)\n#endif\n")
		if at.Line <= 3 {
			fmt.Fprintf(g.code, "#line %d\n", at.Line)
		}
		fmt.Fprintln(g.code, header)
		g.sourceLine = at.Line + 1
	} else {
		g.emit(at, "%s", header)
	}
	g.uncheckedIndices, g.vectorizingLoop = plan.Indices, plan.Pragma
	calls, userCalls := g.calls, g.userCalls
	g.loopBody(n)
	// Both copies use the same source call count to select parameter slots.
	g.calls, g.userCalls = calls, userCalls
	g.uncheckedIndices, g.vectorizingLoop = nil, false
	g.emit(n.Body.Close, "else")
	g.emit(at, "%s", header)
	g.loopBody(n)
}

func (g *generator) loopBody(n *ast.For) {
	oldDepth := g.loopDepth
	g.loopDepth = len(g.blocks)
	g.blockCode(n.Body, "")
	g.loopDepth = oldDepth
	g.emit(n.Body.Close, "}")
}
