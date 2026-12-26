package interp

import "fmt"

type CheckedProgram struct {
	Program    *Program
	Main       *FnDecl
	Globals    []*LetDecl
	GlobalVals []Value
}

type localVar struct {
	slot      int
	typ       *Type
	isVar     bool
	allowInit bool // true for `let x: T` without initializer (7.1, 7.3)
	isScalar  bool // true for a local stored in frame.scalars
	isBytes   bool // true for a small byte-stored local in frame.bytes
	isLent    bool // true for ref or mut parameters (26.2)
}

type checkStats struct {
	litVisits     uint64
	placeVisits   uint64
	typesMade     uint64
	arrayLenEvals uint64
	unifyVisits   uint64
}

type handleFixup struct {
	ht   *Type
	elem TypeExpr
	env  map[string]*typeBinding
	mod  *Module
}

type typeArgFixup struct {
	dst     **Type
	binding *typeBinding
}

const (
	globalUnvisited uint8 = iota
	globalVisiting
	globalDone
)

type checker struct {
	prog             *Program
	mods             []*Module
	curMod           *Module
	globalVals       []Value
	globalState      []uint8
	constEv          *evaluator
	stats            checkStats
	deferHandleDepth int
	pendingHandles   []handleFixup
	pendingTypeArgs  []typeArgFixup
	draining         bool
	resolvingStructs map[*StructDecl]bool
	resolvingUnions  map[*UnionDecl]bool
	resolvingInsts   map[string]bool

	typeEnv      map[string]*typeBinding
	structInsts  map[string]*Type
	unionInsts   map[string]*Type
	fnInsts      map[string]*FnDecl
	arrayLens    map[Expr]int64
	formalTypes  map[formalTypeKey]*formalTypeEntry
	useTokens    int
	pendingFuncs []pendingFunc
	instFuncs    []*FnDecl

	curFn  *FnDecl
	scopes []map[string]localVar
}

func qualModName(modName, name string) string {
	if modName == "" {
		return name
	}
	return modName + "." + name
}

func (c *checker) lookupMod(modName string, pos Pos) *Module {
	if modName == "" {
		return c.curMod
	}
	m, ok := c.curMod.imports[modName]
	if !ok {
		failf("E3001: unknown module %q at %d:%d", modName, pos.Line, pos.Col)
	}
	return m
}

func Check(prog *Program) (*CheckedProgram, error) {
	cp, _, err := checkWithStats(prog)
	return cp, err
}

func checkWithStats(prog *Program) (cp *CheckedProgram, stats checkStats, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ie, ok := r.(interpErr); ok {
				err = ie.err
				return
			}
			panic(r)
		}
	}()
	mods := prog.Modules
	if len(mods) == 0 {
		mods = []*Module{{Name: "", Path: "", Prog: prog}}
	}
	byName := make(map[string]*Module, len(mods))
	var allGlobals []*LetDecl
	for _, m := range mods {
		if m.Name != "" {
			byName[m.Name] = m
		}
		allGlobals = append(allGlobals, m.Prog.Globals...)
	}
	c := &checker{
		prog:             prog,
		mods:             mods,
		curMod:           mods[0],
		globalVals:       make([]Value, len(allGlobals)),
		globalState:      make([]uint8, len(allGlobals)),
		constEv:          newConstEvaluator(len(allGlobals)),
		resolvingStructs: make(map[*StructDecl]bool),
		resolvingUnions:  make(map[*UnionDecl]bool),
		resolvingInsts:   make(map[string]bool),
		structInsts:      make(map[string]*Type),
		unionInsts:       make(map[string]*Type),
		fnInsts:          make(map[string]*FnDecl),
		arrayLens:        make(map[Expr]int64),
		formalTypes:      make(map[formalTypeKey]*formalTypeEntry),
	}
	globalSlot := 0
	for _, m := range mods {
		mp := m.Prog
		m.imports = make(map[string]*Module, len(mp.Imports))
		for _, imp := range mp.Imports {
			target, ok := byName[imp.Name]
			if !ok {
				failf("E3008: missing module %q at %d:%d", imp.Name, imp.Pos.Line, imp.Pos.Col)
			}
			m.imports[imp.Name] = target
		}
		m.structs = make(map[string]*StructDecl, len(mp.Structs))
		for _, s := range mp.Structs {
			s.Mod = m
			m.structs[s.Name] = s
		}
		m.unions = make(map[string]*UnionDecl, len(mp.Unions))
		for _, u := range mp.Unions {
			u.Mod = m
			m.unions[u.Name] = u
		}
		m.distincts = make(map[string]*DistinctDecl, len(mp.Distincts))
		for _, d := range mp.Distincts {
			d.Mod = m
			m.distincts[d.Name] = d
		}
		m.resources = make(map[string]*ResourceDecl, len(mp.Resources))
		for _, r := range mp.Resources {
			r.Mod = m
			r.Resolved = c.recordType(NewResourceType(r.Name, m.Name))
			m.resources[r.Name] = r
		}
		m.funcs = make(map[string]*FnDecl, len(mp.Funcs))
		for _, f := range mp.Funcs {
			f.Mod = m
			f.File = m.Path
			m.funcs[f.Name] = f
		}
		m.externs = make(map[string]*ExternDecl, len(mp.Externs))
		for _, x := range mp.Externs {
			x.Mod = m
			m.externs[x.Name] = x
		}
		m.globals = make(map[string]*LetDecl, len(mp.Globals))
		for _, g := range mp.Globals {
			g.Mod = m
			g.Slot, g.IsGlobal = globalSlot, true
			globalSlot++
			m.globals[g.Name] = g
		}
	}
	c.deferHandleDepth = 1
	for _, m := range mods {
		c.curMod = m
		for _, s := range m.Prog.Structs {
			if len(s.TypeParams) == 0 {
				c.resolveStruct(s)
			}
		}
	}
	for _, m := range mods {
		c.curMod = m
		for _, u := range m.Prog.Unions {
			if len(u.TypeParams) == 0 {
				c.resolveUnion(u)
			}
		}
	}
	for _, m := range mods {
		c.curMod = m
		for _, d := range m.Prog.Distincts {
			c.resolveDistinct(d)
		}
	}
	c.deferHandleDepth = 0
	c.drainPendingTypes()
	for _, g := range allGlobals {
		c.resolveGlobal(g)
	}
	for _, m := range mods {
		c.curMod = m
		for _, f := range m.Prog.Funcs {
			if len(f.TypeParams) == 0 {
				f.ParamTypes, f.ReturnType = c.resolveSignature(f.Params, f.RetType)
			}
		}
	}
	for _, m := range mods {
		c.curMod = m
		for _, x := range m.Prog.Externs {
			x.ParamTypes, x.ReturnType = c.resolveSignature(x.Params, x.RetType)
		}
	}
	for _, m := range mods {
		c.curMod = m
		for _, f := range m.Prog.Funcs {
			if len(f.TypeParams) == 0 {
				c.checkFunc(f)
				f.FrameCost = computeFrameCost(f, &c.stats.placeVisits)
			}
		}
	}
	for len(c.pendingFuncs) > 0 {
		pf := c.pendingFuncs[0]
		c.pendingFuncs = c.pendingFuncs[1:]
		c.curMod = pf.fn.Mod
		c.typeEnv = pf.env
		c.checkFunc(pf.fn)
		c.typeEnv = nil
		pf.fn.FrameCost = computeFrameCost(pf.fn, &c.stats.placeVisits)
		c.instFuncs = append(c.instFuncs, pf.fn)
	}
	for _, m := range mods {
		for _, f := range m.Prog.Funcs {
			if len(f.TypeParams) == 0 {
				f.code = lowerFunc(f, &c.stats.placeVisits)
			}
		}
	}
	for _, f := range c.instFuncs {
		f.code = lowerFunc(f, &c.stats.placeVisits)
	}
	mainFn := mods[0].funcs["main"]
	if mainFn == nil {
		failf("missing main function")
	}
	if len(mainFn.TypeParams) != 0 {
		failf("E3006: main must not have type parameters at %d:%d", mainFn.Pos.Line, mainFn.Pos.Col)
	}
	if len(mainFn.Params) != 0 {
		failf("E3006: main must not take parameters at %d:%d", mainFn.Pos.Line, mainFn.Pos.Col)
	}
	return &CheckedProgram{Program: prog, Main: mainFn, Globals: allGlobals, GlobalVals: c.globalVals}, c.stats, nil
}

func (c *checker) recordType(t *Type) *Type {
	c.stats.typesMade++
	return t
}

func checkParamModeType(p Param, pt *Type) {
	switch p.Mode {
	case ModeNone:
		if pt.IsResourceType() {
			failf("E4020: resource parameter requires a mode at %d:%d", p.Pos.Line, p.Pos.Col)
		}
	case ModeRef, ModeMut:
		if pt.IsResourceType() && pt.Kind != TyResource {
			failf("E4020: ref or mut parameter takes only a resource R at %d:%d", p.Pos.Line, p.Pos.Col)
		}
	case ModeMove:
		if !pt.IsResourceType() {
			failf("E4020: move parameter requires a resource type at %d:%d", p.Pos.Line, p.Pos.Col)
		}
	}
}

// resolveSignature gives the types of the parameters and of the result, which
// is nil if there is none.
func (c *checker) resolveSignature(params []Param, ret TypeExpr) ([]*Type, *Type) {
	types := make([]*Type, len(params))
	for i, p := range params {
		pt := c.resolveType(p.Type)
		checkParamModeType(p, pt)
		types[i] = pt
	}
	if ret == nil {
		return types, nil
	}
	return types, c.resolveType(ret)
}

