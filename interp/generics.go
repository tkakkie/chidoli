package interp

import (
	"fmt"
	"strings"
)

type pendingFunc struct {
	fn  *FnDecl
	env map[string]*Type
}

// typeKey returns a canonical string key for a concrete type, used to cache
// instantiations of generic structs, unions, and functions.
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
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool, TyStr, TyArena, TyDistinct:
		b.WriteString(t.Name)
	case TyStruct, TyUnion:
		b.WriteString(t.Name)
		if t.GenDecl != nil {
			b.WriteByte('[')
			for i, a := range t.TypeArgs {
				if i > 0 {
					b.WriteByte(',')
				}
				writeTypeKey(b, a)
			}
			b.WriteByte(']')
		}
	case TyArray:
		fmt.Fprintf(b, "[%d]", t.Len)
		writeTypeKey(b, t.Elem)
	case TySlice:
		b.WriteString("[]")
		writeTypeKey(b, t.Elem)
	case TySoaArray:
		fmt.Fprintf(b, "soa[%d]", t.Len)
		writeTypeKey(b, t.Elem)
	case TySoaSlice:
		b.WriteString("soa[]")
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
		b.WriteByte(',')
		writeTypeKey(b, t.Cases[1].Payload)
		b.WriteByte(']')
	case TyPool:
		b.WriteString("Pool[")
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyMap:
		b.WriteString("Map[")
		writeTypeKey(b, t.Key)
		b.WriteByte(',')
		writeTypeKey(b, t.Elem)
		b.WriteByte(']')
	case TyHandle:
		if t.Elem == nil {
			fmt.Fprintf(b, "Handle[@%p]", t)
			return
		}
		b.WriteString("Handle[")
		writeTypeKey(b, t.Elem)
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
			b.WriteByte(',')
		}
		writeTypeKey(&b, a)
	}
	b.WriteByte(']')
	return b.String()
}

func (c *checker) drainPendingHandles() {
	for len(c.pendingHandles) > 0 {
		batch := c.pendingHandles
		c.pendingHandles = nil
		for _, f := range batch {
			savedEnv := c.typeEnv
			c.typeEnv = f.env
			f.ht.Elem = c.resolveType(f.elem)
			c.typeEnv = savedEnv
		}
	}
}

func (c *checker) instantiateStruct(sd *StructDecl, args []*Type) *Type {
	key := instKey(sd.Name, args)
	if t, ok := c.structInsts[key]; ok {
		return t
	}
	c.deferHandleDepth++
	env := make(map[string]*Type, len(sd.TypeParams))
	for i, tp := range sd.TypeParams {
		env[tp] = args[i]
	}
	savedEnv := c.typeEnv
	c.typeEnv = env
	fields := make([]StructField, len(sd.Fields))
	for i, fd := range sd.Fields {
		fields[i] = StructField{Name: fd.Name, Type: c.resolveType(fd.Type)}
	}
	c.typeEnv = savedEnv
	t := ComputeStructLayout(sd.Name, fields)
	t.GenDecl = sd
	t.TypeArgs = append([]*Type(nil), args...)
	c.structInsts[key] = t
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingHandles()
	}
	return t
}

func (c *checker) instantiateUnion(ud *UnionDecl, args []*Type) *Type {
	key := instKey(ud.Name, args)
	if t, ok := c.unionInsts[key]; ok {
		return t
	}
	c.deferHandleDepth++
	env := make(map[string]*Type, len(ud.TypeParams))
	for i, tp := range ud.TypeParams {
		env[tp] = args[i]
	}
	savedEnv := c.typeEnv
	c.typeEnv = env
	cases := make([]UnionCase, len(ud.Cases))
	for i, cd := range ud.Cases {
		cases[i].Name = cd.Name
		if cd.Payload != nil {
			cases[i].Payload = c.resolveType(cd.Payload)
		}
	}
	c.typeEnv = savedEnv
	t := NewUnionType(ud.Name, cases)
	t.GenDecl = ud
	t.TypeArgs = append([]*Type(nil), args...)
	c.unionInsts[key] = t
	c.deferHandleDepth--
	if c.deferHandleDepth == 0 {
		c.drainPendingHandles()
	}
	return t
}

