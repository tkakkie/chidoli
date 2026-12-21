// Package check checks declarations and body types of a parsed Chidoli program.
package check

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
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
	poolStruct    bool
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
	poolKind
	handleKind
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
	case unknownKind, boolKind, integerKind, floatKind, structKind, arrayKind, arenaKind, unionKind, distinctKind, optionKind, resultKind, poolKind, handleKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) managed() bool { return t.kind == poolKind || t.poolStruct }

func (t *checkedType) valueOrUnknown() bool {
	switch t.kind {
	case boolKind, integerKind, floatKind, structKind, arrayKind, unknownKind, unionKind, distinctKind, optionKind, resultKind, handleKind:
		return !t.poolStruct
	case stringKind, sliceKind, listKind, arenaKind, poolKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) indexable() bool {
	switch t.kind {
	case arrayKind, stringKind, sliceKind, listKind:
		return true
	case unknownKind, boolKind, integerKind, floatKind, structKind, arenaKind, unionKind, distinctKind, optionKind, resultKind, poolKind, handleKind:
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

var namedBuiltinTypes = map[string]*checkedType{
	ast.StringName: stringType,
	ast.ArenaName:  arenaType,
}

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

// Program holds the checked facts for a syntax tree. Use the original tree
// unchanged as the source of declarations and keys for its lifetime.
type Program struct {
	names     map[string]ast.Decl
	records   map[ast.Decl]*checkedType
	fields    map[*ast.Struct][]*ast.Member
	types     map[ast.Type]*checkedType
	byteSlice *checkedType // Set only for translation. Analysis uses byteSliceType().
	globals   map[*ast.Binding]*global
	bodyInfo  *bodyInfo
	checks    map[lexer.Position]runtimeChecks
}

// AnalyzeForTranslation completes type interning before returning the facts.
func AnalyzeForTranslation(program *ast.Program) (Program, *Diagnostics) {
	c, diagnostic := analyzeAll(program, nil)
	if diagnostic != nil {
		return Program{}, diagnostic
	}
	// The runtime needs this type even if no source expression used it.
	c.byteSlice = c.byteSliceType()
	return c.Program, nil
}

func externalHead(e *ast.Extern) *ast.Function {
	return &ast.Function{Name: e.Name, Params: e.Params, Result: e.Result}
}

func boolNumber(b bool) int {
	if b {
		return 1
	}
	return 0
}

type checker struct {
	Program
	evaluating    *global
	current       ast.Decl
	doubtful      map[string]bool
	problems      map[ast.Decl]lexer.Diagnostic
	cyclic        map[ast.Decl]bool
	declared      map[ast.Decl]string
	limitHelp     int
	result        *checkedType
	inDefer       bool
	missingHelp   func() string
	fieldByName   map[*ast.Struct]map[string]*ast.Member
	composites    map[typeKey]*checkedType
	literals      []literalClass
	report        func(lexer.Diagnostic)
	afterPrepare  []func()
	preparing     bool
	locals        map[string]*local
	localNames    []string
	nextBindingID int
	lengthLiteral *bool    // Set by a struct literal or case value while typing a length.
	initializer   ast.Expr // Whole local initializer (20.2).
	copies        map[lexer.Position]*checkedType

	typeMatches    map[[2]*checkedType]int
	typeMatchSteps *int // Counts structural comparison steps when set by a test.
}

func newChecker(program *ast.Program, report func(lexer.Diagnostic)) *checker {
	return &checker{
		cyclic: make(map[ast.Decl]bool), declared: make(map[ast.Decl]string),
		Program: Program{
			names: make(map[string]ast.Decl), records: make(map[ast.Decl]*checkedType),
			fields: make(map[*ast.Struct][]*ast.Member), types: make(map[ast.Type]*checkedType),
			globals: make(map[*ast.Binding]*global),
			checks:  make(map[lexer.Position]runtimeChecks),
		},
		fieldByName: make(map[*ast.Struct]map[string]*ast.Member),
		composites:  make(map[typeKey]*checkedType),
		literals:    make([]literalClass, program.ExprCount),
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
			// Even cyclic structs reach this pass. Check duplicate fields
			// here so they never contribute to layout or containment (5.2).
			if len(c.fields[d]) != len(d.Fields) {
				for i := range d.Fields {
					field := &d.Fields[i]
					if field != c.fieldByName[d][field.Name.Text] {
						c.resolveField(field.Type)
					}
				}
			}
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

// Prepare dependencies before their consumers.
func (c *checker) prepare(order []ast.Decl) {
	c.preparing = true
	for _, decl := range order {
		c.current = decl
		// exhaustiveness: omit *Function *Distinct *Extern
		switch d := decl.(type) {
		case *ast.Struct, *ast.Union:
			t := c.records[d]
			if c.cyclic[d] {
				// The layout is unknown. Still check each member in isolation.
				for _, field := range c.fields[t.record] {
					c.resolveField(field.Type)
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
	for _, check := range c.afterPrepare {
		check()
	}
	c.afterPrepare = nil
}

func (c *checker) error(at lexer.Position, code, message, help string) {
	if c.evaluating != nil && code == "E7001" {
		c.evaluating.stop = &lexer.Diagnostic{Position: at, Code: code, Message: message}
		return
	}
	c.report(lexer.Diagnostic{Position: at, Code: code, Message: message, Help: help})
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
	case ast.ListName, ast.OptionName, ast.ResultName, ast.PoolName, ast.HandleName, "None":
		return true
	}
	return primitives[name] != nil || namedBuiltinTypes[name] != nil || builtin.Lookup(name).Op != builtin.Unknown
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
			if p, ok := m.Type.(*ast.PoolSyntaxType); ok && p.Name.Text == ast.PoolName && !c.hidden(ast.PoolName) {
				c.records[record].poolStruct = true
			}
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
		return g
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
	fieldType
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

func (c *checker) resolveField(node ast.Type) *checkedType {
	return c.resolveIn(node, fieldType).valueContext()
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
			if (inner != node || position == valueTypeOnly || position == fieldType) && c.types[inner] == nil {
				// Report the forbidden slice before checking its element.
				c.error(s.Position(), "E4020", "type is not allowed here", "")
				c.types[inner] = unknown
				if c.deferViewElement(s.Elem) {
					break
				}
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

// A forbidden view contributes no containment edges. Check its element
// after preparation so that any record layout it needs is already available.
func (c *checker) deferViewElement(elem ast.Type) bool {
	if !c.preparing {
		return false
	}
	decl := c.current
	c.afterPrepare = append(c.afterPrepare, func() {
		c.current = decl
		c.resolve(elem)
	})
	return true
}

// A doubtful bracketed name supplies no type, even in primitive-only
// positions. Its arguments still have their own checks (17.2).
func (c *checker) hiddenArguments(node ast.Type) (ast.Type, ast.Type) {
	switch n := node.(type) {
	case *ast.ListType:
		if c.hidden(ast.ListName) {
			return n.Elem, nil
		}
	case *ast.OptionType:
		if c.hidden(ast.OptionName) {
			return n.Elem, nil
		}
	case *ast.ResultType:
		if c.hidden(ast.ResultName) {
			return n.Elem, n.Error
		}
	case *ast.NamedType, *ast.ArrayType, *ast.SliceType:
	case *ast.PoolSyntaxType:
		if c.hidden(n.Name.Text) {
			return n.Elem, nil
		}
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
		return t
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
			} else if _, distinct := decl.(*ast.Distinct); !distinct && namedBuiltinTypes[name] == nil && c.records[decl] == nil {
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
		} else if builtin := namedBuiltinTypes[n.Name.Text]; builtin != nil {
			t = builtin
		} else if named := c.records[c.names[n.Name.Text]]; named != nil {
			t = named
		} else {
			c.wrongName(n.Name)
		}
	case *ast.ArrayType:
		elem := c.resolve(n.Elem)
		t = c.array(node.Position(), c.arrayLength(n.Length), elem)
	case *ast.SliceType:
		t = &checkedType{kind: sliceKind, elem: c.resolve(n.Elem), size: 16}
	case *ast.ListType:
		if position == valueTypeOnly || position == fieldType {
			c.error(n.Position(), "E4020", "type is not allowed here", "")
			if !c.deferViewElement(n.Elem) {
				c.resolve(n.Elem)
			}
			return unknown
		}
		t = &checkedType{kind: listKind, elem: c.resolve(n.Elem), size: 24}
	case *ast.OptionType:
		t = c.tagged(n.Position(), c.resolve(n.Elem), nil)
	case *ast.ResultType:
		t = c.tagged(n.Position(), c.resolve(n.Elem), c.resolve(n.Error))
	case *ast.PoolSyntaxType:
		elem := c.resolve(n.Elem)
		if n.Name.Text == ast.HandleName {
			t = c.handle(elem)
		} else {
			t = &checkedType{kind: poolKind, elem: elem, size: 40, align: 8}
		}
	default:
		panic("unexpected type syntax")
	}
	if !t.valueOrUnknown() {
		allowed := (t.view() || t.managed()) && (position == localType || position == refParam) ||
			position == fieldType && t.kind == poolKind ||
			position == mutParam && t.kind != stringKind
		if !allowed {
			var help string
			if (t.view() || t.managed()) && position == plainParam {
				help = "Write `ref` or `mut` before the type, for example `p: ref []T`."
				if t.kind == stringKind {
					help = "Write `ref` before the type: `p: ref str`."
				}
			} else if (t.view() || t.managed()) && position == resultType {
				help = "Let the caller make it, and pass it as `mut`."
				if t.kind == stringKind {
					help = "A string cannot be returned. Let the caller pass a list of `u8` as `mut` to fill."
				}
			}
			c.error(node.Position(), "E4020", "type is not allowed here", help)
			t = unknown
		} else if t.elem == unknown {
			t = unknown
		} else if t.kind == sliceKind || t.kind == listKind || t.kind == poolKind {
			t = c.internComposite(*t)
		}
	}
	c.types[node] = t
	if c.bodyInfo != nil && (t.kind == sliceKind || t.kind == listKind || t.kind == poolKind) {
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
	if length >= 0 && c.deferElementLayout(at, t) {
		return c.internShape(t)
	}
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

func (c *checker) handle(elem *checkedType) *checkedType {
	if elem == unknown {
		return unknown
	}
	t := c.internComposite(checkedType{kind: handleKind, elem: elem, size: 12, align: 4})
	if c.bodyInfo != nil {
		c.bodyInfo.compositeTypes = append(c.bodyInfo.compositeTypes, t)
	}
	return t
}

func (c *checker) internComposite(t checkedType) *checkedType {
	// A named record has an identity even before layout. In particular,
	// Handle[Body] may occur in Body itself (5.17).
	if t.size == 0 || !t.elem.hasIdentity() || t.errType != nil && !t.errType.hasIdentity() {
		return &t
	}
	return c.internShape(t)
}

func (t *checkedType) hasIdentity() bool {
	return t.interned || t.record != nil || t.union != nil || t.size != 0 && t.elem == nil
}

// Containment order stops at pools and handles. In Handle[[2]Cell]
// inside Cell, the array has an identity now but can only be sized
// after Cell. Revisit such arguments inside out, in resolution order.
func (c *checker) deferElementLayout(at lexer.Position, t checkedType) bool {
	if !c.preparing || t.elem.size != 0 && (t.errType == nil || t.errType.size != 0) ||
		!t.elem.hasIdentity() || t.errType != nil && !t.errType.hasIdentity() {
		return false
	}
	decl := c.current
	c.afterPrepare = append(c.afterPrepare, func() {
		c.current = decl
		if t.kind == arrayKind {
			c.array(at, t.length, t.elem)
		} else {
			c.tagged(at, t.elem, t.errType)
		}
	})
	return true
}

func (c *checker) internShape(t checkedType) *checkedType {
	key := typeKey{kind: t.kind, args: [2]*checkedType{t.elem, t.errType}, length: t.length}
	if existing := c.composites[key]; existing != nil {
		if existing.size == 0 && t.size != 0 {
			t.interned = true
			*existing = t
		}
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
	case unknownKind, boolKind, integerKind, floatKind, arrayKind, stringKind, sliceKind, listKind, arenaKind, distinctKind, optionKind, resultKind, poolKind, handleKind:
		return t.size
	default:
		panic("unexpected layout type")
	}
	record := t.record
	if t.layoutStarted {
		return t.size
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
		ft := c.resolveField(field.Type)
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
	if c.deferElementLayout(at, t) {
		return c.internShape(t)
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