func (c *checker) resolveStruct(sd *StructDecl) *Type {
	if sd.Resolved != nil {
		return sd.Resolved
	}
	if c.resolvingStructs[sd] {
		failf("E4011: recursive type %q at %d:%d", sd.Name, sd.Pos.Line, sd.Pos.Col)
	}
	c.resolvingStructs[sd] = true
	c.deferHandleDepth++
	savedMod, savedEnv := c.curMod, c.typeEnv
	c.curMod, c.typeEnv = sd.Mod, nil
	fields := make([]StructField, len(sd.Fields))
	for i, fd := range sd.Fields {
		fields[i] = StructField{Name: fd.Name, Type: c.resolveType(fd.Type)}
	}
	c.curMod, c.typeEnv = savedMod, savedEnv
	sd.Resolved = c.recordType(ComputeStructLayout(sd.Name, fields))
	sd.Resolved.ModName = sd.Mod.Name
	delete(c.resolvingStructs, sd)
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingTypes()
	}
	return sd.Resolved
}

func (c *checker) resolveUnion(ud *UnionDecl) *Type {
	if ud.Resolved != nil {
		return ud.Resolved
	}
	if c.resolvingUnions[ud] {
		failf("E4011: recursive type %q at %d:%d", ud.Name, ud.Pos.Line, ud.Pos.Col)
	}
	c.resolvingUnions[ud] = true
	c.deferHandleDepth++
	savedMod, savedEnv := c.curMod, c.typeEnv
	c.curMod, c.typeEnv = ud.Mod, nil
	cases := make([]UnionCase, len(ud.Cases))
	for i, cd := range ud.Cases {
		cases[i].Name = cd.Name
		if cd.Payload != nil {
			cases[i].Payload = c.resolveType(cd.Payload)
		}
	}
	c.curMod, c.typeEnv = savedMod, savedEnv
	ud.Resolved = c.recordType(NewUnionType(ud.Name, cases))
	ud.Resolved.ModName = ud.Mod.Name
	delete(c.resolvingUnions, ud)
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingTypes()
	}
	return ud.Resolved
}

func (c *checker) resolveDistinct(dd *DistinctDecl) *Type {
	if dd.Resolved == nil {
		savedMod, savedEnv := c.curMod, c.typeEnv
		c.curMod, c.typeEnv = dd.Mod, nil
		base := c.resolveType(dd.Base)
		c.curMod, c.typeEnv = savedMod, savedEnv
		dd.Resolved = c.recordType(NewDistinctType(dd.Name, base))
		dd.Resolved.ModName = dd.Mod.Name
	}
	return dd.Resolved
}

func (c *checker) resolveArrayLen(lenExpr Expr, pos Pos) int64 {
	if n, ok := c.arrayLens[lenExpr]; ok {
		return n
	}
	c.stats.arrayLenEvals++
	savedFn, savedScopes, savedEnv := c.curFn, c.scopes, c.typeEnv
	c.curFn, c.scopes, c.typeEnv = nil, nil, nil
	c.checkExpr(lenExpr, nil)
	c.curFn, c.scopes, c.typeEnv = savedFn, savedScopes, savedEnv
	v, stop := c.evalConst(lenExpr)
	if stop != nil {
		failf("const eval stop[%s] at %s:%d:%d: %s", stop.Code, c.curMod.Path, stop.Pos.Line, stop.Pos.Col, stop.Msg)
	}
	n := int64(v.u)
	if n < 0 {
		failf("negative array length %d at %d:%d", n, pos.Line, pos.Col)
	}
	if c.arrayLens != nil {
		c.arrayLens[lenExpr] = n
	}
	return n
}

