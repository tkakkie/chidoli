// Package check checks declarations and body types of a parsed Chidoli program.
package check

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const maxGlobalSize = 64 << 20

type checkedType struct {
	kind          typeKind
	bits          int
	unsigned      bool
	elem          *checkedType
	errType       *checkedType // Second argument of Result.
	keyType       *checkedType // First argument of Map. Its value type is elem.
	base          *checkedType // Primitive underlying a distinct type.
	union         *ast.Union
	cases         []*ast.UnionCase
	caseByName    map[string]int
	length        int64 // -1 means unknown
	columns       bool  // Column representation of an array or slice.
	record        *ast.Struct
	resource      *ast.Resource
	distinct      *ast.Distinct
	poolStruct    bool
	vectorWidth   int
	size, align   int64   // size 0 means unknown
	depth         int     // valid when size is known for a value type
	fieldOffsets  []int64 // In the same order as Program.fields, once layout is known.
	payloadOffset int64   // Zero when there is no payload or layout is unknown.
	layoutStarted bool
	copyKind      copyKind
	interned      bool
	generic       *genericType
	parameter     int
	open          bool
	storesParam   bool // A type parameter occurs in storage, including in zero-length arrays.
	pending       bool
	layoutLimited bool
	layoutError   string
	declaredName  string
	private       bool
}

type typeKey struct {
	kind    typeKind
	args    [2]*checkedType
	length  int64
	columns bool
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
	mapKind
	poolKind
	handleKind
	arenaKind
	unionKind
	resourceKind
	distinctKind
	optionKind
	resultKind
	parameterKind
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
	case stringKind, sliceKind, listKind, mapKind:
		return true
	case unknownKind, boolKind, integerKind, floatKind, structKind, arrayKind, arenaKind, unionKind, resourceKind, distinctKind, optionKind, resultKind, poolKind, handleKind, parameterKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) owns() bool {
	return t != nil && (t.kind == resourceKind || (t.kind == optionKind || t.kind == resultKind) && t.elem.kind == resourceKind)
}

func (t *checkedType) managed() bool { return t.kind == poolKind || t.poolStruct }

