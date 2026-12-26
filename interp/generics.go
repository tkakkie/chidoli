package interp

import (
	"fmt"
	"strings"
)

const (
	// 24.6: a use written as in 24.8 has at most 4,096 bytes, and all uses
	// together have at most 1,000,000 declaration tokens. The compiler reports
	// E4033 for growing chains of uses (24.7); the interpreter only has these
	// bounds to stop them.
	maxGenericUseBytes  = 4096
	maxGenericUseTokens = 1_000_000
)

type typeBinding struct {
	key     string
	typ     *Type
	resolve func() *Type
}

func (b *typeBinding) get() *Type {
	if b.typ == nil {
		b.typ = b.resolve()
	}
	return b.typ
}

func concreteBinding(t *Type) *typeBinding {
	return &typeBinding{key: typeKey(t), typ: t}
}

func concreteBindings(args []*Type) []*typeBinding {
	bs := make([]*typeBinding, len(args))
	for i, a := range args {
		bs[i] = concreteBinding(a)
	}
	return bs
}

func concreteTypeEnv(params []string, args []*Type) map[string]*typeBinding {
	env := make(map[string]*typeBinding, len(params))
	for i, tp := range params {
		env[tp] = concreteBinding(args[i])
	}
	return env
}

type pendingFunc struct {
	fn  *FnDecl
	env map[string]*typeBinding
}

// typeKey returns the canonical 24.8 spelling of a concrete type, used both to
// cache instantiations of generic declarations and to measure the 24.6 byte limit.
func typeKey(t *Type) string {
	var b strings.Builder
	writeTypeKey(&b, t)
	return b.String()
}

func writeTypeKey(b *strings.Builder, t *Type) {
	if t == nil {
		panic("typeKey on nil type")
	}
	switch t.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStr, TyArena,
		TyF32x4, TyF32x8, TyBoolx4, TyBoolx8:
		b.WriteString(t.Name)
	case TyDistinct, TyResource:
		b.WriteString(qualModName(t.ModName, t.Name))
	case TyStruct, TyUnion:
		if t.GenDecl != nil {
			if t.instKey != "" {
				b.WriteString(t.instKey)
				return
			}
			b.WriteString(qualModName(t.ModName, t.Name))
			b.WriteByte('[')
			for i, a := range t.TypeArgs {
				if i > 0 {
					b.WriteString(", ")
				}
				writeTypeKey(b, a)
			}
			b.WriteByte(']')
			return
		}
		b.WriteString(qualModName(t.ModName, t.Name))
	case TyArray:
		fmt.Fprintf(b, "[%d]", t.Len)
		writeTypeKey(b, t.Elem)
	case TySlice:
		b.WriteString("[]")
		writeTypeKey(b, t.Elem)
	case TySoaArray:
		fmt.Fprintf(b, "soa [%d]", t.Len)
		writeTypeKey(b, t.Elem)
	case TySoaSlice:
		b.WriteString("soa []")
		writeTypeKey(b, t.Elem)
	case TyList:
		b.WriteString("List[")
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyOption:
		b.WriteString("Option[")
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyResult:
		b.WriteString("Result[")
		writeTypeKey(b, t.Cases[0].Payload)
		b.WriteString(", ")
		writeTypeKey(b, t.Cases[1].Payload)
		b.WriteByte(']')
	case TyPool:
		b.WriteString("Pool[")
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyMap:
		b.WriteString("Map[")
		writeTypeKey(b, t.Key)
		b.WriteString(", ")
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyHandle:
		b.WriteString("Handle[")
		if t.Elem == nil {
			b.WriteString(t.elemKey)
		} else {
			writeTypeKey(b, t.Elem)
		}
		b.WriteByte(']')
	default:
		panic(fmt.Sprintf("unexpected type kind in typeKey: %d", t.Kind))
	}
}

func instKey(name string, args []*Type) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('[')
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		writeTypeKey(&b, a)
	}
	b.WriteByte(']')
	return b.String()
}

func (c *checker) typeExprKey(te TypeExpr, env map[string]*typeBinding) string {
	var b strings.Builder
	c.writeTypeExprKey(&b, te, env)
	return b.String()
}

