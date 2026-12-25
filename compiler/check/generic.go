package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type genericDecl struct {
	decl      ast.Decl
	fn        *ast.Function
	name      lexer.Token
	spelling  string
	tokens    int
	ready     bool
	params    []*checkedType
	stored    []int
	names     map[string]*checkedType
	instances map[argumentKey]*argumentPrefix
	copy      *copyShape
	copyStep  int // Preparation step for a provisional copyUnknown result.
	named     []*checkedType
}

type argumentKey struct {
	prev *argumentPrefix
	typ  *checkedType
}

type argumentPrefix struct {
	instance *checkedType
}

type genericType struct {
	decl        *genericDecl
	args        []*checkedType
	members     []*checkedType
	memberMemo  map[*checkedType]*checkedType
	columns     []*checkedType
	spelling    string
	nameTooLong bool
	bodyCounted bool
	number      int
	body        *Body
	call        *genericCallShape
}

type genericUse struct {
	owner ast.Decl
	at    lexer.Position
	typ   *checkedType
	given bool // A type given at this site, counted separately if its owner has no uses.
}

func (c *checker) declareGeneric(decl ast.Decl, name lexer.Token, syntax ast.Generic) {
	if len(syntax.TypeParams) == 0 {
		return
	}
	if c.generics == nil {
		c.generics = make(map[ast.Decl]*genericDecl)
	}
	g := &genericDecl{decl: decl, name: name, spelling: c.syntax.QualifiedName(name, "."), tokens: syntax.Tokens, names: make(map[string]*checkedType)}
	g.fn, _ = decl.(*ast.Function)
	c.generics[decl] = g
	for i, name := range syntax.TypeParams {
		t := &checkedType{kind: parameterKind, parameter: i, open: true, storesParam: true, interned: true}
		g.params = append(g.params, t)
		if predeclared(name.Text) || c.names[keyFor(name)] != nil || g.names[name.Text] != nil {
			c.error(name.Position, "E3002", "redeclared name "+name.Text, "")
			continue
		}
		c.naming(name, true)
		g.names[name.Text] = t
	}
}

func (c *checker) typeParameter(name string) *checkedType {
	if g := c.generics[c.current]; g != nil {
		return g.names[name]
	}
	return nil
}

func (c *checker) typeArity(name ast.Reference) {
	c.error(name.Position, "E4032", "wrong number of type arguments", "")
}

func (c *checker) appliedType(node *ast.AppliedType, position typePosition) *checkedType {
	decl := c.lookup(node.Name)
	g := c.generics[decl]
	name := node.Name.Unqualified()
	if g != nil && g.fn != nil {
		g = nil
	}
	switch {
	case g != nil && len(g.params) == len(node.Args):
	case decl == nil && name == ast.MapName && len(node.Args) == 2 && position == valueTypeOnly:
		// A map cannot be a type argument, independently of map storage.
		c.error(node.Position(), "E4020", "type is not allowed here", "")
	case g != nil || c.records[decl] != nil || primitives[name] != nil ||
		namedBuiltinTypes[name] != nil || c.typeParameter(name) != nil:
		c.typeArity(node.Name)
		g = nil
	default:
		c.wrongName(node.Name)
	}
	args := make([]*checkedType, len(node.Args))
	valid := g != nil
	for i, node := range node.Args {
		args[i] = c.resolve(node)
		valid = valid && args[i] != unknown
	}
	if !valid || c.cyclic[decl] {
		return unknown
	}
	return c.nameGeneric(c.instance(g, args), node.Name.Position)
}

// Prefix interning makes identity independent of layout and of the spelling
// of a type argument, including the expression used for an array length.
func (c *checker) instance(g *genericDecl, args []*checkedType) *checkedType {
	if g.instances == nil {
		g.instances = make(map[argumentKey]*argumentPrefix)
	}
	var prefix *argumentPrefix
	open, interned := false, true
	for _, arg := range args {
		key := argumentKey{prefix, arg}
		prefix = g.instances[key]
		if prefix == nil {
			prefix = &argumentPrefix{}
			g.instances[key] = prefix
		}
		open = open || arg.open
		interned = interned && arg.hasIdentity()
	}
	if prefix.instance == nil {
		var t checkedType
		if record := c.records[g.decl]; record != nil {
			t = *record
		}
		t.generic = &genericType{decl: g, args: args}
		t.interned, t.pending, t.open = interned, g.fn == nil, open
		if open {
			for _, i := range g.stored {
				if c.storesParameter(args[i]) {
					t.storesParam = true
					break
				}
			}
		}
		prefix.instance = &t
	}
	return prefix.instance
}