func (c *checker) resolveType(te TypeExpr) *Type {
	switch t := te.(type) {
	case *NamedTypeExpr:
		m := c.lookupMod(t.Module, t.Pos)
		if len(t.TypeArgs) > 0 {
			if sd, ok := m.structs[t.Name]; ok {
				if len(sd.TypeParams) != len(t.TypeArgs) {
					failf("E4032: wrong number of type arguments for %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
				}
				return c.instantiateStruct(sd, c.makeTypeArgBindings(t.TypeArgs, t.Pos))
			}
			if ud, ok := m.unions[t.Name]; ok {
				if len(ud.TypeParams) != len(t.TypeArgs) {
					failf("E4032: wrong number of type arguments for %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
				}
				return c.instantiateUnion(ud, c.makeTypeArgBindings(t.TypeArgs, t.Pos))
			}
			failf("E4032: type %q takes no type arguments at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
			return nil
		}
		if t.Module == "" {
			if tb, ok := c.typeEnv[t.Name]; ok {
				return tb.get()
			}
			if pt := PrimitiveType(t.Name); pt != nil {
				return pt
			}
			if lt := LanesOrMaskType(t.Name); lt != nil {
				return lt
			}
			if t.Name == "str" {
				return TypeStr
			}
			if t.Name == "Arena" {
				return TypeArena
			}
		}
		if sd, ok := m.structs[t.Name]; ok {
			if len(sd.TypeParams) > 0 {
				failf("E4032: missing type arguments for %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
			}
			return c.resolveStruct(sd)
		}
		if ud, ok := m.unions[t.Name]; ok {
			if len(ud.TypeParams) > 0 {
				failf("E4032: missing type arguments for %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
			}
			return c.resolveUnion(ud)
		}
		if dd, ok := m.distincts[t.Name]; ok {
			return c.resolveDistinct(dd)
		}
		if rd, ok := m.resources[t.Name]; ok {
			return rd.Resolved
		}
		if t.Module == "" {
			if vt := VectorType(t.Name); vt != nil {
				return vt
			}
		}
		failf("unknown type %q at %d:%d", t.Name, t.Pos.Line, t.Pos.Col)
		return nil
	case *ArrayTypeExpr:
		n := c.resolveArrayLen(t.Len, t.Pos)
		elem := c.resolveType(t.Elem)
		if elem.IsResourceType() {
			failf("E4020: array element cannot be a resource type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewArrayType(elem, n))
	case *SliceTypeExpr:
		elem := c.resolveType(t.Elem)
		if elem.IsResourceType() {
			failf("E4020: slice element cannot be a resource type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewSliceType(elem))
	case *SoaArrayTypeExpr:
		n := c.resolveArrayLen(t.Len, t.Pos)
		elem := c.resolveType(t.Elem)
		if elem.Kind != TyStruct || elem.IsPoolStruct {
			failf("E4020: column array element type must be a value struct at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewSoaArrayType(elem, n))
	case *SoaSliceTypeExpr:
		elem := c.resolveType(t.Elem)
		if elem.Kind != TyStruct || elem.IsPoolStruct {
			failf("E4020: column slice element type must be a value struct at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewSoaSliceType(elem))
	case *ListTypeExpr:
		elem := c.resolveType(t.Elem)
		if elem.IsResourceType() {
			failf("E4020: List element cannot be a resource type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewListType(elem))
	case *OptionTypeExpr:
		elem := c.resolveType(t.Elem)
		if elem.IsResourceType() && elem.Kind != TyResource {
			failf("E4020: Option cannot nest a resource type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewOptionType(elem))
	case *ResultTypeExpr:
		ok := c.resolveType(t.Ok)
		err := c.resolveType(t.Err)
		if (ok.IsResourceType() && ok.Kind != TyResource) || err.IsResourceType() {
			failf("E4020: invalid resource type in Result at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewResultType(ok, err))
	case *PoolTypeExpr:
		elem := c.resolveType(t.Elem)
		if elem.IsResourceType() {
			failf("E4020: Pool element cannot be a resource type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewPoolType(elem))
	case *MapTypeExpr:
		key := c.resolveType(t.Key)
		if !key.IsMapKey() {
			failf("E4020: invalid map key type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		val := c.resolveType(t.Val)
		if val.IsNoCopy() {
			failf("E4020: map value type must be a value type at %d:%d", t.Pos.Line, t.Pos.Col)
		}
		return c.recordType(NewMapType(key, val))
	case *HandleTypeExpr:
		if c.deferHandleDepth > 0 {
			ht := c.recordType(NewHandleType(nil))
			ht.elemKey = c.typeExprKey(t.Elem, c.typeEnv)
			c.pendingHandles = append(c.pendingHandles, handleFixup{ht: ht, elem: t.Elem, env: c.typeEnv, mod: c.curMod})
			return ht
		}
		return c.recordType(NewHandleType(c.resolveType(t.Elem)))
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

// collectDeps returns the unresolved global constants named in e (in source
// order). Declared types need no walk: an array length is an integer, and an
// integer constant expression can only name primitive or distinct constants
// (6.9), so resolveType inside evalGlobal can re-enter resolveGlobal at most
// once.
func (c *checker) collectDeps(mod *Module, e Expr) []*LetDecl {
	if e == nil {
		return nil
	}
	var buf [16]Expr
	work := append(buf[:0], e)
	var deps []*LetDecl
	for len(work) > 0 {
		cur := work[len(work)-1]
		work = work[:len(work)-1]
		switch x := cur.(type) {
		case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *ByteLitExpr:
		case *IdentExpr:
			targetMod := mod
			if x.Module != "" {
				targetMod = mod.imports[x.Module]
			}
			if targetMod != nil {
				if dep, ok := targetMod.globals[x.Name]; ok && c.globalState[dep.Slot] != globalDone {
					deps = append(deps, dep)
				}
			}
		case *ParenExpr:
			work = append(work, x.Inner)
		case *UnaryExpr:
			work = append(work, x.Operand)
		case *BinaryExpr:
			work = append(work, x.Right, x.Left)
		case *FieldExpr:
			work = append(work, x.Base)
		case *IndexExpr:
			work = append(work, x.Index, x.Base)
		case *CallExpr:
			for i := len(x.Args) - 1; i >= 0; i-- {
				work = append(work, x.Args[i])
			}
		case *StructLitExpr:
			for i := len(x.Fields) - 1; i >= 0; i-- {
				work = append(work, x.Fields[i].Value)
			}
		case *ArrayLitExpr:
			for i := len(x.Elems) - 1; i >= 0; i-- {
				work = append(work, x.Elems[i])
			}
		case *CaseValueExpr:
			for i := len(x.Args) - 1; i >= 0; i-- {
				work = append(work, x.Args[i])
			}
		case *QuestionExpr:
			work = append(work, x.Operand)
		case *MoveExpr:
		default:
			panic(fmt.Sprintf("unexpected Expr: %T", cur))
		}
	}
	return deps
}

func (c *checker) resolveGlobal(root *LetDecl) *Type {
	switch c.globalState[root.Slot] {
	case globalDone:
		return root.ResolvedType
	case globalVisiting:
		failf("E7003: cyclic global constant %q at %d:%d", root.Name, root.Pos.Line, root.Pos.Col)
	}
	deps := c.collectDeps(root.Mod, root.Init)
	c.globalState[root.Slot] = globalVisiting
	if len(deps) == 0 {
		c.evalGlobal(root)
		return root.ResolvedType
	}
	type frame struct {
		gl   *LetDecl
		deps []*LetDecl
		next int
	}
	stack := []frame{{gl: root, deps: deps}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next < len(top.deps) {
			dep := top.deps[top.next]
			top.next++
			switch c.globalState[dep.Slot] {
			case globalDone:
				continue
			case globalVisiting:
				failf("E7003: cyclic global constant %q at %d:%d", dep.Name, dep.Pos.Line, dep.Pos.Col)
			case globalUnvisited:
				c.globalState[dep.Slot] = globalVisiting
				stack = append(stack, frame{gl: dep, deps: c.collectDeps(dep.Mod, dep.Init)})
			}
			continue
		}
		gl := top.gl
		stack = stack[:len(stack)-1]
		c.evalGlobal(gl)
	}
	return root.ResolvedType
}

func (c *checker) evalGlobal(gl *LetDecl) {
	savedFn, savedScopes, savedEnv, savedMod := c.curFn, c.scopes, c.typeEnv, c.curMod
	c.curFn, c.scopes, c.typeEnv, c.curMod = nil, nil, nil, gl.Mod
	var expected *Type
	if gl.Type != nil {
		expected = c.resolveType(gl.Type)
	}
	initTyp := c.checkExpr(gl.Init, expected)
	c.curFn, c.scopes, c.typeEnv, c.curMod = savedFn, savedScopes, savedEnv, savedMod
	if expected != nil {
		gl.ResolvedType = expected
	} else {
		gl.ResolvedType = initTyp
	}
	v, stop := c.evalConst(gl.Init)
	if stop != nil {
		failf("const eval stop[%s] at %s:%d:%d: %s", stop.Code, gl.Mod.Path, stop.Pos.Line, stop.Pos.Col, stop.Msg)
	}
	c.globalVals[gl.Slot] = v
	c.constEv.setGlobal(gl.Slot, gl.ResolvedType, v)
	c.globalState[gl.Slot] = globalDone
}

func (c *checker) evalConst(e Expr) (Value, *StopError) {
	return c.constEv.evalConstExpr(e)
}

func (c *checker) pushScope() { c.scopes = append(c.scopes, make(map[string]localVar)) }
func (c *checker) popScope()  { c.scopes = c.scopes[:len(c.scopes)-1] }

func (c *checker) addLocal(name string, typ *Type, isVar, allowInit bool) (int, bool) {
	isBytes := isFrameByteType(typ) && c.curFn.FrameBytes+typ.Size <= maxFrameBytes
	return c.addLocalVar(name, typ, isVar, allowInit, typ.storage() == storeScalar, isBytes), isBytes
}

func (c *checker) addLocalVar(name string, typ *Type, isVar, allowInit, isScalar, isBytes bool) int {
	var slot int
	switch {
	case isScalar:
		slot = c.curFn.NumScalars
		c.curFn.NumScalars++
	case isBytes:
		slot = len(c.curFn.ByteSlotOffs)
		c.curFn.ByteSlotOffs = append(c.curFn.ByteSlotOffs, c.curFn.FrameBytes)
		c.curFn.FrameBytes += typ.Size
	default:
		slot = c.curFn.NumSlots
		c.curFn.NumSlots++
	}
	c.scopes[len(c.scopes)-1][name] = localVar{
		slot:      slot,
		typ:       typ,
		isVar:     isVar,
		allowInit: allowInit,
		isScalar:  isScalar,
		isBytes:   isBytes,
	}
	return slot
}

func (c *checker) lookupLocal(name string) (localVar, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if lv, ok := c.scopes[i][name]; ok {
			return lv, true
		}
	}
	return localVar{}, false
}

func (c *checker) checkFunc(fn *FnDecl) {
	fn.NumSlots = 0
	fn.NumScalars = 0
	fn.NumScalarParams = 0
	fn.NumSlotParams = 0
	fn.ByteSlotOffs = nil
	fn.FrameBytes = 0
	c.curFn, c.scopes = fn, nil
	c.pushScope()
	for i, p := range fn.Params {
		typ := fn.ParamTypes[i]
		isScalar := (p.Mode == ModeNone || p.Mode == ModeMove) && typ.storage() == storeScalar
		c.addLocalVar(p.Name, typ, p.Mode == ModeMut, false, isScalar, false)
		if p.Mode == ModeRef || p.Mode == ModeMut {
			lv := c.scopes[len(c.scopes)-1][p.Name]
			lv.isLent = true
			c.scopes[len(c.scopes)-1][p.Name] = lv
		}
		if isScalar {
			fn.NumScalarParams++
		} else {
			fn.NumSlotParams++
		}
	}
	c.checkBlock(fn.Body)
	c.popScope()
	c.curFn = nil
}

func (c *checker) checkBlock(b *Block) {
	c.pushScope()
	for _, st := range b.Stmts {
		c.checkStmt(st)
	}
	c.popScope()
}

func (c *checker) checkStmt(st Stmt) {
	switch s := st.(type) {
	case *Block:
		c.checkBlock(s)
	case *LetDecl:
		var expected, typ *Type
		if s.Type != nil {
			expected = c.resolveType(s.Type)
		}
		if s.Init != nil {
			typ = c.checkExpr(s.Init, expected)
		}
		if expected != nil {
			typ = expected
		}
		if typ == nil {
			failf("E4009: cannot infer type for %q at %d:%d", s.Name, s.Pos.Line, s.Pos.Col)
		}
		if s.Init == nil && typ.IsResourceType() {
			failf("E4022: resource variable %q requires an initializer at %d:%d", s.Name, s.Pos.Line, s.Pos.Col)
		}
		s.ResolvedType = typ
		s.Slot, s.IsBytes = c.addLocal(s.Name, typ, s.IsVar, !s.IsVar && s.Init == nil)
	case *AssignStmt:
		tTyp := c.checkExpr(s.Target, nil)
		c.checkAssignTargetLocalMutable(s.Target, s.Op)
		if s.Op == TokShlEq || s.Op == TokShrEq {
			c.checkDefaultExpected(s.Value, TypeU32)
		} else if tTyp.IsVector() && (s.Op == TokStarEq || s.Op == TokSlashEq) {
			c.checkExpr(s.Value, TypeF32)
		} else {
			vTyp := c.checkExprAllowRows(s.Value, tTyp)
			if vTyp != nil && vTyp.Kind == TySoaColumn {
				pos := exprPos(s.Value)
				failf("E4005: column can only be passed as a slice argument at %d:%d", pos.Line, pos.Col)
			}
			if vTyp != nil && vTyp.isRowsView() {
				if c.isImmutableAssignTarget(s.Target, tTyp) {
					pos := exprPos(s.Target)
					failf("E5003: cannot assign to immutable target at %d:%d", pos.Line, pos.Col)
				}
				pos := poolRowsPos(s.Value)
				failf("E4029: invalid use of rows at %d:%d", pos.Line, pos.Col)
			}
		}
	case *CallStmt:
		c.checkCall(s.Call, nil)
	case *DeferStmt:
		c.checkCall(s.Call, nil)
	case *IfStmt:
		for cur := s; ; {
			c.checkDefaultExpected(cur.Cond, TypeBool)
			c.checkBlock(cur.Then)
			if next, ok := cur.Else.(*IfStmt); ok {
				cur = next
				continue
			}
			if cur.Else != nil {
				c.checkStmt(cur.Else)
			}
			break
		}
	case *ForRangeStmt:
		s.IterType = c.checkPair(s.Start, s.End, nil)
		c.pushScope()
		s.Slot, _ = c.addLocal(s.VarName, s.IterType, false, false)
		c.checkBlock(s.Body)
		c.popScope()
	case *ForCondStmt:
		if s.Cond != nil {
			c.checkDefaultExpected(s.Cond, TypeBool)
		}
		c.checkBlock(s.Body)
	case *ArenaStmt:
		c.checkExpr(s.Capacity, TypeI64)
		c.pushScope()
		s.Slot, _ = c.addLocal(s.Name, TypeArena, false, false)
		c.checkBlock(s.Body)
		c.popScope()
	case *BreakStmt, *ContinueStmt:
	case *ReturnStmt:
		if s.Value != nil && c.curFn.ReturnType == nil {
			failf("E4016: return with value in function without return type at %d:%d", s.Pos.Line, s.Pos.Col)
		}
		if s.Value == nil && c.curFn.ReturnType != nil {
			failf("E4016: return without value in function with return type at %d:%d", s.Pos.Line, s.Pos.Col)
		}
		if s.Value != nil {
			c.checkExpr(s.Value, c.curFn.ReturnType)
		}
	case *MatchStmt:
		st := c.checkExpr(s.Subject, nil)
		if !st.IsTagged() {
			failf("match on a value that is no union at %d:%d", s.Pos.Line, s.Pos.Col)
		}
		for _, arm := range s.Arms {
			if arm.Union != "" {
				m := c.lookupMod(arm.Module, arm.CasePos)
				ud, ok := m.unions[arm.Union]
				if !ok {
					failf("E3001: unknown union %q at %d:%d", arm.Union, arm.CasePos.Line, arm.CasePos.Col)
				}
				if st.Kind != TyUnion || (len(ud.TypeParams) > 0 && st.GenDecl != ud) || (len(ud.TypeParams) == 0 && c.resolveUnion(ud) != st) {
					failf("E4024: pattern union %q does not match subject at %d:%d", arm.Union, arm.CasePos.Line, arm.CasePos.Col)
				}
			}
			arm.CaseIdx = st.CaseIndex(arm.Case)
			if arm.CaseIdx < 0 {
				failf("unknown case %q at %d:%d", arm.Case, arm.CasePos.Line, arm.CasePos.Col)
			}
			c.pushScope()
			if arm.Binding != "" {
				arm.PayloadType = st.Cases[arm.CaseIdx].Payload
				arm.Slot, arm.IsBytes = c.addLocal(arm.Binding, arm.PayloadType, false, false)
			}
			c.checkBlock(arm.Body)
			c.popScope()
		}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

const (
	memoUnknown uint8 = iota
	memoFalse
	memoTrue
)

func boolToMemo(b bool) uint8 {
	if b {
		return memoTrue
	}
	return memoFalse
}

func (c *checker) isLiteralExpr(e Expr) bool {
	c.stats.litVisits++
	switch x := e.(type) {
	case *IntLitExpr, *FloatLitExpr:
		return true
	case *ParenExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		res := c.isLiteralExpr(x.Inner)
		x.litState = boolToMemo(res)
		return res
	case *UnaryExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		res := (x.Op == TokMinus || x.Op == TokTilde) && c.isLiteralExpr(x.Operand)
		x.litState = boolToMemo(res)
		return res
	case *BinaryExpr:
		if x.litState != memoUnknown {
			return x.litState == memoTrue
		}
		var spine []*BinaryExpr
		var cur Expr = x
		for {
			b, ok := cur.(*BinaryExpr)
			if !ok || b.litState != memoUnknown {
				break
			}
			switch b.Op {
			case TokPlus, TokMinus, TokStar, TokSlash, TokPercent, TokAmp, TokPipe, TokCaret:
				if len(spine) > 0 {
					c.stats.litVisits++
				}
				spine = append(spine, b)
				cur = b.Left
				continue
			}
			break
		}
		if len(spine) == 0 {
			x.litState = memoFalse
			return false
		}
		res := c.isLiteralExpr(cur)
		for i := len(spine) - 1; i >= 0; i-- {
			b := spine[i]
			if res {
				res = c.isLiteralExpr(b.Right)
			}
			b.litState = boolToMemo(res)
		}
		return res
	case *BoolLitExpr, *StringLitExpr, *ByteLitExpr, *IdentExpr, *FieldExpr, *IndexExpr, *CallExpr, *StructLitExpr, *ArrayLitExpr,
		*CaseValueExpr, *QuestionExpr, *MoveExpr:
		return false
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

func hasFloatLit(e Expr) bool {
	switch x := e.(type) {
	case *FloatLitExpr:
		return true
	case *IntLitExpr:
		return false
	case *ParenExpr:
		return hasFloatLit(x.Inner)
	case *UnaryExpr:
		return hasFloatLit(x.Operand)
	case *BinaryExpr:
		var spine []*BinaryExpr
		var cur Expr = x
		for {
			b, ok := cur.(*BinaryExpr)
			if !ok {
				break
			}
			spine = append(spine, b)
			cur = b.Left
		}
		if hasFloatLit(cur) {
			return true
		}
		for i := len(spine) - 1; i >= 0; i-- {
			if hasFloatLit(spine[i].Right) {
				return true
			}
		}
		return false
	default:
		panic(fmt.Sprintf("unexpected Expr in hasFloatLit: %T", e))
	}
}

func assignLiteralType(e Expr, typ *Type) {
	switch x := e.(type) {
	case *IntLitExpr:
		x.Typ = typ
	case *FloatLitExpr:
		x.Typ = typ
	case *ParenExpr:
		x.Typ = typ
		assignLiteralType(x.Inner, typ)
	case *UnaryExpr:
		x.Typ = typ
		assignLiteralType(x.Operand, typ)
	case *BinaryExpr:
		var spine []*BinaryExpr
		var cur Expr = x
		for {
			b, ok := cur.(*BinaryExpr)
			if !ok {
				break
			}
			b.Typ = typ
			spine = append(spine, b)
			cur = b.Left
		}
		assignLiteralType(cur, typ)
		for i := len(spine) - 1; i >= 0; i-- {
			assignLiteralType(spine[i].Right, typ)
		}
	default:
		panic(fmt.Sprintf("unexpected Expr in assignLiteralType: %T", e))
	}
}

func (c *checker) isDefaultExpectedTarget(e Expr) bool {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Inner
			continue
		}
		break
	}
	if c.isLiteralExpr(e) {
		return true
	}
	if call, ok := e.(*CallExpr); ok && call.Module == "" && (call.Name == "zeroed" || call.Name == "filled") {
		return true
	}
	if arr, ok := e.(*ArrayLitExpr); ok && len(arr.Elems) == 0 {
		return true
	}
	return false
}

func (c *checker) checkDefaultExpected(e Expr, def *Type) *Type {
	if c.isDefaultExpectedTarget(e) {
		return c.checkExpr(e, def)
	}
	return c.checkExpr(e, nil)
}

func (c *checker) checkPair(left, right Expr, expected *Type) *Type {
	_, _, t1, _ := c.checkPairWith(left, right, expected, nil)
	return t1
}

// checkPairWith checks a pair of operands in literal-inference order: a
// non-literal operand is checked first and gives its type to a literal peer.
// If afterFirst is non-nil, it runs right after the first operand is typed.
func (c *checker) checkPairWith(left, right Expr, expected *Type, afterFirst func(Expr, *Type)) (first, second Expr, t1, t2 *Type) {
	lLit, rLit := c.isLiteralExpr(left), c.isLiteralExpr(right)
	first, second = left, right
	if lLit && !rLit {
		first, second = right, left
	}
	t1 = c.checkExpr(first, expected)
	if afterFirst != nil {
		afterFirst(first, t1)
	}
	secondExp := expected
	if lLit || rLit {
		secondExp = t1
	}
	t2 = c.checkExpr(second, secondExp)
	return first, second, t1, t2
}

func targetRoot(target Expr) (Expr, bool) {
	root := target
	isWhole := true
	for {
		switch x := root.(type) {
		case *ParenExpr:
			root = x.Inner
		case *FieldExpr:
			isWhole = false
			root = x.Base
		case *IndexExpr:
			isWhole = false
			root = x.Base
		default:
			return root, isWhole
		}
	}
}

func (c *checker) checkAssignTargetLocalMutable(target Expr, op TokenKind) {
	root, isWhole := targetRoot(target)
	id, ok := root.(*IdentExpr)
	if !ok || id.IsGlobal {
		return
	}
	lv, ok := c.lookupLocal(id.Name)
	if !ok || lv.isVar {
		return
	}
	if lv.allowInit && isWhole && op == TokEq {
		return
	}
	pos := exprPos(target)
	failf("E5003: cannot assign to immutable binding %q at %d:%d", id.Name, pos.Line, pos.Col)
}

func (c *checker) isImmutableAssignTarget(target Expr, tTyp *Type) bool {
	root, isWhole := targetRoot(target)
	if isWhole && tTyp != nil && tTyp.IsNoCopy() {
		return true
	}
	id, ok := root.(*IdentExpr)
	return ok && id.IsGlobal
}

func exprPos(e Expr) Pos {
	for {
		switch x := e.(type) {
		case *ParenExpr:
			e = x.Inner
		case *IntLitExpr:
			return x.Pos
		case *FloatLitExpr:
			return x.Pos
		case *BoolLitExpr:
			return x.Pos
		case *StringLitExpr:
			return x.Pos
		case *ByteLitExpr:
			return x.Pos
		case *IdentExpr:
			return x.Pos
		case *UnaryExpr:
			return x.OpPos
		case *BinaryExpr:
			e = x.Left
		case *FieldExpr:
			e = x.Base
		case *IndexExpr:
			e = x.Base
		case *CallExpr:
			return x.NamePos
		case *StructLitExpr:
			return x.Pos
		case *ArrayLitExpr:
			return x.Pos
		case *CaseValueExpr:
			return x.Pos
		case *QuestionExpr:
			e = x.Operand
		case *MoveExpr:
			return x.Pos
		default:
			panic(fmt.Sprintf("unexpected Expr: %T", e))
		}
	}
}

func poolRowsPos(e Expr) Pos {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Inner
			continue
		}
		break
	}
	if f, ok := e.(*FieldExpr); ok {
		return f.Pos
	}
	return exprPos(e)
}

func (c *checker) checkBinaryExpr(x *BinaryExpr, expected *Type) *Type {
	type frame struct {
		node     *BinaryExpr
		expected *Type
	}
	var spine []frame
	var cur Expr = x
	exp := expected
	for {
		b, ok := cur.(*BinaryExpr)
		if !ok || c.isLiteralExpr(b) {
			break
		}
		var leftExp *Type
		switch b.Op {
		case TokAnd, TokOr:
			if c.isDefaultExpectedTarget(b.Left) {
				leftExp = TypeBool
			}
		case TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq:
			if c.isLiteralExpr(b.Left) {
				goto doneSpine
			}
			leftExp = nil
		case TokShl, TokShr:
			leftExp = exp
		case TokStar, TokSlash:
			if c.isLiteralExpr(b.Left) {
				goto doneSpine
			}
			if exp != nil && exp.IsVector() {
				leftExp = nil
			} else {
				leftExp = exp
			}
		case TokPlus, TokMinus, TokPercent, TokAmp, TokPipe, TokCaret:
			if c.isLiteralExpr(b.Left) {
				goto doneSpine
			}
			leftExp = exp
		default:
			panic(fmt.Sprintf("unexpected binary op: %d", b.Op))
		}
		spine = append(spine, frame{node: b, expected: exp})
		cur = b.Left
		exp = leftExp
	}
doneSpine:
	if len(spine) == 0 {
		switch x.Op {
		case TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq:
			lt := c.checkPair(x.Left, x.Right, nil)
			if lt.IsLanes() {
				x.Typ = lt.MaskType()
			} else {
				x.Typ = TypeBool
			}
			return x.Typ
		case TokStar, TokSlash:
			x.Typ = c.checkMulDiv(x, expected)
			return x.Typ
		case TokPlus, TokMinus, TokPercent, TokAmp, TokPipe, TokCaret:
			x.Typ = c.checkPair(x.Left, x.Right, expected)
			return x.Typ
		default:
			panic(fmt.Sprintf("unexpected binary op: %d", x.Op))
		}
	}
	lt := c.checkExpr(cur, exp)
	for i := len(spine) - 1; i >= 0; i-- {
		b := spine[i].node
		bExp := spine[i].expected
		switch b.Op {
		case TokAnd, TokOr:
			c.checkDefaultExpected(b.Right, TypeBool)
			b.Typ = TypeBool
			lt = TypeBool
		case TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq:
			if c.isLiteralExpr(b.Right) {
				c.checkExpr(b.Right, lt)
			} else {
				c.checkExpr(b.Right, nil)
			}
			if lt.IsLanes() {
				b.Typ = lt.MaskType()
				lt = b.Typ
			} else {
				b.Typ = TypeBool
				lt = TypeBool
			}
		case TokShl, TokShr:
			b.Typ = lt
			c.checkDefaultExpected(b.Right, TypeU32)
		case TokStar, TokSlash:
			opExp := bExp
			if opExp != nil && opExp.IsVector() {
				opExp = nil
			}
			if lt.IsVector() {
				c.checkExpr(b.Right, TypeF32)
				b.Typ = lt
			} else if c.isLiteralExpr(b.Right) {
				c.checkExpr(b.Right, lt)
				b.Typ = lt
			} else {
				rt := c.checkExpr(b.Right, opExp)
				if rt.IsVector() && b.Op == TokStar {
					b.Typ = rt
					lt = rt
				} else {
					b.Typ = lt
				}
			}
		case TokPlus, TokMinus, TokPercent, TokAmp, TokPipe, TokCaret:
			if c.isLiteralExpr(b.Right) {
				c.checkExpr(b.Right, lt)
			} else {
				c.checkExpr(b.Right, bExp)
			}
			b.Typ = lt
		default:
			panic(fmt.Sprintf("unexpected binary op: %d", b.Op))
		}
	}
	return lt
}

// checkMulDiv checks a * or / expression whose left operand is a literal
// expression and whose right operand is not; the caller handles literal-only
// expressions and non-literal left operands before calling this.
func (c *checker) checkMulDiv(b *BinaryExpr, expected *Type) *Type {
	if !c.isLiteralExpr(b.Left) || c.isLiteralExpr(b.Right) {
		panic("checkMulDiv requires a literal left operand and a non-literal right operand")
	}
	opExp := expected
	if opExp != nil && opExp.IsVector() {
		opExp = nil
	}
	rt := c.checkExpr(b.Right, opExp)
	if rt.IsVector() && b.Op == TokStar {
		c.checkExpr(b.Left, TypeF32)
	} else {
		c.checkExpr(b.Left, rt)
	}
	return rt
}

func (c *checker) checkExpr(e Expr, expected *Type) *Type {
	t := c.checkExprAllowRows(e, expected)
	if t != nil && t.Kind == TySoaColumn {
		pos := exprPos(e)
		failf("E4005: column can only be passed as a slice argument at %d:%d", pos.Line, pos.Col)
	}
	if t != nil && t.isRowsView() {
		pos := poolRowsPos(e)
		failf("E4029: invalid use of rows at %d:%d", pos.Line, pos.Col)
	}
	return t
}

func (c *checker) checkExprAllowRows(e Expr, expected *Type) *Type {
	if c.isLiteralExpr(e) {
		var typ *Type
		if expected != nil && expected.IsNumeric() {
			typ = expected
		} else if hasFloatLit(e) {
			typ = TypeF64
		} else {
			typ = TypeI64
		}
		assignLiteralType(e, typ)
		return typ
	}

	switch x := e.(type) {
	case *BoolLitExpr:
		x.Typ = TypeBool
		return TypeBool
	case *StringLitExpr:
		x.Typ = TypeStr
		return TypeStr
	case *ByteLitExpr:
		x.Typ = TypeU8
		return TypeU8
	case *IdentExpr:
		if x.Module == "" {
			if lv, ok := c.lookupLocal(x.Name); ok {
				x.Slot, x.IsGlobal, x.IsScalar, x.IsBytes, x.Typ = lv.slot, false, lv.isScalar, lv.isBytes, lv.typ
				return lv.typ
			}
		}
		m := c.lookupMod(x.Module, x.Pos)
		if gl, ok := m.globals[x.Name]; ok {
			t := c.resolveGlobal(gl)
			x.Slot, x.IsGlobal, x.Typ = gl.Slot, true, t
			return t
		}
		failf("undefined identifier %q at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		return nil
	case *ParenExpr, *FieldExpr, *IndexExpr:
		return c.checkPostfix(e, expected)
	case *UnaryExpr:
		switch x.Op {
		case TokNot:
			c.checkDefaultExpected(x.Operand, TypeBool)
			x.Typ = TypeBool
			return TypeBool
		case TokMinus, TokTilde:
			x.Typ = c.checkExpr(x.Operand, expected)
			return x.Typ
		default:
			panic(fmt.Sprintf("unexpected unary op: %d", x.Op))
		}
	case *BinaryExpr:
		return c.checkBinaryExpr(x, expected)
	case *CallExpr:
		return c.checkCall(x, expected)
	case *StructLitExpr:
		var st *Type
		m := c.lookupMod(x.Module, x.Pos)
		if sd, ok := m.structs[x.Name]; ok {
			if len(sd.TypeParams) > 0 {
				return c.checkGenericStructLit(sd, x, expected)
			}
			st = c.resolveStruct(sd)
		} else if x.Module == "" {
			if vt := VectorType(x.Name); vt != nil {
				st = vt
			} else {
				failf("E3001: unknown struct %q at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
			}
		} else {
			failf("E3001: unknown struct %q at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
		if len(x.Fields) != len(st.Fields) {
			failf("E4008: struct literal %q field count mismatch at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
		for i := range x.Fields {
			if x.Fields[i].Name != st.Fields[i].Name {
				failf("E4008: struct literal %q field mismatch at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
			}
		}
		for i := range x.Fields {
			c.checkExpr(x.Fields[i].Value, st.Fields[i].Type)
		}
		x.Typ = st
		return st
	case *ArrayLitExpr:
		if expected != nil {
			if expected.Kind != TyArray {
				failf("E4001: array literal with non-array expected type at %d:%d", x.Pos.Line, x.Pos.Col)
			}
			if int64(len(x.Elems)) != expected.Len {
				failf("E4018: array literal length mismatch at %d:%d", x.Pos.Line, x.Pos.Col)
			}
			for _, el := range x.Elems {
				c.checkExpr(el, expected.Elem)
			}
			x.Typ = expected
			return expected
		}
		if len(x.Elems) == 0 {
			failf("E4009: empty array literal without expected type at %d:%d", x.Pos.Line, x.Pos.Col)
		}
		elemTyp := c.checkExpr(x.Elems[0], nil)
		for _, el := range x.Elems[1:] {
			c.checkExpr(el, elemTyp)
		}
		x.Typ = NewArrayType(elemTyp, int64(len(x.Elems)))
		return x.Typ
	case *CaseValueExpr:
		return c.checkCaseValue(x, expected)
	case *QuestionExpr:
		// e has no expected type (5.16); the type of e? is that of the payload
		// of Some or Ok (7.11).
		t := c.checkExpr(x.Operand, nil)
		goesOn, _ := questionCases(t)
		x.Typ = t.Cases[goesOn].Payload
		return x.Typ
	case *MoveExpr:
		lv, ok := c.lookupLocal(x.Name)
		if !ok {
			failf("E3001: undefined variable %q at %d:%d", x.Name, x.NamePos.Line, x.NamePos.Col)
		}
		if !lv.typ.IsResourceType() {
			failf("E4034: move of non-resource %q at %d:%d", x.Name, x.NamePos.Line, x.NamePos.Col)
		}
		if lv.isLent {
			failf("E6005: move of lent resource %q at %d:%d", x.Name, x.NamePos.Line, x.NamePos.Col)
		}
		x.Slot, x.IsScalar, x.IsBytes, x.Typ = lv.slot, lv.isScalar, lv.isBytes, lv.typ
		return lv.typ
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

// checkPostfix checks a chain of field accesses, indexes and parentheses in a
// loop so deep chains do not grow the Go stack.
func (c *checker) checkPostfix(e Expr, expected *Type) *Type {
	var buf [8]Expr
	chain := buf[:0]
	cur := e
	onlyParens := true
	for {
		switch x := cur.(type) {
		case *ParenExpr:
			chain = append(chain, x)
			cur = x.Inner
		case *FieldExpr:
			onlyParens = false
			chain = append(chain, x)
			cur = x.Base
		case *IndexExpr:
			onlyParens = false
			chain = append(chain, x)
			cur = x.Base
		default:
			goto checkBase
		}
	}
checkBase:
	var bt *Type
	if onlyParens {
		bt = c.checkExprAllowRows(cur, expected)
	} else {
		bt = c.checkExprAllowRows(cur, nil)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		switch x := chain[i].(type) {
		case *ParenExpr:
			x.Typ = bt
		case *FieldExpr:
			if bt != nil && bt.Kind == TySoaColumn {
				failf("E4005: column has no field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
			}
			if x.Field != "len" && bt != nil && bt.isRowsView() {
				pos := poolRowsPos(x.Base)
				failf("E4029: invalid use of rows at %d:%d", pos.Line, pos.Col)
			}
			if bt.Kind == TyPool {
				if x.Field != "rows" {
					failf("E4005: unknown field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
				}
				x.IsRows, x.Typ = true, NewPoolRowsType(bt.Elem)
				bt = x.Typ
				continue
			}
			if bt.Kind == TyMap {
				switch x.Field {
				case "keys":
					x.IsMapKeys, x.Typ = true, NewMapKeysType(bt.Key)
				case "values":
					x.IsMapValues, x.Typ = true, NewMapValuesType(bt.Elem)
				default:
					failf("E4005: unknown field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
				}
				bt = x.Typ
				continue
			}
			if bt.isIndexable() && x.Field == "len" {
				x.IsLen, x.Typ = true, TypeI64
				bt = TypeI64
				continue
			}
			if bt.Kind == TySoaArray || bt.Kind == TySoaSlice {
				if !isPlace(x.Base, &c.stats.placeVisits) {
					failf("E4005: column %q requires a place at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
				}
				idx := bt.Elem.FieldIndex(x.Field)
				if idx < 0 {
					failf("E4005: unknown field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
				}
				x.IsSoaCol, x.FieldIdx, x.Typ = true, idx, NewSoaColumnType(bt.Elem.Fields[idx].Type)
				bt = x.Typ
				continue
			}
			idx := bt.FieldIndex(x.Field)
			if idx < 0 {
				if bt.IsVector() {
					if sw, n, ok := parseSwizzle(bt, x.Field); ok {
						x.IsSwizzle, x.Swizzle, x.SwizzleLen, x.Typ = true, sw, n, VectorTypeOfLen(n)
						bt = x.Typ
						continue
					}
				}
				failf("E4005: unknown field %q at %d:%d", x.Field, x.Pos.Line, x.Pos.Col)
			}
			x.FieldIdx, x.Typ = idx, bt.Fields[idx].Type
			bt = x.Typ
		case *IndexExpr:
			if bt.Kind == TySoaColumn {
				failf("E4005: cannot index column at %d:%d", x.LBracket.Line, x.LBracket.Col)
			}
			c.checkDefaultExpected(x.Index, TypeI64)
			switch bt.Kind {
			case TyArray, TySlice, TySoaArray, TySoaSlice, TyList, TyPoolRows, TyMapKeys, TyMapValues,
				TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
				x.Typ = bt.Elem
			case TyStr:
				x.Typ = TypeU8
			default:
				failf("E4006: cannot index type %q at %d:%d", bt.Name, x.LBracket.Line, x.LBracket.Col)
			}
			bt = x.Typ
		default:
			panic(fmt.Sprintf("unexpected postfix Expr: %T", chain[i]))
		}
	}
	return bt
}

// questionCases gives, for the type of e in `e?`, the number of the case whose
// payload is the value of `e?`, and of the one that leaves the function (7.11).
func questionCases(t *Type) (goesOn, leaves int) {
	switch t.Kind {
	case TyOption:
		return 1, 0
	case TyResult:
		return 0, 1
	default:
		failf("? after a value that is no Option or Result, but of type kind %d", t.Kind)
		return 0, 0
	}
}

// checkCaseValue types a case value (5.13) or Some, None, Ok or Err, whose
// type comes from the expected type, or for Some from its payload (5.14).
func (c *checker) checkCaseValue(x *CaseValueExpr, expected *Type) *Type {
	var t *Type
	if x.Union != "" {
		m := c.lookupMod(x.Module, x.Pos)
		ud, ok := m.unions[x.Union]
		if !ok {
			failf("E3001: unknown union %q at %d:%d", x.Union, x.Pos.Line, x.Pos.Col)
		}
		if len(ud.TypeParams) > 0 {
			return c.checkGenericCaseValue(ud, x, expected)
		}
		t = c.resolveUnion(ud)
	} else {
		switch x.Case {
		case "Some", "None":
			if expected != nil {
				if expected.Kind != TyOption {
					failf("E4001: %s with non-Option expected type at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
				}
				t = expected
			}
		case "Ok", "Err":
			if expected != nil {
				if expected.Kind != TyResult {
					failf("E4001: %s with non-Result expected type at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
				}
				t = expected
			}
		}
		if t == nil && x.Case == "Some" && len(x.Args) == 1 {
			t = NewOptionType(c.checkExpr(x.Args[0], nil))
			x.Typ, x.CaseIdx = t, 1
			return t
		}
	}
	if t == nil {
		failf("E4009: %s without an expected type at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
	}
	x.CaseIdx = t.CaseIndex(x.Case)
	if x.CaseIdx < 0 {
		failf("E4005: unknown case %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
	}
	pt := t.Cases[x.CaseIdx].Payload
	if (pt == nil) != (len(x.Args) == 0) || len(x.Args) > 1 {
		failf("E4007: wrong payload for %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
	}
	if pt != nil {
		c.checkExpr(x.Args[0], pt)
	}
	x.Typ = t
	return t
}

func requireArgs(call *CallExpr, n int) {
	if len(call.Args) != n {
		failf("E4007: wrong argument count for %q at %d:%d: got %d, want %d",
			call.Name, call.NamePos.Line, call.NamePos.Col, len(call.Args), n)
	}
}

func checkArgMut(call *CallExpr, i int, wantMut bool) {
	gotMut := i < len(call.ArgMut) && call.ArgMut[i]
	if gotMut != wantMut {
		if gotMut {
			pos := call.ArgMutPos[i]
			failf("E4021: unexpected mut before argument at %d:%d", pos.Line, pos.Col)
		}
		pos := exprPos(call.Args[i])
		failf("E4021: missing mut before argument at %d:%d", pos.Line, pos.Col)
	}
}

func (c *checker) checkSliceArg(arg Expr, paramTyp *Type, isRef bool) *Type {
	inner := arg
	for {
		if p, ok := inner.(*ParenExpr); ok {
			inner = p.Inner
			continue
		}
		break
	}
	if isRef {
		if arr, ok := inner.(*ArrayLitExpr); ok {
			return c.checkExpr(arg, NewArrayType(paramTyp.Elem, int64(len(arr.Elems))))
		}
	}
	t := c.checkExprAllowRows(arg, paramTyp)
	if t.Kind == TyMapKeys && !isRef {
		pos := exprPos(arg)
		failf("E5003: map keys cannot be mutated at %d:%d", pos.Line, pos.Col)
	}
	if t.isRowsView() && !t.Elem.Equal(paramTyp.Elem) {
		pos := exprPos(arg)
		failf("E4001: rows element type mismatch at %d:%d", pos.Line, pos.Col)
	}
	if t.Kind == TySoaColumn && !t.Elem.Equal(paramTyp.Elem) {
		pos := exprPos(arg)
		failf("E4001: column element type mismatch at %d:%d", pos.Line, pos.Col)
	}
	return t
}

func (c *checker) checkCall(call *CallExpr, expected *Type) *Type {
	if call.Module == "" {
		if pt := PrimitiveType(call.Name); pt != nil {
			requireArgs(call, 1)
			checkArgMut(call, 0, false)
			call.Kind, call.ConvType, call.Typ = CallConv, pt, pt
			c.checkExpr(call.Args[0], nil)
			return pt
		}
	}
	m := c.lookupMod(call.Module, call.NamePos)
	if dd, ok := m.distincts[call.Name]; ok {
		// Meters(x): x expects the base type (5.15, 5.16).
		requireArgs(call, 1)
		checkArgMut(call, 0, false)
		dt := c.resolveDistinct(dd)
		call.Kind, call.ConvType, call.Typ = CallConv, dt, dt
		c.checkExpr(call.Args[0], dt.Base)
		return dt
	}
	if x, ok := m.externs[call.Name]; ok {
		requireArgs(call, len(x.Params))
		for i := range call.Args {
			checkArgMut(call, i, x.Params[i].Mode == ModeMut)
		}
		call.Kind, call.Extern, call.Typ = CallExtern, x, x.ReturnType
		for i, arg := range call.Args {
			mode := x.Params[i].Mode
			if (mode == ModeRef || mode == ModeMut) && x.ParamTypes[i].Kind == TySlice {
				c.checkSliceArg(arg, x.ParamTypes[i], mode == ModeRef)
			} else {
				c.checkExpr(arg, x.ParamTypes[i])
			}
		}
		return x.ReturnType
	}
	if fn, ok := m.funcs[call.Name]; ok {
		if len(fn.TypeParams) > 0 {
			return c.checkGenericCall(fn, call)
		}
		requireArgs(call, len(fn.Params))
		for i := range call.Args {
			checkArgMut(call, i, fn.Params[i].Mode == ModeMut)
		}
		call.Kind, call.Fn, call.Typ = CallUser, fn, fn.ReturnType
		for i, arg := range call.Args {
			mode := fn.Params[i].Mode
			if (mode == ModeRef || mode == ModeMut) && fn.ParamTypes[i].Kind == TySlice {
				c.checkSliceArg(arg, fn.ParamTypes[i], mode == ModeRef)
			} else {
				c.checkExpr(arg, fn.ParamTypes[i])
			}
		}
		return fn.ReturnType
	}
	if call.Module == "" {
		if kind, ok := builtinByName[call.Name]; ok {
			return c.checkBuiltin(call, kind, expected)
		}
	}
	failf("E3001: undefined function %q at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
	return nil
}

func (c *checker) checkSelectNoExpected(left, right Expr) *Type {
	var firstPlace bool
	first, second, t1, t2 := c.checkPairWith(left, right, nil, func(first Expr, t1 *Type) {
		firstPlace = isPlace(first, &c.stats.placeVisits)
		if t1.IsNoCopy() && firstPlace {
			pos := exprPos(first)
			failf("E6003: cannot copy non-value place at %d:%d", pos.Line, pos.Col)
		}
	})
	secondPlace := isPlace(second, &c.stats.placeVisits)
	if t2.IsNoCopy() && secondPlace {
		pos := exprPos(second)
		if t1.Equal(t2) {
			failf("E6003: cannot copy non-value place at %d:%d", pos.Line, pos.Col)
		}
		failf("E4001: select operand type mismatch at %d:%d", pos.Line, pos.Col)
	}
	if !firstPlace && !secondPlace && t1.IsNoCopy() && t1.Equal(t2) {
		pos := exprPos(first)
		failf("E4001: select requires value type at %d:%d", pos.Line, pos.Col)
	}
	return t1
}

func (c *checker) checkBuiltin(call *CallExpr, kind CallKind, expected *Type) *Type {
	info := builtinTable[kind]
	requireArgs(call, len(info.params))
	for i, p := range info.params {
		checkArgMut(call, i, p.mode == argMut)
	}
	call.Kind = kind
	// Borrowed and copied arguments are typed by their mode; the cases below
	// type the arguments passed as values.
	for i, p := range info.params {
		switch p.mode {
		case argValue:
		case argPlaceRead:
			c.checkExpr(call.Args[i], nil)
		case argMut:
			if p.typ != nil && p.typ.Kind == TySlice {
				c.checkSliceArg(call.Args[i], p.typ, false)
			} else {
				c.checkExpr(call.Args[i], p.typ)
			}
		case argRef:
			if p.typ != nil && p.typ.Kind == TySlice {
				c.checkSliceArg(call.Args[i], p.typ, true)
			} else {
				c.checkExpr(call.Args[i], p.typ)
			}
		default:
			panic(fmt.Sprintf("unexpected argMode: %d", p.mode))
		}
	}
	args := call.Args
	switch kind {
	case CallPrint:
		c.checkExpr(args[0], nil)
	case CallAssert:
		c.checkExpr(args[0], TypeBool)
	case CallSelect:
		ct := c.checkExpr(args[0], TypeBool)
		if !ct.IsMask() && ct.Kind != TyBool {
			pos := exprPos(args[0])
			failf("E4001: select condition must be bool or mask at %d:%d", pos.Line, pos.Col)
		}
		if expected != nil && expected.IsNoCopy() {
			failf("E4001: select requires value expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		if expected == nil {
			call.Typ = c.checkSelectNoExpected(args[1], args[2])
		} else {
			call.Typ = c.checkPair(args[1], args[2], expected)
		}
		if ct.IsMask() && (!call.Typ.IsLanesOrMask() || call.Typ.Len != ct.Len) {
			pos := exprPos(args[1])
			failf("E4001: select with mask requires matching lanes or mask operands at %d:%d", pos.Line, pos.Col)
		}
	case CallCopy:
		call.Typ = args[0].GetType()
	case CallZeroed:
		if expected == nil {
			failf("E4009: zeroed() without expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		if expected.IsNoCopy() {
			failf("E4001: zeroed() requires value expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Typ = expected
	case CallFilled:
		if expected == nil {
			failf("E4009: filled() without expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		if expected.Kind != TyArray && expected.Kind != TySoaArray && !expected.IsLanesOrMask() {
			failf("E4001: filled() without expected array, lanes or mask type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Typ = expected
		c.checkExpr(args[0], expected.Elem)
	case CallClockNs:
		call.Typ = TypeI64
	case CallWrappingAdd, CallWrappingSub, CallWrappingMul, CallSaturatingAdd, CallSaturatingSub, CallSaturatingMul:
		call.Typ = c.checkPair(args[0], args[1], expected)
	case CallWrappingNeg:
		call.Typ = c.checkExpr(args[0], expected)
	case CallWrappingShl:
		call.Typ = c.checkExpr(args[0], expected)
		c.checkDefaultExpected(args[1], TypeU32)
	case CallCheckedAdd, CallCheckedSub, CallCheckedMul, CallCheckedDiv, CallCheckedRem:
		// With the expected type Option[T], T is expected for both (5.16).
		var elem *Type
		if expected != nil {
			if expected.Kind != TyOption {
				failf("E4001: %s() with non-Option expected type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
			}
			elem = expected.Elem
		}
		call.Typ = NewOptionType(c.checkPair(args[0], args[1], elem))
	case CallOkOr:
		if expected != nil {
			if expected.Kind != TyResult {
				failf("E4001: ok_or() with non-Result expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
			}
			c.checkExpr(args[0], NewOptionType(expected.Cases[0].Payload))
			c.checkExpr(args[1], expected.Cases[1].Payload)
			call.Typ = expected
		} else {
			ot := c.checkExpr(args[0], nil)
			if ot.Kind != TyOption {
				pos := exprPos(args[0])
				failf("E4001: ok_or of a value that is no Option at %d:%d", pos.Line, pos.Col)
			}
			call.Typ = NewResultType(ot.Elem, c.checkExpr(args[1], nil))
		}
	case CallAllocZeroed, CallAllocFilled, CallAllocList:
		if expected == nil {
			failf("E4009: %s() without expected type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
		}
		if kind == CallAllocList {
			if expected.Kind != TyList {
				failf("E4001: %s() with wrong expected type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
			}
		} else if expected.Kind != TySlice && expected.Kind != TySoaSlice {
			failf("E4001: %s() with wrong expected type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
		}
		call.Typ = expected
		c.checkExpr(args[1], TypeI64)
		if kind == CallAllocFilled {
			c.checkExpr(args[2], expected.Elem)
		}
	case CallAppend:
		lt := args[0].GetType()
		if lt == nil || lt.Kind != TyList {
			pos := exprPos(args[0])
			failf("E4001: append() target is not a list at %d:%d", pos.Line, pos.Col)
		}
		c.checkExpr(args[1], lt.Elem)
	case CallClear:
		lt := args[0].GetType()
		if lt == nil || (lt.Kind != TyList && lt.Kind != TyMap) {
			pos := exprPos(args[0])
			failf("E4001: clear() target is not a list or map at %d:%d", pos.Line, pos.Col)
		}
	case CallCopyString:
		call.Typ = TypeStr
	case CallIsUTF8:
		call.Typ = TypeBool
	case CallAllocPool:
		if expected == nil {
			failf("E4009: %s() without expected pool type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
		}
		if expected.Kind != TyPool {
			failf("E4001: %s() with non-pool expected type at %d:%d", call.Name, call.NamePos.Line, call.NamePos.Col)
		}
		call.Typ = expected
		c.checkExpr(args[1], TypeI64)
	case CallInsert:
		pt := args[0].GetType()
		if pt == nil || pt.Kind != TyPool {
			pos := exprPos(args[0])
			failf("E4001: insert() target is not a pool at %d:%d", pos.Line, pos.Col)
		}
		c.checkExpr(args[1], pt.Elem)
		call.Typ = NewHandleType(pt.Elem)
	case CallGet, CallRemove:
		pt := args[0].GetType()
		if pt != nil && pt.Kind == TyMap {
			c.checkExpr(args[1], pt.Key)
			call.Typ = NewOptionType(pt.Elem)
			break
		}
		if pt == nil || pt.Kind != TyPool {
			pos := exprPos(args[0])
			failf("E4001: %s() target is not a pool or map at %d:%d", call.Name, pos.Line, pos.Col)
		}
		c.checkExpr(args[1], NewHandleType(pt.Elem))
		call.Typ = NewOptionType(pt.Elem)
	case CallSet:
		pt := args[0].GetType()
		if pt == nil || pt.Kind != TyPool {
			pos := exprPos(args[0])
			failf("E4001: set() target is not a pool at %d:%d", pos.Line, pos.Col)
		}
		c.checkExpr(args[1], NewHandleType(pt.Elem))
		c.checkExpr(args[2], pt.Elem)
		call.Typ = NewOptionType(pt.Elem)
	case CallHandleAt:
		pt := args[0].GetType()
		if pt == nil || pt.Kind != TyPool {
			pos := exprPos(args[0])
			failf("E4001: handle_at() target is not a pool at %d:%d", pos.Line, pos.Col)
		}
		c.checkDefaultExpected(args[1], TypeI64)
		call.Typ = NewHandleType(pt.Elem)
	case CallDot:
		vt := c.checkPair(args[0], args[1], nil)
		if !vt.IsVector() {
			pos := exprPos(args[0])
			failf("E4001: dot() requires vector arguments at %d:%d", pos.Line, pos.Col)
		}
		call.Typ = TypeF32
	case CallCross:
		c.checkExpr(args[0], TypeVec3)
		c.checkExpr(args[1], TypeVec3)
		call.Typ = TypeVec3
	case CallSqrt:
		t := c.checkExpr(args[0], expected)
		if t.Kind != TyF32 && t.Kind != TyF64 && !t.IsLanes() {
			pos := exprPos(args[0])
			failf("E4001: sqrt() requires f32, f64 or lanes at %d:%d", pos.Line, pos.Col)
		}
		call.Typ = t
	case CallAllocMap:
		if expected == nil {
			failf("E4009: alloc_map() without expected map type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		if expected.Kind != TyMap {
			failf("E4001: alloc_map() with non-map expected type at %d:%d", call.NamePos.Line, call.NamePos.Col)
		}
		call.Typ = expected
		c.checkExpr(args[1], TypeI64)
	case CallPut:
		mt := args[0].GetType()
		if mt == nil || mt.Kind != TyMap {
			pos := exprPos(args[0])
			failf("E4001: put() target is not a map at %d:%d", pos.Line, pos.Col)
		}
		c.checkExpr(args[1], mt.Key)
		c.checkExpr(args[2], mt.Elem)
		call.Typ = NewOptionType(mt.Elem)
	case CallLoad4, CallLoad8:
		it := c.checkDefaultExpected(args[1], TypeI64)
		if !it.IsInt() {
			pos := exprPos(args[1])
			failf("E4001: %s() index must be an integer at %d:%d", call.Name, pos.Line, pos.Col)
		}
		if kind == CallLoad4 {
			call.Typ = TypeF32x4
		} else {
			call.Typ = TypeF32x8
		}
	case CallStore4, CallStore8:
		it := c.checkDefaultExpected(args[1], TypeI64)
		if !it.IsInt() {
			pos := exprPos(args[1])
			failf("E4001: %s() index must be an integer at %d:%d", call.Name, pos.Line, pos.Col)
		}
		if kind == CallStore4 {
			c.checkExpr(args[2], TypeF32x4)
		} else {
			c.checkExpr(args[2], TypeF32x8)
		}
	case CallAnyOf, CallAllOf:
		mt := c.checkExpr(args[0], nil)
		if !mt.IsMask() {
			pos := exprPos(args[0])
			failf("E4001: %s() requires a mask at %d:%d", call.Name, pos.Line, pos.Col)
		}
		call.Typ = TypeBool
	case CallCountOf:
		mt := c.checkExpr(args[0], nil)
		if !mt.IsMask() {
			pos := exprPos(args[0])
			failf("E4001: count_of() requires a mask at %d:%d", pos.Line, pos.Col)
		}
		call.Typ = TypeI64
	default:
		panic(fmt.Sprintf("unexpected built-in CallKind: %d", kind))
	}
	return call.Typ
}

func parseSwizzle(bt *Type, name string) ([4]uint8, int, bool) {
	n := len(name)
	if n < 2 || n > 4 {
		return [4]uint8{}, 0, false
	}
	var out [4]uint8
	maxIdx := len(bt.Fields)
	for i := range n {
		var idx int
		switch name[i] {
		case 'x':
			idx = 0
		case 'y':
			idx = 1
		case 'z':
			idx = 2
		case 'w':
			idx = 3
		default:
			return [4]uint8{}, 0, false
		}
		if idx >= maxIdx {
			return [4]uint8{}, 0, false
		}
		out[i] = uint8(idx)
	}
	return out, n, true
}

func isPlace(e Expr, visits *uint64) bool {
	var buf [8]Expr
	path := buf[:0]
	cur := e
	var res bool
	for {
		if visits != nil {
			*visits++
		}
		switch x := cur.(type) {
		case *IdentExpr:
			res = true
		case *ParenExpr:
			if x.placeState != memoUnknown {
				res = x.placeState == memoTrue
			} else {
				path = append(path, x)
				cur = x.Inner
				continue
			}
		case *FieldExpr:
			if x.placeState != memoUnknown {
				res = x.placeState == memoTrue
			} else if x.IsLen || x.IsSwizzle {
				x.placeState = memoFalse
				res = false
			} else {
				path = append(path, x)
				cur = x.Base
				continue
			}
		case *IndexExpr:
			if x.placeState != memoUnknown {
				res = x.placeState == memoTrue
			} else if x.Base.GetType() != nil && x.Base.GetType().IsLanesOrMask() {
				x.placeState = memoFalse
				res = false
			} else {
				path = append(path, x)
				cur = x.Base
				continue
			}
		case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *ByteLitExpr, *UnaryExpr, *BinaryExpr, *CallExpr, *StructLitExpr, *ArrayLitExpr,
			*CaseValueExpr, *QuestionExpr, *MoveExpr:
			res = false
		default:
			panic(fmt.Sprintf("unexpected Expr: %T", cur))
		}
		break
	}
	m := boolToMemo(res)
	for _, node := range path {
		switch x := node.(type) {
		case *ParenExpr:
			x.placeState = m
		case *FieldExpr:
			x.placeState = m
		case *IndexExpr:
			x.placeState = m
		default:
			panic(fmt.Sprintf("unexpected Expr: %T", node))
		}
	}
	return res
}

// computeFrameCost computes cost(f) per section 11.3.
func computeFrameCost(fn *FnDecl, placeVisits *uint64) int64 {
	var cost int64 = 256
	for i, pt := range fn.ParamTypes {
		if fn.Params[i].Mode == ModeRef || fn.Params[i].Mode == ModeMut {
			cost += 16
		} else {
			cost += pt.Size
		}
	}
	if fn.ReturnType != nil {
		cost += fn.ReturnType.Size
	}
	return cost + stmtCost(fn.Body, placeVisits)
}

func stmtCost(st Stmt, placeVisits *uint64) int64 {
	switch s := st.(type) {
	case *Block:
		var cost int64
		for _, sub := range s.Stmts {
			cost += stmtCost(sub, placeVisits)
		}
		return cost
	case *LetDecl:
		cost := s.ResolvedType.Size
		if s.Init != nil {
			cost += exprCost(s.Init, false, placeVisits)
		}
		return cost
	case *AssignStmt:
		return exprCost(s.Target, true, placeVisits) + exprCost(s.Value, false, placeVisits)
	case *CallStmt:
		return exprCost(s.Call, false, placeVisits)
	case *DeferStmt:
		return exprCost(s.Call, false, placeVisits)
	case *IfStmt:
		var cost int64
		for cur := s; ; {
			cost += exprCost(cur.Cond, false, placeVisits) + stmtCost(cur.Then, placeVisits)
			if next, ok := cur.Else.(*IfStmt); ok {
				cur = next
				continue
			}
			if cur.Else != nil {
				cost += stmtCost(cur.Else, placeVisits)
			}
			break
		}
		return cost
	case *ForRangeStmt:
		return s.IterType.Size + exprCost(s.Start, false, placeVisits) + exprCost(s.End, false, placeVisits) + stmtCost(s.Body, placeVisits)
	case *ForCondStmt:
		var cost int64
		if s.Cond != nil {
			cost += exprCost(s.Cond, false, placeVisits)
		}
		return cost + stmtCost(s.Body, placeVisits)
	case *ArenaStmt:
		return 24 + exprCost(s.Capacity, false, placeVisits) + stmtCost(s.Body, placeVisits)
	case *BreakStmt, *ContinueStmt:
		return 0
	case *ReturnStmt:
		if s.Value != nil {
			return exprCost(s.Value, false, placeVisits)
		}
		return 0
	case *MatchStmt:
		cost := exprCost(s.Subject, false, placeVisits)
		for _, arm := range s.Arms {
			if arm.Binding != "" {
				cost += arm.PayloadType.Size
			}
			cost += stmtCost(arm.Body, placeVisits)
		}
		return cost
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func exprCost(e Expr, excluded bool, placeVisits *uint64) int64 {
	var self int64
	if !excluded && e.GetType() != nil {
		self = e.GetType().Size
	}
	switch x := e.(type) {
	case *ParenExpr, *FieldExpr, *IndexExpr:
		var cost int64
		cur := e
		curExcl := excluded
		for {
			switch y := cur.(type) {
			case *ParenExpr:
				cur = y.Inner
			case *FieldExpr:
				if !curExcl && y.GetType() != nil {
					cost += y.GetType().Size
				}
				cur = y.Base
				curExcl = isPlace(cur, placeVisits)
			case *IndexExpr:
				if !curExcl && y.GetType() != nil {
					cost += y.GetType().Size
				}
				cost += exprCost(y.Index, false, placeVisits)
				cur = y.Base
				curExcl = isPlace(cur, placeVisits)
			default:
				return cost + exprCost(cur, curExcl, placeVisits)
			}
		}
	case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *ByteLitExpr, *IdentExpr, *MoveExpr:
		return self
	case *UnaryExpr:
		return self + exprCost(x.Operand, false, placeVisits)
	case *BinaryExpr:
		cost := self + exprCost(x.Right, false, placeVisits)
		cur := x.Left
		for {
			b, ok := cur.(*BinaryExpr)
			if !ok {
				break
			}
			if b.GetType() != nil {
				cost += b.GetType().Size
			}
			cost += exprCost(b.Right, false, placeVisits)
			cur = b.Left
		}
		return cost + exprCost(cur, false, placeVisits)
	case *CallExpr:
		cost := self
		for i, arg := range x.Args {
			switch m := callArgMode(x, i); m {
			case argValue:
				cost += exprCost(arg, false, placeVisits)
			case argPlaceRead:
				cost += exprCost(arg, true, placeVisits)
			case argMut, argRef:
				cost += 16 + exprCost(arg, isPlace(arg, placeVisits), placeVisits)
			default:
				panic(fmt.Sprintf("unexpected argMode: %d", m))
			}
		}
		return cost
	case *StructLitExpr:
		cost := self
		for _, f := range x.Fields {
			cost += exprCost(f.Value, false, placeVisits)
		}
		return cost
	case *ArrayLitExpr:
		cost := self
		for _, el := range x.Elems {
			cost += exprCost(el, false, placeVisits)
		}
		return cost
	case *CaseValueExpr:
		cost := self
		for _, a := range x.Args {
			cost += exprCost(a, false, placeVisits)
		}
		return cost
	case *QuestionExpr:
		return self + exprCost(x.Operand, false, placeVisits)
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}
