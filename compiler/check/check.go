// Package check checks declarations and body types of a parsed Chidoli program.
package check

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxTypeSize = 16 << 20
const maxTypeDepth = 1000
const maxGlobalSize = 64 << 20

type checkedType struct {
	kind          typeKind
	bits          int
	unsigned      bool
	elem          *checkedType
	errType       *checkedType // Second argument of Result.
	base          *checkedType // Primitive underlying a distinct type.
	union         *ast.Union
	cases         []*ast.UnionCase
	caseByName    map[string]int
	length        int64 // -1 means unknown
	record        *ast.Struct
	size, align   int64 // size 0 means unknown
	depth         int   // valid when size is known for a value type
	layoutStarted bool
	copyKind      copyKind
	interned      bool
}

type typeKey struct {
	kind   typeKind
	args   [2]*checkedType
	length int64
}

type typeKind uint8

const (
	unknownKind typeKind = iota
	boolKind
	integerKind
	floatKind
	structKind
	arrayKind
	stringKind
	sliceKind
	listKind
	arenaKind
	unionKind
	distinctKind
	optionKind
	resultKind
)

func (t *checkedType) underlying() *checkedType {
	if t != nil && t.kind == distinctKind {
		return t.base
	}
	return t
}

func (t *checkedType) integer() bool { return t != nil && t.kind == integerKind }
func (t *checkedType) numeric() bool {
	return t != nil && (t.kind == integerKind || t.kind == floatKind)
}
func (t *checkedType) array() bool { return t.kind == arrayKind }
func (t *checkedType) view() bool {
	switch t.kind {
	case stringKind, sliceKind, listKind:
		return true
	case unknownKind, boolKind, integerKind, floatKind, structKind, arrayKind, arenaKind, unionKind, distinctKind, optionKind, resultKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) valueOrUnknown() bool {
	switch t.kind {
	case boolKind, integerKind, floatKind, structKind, arrayKind, unknownKind, unionKind, distinctKind, optionKind, resultKind:
		return true
	case stringKind, sliceKind, listKind, arenaKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) indexable() bool {
	switch t.kind {
	case arrayKind, stringKind, sliceKind, listKind:
		return true
	case unknownKind, boolKind, integerKind, floatKind, structKind, arenaKind, unionKind, distinctKind, optionKind, resultKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

var unknown = &checkedType{kind: unknownKind}
var primitives = func() map[string]*checkedType {
	types := map[string]*checkedType{"bool": {kind: boolKind, size: 1, align: 1}}
	for _, name := range strings.Fields("i8 i16 i32 i64 u8 u16 u32 u64 f32 f64") {
		bits, _ := strconv.Atoi(name[1:])
		size := int64(bits / 8)
		kind := integerKind
		if name[0] == 'f' {
			kind = floatKind
		}
		types[name] = &checkedType{kind: kind, bits: bits, unsigned: name[0] == 'u', size: size, align: size}
	}
	return types
}()
var stringType = &checkedType{kind: stringKind, elem: primitives["u8"], size: 16}
var arenaType = &checkedType{kind: arenaKind}

var snake = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
var cIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validSymbol(s string) bool {
	return len(s) <= 255 && cIdentifier.MatchString(s) && s != "main" &&
		!strings.HasPrefix(s, "__") && !strings.HasPrefix(s, "chd_") &&
		!strings.HasPrefix(s, "chdu_") && !strings.HasPrefix(s, "chdt_")
}

var pascal = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
var wordBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)
var acronymBoundary = regexp.MustCompile(`([A-Z])([A-Z][a-z])`)

type global struct {
	inputs          []*global
	needed, blocked bool
	stop            *lexer.Diagnostic
	typing, typed   bool
	initializer     expression
	typ             *checkedType
	evaluated       bool
	value           *value
}

type checker struct {
	evaluating    *global
	current       ast.Decl
	doubtful      map[string]bool
	problems      map[ast.Decl]lexer.Diagnostic
	cyclic        map[ast.Decl]bool
	declared      map[ast.Decl]string
	limitHelp     int
	names         map[string]ast.Decl
	records       map[ast.Decl]*checkedType
	result        *checkedType
	inDefer       bool
	missingHelp   func() string
	fields        map[*ast.Struct][]*ast.Member
	fieldByName   map[*ast.Struct]map[string]*ast.Member
	types         map[ast.Type]*checkedType
	composites    map[typeKey]*checkedType
	literals      []literalClass
	globals       map[*ast.Binding]*global
	report        func(lexer.Diagnostic)
	preparing     bool
	afterPrepare  []func()
	failures      map[any]*lexer.Diagnostic
	captured      *lexer.Diagnostic
	locals        map[string]*local
	localNames    []string
	nextBindingID int
	lengthLiteral *bool // Set by a struct literal or case value while typing a length.
	bodyInfo      *bodyInfo
	copies        map[lexer.Position]*checkedType
	checks        map[lexer.Position]runtimeChecks
}

// Check stops at the first failing phase. Commands use the section 17
// report returned by Copies and Translate.
func Check(program *ast.Program) *lexer.Diagnostic {
	_, first := analyze(program)
	return first
}

// Copy is a call to copy and the layout size of its operand in bytes.
type Copy struct {
	lexer.Position
	Size int64
}

// Copies checks all language phases and returns the copy calls in source order.
func Copies(program *ast.Program) ([]Copy, *Diagnostics) {
	recorded := make(map[lexer.Position]*checkedType)
	_, diagnostic := analyzeAll(program, recorded)
	if diagnostic != nil {
		return nil, diagnostic
	}
	copies := make([]Copy, 0, len(recorded))
	for at, typ := range recorded {
		copies = append(copies, Copy{Position: at, Size: typ.size})
	}
	slices.SortFunc(copies, func(a, b Copy) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	return copies, nil
}

func analyze(program *ast.Program) (*checker, *lexer.Diagnostic) {
	return analyzeProgram(program, nil)
}

func analyzeProgram(program *ast.Program, copies map[lexer.Position]*checkedType) (*checker, *lexer.Diagnostic) {
	var first *lexer.Diagnostic
	c := newChecker(program, func(d lexer.Diagnostic) {
		if first == nil {
			first = &d
		}
	})
	c.copies = copies
	c.declare(program)
	if first != nil {
		return c, first
	}
	order := c.cycles(program.Decls)
	if first != nil {
		return c, first
	}
	c.prepare(order)
	c.sizeDeclarations(program)
	if first != nil {
		return c, first
	}
	c.evaluateGlobals(program)
	if first == nil {
		c.bodyInfo = newBodyInfo(program)
		c.checkBodies(program)
		if first != nil && first.Code == "E4026" {
			first.Help = c.missingHelp()
		}
	}
	if first == nil {
		c.literals = nil
		first = c.checkFlow(program)
	}
	return c, first
}

func newChecker(program *ast.Program, report func(lexer.Diagnostic)) *checker {
	return &checker{
		cyclic: make(map[ast.Decl]bool), declared: make(map[ast.Decl]string),
		names: make(map[string]ast.Decl), records: make(map[ast.Decl]*checkedType),
		fields: make(map[*ast.Struct][]*ast.Member), types: make(map[ast.Type]*checkedType),
		fieldByName: make(map[*ast.Struct]map[string]*ast.Member),
		composites:  make(map[typeKey]*checkedType),
		literals:    make([]literalClass, program.ExprCount),
		globals:     make(map[*ast.Binding]*global),
		report:      report,
	}
}

func (c *checker) sizeDeclarations(program *ast.Program) {
	var total int64
	for _, decl := range program.Decls {
		c.current = decl
		switch d := decl.(type) {
		case *ast.Struct:
			c.layout(c.records[d])
		case *ast.Union:
			t := c.records[d]
			c.layout(t)
			if len(t.cases) != len(d.Cases) {
				// Check discarded payload types after laying out the union.
				for i := range d.Cases {
					item := &d.Cases[i]
					if item != t.cases[t.caseByName[item.Name.Text]] {
						c.resolve(item.Payload)
					}
				}
			}
		case *ast.Distinct: // Resolved during declaration.
		case *ast.Extern:
			for _, p := range d.Params {
				c.resolveIn(p.Type, externalType)
			}
			c.resolveIn(d.Result, externalType)
		case *ast.Binding:
			g := c.typeGlobal(d)
			previous := total
			total += c.layout(g.typ)
			g.blocked = total > maxGlobalSize
			if g.blocked && previous <= maxGlobalSize {
				c.error(d.Name.Position, "E9001", "global constants exceed 64 MiB", "")
			}
		case *ast.Function:
			for _, param := range d.Params {
				c.resolveParam(param)
			}
			c.resolveIn(d.Result, resultType)
		default:
			panic("unexpected declaration")
		}
	}
}

func (c *checker) evaluateGlobals(program *ast.Program) {
	// Array lengths have already pulled in all values needed for sizing.
	for _, decl := range program.Decls {
		c.current = decl
		if d, ok := decl.(*ast.Binding); ok {
			c.globalValue(d)
		}
	}
}

// Prepare dependencies before their consumers. Only the single-error API
// replays cached failures. Section 17 records them at their origin.
func (c *checker) prepare(order []ast.Decl) {
	c.preparing = c.problems == nil
	for _, decl := range order {
		c.current = decl
		c.captured = nil
		// exhaustiveness: omit *Function *Distinct *Extern
		switch d := decl.(type) {
		case *ast.Struct, *ast.Union:
			t := c.records[d]
			if c.cyclic[d] {
				// The layout is unknown. Still check each member in isolation.
				for _, field := range c.fields[t.record] {
					c.resolve(field.Type)
				}
				for _, item := range t.cases {
					c.resolve(item.Payload)
				}
				continue
			}
			c.layout(t)
			c.copyClass(t)
		case *ast.Binding:
			c.globals[d].typing = false
			c.globalValue(d)
		default:
			panic("unexpected dependency")
		}
	}
	c.preparing = false
	c.captured = nil
	for _, check := range c.afterPrepare {
		check()
	}
	c.afterPrepare = nil
}

func (c *checker) startCapture() *lexer.Diagnostic {
	parent := c.captured
	c.captured = nil
	return parent
}

func (c *checker) finishCapture(key any, parent *lexer.Diagnostic) {
	if c.captured != nil {
		if c.failures == nil {
			c.failures = make(map[any]*lexer.Diagnostic)
		}
		c.failures[key] = c.captured
	}
	if parent != nil {
		c.captured = parent
	}
}

func (c *checker) replay(key any) {
	if d := c.failures[key]; d != nil {
		c.note(d)
	}
}

func (c *checker) note(d *lexer.Diagnostic) {
	if !c.preparing {
		c.report(*d)
	} else if c.captured == nil {
		c.captured = d
	}
}

func (c *checker) error(at lexer.Position, code, message, help string) {
	if c.evaluating != nil && code == "E7001" {
		c.evaluating.stop = &lexer.Diagnostic{Position: at, Code: code, Message: message}
		return
	}
	c.note(&lexer.Diagnostic{Position: at, Code: code, Message: message, Help: help})
}

func (c *checker) naming(name lexer.Token, structure bool) {
	code, message, help := "E3003", "invalid snake_case name", "Names other than those of types and cases are snake_case."
	pattern := snake
	if structure {
		pattern = pascal
		code, message, help = "E3004", "invalid PascalCase name", "Names of types and cases are PascalCase."
	}
	if pattern.MatchString(name.Text) {
		return
	}
	separated := acronymBoundary.ReplaceAllString(name.Text, "${1}_${2}")
	separated = wordBoundary.ReplaceAllString(separated, "${1}_${2}")
	words := strings.FieldsFunc(separated, func(r rune) bool { return r == '_' })
	var suggestion string
	if structure {
		for i, word := range words {
			words[i] = strings.ToUpper(word[:1]) + strings.ToLower(word[1:])
		}
		suggestion = strings.Join(words, "")
	} else {
		suggestion = strings.ToLower(strings.Join(words, "_"))
	}
	if pattern.MatchString(suggestion) && !predeclared(suggestion) {
		tokens, diagnostic := lexer.Scan([]byte(suggestion))
		if diagnostic == nil && tokens[0].Kind == lexer.Identifier {
			help += fmt.Sprintf(" Write `%s`.", suggestion)
		}
	}
	c.error(name.Position, code, message, help)
}

func predeclared(name string) bool {
	switch name {
	case "str", "Arena", "List", "Option", "Result", "None":
		return true
	}
	_, isBuiltin := builtins[name]
	return primitives[name] != nil || isBuiltin
}

func (c *checker) declare(program *ast.Program) {
	hasMain, wrongMain := false, false
	symbols := make(map[string]bool)
	for _, decl := range program.Decls {
		c.current = decl
		var name lexer.Token
		var mainSignature bool
		typeName := true
		switch d := decl.(type) {
		case *ast.Union:
			name = d.Name
			c.records[d] = &checkedType{kind: unionKind, union: d, caseByName: make(map[string]int)}
		case *ast.Distinct:
			name = d.Name
		case *ast.Extern:
			name, typeName = d.Name, false
		case *ast.Struct:
			name = d.Name
			c.records[d] = &checkedType{kind: structKind, record: d}
		case *ast.Binding:
			name, typeName = d.Name, false
			c.globals[d] = &global{}
		case *ast.Function:
			name, typeName = d.Name, false
			mainSignature = len(d.Params) == 0 && d.Result == nil
		default:
			panic("unexpected declaration")
		}
		c.declared[decl] = name.Text
		if ext, ok := decl.(*ast.Extern); ok {
			s := string(ext.Symbol.Value)
			if !validSymbol(s) || symbols[s] {
				c.error(ext.Symbol.Position, "E3007", "invalid or repeated C function name", "")
			}
			symbols[s] = true
		}
		if name.Text == "main" {
			hasMain = true
			if !mainSignature && !wrongMain {
				wrongMain = true
				c.error(name.Position, "E3006", "main must be declared as fn main()", "")
			}
		}
		if predeclared(name.Text) || c.names[name.Text] != nil {
			c.error(name.Position, "E3002", "redeclared name "+name.Text, "")
		} else {
			c.names[name.Text] = decl
		}
		if !predeclared(name.Text) {
			c.naming(name, typeName)
		}
	}
	if !hasMain {
		c.current = nil
		c.error(lexer.Position{Line: 1, Column: 1}, "E3006", "missing fn main()", "")
	}
	for _, decl := range program.Decls {
		c.current = decl
		switch d := decl.(type) {
		case *ast.Extern:
			c.members(d.Params, nil)
		case *ast.Distinct:
			base := c.resolveIn(d.Base, distinctBase)
			if base == unknown {
				c.records[d] = unknown
			} else {
				c.records[d] = &checkedType{kind: distinctKind, base: base, size: base.size, align: base.align}
			}
		case *ast.Union:
			if len(d.Cases) == 0 {
				c.error(d.Name.Position, "E4013", "union has no cases", "")
			}
			t := c.records[d]
			for i := range d.Cases {
				item := &d.Cases[i]
				if _, exists := t.caseByName[item.Name.Text]; exists {
					c.error(item.Name.Position, "E3002", "redeclared case "+item.Name.Text, "")
				} else {
					t.caseByName[item.Name.Text] = len(t.cases)
					t.cases = append(t.cases, item)
				}
				c.naming(item.Name, true)
			}
		case *ast.Function:
			c.members(d.Params, nil)
		case *ast.Struct:
			c.members(d.Fields, d)
			if len(d.Fields) == 0 {
				c.error(d.Name.Position, "E4013", "struct has no fields", "")
			}
		case *ast.Binding:
		default:
			panic("unexpected declaration")
		}
	}
}

func (c *checker) members(members []ast.Member, record *ast.Struct) {
	seen := make(map[string]*ast.Member)
	if record != nil {
		c.fieldByName[record] = seen
	}
	for i := range members {
		m := &members[i]
		name := m.Name.Text
		if seen[name] != nil || record == nil && (c.names[name] != nil || predeclared(name)) {
			c.error(m.Name.Position, "E3002", "redeclared name "+name, "")
		} else if record != nil {
			c.fields[record] = append(c.fields[record], m)
		}
		if seen[name] == nil {
			seen[name] = m
		}
		if record != nil || !predeclared(name) {
			c.naming(m.Name, false)
		}
	}
}

func (c *checker) typeGlobal(d *ast.Binding) *global {
	g := c.globals[d]
	if g.typed || g.typing {
		c.replay(g)
		return g
	}
	if c.preparing {
		defer c.finishCapture(g, c.startCapture())
	}
	g.typing = true
	g.typ = c.resolve(d.Type)
	if d.Value == nil {
		if g.typ == nil {
			g.typ = unknown
		}
		c.error(d.Name.Position, "E7002", "global constant needs an initializer", "")
	} else {
		// An invalid view element can lead from an array length to a global
		// whose initializer has yet to be typed in its own context.
		lengthLiteral := c.lengthLiteral
		c.lengthLiteral = nil
		g.initializer = c.useValue(d.Value, g.typ)
		c.lengthLiteral = lengthLiteral
		if d.Type == nil {
			g.typ = g.initializer.typ
			if c.cyclic[d] {
				g.typ = unknown
			}
		}
	}
	g.typing, g.typed = false, true
	return g
}

type typePosition uint8

const (
	valueTypeOnly typePosition = iota
	localType
	plainParam
	refParam
	mutParam
	resultType
	distinctBase
	externalType
)

func (c *checker) resolveParam(p ast.Member) *checkedType {
	switch p.Mode.Kind {
	case "":
		return c.resolveIn(p.Type, plainParam)
	case "ref":
		return c.resolveIn(p.Type, refParam)
	case "mut":
		return c.resolveIn(p.Type, mutParam)
	default:
		panic("unexpected parameter mode")
	}
}

func (c *checker) resolve(node ast.Type) *checkedType {
	return c.resolveIn(node, valueTypeOnly).valueContext()
}

// Keep the array shape for structural comparisons, but an unknown element
// makes the entire type unknown as a context for a value or another type.
func (t *checkedType) valueContext() *checkedType {
	if t != nil && t.array() && t.elem == unknown {
		return unknown
	}
	return t
}

func (c *checker) resolveIn(node ast.Type, position typePosition) *checkedType {
	if node == nil || c.types[node] != nil || position == distinctBase || position == externalType {
		return c.resolveOne(node, position)
	}
	// Adjacent dimensions do not count against the open bracket limit.
	// Resolve inside out so each element lookup below hits the cache.
	var dims []ast.Type
	inner := node
	for {
		if a, ok := inner.(*ast.ArrayType); ok {
			inner = a.Elem
		} else if s, ok := inner.(*ast.SliceType); ok {
			if c.problems != nil && (inner != node || position == valueTypeOnly) {
				break
			}
			inner = s.Elem
		} else {
			break
		}
		dims = append(dims, inner)
	}
	for i := len(dims) - 1; i >= 0; i-- {
		c.resolveOne(dims[i], valueTypeOnly)
	}
	return c.resolveOne(node, position)
}

// A doubtful bracketed name supplies no type, even in primitive-only
// positions. Its arguments still have their own checks (17.2).
func (c *checker) hiddenArguments(node ast.Type) (ast.Type, ast.Type) {
	switch n := node.(type) {
	case *ast.ListType:
		if c.hidden("List") {
			return n.Elem, nil
		}
	case *ast.OptionType:
		if c.hidden("Option") {
			return n.Elem, nil
		}
	case *ast.ResultType:
		if c.hidden("Result") {
			return n.Elem, n.Error
		}
	case *ast.NamedType, *ast.ArrayType, *ast.SliceType:
	default:
		panic("unexpected type syntax")
	}
	return nil, nil
}

func (c *checker) resolveOne(node ast.Type, position typePosition) *checkedType {
	if node == nil {
		return nil
	}
	if t := c.types[node]; t != nil {
		c.replay(node)
		return t
	}
	if c.preparing {
		defer c.finishCapture(node, c.startCapture())
	}
	c.types[node] = unknown // A length may refer back to this declaration.
	t := unknown
	if elem, errType := c.hiddenArguments(node); elem != nil {
		if position == distinctBase {
			// Records and constants are not ready during declaration.
			decl := c.current
			c.afterPrepare = append(c.afterPrepare, func() {
				c.current = decl
				c.resolve(elem)
				c.resolve(errType)
			})
		} else {
			c.resolve(elem)
			c.resolve(errType)
		}
		return unknown
	}
	if position == externalType || position == distinctBase {
		if n, ok := node.(*ast.NamedType); ok {
			name := n.Name.Text
			decl := c.names[name]
			if c.hidden(name) {
				// Only a declaration rules out a primitive even when doubtful.
				if decl == nil {
					return unknown
				}
			} else if p := primitives[name]; p != nil {
				c.types[node] = p
				return p
			} else if _, distinct := decl.(*ast.Distinct); !distinct && name != "str" && name != "Arena" && c.records[decl] == nil {
				c.wrongName(n.Name)
				return unknown
			}
		}
		help := ""
		if position == externalType {
			help = "A C function takes and returns only numbers and `bool`."
		}
		c.error(node.Position(), "E4020", "expected a primitive type", help)
		return unknown
	}
	switch n := node.(type) {
	case *ast.NamedType:
		if c.hidden(n.Name.Text) {
			return unknown
		}
		if primitive := primitives[n.Name.Text]; primitive != nil {
			t = primitive
		} else if n.Name.Text == "str" {
			t = stringType
		} else if n.Name.Text == "Arena" {
			t = arenaType
		} else if named := c.records[c.names[n.Name.Text]]; named != nil {
			t = named
		} else {
			c.wrongName(n.Name)
		}
	case *ast.ArrayType:
		elem := c.resolve(n.Elem)
		t = c.array(node.Position(), c.arrayLength(n.Length), elem)
	case *ast.SliceType:
		if position == valueTypeOnly && c.problems != nil {
			c.error(n.Position(), "E4020", "type is not allowed here", "")
			return unknown
		}
		t = &checkedType{kind: sliceKind, elem: c.resolve(n.Elem), size: 16}
	case *ast.ListType:
		if position == valueTypeOnly && c.problems != nil {
			c.error(n.Position(), "E4020", "type is not allowed here", "")
			return unknown
		}
		t = &checkedType{kind: listKind, elem: c.resolve(n.Elem), size: 24}
	case *ast.OptionType:
		t = c.tagged(n.Position(), c.resolve(n.Elem), nil)
	case *ast.ResultType:
		t = c.tagged(n.Position(), c.resolve(n.Elem), c.resolve(n.Error))
	default:
		panic("unexpected type syntax")
	}
	if !t.valueOrUnknown() {
		allowed := t.view() && (position == localType || position == refParam) ||
			position == mutParam && t.kind != stringKind
		if !allowed {
			var help string
			if t.view() && position == plainParam {
				help = "Write `ref` or `mut` before the type, for example `p: ref []T`."
				if t.kind == stringKind {
					help = "Write `ref` before the type: `p: ref str`."
				}
			} else if t.view() && position == resultType {
				help = "Let the caller allocate, and write the elements through a `mut` parameter."
			}
			c.error(node.Position(), "E4020", "type is not allowed here", help)
			t = unknown
		} else if t.elem == unknown {
			t = unknown
		} else if t.kind == sliceKind || t.kind == listKind {
			t = c.internComposite(*t)
		}
	}
	c.types[node] = t
	if c.bodyInfo != nil && (t.kind == sliceKind || t.kind == listKind) {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, t)
	}
	return t
}

func (c *checker) arrayLength(node ast.Expr) int64 {
	// A cyclic input makes the length unknown immediately. Wait for
	// declared types before checking the expression itself (6.10).
	if len(c.cyclic) != 0 {
		wait := false
		c.references(node, func(d ast.Decl) {
			if b, ok := d.(*ast.Binding); ok && c.cyclic[b] && b.Type != nil && c.globals[b].typing {
				wait = true
			}
		})
		if wait {
			decl := c.current
			c.afterPrepare = append(c.afterPrepare, func() {
				c.current = decl
				c.checkLength(node)
			})
			return -1
		}
	}
	return c.checkLength(node)
}

func (c *checker) checkLength(node ast.Expr) int64 {
	outer := c.lengthLiteral
	skip := false
	c.lengthLiteral = &skip
	e := c.expr(node, nil)
	c.lengthLiteral = outer
	if e.known() && !e.typ.integer() {
		c.error(anchor(node), "E4010", "array length must be an integer", "")
	}
	if !skip {
		if v := c.evaluate(e); v != nil && e.typ.integer() {
			if v.integer.Sign() < 0 || v.integer.BitLen() > 31 {
				c.error(anchor(node), "E4010", "array length is out of range", "")
			} else {
				return v.integer.Int64()
			}
		}
	}
	return -1
}

func (c *checker) wrongName(name lexer.Token) {
	if c.hidden(name.Text) {
		return
	}
	if predeclared(name.Text) || c.names[name.Text] != nil || c.locals[name.Text] != nil {
		c.error(name.Position, "E3005", "name used in the wrong role: "+name.Text, "")
	} else {
		c.error(name.Position, "E3001", "undefined name "+name.Text, "")
	}
}

func (c *checker) array(at lexer.Position, length int64, elem *checkedType) *checkedType {
	t := checkedType{kind: arrayKind, elem: elem, length: length}
	if size := c.layout(elem); length >= 0 && size != 0 {
		depth := elem.depth + 1
		switch {
		case length > maxTypeSize/size:
			c.error(at, "E4012", "type exceeds 16 MiB", "")
			t.length = -1
		case depth > maxTypeDepth:
			c.error(at, "E4012", "type depth exceeds 1,000", "")
			t.length = -1
		case length == 0:
			t.size, t.align, t.depth = 1, 1, depth
		default:
			t.size, t.align, t.depth = length*size, elem.align, depth
		}
	}
	result := c.internComposite(t)
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, result)
	}
	return result
}

func (c *checker) internComposite(t checkedType) *checkedType {
	// A view has its own size even when its element's size is unknown.
	if t.size == 0 || t.elem.size == 0 {
		return &t
	}
	key := typeKey{kind: t.kind, args: [2]*checkedType{t.elem, t.errType}, length: t.length}
	if existing := c.composites[key]; existing != nil {
		return existing
	}
	t.interned = true
	c.composites[key] = &t
	return &t
}

func (c *checker) layout(t *checkedType) int64 {
	if t == nil {
		return 0
	}
	switch t.kind {
	case structKind, unionKind:
	case unknownKind, boolKind, integerKind, floatKind, arrayKind, stringKind, sliceKind, listKind, arenaKind, distinctKind, optionKind, resultKind:
		return t.size
	default:
		panic("unexpected layout type")
	}
	record := t.record
	if t.layoutStarted {
		c.replay(t)
		return t.size
	}
	if c.preparing {
		defer c.finishCapture(t, c.startCapture())
	}
	t.layoutStarted = true
	if t.union != nil {
		if len(t.cases) == 0 {
			return 0
		}
		var layout taggedLayout
		for _, item := range t.cases {
			if item.Payload != nil {
				layout.add(c, c.resolve(item.Payload))
			}
		}
		layout.finish(c, t, t.union.Name.Position)
		return t.size
	}
	size, align := int64(0), int64(1)
	depth := 0
	valid := true
	for _, field := range c.fields[record] {
		ft := c.resolve(field.Type)
		if c.layout(ft) == 0 {
			valid = false
			continue
		}
		if size <= maxTypeSize {
			size = roundUp(size, ft.align) + ft.size
		}
		align = max(align, ft.align)
		depth = max(depth, ft.depth+1)
	}
	if valid {
		size = roundUp(size, align)
		c.setLayout(t, record.Name.Position, size, align, depth)
	}
	return t.size
}

func (c *checker) setLayout(t *checkedType, at lexer.Position, size, align int64, depth int) {
	switch {
	case size > maxTypeSize:
		c.error(at, "E4012", "type exceeds 16 MiB", "")
	case depth > maxTypeDepth:
		c.error(at, "E4012", "type depth exceeds 1,000", "")
	default:
		t.size, t.align, t.depth = size, align, depth
	}
}

func roundUp(size, align int64) int64 { return (size + align - 1) &^ (align - 1) }

// Unions and both bracketed types share the layout of a tag and one payload.
type taggedLayout struct {
	size, align int64
	depth       int
	incomplete  bool
	copy        copyKind
}

func (l *taggedLayout) add(c *checker, payload *checkedType) {
	if c.layout(payload) == 0 {
		l.incomplete = true
	}
	l.size = max(l.size, payload.size)
	l.align = max(l.align, payload.align)
	l.depth = max(l.depth, payload.depth)
	switch c.copyClass(payload) {
	case copyExplicit:
		l.copy = copyExplicit
	case copyUnknown:
		if l.copy != copyExplicit {
			l.copy = copyUnknown
		}
	case copyOrdinary:
	default:
		panic("unexpected payload copy kind")
	}
}

func (l taggedLayout) finish(c *checker, t *checkedType, at lexer.Position) {
	t.copyKind = l.copy
	if t.copyKind == copyUnchecked {
		t.copyKind = copyOrdinary
	}
	if !l.incomplete {
		align := max(4, l.align)
		c.setLayout(t, at, roundUp(align+l.size, align), align, l.depth+1)
	}
}

func (c *checker) tagged(at lexer.Position, elem, errType *checkedType) *checkedType {
	if elem == unknown || errType == unknown {
		return unknown
	}
	t := checkedType{kind: optionKind, elem: elem, errType: errType}
	if errType != nil {
		t.kind = resultKind
	}
	if c.lengthLiteral != nil && *c.lengthLiteral {
		return &t
	}
	var l taggedLayout
	l.add(c, elem)
	if errType != nil {
		l.add(c, errType)
	}
	l.finish(c, &t, at)
	result := c.internComposite(t)
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, result)
	}
	return result
}