func (c *checker) nameGeneric(t *checkedType, at lexer.Position) *checkedType {
	if t == unknown || !t.hasIdentity() {
		return t
	}
	if c.genericBody() && !t.functionUse() && !c.givenLayouts(at, t) {
		return unknown
	}
	if owner := c.generics[c.current]; owner != nil && owner.fn != nil {
		owner.named = append(owner.named, t)
	}
	if !t.open {
		c.namedUses = append(c.namedUses, genericUse{owner: c.current, at: at, typ: t})
		if !c.preparing && !t.functionUse() {
			c.layout(t)
		}
	}
	return t
}

func (t *checkedType) functionUse() bool {
	return t.generic != nil && t.generic.decl.fn != nil
}

func (t *checkedType) argumentCount() int {
	if t.generic != nil {
		return len(t.generic.args)
	}
	if t.errType != nil || t.keyType != nil {
		return 2
	}
	if t.elem != nil && t.kind != stringKind && t.kind != laneKind {
		return 1
	}
	return 0
}

func (t *checkedType) argument(i int) *checkedType {
	if t.generic != nil {
		return t.generic.args[i]
	}
	if t.keyType != nil {
		if i == 0 {
			return t.keyType
		}
		return t.elem
	}
	if i == 0 {
		return t.elem
	}
	return t.errType
}

// substitute walks only type syntax, never fields or payloads. Reuse the
// memo for all the types specialized with one set of arguments.
func (c *checker) substitute(t *checkedType, args []*checkedType, memo map[*checkedType]*checkedType) *checkedType {
	if t == nil || !t.open {
		return t
	}
	type frame struct {
		typ  *checkedType
		next int
	}
	stack := []frame{{typ: t}}
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		s := f.typ
		switch {
		case memo[s] != nil:
		case s.kind == parameterKind:
			if c.substituteSteps != nil {
				(*c.substituteSteps)++
			}
			memo[s] = args[s.parameter]
		case f.next < s.argumentCount():
			child := s.argument(f.next)
			f.next++
			if child.open && memo[child] == nil {
				stack = append(stack, frame{typ: child})
			}
			continue
		default:
			if c.substituteSteps != nil {
				(*c.substituteSteps)++
			}
			replaced := make([]*checkedType, s.argumentCount())
			valid := true
			for j := range replaced {
				child := s.argument(j)
				if child.open {
					child = memo[child]
				}
				replaced[j] = child
				valid = valid && child != unknown
			}
			switch {
			case !valid:
				memo[s] = unknown
			case s.generic != nil:
				memo[s] = c.instance(s.generic.decl, replaced)
			default:
				shaped := *s
				if s.kind == mapKind {
					shaped.keyType, shaped.elem = replaced[0], replaced[1]
				} else {
					shaped.elem = replaced[0]
					if len(replaced) == 2 {
						shaped.errType = replaced[1]
					}
				}
				shaped.open = replaced[0].open || len(replaced) == 2 && replaced[1].open
				memo[s] = c.internShape(shaped)
			}
		}
		stack = stack[:i]
	}
	return memo[t]
}

func (c *checker) specializeMembers(t *checkedType) []*checkedType {
	g := t.generic
	if !g.decl.ready {
		panic("specializing unresolved members")
	}
	if g.members != nil {
		return g.members
	}
	memo := g.memberMemo
	if memo == nil {
		memo = make(map[*checkedType]*checkedType)
	}
	if t.record != nil {
		g.members = make([]*checkedType, len(c.fields[t.record]))
		for i, field := range c.fields[t.record] {
			g.members[i] = c.substitute(c.types[field.Type], g.args, memo)
		}
	} else {
		g.members = make([]*checkedType, len(t.cases))
		for i, item := range t.cases {
			g.members[i] = c.substitute(c.types[item.Payload], g.args, memo)
		}
	}
	for original, concrete := range memo {
		if original.array() && original.columns && concrete != unknown {
			g.columns = append(g.columns, concrete)
		}
	}
	g.memberMemo = nil
	return g.members
}

// An access can still be checked after its type's layout hits the limit.
// Resolve just the requested member until a bounded walk expands the type.
func (c *checker) specializeMember(g *genericType, i int, node ast.Type) *checkedType {
	if g.members != nil {
		return g.members[i]
	}
	if !g.decl.ready {
		panic("specializing unresolved members")
	}
	t := c.types[node]
	if t == nil || !t.open {
		return t
	}
	if g.memberMemo == nil {
		g.memberMemo = make(map[*checkedType]*checkedType)
	}
	return c.substitute(t, g.args, g.memberMemo)
}

func (c *checker) fieldType(t *checkedType, i int) *checkedType {
	node := c.fields[t.record][i].Type
	if t.generic != nil {
		return c.specializeMember(t.generic, i, node)
	}
	return c.resolveField(node)
}

func (c *checker) payloadType(t *checkedType, tag int) *checkedType {
	node := t.cases[tag].Payload
	if t.generic != nil {
		return c.specializeMember(t.generic, tag, node)
	}
	return c.resolve(node)
}