func (t *checkedType) valueOrUnknown() bool {
	switch t.kind {
	case boolKind, integerKind, floatKind, structKind, arrayKind, unknownKind, unionKind, resourceKind, distinctKind, optionKind, resultKind, handleKind, parameterKind:
		return !t.poolStruct && !t.owns()
	case stringKind, sliceKind, listKind, arenaKind, poolKind, mapKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

func (t *checkedType) indexable() bool {
	switch t.kind {
	case arrayKind, stringKind, sliceKind, listKind:
		return true
	case unknownKind, boolKind, integerKind, floatKind, structKind, arenaKind, unionKind, resourceKind, distinctKind, optionKind, resultKind, poolKind, handleKind, mapKind, parameterKind:
		return false
	default:
		panic("unexpected type kind")
	}
}

var unknown = &checkedType{kind: unknownKind}

var namedBuiltinTypes = func() map[string]*checkedType {
	types := map[string]*checkedType{ast.StringName: stringType, ast.ArenaName: arenaType}
	for _, t := range vectors[2:] {
		types[t.record.Name.Text] = t
	}
	return types
}()

var cIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validSymbol(s string) bool {
	return len(s) <= 255 && cIdentifier.MatchString(s) && s != "main" &&
		!strings.HasPrefix(s, "__") && !strings.HasPrefix(s, "chd_") &&
		!strings.HasPrefix(s, "chdu_") && !strings.HasPrefix(s, "chdt_") && !strings.HasPrefix(s, "chdg_")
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

type declarationKey struct {
	file lexer.FileIndex
	name string
}

func keyFor(name lexer.Token) declarationKey {
	return declarationKey{name.File, name.Text}
}

// Program holds the checked facts for a syntax tree. Use the original tree
// unchanged as the source of declarations and keys for its lifetime.
type Program struct {
	main           *ast.Function
	names          map[declarationKey]ast.Decl
	records        map[ast.Decl]*checkedType
	fields         map[*ast.Struct][]*ast.Member
	fieldIndex     map[*ast.Struct]map[string]int
	types          map[ast.Type]*checkedType
	byteSlice      *checkedType // Set only for translation. Analysis uses byteSliceType().
	globals        map[*ast.Binding]*global
	bodies         map[*ast.Function]*Body
	compositeTypes []*checkedType
	genericUses    []*checkedType
	functionUses   []*checkedType
}

// AnalyzeForTranslation completes type interning before returning the facts.
func AnalyzeForTranslation(program *ast.Program) (Program, *Diagnostics) {
	c, diagnostic := analyzeAll(program)
	if diagnostic != nil {
		return Program{}, diagnostic
	}
	// The runtime needs this type even if no source expression used it.
	c.byteSlice = c.byteSliceType()
	c.main = c.names[declarationKey{program.Position().File, "main"}].(*ast.Function)
	return c.Program, nil
}

func boolNumber(b bool) int {
	if b {
		return 1
	}
	return 0
}

type checker struct {
	transfers
	shortCircuit bool
	hasResources bool
	Program
	syntax        *ast.Program
	body          *Body
	evaluating    *global
	current       ast.Decl
	doubtful      map[declarationKey]bool
	problems      map[ast.Decl]lexer.Diagnostic
	cyclic        map[ast.Decl]bool
	importCycles  map[declarationKey]bool
	declared      map[ast.Decl]declarationKey
	limitHelp     int
	result        *checkedType
	inDefer       bool
	missingHelp   func() string
	composites    map[typeKey]*checkedType
	columnSizes   map[*checkedType]*[viewAlignment]columnSize
	literals      []literalClass
	report        func(lexer.Diagnostic)
	errorCount    int
	afterPrepare  []func()
	preparing     bool
	prepareStep   int
	locals        map[string]*local
	localNames    []string
	nextBindingID int
	lengthLiteral *bool    // Set by a struct literal or case value while typing a length.
	initializer   ast.Expr // Whole local initializer (20.2).
	generics      map[ast.Decl]*genericDecl
	namedUses     []genericUse
	useColumns    map[*checkedType]lexer.Position

	bodyTokens          int
	bodyLimited         bool
	bodyHasTypes        bool // Keep the original diagnostic for call heads alone.
	programLayoutBudget useBudget
	genericLayoutBudget useBudget
	givenLayoutErrors   map[*checkedType]string
	symbolicCopies      map[*checkedType]symbolicCopyResult
	inferenceShapes     map[*checkedType]*inferenceShape
	inferenceBindings   map[inferenceKey]*inferenceBinding

	declarationCopies map[lexer.Position]*checkedType

	typeMatches     map[[2]*checkedType]int
	typeMatchSteps  *int // Counts structural comparison steps when set by a test.
	copyShapeSteps  *int // Counts computed generic copy shapes when set by a test.
	useWalkSteps    *int // Counts generic uses visited when set by a test.
	givenTypeSteps  *int // Counts visits to given types when set by a test.
	copyTypeSteps   *int // Counts symbolic copy visits when set by a test.
	storedTypeSteps *int // Counts stored type arguments inspected when set by a test.
	inferenceSteps  *int // Counts type visits for inference when set by a test.
	substituteSteps *int // Counts uncached substitutions when set by a test.
}

func newChecker(program *ast.Program, report func(lexer.Diagnostic)) *checker {
	c := &checker{
		syntax: program,
		cyclic: make(map[ast.Decl]bool), declared: make(map[ast.Decl]declarationKey),
		Program: Program{
			names: make(map[declarationKey]ast.Decl), records: make(map[ast.Decl]*checkedType),
			fields: make(map[*ast.Struct][]*ast.Member), types: make(map[ast.Type]*checkedType),
			fieldIndex: make(map[*ast.Struct]map[string]int),
			globals:    make(map[*ast.Binding]*global),
			bodies:     make(map[*ast.Function]*Body),
		},
		composites: make(map[typeKey]*checkedType),
		literals:   make([]literalClass, program.ExprCount),
		report:     report,
	}
	c.predeclareVectors()
	return c
}

func (c *checker) sizeDeclarations(program *ast.Program) {
	var total int64
	for _, decl := range program.Decls {
		c.current = decl
		switch d := decl.(type) {
		case *ast.Struct:
			if c.generics[d] == nil {
				c.layout(c.records[d])
			}
			// Even cyclic structs reach this pass. Check duplicate fields
			// here so they never contribute to layout or containment (5.2).
			if len(c.fields[d]) != len(d.Fields) {
				for i := range d.Fields {
					field := &d.Fields[i]
					if field != c.fields[d][c.fieldIndex[d][field.Name.Text]] {
						c.resolveField(field.Type)
					}
				}
			}
		case *ast.Union:
			t := c.records[d]
			if c.generics[d] == nil {
				c.layout(t)
			}
			if len(t.cases) != len(d.Cases) {
				// Check discarded payload types after laying out the union.
				for i := range d.Cases {
					item := &d.Cases[i]
					if item != t.cases[t.caseByName[item.Name.Text]] {
						c.resolve(item.Payload)
					}
				}
			}
		case *ast.Import, *ast.Resource, *ast.Distinct: // Resolved during declaration.
		case *ast.Extern:
			for _, p := range d.Params {
				c.external(p.Type, p.Mode.Kind, false)
			}
			if d.Result != nil {
				c.external(d.Result, "", true)
			}
		case *ast.Binding:
			g := c.typeGlobal(d)
			previous := total
			total += c.layout(g.typ)
			g.blocked = total > maxGlobalSize
			if g.blocked && previous <= maxGlobalSize {
				c.error(d.Name.Position, "E9001", "global constants exceed 64 MiB", "")
			}
		case *ast.Function:
			c.body = newBody(d)
			c.bodies[d] = c.body
			for _, param := range d.Params {
				c.resolveParam(param)
			}
			c.resolveIn(d.Result, resultType)
			c.checkTypeParameters(d)
			c.body = nil
		default:
			panic("unexpected declaration")
		}
	}
}

// Prepare dependencies before their consumers.
func (c *checker) prepare(order []ast.Decl) {
	c.preparing = true
	for _, decl := range order {
		c.prepareStep++
		c.current = decl
		// exhaustiveness: omit *Function *Resource *Distinct *Extern *Import
		switch d := decl.(type) {
		case *ast.Struct, *ast.Union:
			t := c.records[d]
			if c.cyclic[d] || c.generics[d] != nil {
				// The layout is unknown. Still check each member in isolation.
				for _, field := range c.fields[t.record] {
					c.resolveField(field.Type)
				}
				for _, item := range t.cases {
					c.resolve(item.Payload)
				}
				if generic := c.generics[d]; generic != nil {
					generic.ready = true
				}
				continue
			}
			c.layoutRecord(t)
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
	c.errorCount++
	if c.evaluating != nil && code == "E7001" {
		c.evaluating.stop = &lexer.Diagnostic{Position: at, Code: code, Message: message}
		return
	}
	c.report(lexer.Diagnostic{Position: at, Code: code, Message: message, Help: help})
}

func (c *checker) naming(name lexer.Token, structure bool) {
	code, message, help := "E3003", "invalid snake_case name", "Names other than those of types and cases are snake_case."
	pattern := builtin.SnakeName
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
	return builtin.Predeclared(name)
}

func (c *checker) declare(program *ast.Program) {
	hasMain, wrongMain := false, false
	symbols := make(map[declarationKey]bool)
	for _, decl := range program.Decls {
		c.current = decl
		var name lexer.Token
		var mainSignature bool
		typeName := true
		switch d := decl.(type) {
		case *ast.Import:
			name, typeName = d.Name, false
		case *ast.Union:
			name = d.Name
			c.records[d] = &checkedType{kind: unionKind, union: d, caseByName: make(map[string]int)}
		case *ast.Resource:
			c.hasResources = true
			name = d.Name
			c.records[d] = &checkedType{kind: resourceKind, resource: d, size: 8, align: 8}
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
			mainSignature = len(d.Params) == 0 && d.Result == nil && len(d.TypeParams) == 0
		default:
			panic("unexpected declaration")
		}
		c.declared[decl] = keyFor(name)
		if ext, ok := decl.(*ast.Extern); ok {
			s := string(ext.Symbol.Value)
			key := declarationKey{name.File, s}
			if !validSymbol(s) || symbols[key] {
				c.error(ext.Symbol.Position, "E3007", "invalid or repeated C function name", "")
			}
			symbols[key] = true
		}
		_, imported := decl.(*ast.Import)
		if !imported && name.Text == "main" {
			if name.File != program.Position().File {
				c.error(name.Position, "E3006", "main is only allowed in the main module", "")
			} else {
				hasMain = true
				if !mainSignature && !wrongMain {
					wrongMain = true
					c.error(name.Position, "E3006", "main must be declared as fn main()", "")
				}
			}
		}
		if t := c.records[decl]; t != nil {
			t.declaredName = program.QualifiedName(name, ".")
			t.private = !program.Public[decl]
		}
		reserved := predeclared(name.Text)
		if reserved || c.names[keyFor(name)] != nil {
			c.error(name.Position, "E3002", "redeclared name "+name.Text, "")
		} else {
			c.names[keyFor(name)] = decl
		}
		if !reserved {
			c.naming(name, typeName)
		}
	}
	c.importErrors(program)
	if !hasMain {
		c.current = nil
		at := program.Position()
		at.Line, at.Column = 1, 1
		c.error(at, "E3006", "missing fn main()", "")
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
				c.records[d] = newDistinctType(base)
				c.records[d].distinct = d
				c.records[d].declaredName = program.QualifiedName(d.Name, ".")
				c.records[d].private = !program.Public[d]
			}
		case *ast.Union:
			c.declareGeneric(d, d.Name, d.Generic)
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
			c.declareGeneric(d, d.Name, d.Generic)
			c.members(d.Params, nil)
		case *ast.Struct:
			c.declareGeneric(d, d.Name, d.Generic)
			c.members(d.Fields, d)
			if len(d.Fields) == 0 {
				c.error(d.Name.Position, "E4013", "struct has no fields", "")
			}
		case *ast.Resource, *ast.Binding, *ast.Import:
		default:
			panic("unexpected declaration")
		}
	}
}

func (c *checker) members(members []ast.Member, record *ast.Struct) {
	seen := make(map[string]int)
	if record != nil {
		c.fieldIndex[record] = seen
	}
	for i := range members {
		m := &members[i]
		name := m.Name.Text
		_, duplicate := seen[name]
		if duplicate || record == nil && (c.names[keyFor(m.Name)] != nil || predeclared(name) || c.typeParameter(name) != nil) {
			c.error(m.Name.Position, "E3002", "redeclared name "+name, "")
		} else if record != nil {
			seen[name] = len(c.fields[record])
			c.fields[record] = append(c.fields[record], m)
			if p, ok := m.Type.(*ast.AppliedType); ok && p.Name.Unqualified() == ast.PoolName && !c.hidden(p.Name) {
				c.records[record].poolStruct = true
			}
		}
		if record == nil {
			seen[name] = i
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
	externalArgument
	moveParam
	payloadType
	columnElementType
	mapKeyType
)

func (c *checker) external(node ast.Type, mode lexer.Kind, result bool) {
	if _, named := node.(*ast.NamedType); mode == "" && (named || !c.hasResources) {
		c.resolveIn(node, externalType)
		return
	}
	t := c.resolveIn(node, externalArgument)
	if t == unknown {
		return
	}
	allowed := false
	help := "A C function takes and returns only numbers and `bool`."
	switch mode {
	case "":
		allowed = result && t.kind == optionKind && t.owns()
	case "move":
		allowed = t.kind == resourceKind
		help = ""
	case "ref", "mut":
		scalar := t
		if t.kind == sliceKind && !t.columns {
			scalar = t.elem
		}
		allowed = t.kind == resourceKind || scalar.numeric() || mode == "ref" && (t.kind == stringKind || scalar.kind == boolKind)
		help = ""
	default:
		panic("unexpected C mode")
	}
	if !allowed {
		base := t
		for base.array() || base.kind == sliceKind {
			base = base.elem
		}
		if mode != "" && (t.kind == listKind || t.kind == mapKind || t.kind == poolKind || t.kind == arenaKind) {
			help = "C cannot use it. Let the C function take a slice, `ref []T` or `mut []T`."
		} else if mode == "mut" && (base.underlying().kind == boolKind || base.kind == unionKind || base.kind == optionKind || base.kind == resultKind || base.kind == handleKind) {
			help = "C could write bytes that are no value. Pass numbers and convert them."
		}
		message := "expected a primitive type"
		if mode != "" || t.owns() {
			message = "invalid C function type"
		}
		if t.owns() && mode == "" {
			help = ""
		}
		c.error(node.Position(), "E4020", message, help)
		c.types[node] = unknown
	} else if t.owns() && (result || mode == "move") {
		if result {
			t = t.elem
		}
		if t.resource.Name.File != node.Position().File {
			c.error(node.Position(), "E4035", "C must take or give a resource in its declaring module", "")
		}
	}
}

func (c *checker) resolveParam(p ast.Member) *checkedType {
	switch p.Mode.Kind {
	case "":
		return c.resolveIn(p.Type, plainParam)
	case "ref":
		return c.resolveIn(p.Type, refParam)
	case "mut":
		return c.resolveIn(p.Type, mutParam)
	case "move":
		return c.resolveIn(p.Type, moveParam)
	default:
		panic("unexpected parameter mode")
	}
}

func (c *checker) resolve(node ast.Type) *checkedType {
	return c.resolveIn(node, valueTypeOnly).valueContext()
}

func (c *checker) resolvePayload(node ast.Type) *checkedType {
	if _, named := node.(*ast.NamedType); named {
		return c.resolveIn(node, payloadType)
	}
	return c.resolve(node)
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
	if node == nil || c.typeFacts(node)[node] != nil || position == distinctBase || position == externalType {
		return c.resolveOne(node, position)
	}
	// Adjacent dimensions do not count against the open bracket limit.
	// Resolve inside out so each element lookup below hits the cache.
	type dimension struct {
		node    ast.Type
		context typePosition
	}
	var dims []dimension
	inner, context := node, position
	for {
		if a, ok := inner.(*ast.ArrayType); ok {
			inner = a.Elem
			context = elementContext(a.SoA)
		} else if s, ok := inner.(*ast.SliceType); ok {
			facts := c.typeFacts(inner)
			if (context == valueTypeOnly || context == fieldType) && facts[inner] == nil {
				// Report the forbidden slice before checking its element.
				c.error(s.Position(), "E4020", "type is not allowed here", "")
				facts[inner] = unknown
				if c.deferViewElements(func() { c.resolve(s.Elem) }) {
					break
				}
			}
			inner = s.Elem
			context = elementContext(s.SoA)
		} else {
			break
		}
		dims = append(dims, dimension{inner, context})
	}
	for i := len(dims) - 1; i >= 0; i-- {
		c.resolveOne(dims[i].node, dims[i].context)
	}
	return c.resolveOne(node, position)
}

func elementContext(soa lexer.Position) typePosition {
	if soa.Line != 0 {
		return columnElementType
	}
	return valueTypeOnly
}

// A forbidden view contributes no containment edges. Check its arguments
// after preparation so that any record layout they need is already available.
func (c *checker) deferViewElements(resolve func()) bool {
	if !c.preparing {
		return false
	}
	decl := c.current
	c.afterPrepare = append(c.afterPrepare, func() {
		c.current = decl
		resolve()
	})
	return true
}

func (c *checker) resolveOne(node ast.Type, position typePosition) *checkedType {
	if node == nil {
		return nil
	}
	facts := c.typeFacts(node)
	if t := facts[node]; t != nil {
		return t
	}
	facts[node] = unknown // A length may refer back to this declaration.
	t := unknown
	// A doubtful bracketed name supplies no type, even in primitive-only
	// positions. Its arguments still have their own checks (17.2).
	if n, ok := node.(*ast.AppliedType); ok && !c.available(n.Name) {
		if position == distinctBase {
			// Records and constants are not ready during declaration.
			decl := c.current
			c.afterPrepare = append(c.afterPrepare, func() {
				c.current = decl
				for _, arg := range n.Args {
					c.resolve(arg)
				}
			})
		} else {
			for _, arg := range n.Args {
				c.resolve(arg)
			}
		}
		return unknown
	}
	if position == externalType || position == distinctBase {
		if n, ok := node.(*ast.NamedType); ok {
			name := n.Name.Unqualified()
			decl := c.lookup(n.Name)
			if c.hidden(n.Name) {
				// Only a declaration rules out a primitive even when doubtful.
				if decl == nil {
					return unknown
				}
			} else if n.Name.Qualifier != "" && !c.available(n.Name) {
				return unknown
			} else if p := primitives[name]; p != nil {
				facts[node] = p
				return p
			} else if _, distinct := decl.(*ast.Distinct); !distinct && namedBuiltinTypes[name] == nil && c.records[decl] == nil {
				c.wrongName(n.Name)
				return unknown
			}
		}
		help := ""
		if position == externalType {
			help = "A C function takes and returns only numbers and `bool`."
			if n, ok := node.(*ast.NamedType); ok {
				if _, resource := c.lookup(n.Name).(*ast.Resource); resource && node == c.current.(*ast.Extern).Result {
					help = "Opening can fail: write `Option[R]`. A null pointer of C is `None`."
				}
			}
		}
		c.error(node.Position(), "E4020", "expected a primitive type", help)
		return unknown
	}
	switch n := node.(type) {
	case *ast.NamedType:
		if !c.available(n.Name) {
			return unknown
		}
		name := n.Name.Unqualified()
		if param := c.typeParameter(name); param != nil {
			t = param
		} else if primitive := primitives[name]; primitive != nil {
			t = primitive
		} else if builtin := namedBuiltinTypes[name]; builtin != nil {
			t = builtin
		} else if named := c.records[c.lookup(n.Name)]; named != nil {
			if c.generics[c.lookup(n.Name)] != nil {
				c.typeArity(n.Name)
			} else {
				t = named
			}
		} else {
			c.wrongName(n.Name)
		}
	case *ast.ArrayType:
		elem := c.resolveIn(n.Elem, elementContext(n.SoA))
		length := c.arrayLength(n.Length)
		if n.SoA.Line == 0 {
			t = c.array(n.Position(), length, elem.valueContext())
		} else if c.columnElement(n.Elem, elem) {
			t = c.arrayLayout(n.At.Position(), length, elem, true)
		}
	case *ast.SliceType:
		elem := c.resolveIn(n.Elem, elementContext(n.SoA))
		if n.SoA.Line == 0 || c.columnElement(n.Elem, elem) {
			t = newSliceType(elem.valueContext())
			t.columns = n.SoA.Line != 0
		}
	case *ast.AppliedType:
		elem := n.Args[0]
		switch n.Name.Unqualified() {
		case ast.ListName:
			if position == valueTypeOnly || position == fieldType {
				c.error(n.Position(), "E4020", "type is not allowed here", "")
				if !c.deferViewElements(func() { c.resolve(elem) }) {
					c.resolve(elem)
				}
				return unknown
			}
			t = newListType(c.resolve(elem))
		case ast.MapName:
			t = c.mapType(n, position)
		case ast.OptionName:
			t = c.tagged(n.Position(), c.resolvePayload(elem), nil)
		case ast.ResultName:
			t = c.tagged(n.Position(), c.resolvePayload(elem), c.resolve(n.Args[1]))
		case ast.HandleName:
			t = c.handle(c.resolve(elem))
		case ast.PoolName:
			t = newPoolType(c.resolve(elem))
		default:
			t = c.appliedType(n, position)
		}
	default:
		panic("unexpected type syntax")
	}
	if t.owns() && position != mapKeyType || position == moveParam && t != unknown {
		allowed := position == externalArgument || position == localType || position == resultType || position == payloadType && t.kind == resourceKind ||
			c.generics[c.current] == nil && t.owns() && (position == moveParam || (position == refParam || position == mutParam) && t.kind == resourceKind)
		if !allowed {
			c.error(node.Position(), "E4020", "type is not allowed here", "")
			t = unknown
		}
	} else if !t.valueOrUnknown() && position != columnElementType && position != mapKeyType {
		allowed := position == externalArgument || (t.view() || t.managed()) && (position == localType || position == refParam) ||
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
		} else if t.kind == sliceKind || t.kind == listKind || t.kind == poolKind || t.kind == mapKind {
			t = c.internComposite(*t)
		}
	}
	facts[node] = t
	if c.body != nil && c.generics[c.current] != nil {
		c.body.noteLayout(t)
	}
	if t.kind == sliceKind || t.kind == listKind || t.kind == poolKind || t.kind == mapKind {
		c.registerBodyComposite(t)
	}
	return t
}

// Only types written in the function's signature or block belong to its
// body. Resolving a global or a field can reach another declaration.
func (c *checker) typeFacts(node ast.Type) map[ast.Type]*checkedType {
	if c.body != nil && c.body.contains(node.Position()) {
		return c.body.types
	}
	return c.types
}

func (c *checker) columnElement(node ast.Type, elem *checkedType) bool {
	if elem == unknown {
		return false
	}
	if elem.kind != structKind || elem.poolStruct {
		c.error(node.Position(), "E4020", "invalid column element type",
			"Only an array or slice of structs that are values can be stored by column.")
		return false
	}
	return true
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

func (c *checker) wrongName(name ast.Reference) {
	if c.hidden(name) {
		return
	}
	bare := name.Unqualified()
	if predeclared(bare) || c.lookup(name) != nil || c.locals[bare] != nil || c.typeParameter(bare) != nil {
		c.error(name.Position, "E3005", "name used in the wrong role: "+name.Spelling(), "")
	} else {
		c.error(name.Position, "E3001", "undefined name "+name.Spelling(), "")
	}
}

func (c *checker) internComposite(t checkedType) *checkedType {
	t.open = t.elem.open || t.errType != nil && t.errType.open || t.keyType != nil && t.keyType.open
	// A named record has an identity even before layout. In particular,
	// Handle[Body] may occur in Body itself (5.17).
	if t.size == 0 && !t.open && !t.layoutLimited {
		return &t
	}
	return c.internShape(t)
}

func (t *checkedType) hasIdentity() bool {
	return t.interned || t.generic == nil && (t.record != nil || t.union != nil || t.size != 0 && t.elem == nil)
}

func (c *checker) internShape(t checkedType) *checkedType {
	if t.open && (t.array() || t.kind == optionKind || t.kind == resultKind) {
		t.storesParam = c.storesParameter(t.elem) || t.errType != nil && c.storesParameter(t.errType)
	} else {
		t.storesParam = false
	}
	if !t.elem.hasIdentity() || t.errType != nil && !t.errType.hasIdentity() ||
		t.keyType != nil && !t.keyType.hasIdentity() || t.array() && t.length < 0 {
		t.interned = false
		return &t
	}
	key := t.key()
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

func (c *checker) storesParameter(t *checkedType) bool {
	if c.storedTypeSteps != nil {
		(*c.storedTypeSteps)++
	}
	return t.storesParam
}

func (t checkedType) key() typeKey {
	if t.kind == mapKind {
		return typeKey{kind: mapKind, args: [2]*checkedType{t.keyType, t.elem}}
	}
	return typeKey{kind: t.kind, args: [2]*checkedType{t.elem, t.errType}, length: t.length, columns: t.columns}
}