func (c *checker) writeTypeExprKey(b *strings.Builder, te TypeExpr, env map[string]*typeBinding) {
	switch t := te.(type) {
	case *NamedTypeExpr:
		if t.Module == "" && len(t.TypeArgs) == 0 {
			if tb, ok := env[t.Name]; ok {
				b.WriteString(tb.key)
				return
			}
			if PrimitiveType(t.Name) != nil || t.Name == "str" || t.Name == "Arena" || VectorType(t.Name) != nil || LanesOrMaskType(t.Name) != nil {
				b.WriteString(t.Name)
				return
			}
		}
		m := c.lookupMod(t.Module, t.Pos)
		b.WriteString(qualModName(m.Name, t.Name))
		if len(t.TypeArgs) == 0 {
			return
		}
		b.WriteByte('[')
		for i, a := range t.TypeArgs {
			if i > 0 {
				b.WriteString(", ")
			}
			c.writeTypeExprKey(b, a, env)
		}
		b.WriteByte(']')
	case *ArrayTypeExpr:
		fmt.Fprintf(b, "[%d]", c.resolveArrayLen(t.Len, t.Pos))
		c.writeTypeExprKey(b, t.Elem, env)
	case *SliceTypeExpr:
		b.WriteString("[]")
		c.writeTypeExprKey(b, t.Elem, env)
	case *SoaArrayTypeExpr:
		fmt.Fprintf(b, "soa [%d]", c.resolveArrayLen(t.Len, t.Pos))
		c.writeTypeExprKey(b, t.Elem, env)
	case *SoaSliceTypeExpr:
		b.WriteString("soa []")
		c.writeTypeExprKey(b, t.Elem, env)
	case *ListTypeExpr:
		b.WriteString("List[")
		c.writeTypeExprKey(b, t.Elem, env)
		b.WriteByte(']')
	case *OptionTypeExpr:
		b.WriteString("Option[")
		c.writeTypeExprKey(b, t.Elem, env)
		b.WriteByte(']')
	case *ResultTypeExpr:
		b.WriteString("Result[")
		c.writeTypeExprKey(b, t.Ok, env)
		b.WriteString(", ")
		c.writeTypeExprKey(b, t.Err, env)
		b.WriteByte(']')
	case *PoolTypeExpr:
		b.WriteString("Pool[")
		c.writeTypeExprKey(b, t.Elem, env)
		b.WriteByte(']')
	case *MapTypeExpr:
		b.WriteString("Map[")
		c.writeTypeExprKey(b, t.Key, env)
		b.WriteString(", ")
		c.writeTypeExprKey(b, t.Val, env)
		b.WriteByte(']')
	case *HandleTypeExpr:
		b.WriteString("Handle[")
		c.writeTypeExprKey(b, t.Elem, env)
		b.WriteByte(']')
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

func instKeyBindings(name string, args []*typeBinding) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('[')
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.key)
	}
	b.WriteByte(']')
	return b.String()
}

func (c *checker) checkUseLimit(key string, tokens int, pos Pos) {
	if len(key) > maxGenericUseBytes {
		failf("E9001: generic use exceeds %d bytes at %d:%d", maxGenericUseBytes, pos.Line, pos.Col)
	}
	if c.useTokens+tokens > maxGenericUseTokens {
		failf("E9001: generic uses exceed %d tokens at %d:%d", maxGenericUseTokens, pos.Line, pos.Col)
	}
	c.useTokens += tokens
}

func (c *checker) makeTypeArgBindings(argExprs []TypeExpr, pos Pos) []*typeBinding {
	outerEnv := c.typeEnv
	outerMod := c.curMod
	bindings := make([]*typeBinding, len(argExprs))
	for i, a := range argExprs {
		if nt, ok := a.(*NamedTypeExpr); ok && nt.Module == "" && len(nt.TypeArgs) == 0 {
			if tb, ok := outerEnv[nt.Name]; ok {
				bindings[i] = tb
				continue
			}
		}
		argExpr := a
		key := c.typeExprKey(argExpr, outerEnv)
		bindings[i] = &typeBinding{
			key: key,
			resolve: func() *Type {
				savedEnv, savedMod := c.typeEnv, c.curMod
				c.typeEnv, c.curMod = outerEnv, outerMod
				at := c.resolveType(argExpr)
				c.typeEnv, c.curMod = savedEnv, savedMod
				if at.IsNoCopy() {
					failf("E4020: type argument must be a value type at %d:%d", pos.Line, pos.Col)
				}
				return at
			},
		}
	}
	return bindings
}

func (c *checker) drainPendingTypes() {
	if c.draining {
		return
	}
	c.draining = true
	defer func() { c.draining = false }()
	for len(c.pendingHandles) > 0 || len(c.pendingTypeArgs) > 0 {
		if len(c.pendingHandles) > 0 {
			batch := c.pendingHandles
			c.pendingHandles = nil
			for _, f := range batch {
				savedEnv, savedMod := c.typeEnv, c.curMod
				c.typeEnv, c.curMod = f.env, f.mod
				f.ht.Elem = c.resolveType(f.elem)
				f.ht.elemKey = ""
				c.typeEnv, c.curMod = savedEnv, savedMod
			}
		}
		if len(c.pendingTypeArgs) > 0 {
			batch := c.pendingTypeArgs
			c.pendingTypeArgs = nil
			for _, f := range batch {
				*f.dst = f.binding.get()
			}
		}
	}
}

func (c *checker) instantiateStruct(sd *StructDecl, args []*typeBinding) *Type {
	key := instKeyBindings(qualModName(sd.Mod.Name, sd.Name), args)
	if t, ok := c.structInsts[key]; ok {
		return t
	}
	if c.resolvingInsts[key] {
		failf("E4011: recursive type %q at %d:%d", key, sd.Pos.Line, sd.Pos.Col)
	}
	c.checkUseLimit(key, sd.TokenCount, sd.Pos)
	c.resolvingInsts[key] = true
	c.deferHandleDepth++
	env := make(map[string]*typeBinding, len(sd.TypeParams))
	for i, tp := range sd.TypeParams {
		env[tp] = args[i]
	}
	savedEnv, savedMod := c.typeEnv, c.curMod
	c.typeEnv, c.curMod = env, sd.Mod
	fields := make([]StructField, len(sd.Fields))
	for i, fd := range sd.Fields {
		fields[i] = StructField{Name: fd.Name, Type: c.resolveType(fd.Type)}
	}
	c.typeEnv, c.curMod = savedEnv, savedMod
	t := c.recordType(ComputeStructLayout(sd.Name, fields))
	t.ModName = sd.Mod.Name
	t.GenDecl = sd
	t.instKey = key
	t.TypeArgs = make([]*Type, len(args))
	for i, a := range args {
		if a.typ != nil {
			t.TypeArgs[i] = a.typ
		} else {
			c.pendingTypeArgs = append(c.pendingTypeArgs, typeArgFixup{dst: &t.TypeArgs[i], binding: a})
		}
	}
	c.structInsts[key] = t
	delete(c.resolvingInsts, key)
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingTypes()
	}
	return t
}