func (c *checker) getOrInstantiateFunc(fn *FnDecl, args []*Type) *FnDecl {
	key := instKey(fn.Name, args)
	if inst, ok := c.fnInsts[key]; ok {
		return inst
	}
	env := make(map[string]*Type, len(fn.TypeParams))
	for i, tp := range fn.TypeParams {
		env[tp] = args[i]
	}
	inst := cloneFnDecl(fn)
	savedEnv := c.typeEnv
	c.typeEnv = env
	inst.ParamTypes, inst.ReturnType = c.resolveSignature(inst.Params, inst.RetType)
	c.typeEnv = savedEnv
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

// allTypeParamsSettled reports whether every type parameter in tpSet that
// appears in te has already been settled in settled (24.4 rule 3).
func allTypeParamsSettled(te TypeExpr, tpSet map[string]bool, settled map[string]*Type) bool {
	switch t := te.(type) {
	case *NamedTypeExpr:
		if len(t.TypeArgs) == 0 && tpSet[t.Name] {
			return settled[t.Name] != nil
		}
		for _, a := range t.TypeArgs {
			if !allTypeParamsSettled(a, tpSet, settled) {
				return false
			}
		}
		return true
	case *ArrayTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *SliceTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *SoaArrayTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *SoaSliceTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *ListTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *OptionTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *ResultTypeExpr:
		return allTypeParamsSettled(t.Ok, tpSet, settled) && allTypeParamsSettled(t.Err, tpSet, settled)
	case *PoolTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	case *MapTypeExpr:
		return allTypeParamsSettled(t.Key, tpSet, settled) && allTypeParamsSettled(t.Val, tpSet, settled)
	case *HandleTypeExpr:
		return allTypeParamsSettled(t.Elem, tpSet, settled)
	default:
		panic(fmt.Sprintf("unexpected TypeExpr: %T", te))
	}
}

// unifyTypeExpr lays the parameter type te over the concrete argument type
// actual, settling unsettled type parameters in tpSet and verifying already
// settled ones and concrete structure (24.4 rule 4).
func (c *checker) unifyTypeExpr(te TypeExpr, actual *Type, tpSet map[string]bool, settled map[string]*Type, argPos Pos) {
	if actual == nil {
		failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
	}
	switch t := te.(type) {
	case *NamedTypeExpr:
		if len(t.TypeArgs) == 0 && tpSet[t.Name] {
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
			if sd, ok := c.structs[t.Name]; ok {
				if actual.Kind != TyStruct || actual.GenDecl != sd || len(actual.TypeArgs) != len(t.TypeArgs) {
					failf("E4001: argument type mismatch at %d:%d", argPos.Line, argPos.Col)
				}
				for i, a := range t.TypeArgs {
					c.unifyTypeExpr(a, actual.TypeArgs[i], tpSet, settled, argPos)
				}
				return
			}
			if ud, ok := c.unions[t.Name]; ok {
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

// settleTypeParams types args in the three-group order of 24.4 and returns the
// settled concrete type arguments for typeParams.
func (c *checker) settleTypeParams(typeParams []string, paramTypes []TypeExpr, paramModes []ParamMode, args []Expr, callPos Pos) []*Type {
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
			if allTypeParamsSettled(ptExpr, tpSet, settled) {
				savedEnv := c.typeEnv
				c.typeEnv = settled
				pt := c.resolveType(ptExpr)
				c.typeEnv = savedEnv
				if mode != ModeNone && pt.Kind == TySlice {
					c.checkSliceArg(arg, pt, mode == ModeRef)
				} else {
					c.checkExpr(arg, pt)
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
					case TyArray, TyList, TyPoolRows, TyMapValues:
						argTyp = NewSliceType(raw.Elem)
					case TyMapKeys:
						if mode == ModeMut {
							failf("E5003: map keys cannot be mutated at %d:%d", argPos.Line, argPos.Col)
						}
						argTyp = NewSliceType(raw.Elem)
					default:
						failf("E4001: argument cannot be taken as slice at %d:%d", argPos.Line, argPos.Col)
					}
				} else if _, isSoaSlice := ptExpr.(*SoaSliceTypeExpr); isSoaSlice {
					raw := c.checkExpr(arg, nil)
					switch raw.Kind {
					case TySoaSlice:
						argTyp = raw
					case TySoaArray:
						argTyp = NewSoaSliceType(raw.Elem)
					default:
						failf("E4001: argument cannot be taken as column slice at %d:%d", argPos.Line, argPos.Col)
					}
				} else {
					argTyp = c.checkExpr(arg, nil)
				}
			} else {
				argTyp = c.checkExpr(arg, nil)
			}
			c.unifyTypeExpr(ptExpr, argTyp, tpSet, settled, argPos)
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
		checkArgMut(call, i, p.Mode == ModeMut)
		paramTypes[i] = p.Type
		paramModes[i] = p.Mode
	}
	typeArgs := c.settleTypeParams(fn.TypeParams, paramTypes, paramModes, call.Args, call.NamePos)
	inst := c.getOrInstantiateFunc(fn, typeArgs)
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
	typeArgs := c.settleTypeParams(sd.TypeParams, paramTypes, nil, args, x.Pos)
	st := c.instantiateStruct(sd, typeArgs)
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
	typeArgs := c.settleTypeParams(ud.TypeParams, []TypeExpr{cd.Payload}, nil, x.Args, x.Pos)
	t := c.instantiateUnion(ud, typeArgs)
	x.CaseIdx = caseIdx
	x.Typ = t
	return t
}

// AST deep-cloning for generic function monomorphization.

func cloneFnDecl(fn *FnDecl) *FnDecl {
	params := make([]Param, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = Param{
			Name: p.Name,
			Pos:  p.Pos,
			Mode: p.Mode,
			Type: cloneTypeExpr(p.Type),
		}
	}
	return &FnDecl{
		Name:    fn.Name,
		Pos:     fn.Pos,
		Params:  params,
		RetType: cloneTypeExpr(fn.RetType),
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
		return &NamedTypeExpr{Name: t.Name, TypeArgs: args, Pos: t.Pos}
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
	case *IdentExpr:
		return &IdentExpr{Name: x.Name, Pos: x.Pos}
	case *ParenExpr:
		return &ParenExpr{Inner: cloneExpr(x.Inner), Pos: x.Pos}
	case *UnaryExpr:
		return &UnaryExpr{Op: x.Op, OpPos: x.OpPos, Operand: cloneExpr(x.Operand)}
	case *BinaryExpr:
		return &BinaryExpr{Op: x.Op, OpPos: x.OpPos, Left: cloneExpr(x.Left), Right: cloneExpr(x.Right)}
	case *FieldExpr:
		return &FieldExpr{Base: cloneExpr(x.Base), Field: x.Field, Pos: x.Pos}
	case *IndexExpr:
		return &IndexExpr{Base: cloneExpr(x.Base), Index: cloneExpr(x.Index), LBracket: x.LBracket}
	case *CallExpr:
		return cloneCallExpr(x)
	case *StructLitExpr:
		fields := make([]FieldInit, len(x.Fields))
		for i, f := range x.Fields {
			fields[i] = FieldInit{Name: f.Name, Pos: f.Pos, Value: cloneExpr(f.Value)}
		}
		return &StructLitExpr{Name: x.Name, Pos: x.Pos, Fields: fields}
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
		return &CaseValueExpr{Union: x.Union, Case: x.Case, Pos: x.Pos, Args: args}
	case *QuestionExpr:
		return &QuestionExpr{Operand: cloneExpr(x.Operand), Pos: x.Pos}
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}