func (c *checker) instantiateUnion(ud *UnionDecl, args []*typeBinding) *Type {
	key := instKeyBindings(qualModName(ud.Mod.Name, ud.Name), args)
	if t, ok := c.unionInsts[key]; ok {
		return t
	}
	if c.resolvingInsts[key] {
		failf("E4011: recursive type %q at %d:%d", key, ud.Pos.Line, ud.Pos.Col)
	}
	c.checkUseLimit(key, ud.TokenCount, ud.Pos)
	c.resolvingInsts[key] = true
	c.deferHandleDepth++
	env := make(map[string]*typeBinding, len(ud.TypeParams))
	for i, tp := range ud.TypeParams {
		env[tp] = args[i]
	}
	savedEnv, savedMod := c.typeEnv, c.curMod
	c.typeEnv, c.curMod = env, ud.Mod
	cases := make([]UnionCase, len(ud.Cases))
	for i, cd := range ud.Cases {
		cases[i].Name = cd.Name
		if cd.Payload != nil {
			cases[i].Payload = c.resolveType(cd.Payload)
		}
	}
	c.typeEnv, c.curMod = savedEnv, savedMod
	t := c.recordType(NewUnionType(ud.Name, cases))
	t.ModName = ud.Mod.Name
	t.GenDecl = ud
	t.instKey = key
	t.TypeArgs = make([]*Type, len(args))
	for i, a := range args {
		if a.typ != nil {
			t.TypeArgs[i] = a.typ
		} else {
			c.pendingTypeArgs = append(c.pendingTypeArgs, typeArgFixup{dst: &t.TypeArgs[i], binding: a})
		}
	}
	c.unionInsts[key] = t
	delete(c.resolvingInsts, key)
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingTypes()
	}
	return t
}

func (c *checker) resolveGenericSignature(fn *FnDecl, settled map[string]*Type) ([]*Type, *Type) {
	tpSet := make(map[string]bool, len(fn.TypeParams))
	for _, tp := range fn.TypeParams {
		tpSet[tp] = true
	}
	types := make([]*Type, len(fn.Params))
	for i, p := range fn.Params {
		pt := c.resolveFormalType(fn, fn.Mod, fn.TypeParams, tpSet, p.Type, settled)
		checkParamModeType(p, pt)
		types[i] = pt
	}
	if fn.RetType == nil {
		return types, nil
	}
	return types, c.resolveFormalType(fn, fn.Mod, fn.TypeParams, tpSet, fn.RetType, settled)
}

func (c *checker) getOrInstantiateFunc(fn *FnDecl, args []*Type) *FnDecl {
	key := instKey(qualModName(fn.Mod.Name, fn.Name), args)
	if inst, ok := c.fnInsts[key]; ok {
		return inst
	}
	c.checkUseLimit(key, fn.TokenCount, fn.Pos)
	env := concreteTypeEnv(fn.TypeParams, args)
	settled := make(map[string]*Type, len(fn.TypeParams))
	for i, tp := range fn.TypeParams {
		settled[tp] = args[i]
	}
	inst := cloneFnDecl(fn)
	inst.ParamTypes, inst.ReturnType = c.resolveGenericSignature(fn, settled)
	c.fnInsts[key] = inst
	c.pendingFuncs = append(c.pendingFuncs, pendingFunc{fn: inst, env: env})
	return inst
}

// classifyOpenArg classifies an argument per 24.4 rule 1:
// open is true for a literal expression, true, false, string literal, None,
// Some(x) with open x, or an array literal with only open elements ([] too),
// possibly in parentheses. hasNoneOrEmpty is true if it contains None or [].
func (c *checker) classifyOpenArg(e Expr) (open bool, hasNoneOrEmpty bool) {
	for {
		if p, ok := e.(*ParenExpr); ok {
			e = p.Inner
			continue
		}
		break
	}
	if c.isLiteralExpr(e) {
		return true, false
	}
	switch x := e.(type) {
	case *BoolLitExpr, *StringLitExpr:
		return true, false
	case *ByteLitExpr:
		return false, false
	case *CaseValueExpr:
		if x.Union != "" {
			return false, false
		}
		if x.Case == "None" {
			return true, true
		}
		if x.Case == "Some" && len(x.Args) == 1 {
			return c.classifyOpenArg(x.Args[0])
		}
		return false, false
	case *ArrayLitExpr:
		if len(x.Elems) == 0 {
			return true, true
		}
		has := false
		for _, el := range x.Elems {
			elOpen, elHas := c.classifyOpenArg(el)
			if !elOpen {
				return false, false
			}
			if elHas {
				has = true
			}
		}
		return true, has
	default:
		return false, false
	}
}

type formalTypeKey struct {
	decl any
	te   TypeExpr
}

type unifyFastEntry struct {
	arg      *Type
	bindings []*Type
}

type formalTypeEntry struct {
	deps       []string
	fixed      *Type
	byArgs     map[string]*Type
	unifyByArg map[string][]*Type
	unifyFast  [4]unifyFastEntry
	unifyNext  int
}

func collectTypeParamDeps(te TypeExpr, tpSet map[string]bool, seen map[string]bool) {
	switch t := te.(type) {
	case *NamedTypeExpr:
		if t.Module == "" && len(t.TypeArgs) == 0 && tpSet[t.Name] {
			seen[t.Name] = true
			return
		}
		for _, a := range t.TypeArgs {
			collectTypeParamDeps(a, tpSet, seen)
		}
	case *ArrayTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *SliceTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *SoaArrayTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *SoaSliceTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *ListTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *OptionTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *ResultTypeExpr:
		collectTypeParamDeps(t.Ok, tpSet, seen)
		collectTypeParamDeps(t.Err, tpSet, seen)
	case *PoolTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	case *MapTypeExpr:
		collectTypeParamDeps(t.Key, tpSet, seen)
		collectTypeParamDeps(t.Val, tpSet, seen)
	case *HandleTypeExpr:
		collectTypeParamDeps(t.Elem, tpSet, seen)
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

func (c *checker) getFormalTypeEntry(decl any, typeParams []string, tpSet map[string]bool, te TypeExpr) *formalTypeEntry {
	key := formalTypeKey{decl: decl, te: te}
	if entry, ok := c.formalTypes[key]; ok {
		return entry
	}
	seen := make(map[string]bool, len(typeParams))
	collectTypeParamDeps(te, tpSet, seen)
	var deps []string
	if len(seen) > 0 {
		deps = make([]string, 0, len(seen))
		for _, tp := range typeParams {
			if seen[tp] {
				deps = append(deps, tp)
			}
		}
	}
	entry := &formalTypeEntry{deps: deps}
	if c.formalTypes != nil {
		c.formalTypes[key] = entry
	}
	return entry
}

func allDepsSettled(deps []string, settled map[string]*Type) bool {
	for _, tp := range deps {
		if settled[tp] == nil {
			return false
		}
	}
	return true
}

func formalArgsKey(deps []string, settled map[string]*Type) string {
	if len(deps) == 1 {
		return typeKey(settled[deps[0]])
	}
	var b strings.Builder
	for i, tp := range deps {
		if i > 0 {
			b.WriteByte(0)
		}
		writeTypeKey(&b, settled[tp])
	}
	return b.String()
}

func (c *checker) canCacheFormalType() bool {
	return c.deferHandleDepth == 0 &&
		!c.draining &&
		len(c.pendingHandles) == 0 &&
		len(c.pendingTypeArgs) == 0 &&
		len(c.resolvingStructs) == 0 &&
		len(c.resolvingUnions) == 0 &&
		len(c.resolvingInsts) == 0
}

func (c *checker) resolveFormalType(decl any, declMod *Module, typeParams []string, tpSet map[string]bool, te TypeExpr, settled map[string]*Type) *Type {
	entry := c.getFormalTypeEntry(decl, typeParams, tpSet, te)
	if len(entry.deps) == 0 {
		if entry.fixed != nil {
			return entry.fixed
		}
		savedEnv, savedMod := c.typeEnv, c.curMod
		defer func() { c.typeEnv, c.curMod = savedEnv, savedMod }()
		c.typeEnv, c.curMod = nil, declMod
		pt := c.resolveType(te)
		if pt != nil && c.canCacheFormalType() {
			entry.fixed = pt
		}
		return pt
	}
	if nt, ok := te.(*NamedTypeExpr); ok && nt.Module == "" && len(nt.TypeArgs) == 0 && len(entry.deps) == 1 && entry.deps[0] == nt.Name {
		return settled[nt.Name]
	}
	argKey := formalArgsKey(entry.deps, settled)
	if pt, ok := entry.byArgs[argKey]; ok {
		return pt
	}
	env := make(map[string]*typeBinding, len(entry.deps))
	for _, tp := range entry.deps {
		env[tp] = concreteBinding(settled[tp])
	}
	savedEnv, savedMod := c.typeEnv, c.curMod
	defer func() { c.typeEnv, c.curMod = savedEnv, savedMod }()
	c.typeEnv, c.curMod = env, declMod
	pt := c.resolveType(te)
	if pt != nil && c.canCacheFormalType() {
		if entry.byArgs == nil {
			entry.byArgs = make(map[string]*Type)
		}
		entry.byArgs[argKey] = pt
	}
	return pt
}

// unifyTypeExpr lays the parameter type te over the concrete argument type
// actual, settling unsettled type parameters in tpSet and verifying already
// settled ones and concrete structure (24.4 rule 4).
func (c *checker) unifyTypeExpr(te TypeExpr, actual *Type, tpSet map[string]bool, settled map[string]*Type, argPos Pos) {
	c.stats.unifyVisits++
	if actual == nil {
		failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
	}
	switch t := te.(type) {
	case *NamedTypeExpr:
		if t.Module == "" && len(t.TypeArgs) == 0 && tpSet[t.Name] {
			if prev, ok := settled[t.Name]; ok {
				if !prev.Equal(actual) {
					failf("E4001: argument type mismatch for %s at %d:%d", t.Name, argPos.Line, argPos.Col)
				}
				return
			}
			if actual.IsNoCopy() {
				failf("E4020: non-value type cannot settle type parameter %s at %d:%d", t.Name, argPos.Line, argPos.Col)
			}
			settled[t.Name] = actual
			return
		}
		if len(t.TypeArgs) > 0 {
			m := c.lookupMod(t.Module, argPos)
			if sd, ok := m.structs[t.Name]; ok {
				if actual.Kind != TyStruct || actual.GenDecl != sd || len(actual.TypeArgs) != len(t.TypeArgs) {
					failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
				}
				for i, a := range t.TypeArgs {
					c.unifyTypeExpr(a, actual.TypeArgs[i], tpSet, settled, argPos)
				}
				return
			}
			if ud, ok := m.unions[t.Name]; ok {
				if actual.Kind != TyUnion || actual.GenDecl != ud || len(actual.TypeArgs) != len(t.TypeArgs) {
					failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
				}
				for i, a := range t.TypeArgs {
					c.unifyTypeExpr(a, actual.TypeArgs[i], tpSet, settled, argPos)
				}
				return
			}
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		savedEnv := c.typeEnv
		c.typeEnv = nil
		expected := c.resolveType(t)
		c.typeEnv = savedEnv
		if !expected.Equal(actual) {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
	case *ArrayTypeExpr:
		if actual.Kind != TyArray || c.resolveArrayLen(t.Len, t.Pos) != actual.Len {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *SliceTypeExpr:
		if actual.Kind != TySlice {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *SoaArrayTypeExpr:
		if actual.Kind != TySoaArray || c.resolveArrayLen(t.Len, t.Pos) != actual.Len {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *SoaSliceTypeExpr:
		if actual.Kind != TySoaSlice {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *ListTypeExpr:
		if actual.Kind != TyList {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *OptionTypeExpr:
		if actual.Kind != TyOption {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *ResultTypeExpr:
		if actual.Kind != TyResult {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Ok, actual.Cases[0].Payload, tpSet, settled, argPos)
		c.unifyTypeExpr(t.Err, actual.Cases[1].Payload, tpSet, settled, argPos)
	case *PoolTypeExpr:
		if actual.Kind != TyPool {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	case *MapTypeExpr:
		if actual.Kind != TyMap {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Key, actual.Key, tpSet, settled, argPos)
		c.unifyTypeExpr(t.Val, actual.Elem, tpSet, settled, argPos)
	case *HandleTypeExpr:
		if actual.Kind != TyHandle {
			failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
		}
		c.unifyTypeExpr(t.Elem, actual.Elem, tpSet, settled, argPos)
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

func (c *checker) applyUnifyBindings(deps []string, bindings []*Type, settled map[string]*Type, argPos Pos) {
	for i, tp := range deps {
		if prev, ok := settled[tp]; ok {
			if !prev.Equal(bindings[i]) {
				failf("E4001: argument type mismatch for %s at %d:%d", tp, argPos.Line, argPos.Col)
			}
			continue
		}
		settled[tp] = bindings[i]
	}
}

func (c *checker) unifyFormalType(entry *formalTypeEntry, declMod *Module, ptExpr TypeExpr, argTyp *Type, tpSet map[string]bool, settled map[string]*Type, argPos Pos) {
	if argTyp == nil {
		failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
	}
	for i := range entry.unifyFast {
		if entry.unifyFast[i].arg == argTyp {
			c.applyUnifyBindings(entry.deps, entry.unifyFast[i].bindings, settled, argPos)
			return
		}
	}
	var argKey string
	if entry.unifyByArg != nil {
		argKey = typeKey(argTyp)
		if bindings, ok := entry.unifyByArg[argKey]; ok {
			entry.unifyFast[entry.unifyNext] = unifyFastEntry{arg: argTyp, bindings: bindings}
			entry.unifyNext = (entry.unifyNext + 1) % len(entry.unifyFast)
			c.applyUnifyBindings(entry.deps, bindings, settled, argPos)
			return
		}
	}
	callerMod := c.curMod
	c.curMod = declMod
	c.unifyTypeExpr(ptExpr, argTyp, tpSet, settled, argPos)
	c.curMod = callerMod
	if c.canCacheFormalType() {
		bindings := make([]*Type, len(entry.deps))
		for i, tp := range entry.deps {
			bindings[i] = settled[tp]
		}
		if entry.unifyByArg == nil {
			entry.unifyByArg = make(map[string][]*Type)
		}
		if argKey == "" {
			argKey = typeKey(argTyp)
		}
		entry.unifyByArg[argKey] = bindings
		entry.unifyFast[entry.unifyNext] = unifyFastEntry{arg: argTyp, bindings: bindings}
		entry.unifyNext = (entry.unifyNext + 1) % len(entry.unifyFast)
	}
}

// settleTypeParams types args in the three-group order of 24.4 and returns the
// settled concrete type arguments for typeParams. Parameter types are resolved
// in declMod while arguments are checked in the caller's module.
func (c *checker) settleTypeParams(decl any, declMod *Module, typeParams []string, paramTypes []TypeExpr, paramModes []ParamMode, args []Expr, callPos Pos) []*Type {
	tpSet := make(map[string]bool, len(typeParams))
	for _, tp := range typeParams {
		tpSet[tp] = true
	}
	settled := make(map[string]*Type, len(typeParams))

	var groups [3][]int
	for i, arg := range args {
		open, hasNoneOrEmpty := c.classifyOpenArg(arg)
		switch {
		case !open:
			groups[0] = append(groups[0], i)
		case !hasNoneOrEmpty:
			groups[1] = append(groups[1], i)
		default:
			groups[2] = append(groups[2], i)
		}
	}

	for g := range 3 {
		for _, i := range groups[g] {
			arg := args[i]
			ptExpr := paramTypes[i]
			mode := ModeNone
			if paramModes != nil {
				mode = paramModes[i]
			}
			entry := c.getFormalTypeEntry(decl, typeParams, tpSet, ptExpr)
			if allDepsSettled(entry.deps, settled) {
				pt := c.resolveFormalType(decl, declMod, typeParams, tpSet, ptExpr, settled)
				if mode != ModeNone && pt.Kind == TySlice {
					c.checkSliceArg(arg, pt, mode == ModeRef)
				} else {
					got := c.checkExpr(arg, pt)
					ok := got.Equal(pt)
					if !ok && mode != ModeNone && pt.Kind == TySoaSlice && got.Kind == TySoaArray {
						ok = got.Elem.Equal(pt.Elem)
					}
					if !ok {
						argPos := exprPos(arg)
						failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
					}
				}
				continue
			}
			// Step 4: type without expected type and lay parameter type over it.
			argPos := exprPos(arg)
			var argTyp *Type
			if mode != ModeNone {
				if _, isSlice := ptExpr.(*SliceTypeExpr); isSlice {
					raw := c.checkExprAllowRows(arg, nil)
					switch raw.Kind {
					case TySlice:
						argTyp = raw
					case TyArray, TyList, TyPoolRows, TyMapValues, TySoaColumn:
						argTyp = c.recordType(NewSliceType(raw.Elem))
					case TyMapKeys:
						if mode == ModeMut {
							failf("E5003: map keys cannot be mutated at %d:%d", argPos.Line, argPos.Col)
						}
						argTyp = c.recordType(NewSliceType(raw.Elem))
					default:
						failf("E4001: argument cannot be taken as slice at %d:%d", argPos.Line, argPos.Col)
					}
				} else if _, isSoaSlice := ptExpr.(*SoaSliceTypeExpr); isSoaSlice {
					raw := c.checkExpr(arg, nil)
					switch raw.Kind {
					case TySoaSlice:
						argTyp = raw
					case TySoaArray:
						argTyp = c.recordType(NewSoaSliceType(raw.Elem))
					default:
						failf("E4001: argument cannot be taken as column slice at %d:%d", argPos.Line, argPos.Col)
					}
				} else {
					argTyp = c.checkExpr(arg, nil)
				}
			} else {
				argTyp = c.checkExpr(arg, nil)
			}
			c.unifyFormalType(entry, declMod, ptExpr, argTyp, tpSet, settled, argPos)
		}
	}

	typeArgs := make([]*Type, len(typeParams))
	for i, tp := range typeParams {
		t := settled[tp]
		if t == nil {
			failf("E4009: cannot infer type parameter %s at %d:%d", tp, callPos.Line, callPos.Col)
		}
		typeArgs[i] = t
	}
	return typeArgs
}

func (c *checker) checkGenericCall(fn *FnDecl, call *CallExpr) *Type {
	requireArgs(call, len(fn.Params))
	paramTypes := make([]TypeExpr, len(fn.Params))
	paramModes := make([]ParamMode, len(fn.Params))
	for i, p := range fn.Params {
		if p.Mode == ModeMove {
			failf("E4020: generic function parameter cannot have move mode at %d:%d", p.Pos.Line, p.Pos.Col)
		}
		checkArgMut(call, i, p.Mode == ModeMut)
		paramTypes[i] = p.Type
		paramModes[i] = p.Mode
	}
	typeArgs := c.settleTypeParams(fn, fn.Mod, fn.TypeParams, paramTypes, paramModes, call.Args, call.NamePos)
	inst := c.getOrInstantiateFunc(fn, typeArgs)
	for i, pt := range inst.ParamTypes {
		if pt.IsResourceType() {
			p := fn.Params[i]
			failf("E4020: generic function parameter cannot have resource type at %d:%d", p.Pos.Line, p.Pos.Col)
		}
	}
	call.Kind, call.Fn, call.Typ = CallUser, inst, inst.ReturnType
	return inst.ReturnType
}

func (c *checker) checkGenericStructLit(sd *StructDecl, x *StructLitExpr, expected *Type) *Type {
	if len(x.Fields) != len(sd.Fields) {
		failf("E4008: struct literal %q field count mismatch at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
	}
	for i := range x.Fields {
		if x.Fields[i].Name != sd.Fields[i].Name {
			failf("E4008: struct literal %q field mismatch at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
	}
	if expected != nil {
		if expected.Kind != TyStruct || expected.GenDecl != sd {
			failf("E4001: struct literal %q does not match expected type at %d:%d", x.Name, x.Pos.Line, x.Pos.Col)
		}
		for i := range x.Fields {
			c.checkExpr(x.Fields[i].Value, expected.Fields[i].Type)
		}
		x.Typ = expected
		return expected
	}
	paramTypes := make([]TypeExpr, len(sd.Fields))
	args := make([]Expr, len(x.Fields))
	for i := range sd.Fields {
		paramTypes[i] = sd.Fields[i].Type
		args[i] = x.Fields[i].Value
	}
	typeArgs := c.settleTypeParams(sd, sd.Mod, sd.TypeParams, paramTypes, nil, args, x.Pos)
	st := c.instantiateStruct(sd, concreteBindings(typeArgs))
	x.Typ = st
	return st
}

func (c *checker) checkGenericCaseValue(ud *UnionDecl, x *CaseValueExpr, expected *Type) *Type {
	if expected != nil {
		if expected.Kind != TyUnion || expected.GenDecl != ud {
			failf("E4001: case value %q does not match expected type at %d:%d", x.Union, x.Pos.Line, x.Pos.Col)
		}
		x.CaseIdx = expected.CaseIndex(x.Case)
		if x.CaseIdx < 0 {
			failf("E4005: unknown case %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
		}
		pt := expected.Cases[x.CaseIdx].Payload
		if (pt == nil) != (len(x.Args) == 0) || len(x.Args) > 1 {
			failf("E4007: wrong payload for %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
		}
		if pt != nil {
			c.checkExpr(x.Args[0], pt)
		}
		x.Typ = expected
		return expected
	}
	caseIdx := -1
	for i, cd := range ud.Cases {
		if cd.Name == x.Case {
			caseIdx = i
			break
		}
	}
	if caseIdx < 0 {
		failf("E4005: unknown case %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
	}
	cd := ud.Cases[caseIdx]
	if (cd.Payload == nil) != (len(x.Args) == 0) || len(x.Args) > 1 {
		failf("E4007: wrong payload for %q at %d:%d", x.Case, x.Pos.Line, x.Pos.Col)
	}
	if cd.Payload == nil {
		failf("E4009: cannot infer type arguments for %s.%s at %d:%d", x.Union, x.Case, x.Pos.Line, x.Pos.Col)
	}
	typeArgs := c.settleTypeParams(ud, ud.Mod, ud.TypeParams, []TypeExpr{cd.Payload}, nil, x.Args, x.Pos)
	t := c.instantiateUnion(ud, concreteBindings(typeArgs))
	x.CaseIdx = caseIdx
	x.Typ = t
	return t
}

// AST deep-cloning for generic function monomorphization.

func cloneFnDecl(fn *FnDecl) *FnDecl {
	params := make([]Param, len(fn.Params))
	copy(params, fn.Params)
	return &FnDecl{
		Name:    fn.Name,
		Pos:     fn.Pos,
		File:    fn.File,
		Mod:     fn.Mod,
		Params:  params,
		RetType: fn.RetType,
		Body:    cloneBlock(fn.Body),
	}
}

func cloneTypeExpr(te TypeExpr) TypeExpr {
	if te == nil {
		return nil
	}
	switch t := te.(type) {
	case *NamedTypeExpr:
		var args []TypeExpr
		if len(t.TypeArgs) > 0 {
			args = make([]TypeExpr, len(t.TypeArgs))
			for i, a := range t.TypeArgs {
				args[i] = cloneTypeExpr(a)
			}
		}
		return &NamedTypeExpr{Module: t.Module, Name: t.Name, TypeArgs: args, Pos: t.Pos}
	case *ArrayTypeExpr:
		return &ArrayTypeExpr{Len: cloneExpr(t.Len), Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *SliceTypeExpr:
		return &SliceTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *SoaArrayTypeExpr:
		return &SoaArrayTypeExpr{Len: cloneExpr(t.Len), Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *SoaSliceTypeExpr:
		return &SoaSliceTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *ListTypeExpr:
		return &ListTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *OptionTypeExpr:
		return &OptionTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *ResultTypeExpr:
		return &ResultTypeExpr{Ok: cloneTypeExpr(t.Ok), Err: cloneTypeExpr(t.Err), Pos: t.Pos}
	case *PoolTypeExpr:
		return &PoolTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	case *MapTypeExpr:
		return &MapTypeExpr{Key: cloneTypeExpr(t.Key), Val: cloneTypeExpr(t.Val), Pos: t.Pos}
	case *HandleTypeExpr:
		return &HandleTypeExpr{Elem: cloneTypeExpr(t.Elem), Pos: t.Pos}
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

func cloneBlock(b *Block) *Block {
	if b == nil {
		return nil
	}
	stmts := make([]Stmt, len(b.Stmts))
	for i, s := range b.Stmts {
		stmts[i] = cloneStmt(s)
	}
	return &Block{Stmts: stmts}
}

func cloneStmt(st Stmt) Stmt {
	if st == nil {
		return nil
	}
	switch s := st.(type) {
	case *Block:
		return cloneBlock(s)
	case *LetDecl:
		return &LetDecl{
			Name:  s.Name,
			Pos:   s.Pos,
			IsVar: s.IsVar,
			Type:  cloneTypeExpr(s.Type),
			Init:  cloneExpr(s.Init),
		}
	case *AssignStmt:
		return &AssignStmt{
			Target: cloneExpr(s.Target),
			Op:     s.Op,
			OpPos:  s.OpPos,
			Value:  cloneExpr(s.Value),
		}
	case *CallStmt:
		return &CallStmt{Call: cloneCallExpr(s.Call)}
	case *IfStmt:
		return &IfStmt{
			Cond: cloneExpr(s.Cond),
			Then: cloneBlock(s.Then),
			Else: cloneStmt(s.Else),
		}
	case *ForRangeStmt:
		return &ForRangeStmt{
			VarName: s.VarName,
			VarPos:  s.VarPos,
			Start:   cloneExpr(s.Start),
			End:     cloneExpr(s.End),
			Body:    cloneBlock(s.Body),
		}
	case *ForCondStmt:
		return &ForCondStmt{
			Cond: cloneExpr(s.Cond),
			Body: cloneBlock(s.Body),
		}
	case *ArenaStmt:
		return &ArenaStmt{
			Name:     s.Name,
			Pos:      s.Pos,
			Capacity: cloneExpr(s.Capacity),
			Body:     cloneBlock(s.Body),
		}
	case *BreakStmt:
		return &BreakStmt{Pos: s.Pos}
	case *ContinueStmt:
		return &ContinueStmt{Pos: s.Pos}
	case *ReturnStmt:
		return &ReturnStmt{Pos: s.Pos, Value: cloneExpr(s.Value)}
	case *MatchStmt:
		arms := make([]*MatchArm, len(s.Arms))
		for i, a := range s.Arms {
			arms[i] = &MatchArm{
				Module:     a.Module,
				Union:      a.Union,
				Case:       a.Case,
				CasePos:    a.CasePos,
				Binding:    a.Binding,
				BindingPos: a.BindingPos,
				Body:       cloneBlock(a.Body),
				Slot:       -1,
			}
		}
		return &MatchStmt{
			Pos:     s.Pos,
			Subject: cloneExpr(s.Subject),
			Arms:    arms,
		}
	case *DeferStmt:
		return &DeferStmt{Pos: s.Pos, Call: cloneCallExpr(s.Call)}
	default:
		panic(fmt.Sprintf("unexpected Stmt: %T", st))
	}
}

func cloneCallExpr(e *CallExpr) *CallExpr {
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = cloneExpr(a)
	}
	return &CallExpr{
		Module:    e.Module,
		Name:      e.Name,
		NamePos:   e.NamePos,
		Args:      args,
		ArgMut:    append([]bool(nil), e.ArgMut...),
		ArgMutPos: append([]Pos(nil), e.ArgMutPos...),
	}
}

func cloneExpr(e Expr) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IntLitExpr:
		return &IntLitExpr{Text: x.Text, Neg: x.Neg, Pos: x.Pos}
	case *FloatLitExpr:
		return &FloatLitExpr{Text: x.Text, Neg: x.Neg, Pos: x.Pos}
	case *BoolLitExpr:
		return &BoolLitExpr{Val: x.Val, Pos: x.Pos}
	case *StringLitExpr:
		return &StringLitExpr{Val: x.Val, Pos: x.Pos}
	case *ByteLitExpr:
		return &ByteLitExpr{Val: x.Val, Pos: x.Pos}
	case *IdentExpr:
		return &IdentExpr{Module: x.Module, Name: x.Name, Pos: x.Pos}
	case *ParenExpr, *FieldExpr, *IndexExpr:
		var buf [8]Expr
		chain := buf[:0]
		cur := e
		for {
			switch y := cur.(type) {
			case *ParenExpr:
				chain = append(chain, y)
				cur = y.Inner
			case *FieldExpr:
				chain = append(chain, y)
				cur = y.Base
			case *IndexExpr:
				chain = append(chain, y)
				cur = y.Base
			default:
				goto rebuild
			}
		}
	rebuild:
		res := cloneExpr(cur)
		for i := len(chain) - 1; i >= 0; i-- {
			switch y := chain[i].(type) {
			case *ParenExpr:
				res = &ParenExpr{Inner: res, Pos: y.Pos}
			case *FieldExpr:
				res = &FieldExpr{Base: res, Field: y.Field, Pos: y.Pos}
			case *IndexExpr:
				res = &IndexExpr{Base: res, Index: cloneExpr(y.Index), LBracket: y.LBracket}
			default:
				panic(fmt.Sprintf("unexpected Expr: %T", chain[i]))
			}
		}
		return res
	case *UnaryExpr:
		return &UnaryExpr{Op: x.Op, OpPos: x.OpPos, Operand: cloneExpr(x.Operand)}
	case *BinaryExpr:
		return &BinaryExpr{Op: x.Op, OpPos: x.OpPos, Left: cloneExpr(x.Left), Right: cloneExpr(x.Right)}
	case *CallExpr:
		return cloneCallExpr(x)
	case *StructLitExpr:
		fields := make([]FieldInit, len(x.Fields))
		for i, f := range x.Fields {
			fields[i] = FieldInit{Name: f.Name, Pos: f.Pos, Value: cloneExpr(f.Value)}
		}
		return &StructLitExpr{Module: x.Module, Name: x.Name, Pos: x.Pos, Fields: fields}
	case *ArrayLitExpr:
		elems := make([]Expr, len(x.Elems))
		for i, el := range x.Elems {
			elems[i] = cloneExpr(el)
		}
		return &ArrayLitExpr{Pos: x.Pos, Elems: elems}
	case *CaseValueExpr:
		var args []Expr
		if len(x.Args) > 0 {
			args = make([]Expr, len(x.Args))
			for i, a := range x.Args {
				args[i] = cloneExpr(a)
			}
		}
		return &CaseValueExpr{Module: x.Module, Union: x.Union, Case: x.Case, Pos: x.Pos, Args: args}
	case *QuestionExpr:
		return &QuestionExpr{Operand: cloneExpr(x.Operand), Pos: x.Pos}
	case *MoveExpr:
		return &MoveExpr{Name: x.Name, Pos: x.Pos, NamePos: x.NamePos}
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}
