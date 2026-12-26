package interp

import (
	"fmt"
	"reflect"
	"testing"
)

// cloneCheckerFields lists every field on body AST structs that the checker
// (or lowerer) populates after cloning, so cloneStmt/cloneExpr/cloneTypeExpr
// intentionally leave them zero (except MatchArm.Slot, reset to -1).
var cloneCheckerFields = map[string]string{
	// TypeExpr: none.

	// Stmt
	"LetDecl.Mod":           "resolved module filled by checker",
	"LetDecl.Slot":          "local/global slot assigned by checker",
	"LetDecl.IsGlobal":      "global flag set by checker",
	"LetDecl.IsBytes":       "byte-storage flag set by checker",
	"LetDecl.ResolvedType":  "resolved type filled by checker",
	"ForRangeStmt.Slot":     "loop variable slot assigned by checker",
	"ForRangeStmt.IterType": "resolved iteration type filled by checker",
	"ArenaStmt.Slot":        "arena slot assigned by checker",
	"MatchArm.CaseIdx":      "resolved union case index filled by checker",
	"MatchArm.Slot":         "payload binding slot assigned by checker (clone resets to -1)",
	"MatchArm.IsBytes":      "payload byte-storage flag set by checker",
	"MatchArm.PayloadType":  "resolved payload type filled by checker",

	// Expr
	"IntLitExpr.Typ":        "resolved type filled by checker",
	"FloatLitExpr.Typ":      "resolved type filled by checker",
	"BoolLitExpr.Typ":       "resolved type filled by checker",
	"StringLitExpr.Typ":     "resolved type filled by checker",
	"ByteLitExpr.Typ":       "resolved type filled by checker",
	"IdentExpr.Typ":         "resolved type filled by checker",
	"IdentExpr.Slot":        "local/global slot assigned by checker",
	"IdentExpr.IsGlobal":    "global flag set by checker",
	"IdentExpr.IsScalar":    "scalar-storage flag set by checker",
	"IdentExpr.IsBytes":     "byte-storage flag set by checker",
	"ParenExpr.Typ":         "resolved type filled by checker",
	"ParenExpr.litState":    "cached literal classification filled by checker",
	"ParenExpr.placeState":  "cached place classification filled by checker",
	"UnaryExpr.Typ":         "resolved type filled by checker",
	"UnaryExpr.litState":    "cached literal classification filled by checker",
	"BinaryExpr.Typ":        "resolved type filled by checker",
	"BinaryExpr.litState":   "cached literal classification filled by checker",
	"FieldExpr.Typ":         "resolved type filled by checker",
	"FieldExpr.IsLen":       "resolved .len access flag filled by checker",
	"FieldExpr.IsRows":      "resolved .rows access flag filled by checker",
	"FieldExpr.IsMapKeys":   "resolved .keys access flag filled by checker",
	"FieldExpr.IsMapValues": "resolved .values access flag filled by checker",
	"FieldExpr.IsSoaCol":    "resolved soa column flag filled by checker",
	"FieldExpr.IsSwizzle":   "resolved vector swizzle flag filled by checker",
	"FieldExpr.Swizzle":     "resolved swizzle lane indices filled by checker",
	"FieldExpr.SwizzleLen":  "resolved swizzle length filled by checker",
	"FieldExpr.FieldIdx":    "resolved struct field index filled by checker",
	"FieldExpr.placeState":  "cached place classification filled by checker",
	"IndexExpr.Typ":         "resolved type filled by checker",
	"IndexExpr.placeState":  "cached place classification filled by checker",
	"CallExpr.Typ":          "resolved return type filled by checker",
	"CallExpr.Kind":         "resolved call kind filled by checker",
	"CallExpr.Fn":           "resolved user function filled by checker",
	"CallExpr.Extern":       "resolved extern declaration filled by checker",
	"CallExpr.ConvType":     "resolved conversion target type filled by checker",
	"StructLitExpr.Typ":     "resolved struct type filled by checker",
	"ArrayLitExpr.Typ":      "resolved array type filled by checker",
	"CaseValueExpr.Typ":     "resolved union/option/result type filled by checker",
	"CaseValueExpr.CaseIdx": "resolved case index filled by checker",
	"QuestionExpr.Typ":      "resolved unwrapped type filled by checker",
	"MoveExpr.Typ":          "resolved moved type filled by checker",
	"MoveExpr.Slot":         "local slot assigned by checker",
	"MoveExpr.IsScalar":     "scalar-storage flag set by checker",
	"MoveExpr.IsBytes":      "byte-storage flag set by checker",
}

func fillNonZero(t *testing.T, v reflect.Value, seq *int) {
	t.Helper()
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		*seq++
		v.SetInt(int64(*seq))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		*seq++
		v.SetUint(uint64(*seq))
	case reflect.String:
		*seq++
		v.SetString(fmt.Sprintf("s%d", *seq))
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fillNonZero(t, v.Index(i), seq)
		}
	case reflect.Slice:
		sl := reflect.MakeSlice(v.Type(), 1, 1)
		fillNonZero(t, sl.Index(0), seq)
		v.Set(sl)
	case reflect.Struct:
		st := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := st.Field(i)
			if !v.Field(i).CanSet() {
				continue
			}
			key := st.Name() + "." + f.Name
			if _, isChecker := cloneCheckerFields[key]; isChecker {
				fillCheckerField(t, v.Field(i), seq)
				continue
			}
			fillNonZero(t, v.Field(i), seq)
		}
	case reflect.Ptr:
		p := reflect.New(v.Type().Elem())
		fillNonZero(t, p.Elem(), seq)
		v.Set(p)
	case reflect.Interface:
		*seq++
		switch v.Type() {
		case reflect.TypeOf((*Expr)(nil)).Elem():
			e := &IdentExpr{}
			fillNonZero(t, reflect.ValueOf(e).Elem(), seq)
			v.Set(reflect.ValueOf(e))
		case reflect.TypeOf((*Stmt)(nil)).Elem():
			s := &BreakStmt{}
			fillNonZero(t, reflect.ValueOf(s).Elem(), seq)
			v.Set(reflect.ValueOf(s))
		case reflect.TypeOf((*TypeExpr)(nil)).Elem():
			// Its Args are types again, so filling it whole would never end.
			v.Set(reflect.ValueOf(&NamedTypeExpr{Name: fmt.Sprintf("T%d", *seq), Pos: Pos{Line: *seq, Col: *seq + 1}}))
		default:
			t.Fatalf("unhandled interface type in fillNonZero: %s", v.Type())
		}
	default:
		t.Fatalf("unhandled kind in fillNonZero: %s (%s)", v.Kind(), v.Type())
	}
}

func fillCheckerField(t *testing.T, v reflect.Value, seq *int) {
	t.Helper()
	if v.Kind() == reflect.Ptr {
		// Use a shallow non-nil pointer so cyclic checker types do not recurse.
		v.Set(reflect.New(v.Type().Elem()))
		return
	}
	fillNonZero(t, v, seq)
}

func fillUnexportedCheckerFields(node any) {
	switch e := node.(type) {
	case *ParenExpr:
		e.litState = memoTrue
		e.placeState = memoTrue
	case *UnaryExpr:
		e.litState = memoTrue
	case *BinaryExpr:
		e.litState = memoTrue
	case *FieldExpr:
		e.placeState = memoTrue
	case *IndexExpr:
		e.placeState = memoTrue
	}
}

func assertClonedStruct(t *testing.T, path string, orig, cloned reflect.Value) {
	t.Helper()
	if orig.Type() != cloned.Type() {
		t.Fatalf("%s: type mismatch: got %s, want %s", path, cloned.Type(), orig.Type())
	}
	switch orig.Kind() {
	case reflect.Ptr:
		if orig.IsNil() && cloned.IsNil() {
			return
		}
		if orig.IsNil() != cloned.IsNil() {
			t.Fatalf("%s: nil mismatch: orig=%v cloned=%v", path, orig.IsNil(), cloned.IsNil())
		}
		if orig.Pointer() == cloned.Pointer() {
			t.Fatalf("%s: pointer shared between original and clone (%#x)", path, orig.Pointer())
		}
		assertClonedStruct(t, path, orig.Elem(), cloned.Elem())
	case reflect.Interface:
		if orig.IsNil() && cloned.IsNil() {
			return
		}
		if orig.IsNil() != cloned.IsNil() {
			t.Fatalf("%s: interface nil mismatch: orig=%v cloned=%v", path, orig.IsNil(), cloned.IsNil())
		}
		assertClonedStruct(t, path, orig.Elem(), cloned.Elem())
	case reflect.Slice:
		if orig.Len() != cloned.Len() {
			t.Fatalf("%s: slice len mismatch: got %d, want %d", path, cloned.Len(), orig.Len())
		}
		if orig.Len() > 0 && orig.Pointer() == cloned.Pointer() {
			t.Fatalf("%s: slice backing array shared between original and clone (%#x)", path, orig.Pointer())
		}
		for i := 0; i < orig.Len(); i++ {
			assertClonedStruct(t, fmt.Sprintf("%s[%d]", path, i), orig.Index(i), cloned.Index(i))
		}
	case reflect.Map:
		if !orig.IsNil() && !cloned.IsNil() && orig.Pointer() == cloned.Pointer() {
			t.Fatalf("%s: map shared between original and clone (%#x)", path, orig.Pointer())
		}
	case reflect.Struct:
		st := orig.Type()
		for i := 0; i < orig.NumField(); i++ {
			f := st.Field(i)
			fpath := path + "." + f.Name
			key := st.Name() + "." + f.Name
			if _, isChecker := cloneCheckerFields[key]; isChecker {
				if orig.Field(i).IsZero() {
					t.Fatalf("%s: original checker field was not set to a non-zero value", fpath)
				}
				if key == "MatchArm.Slot" {
					if cloned.Field(i).Int() != -1 {
						t.Fatalf("%s: got %d, want -1", fpath, cloned.Field(i).Int())
					}
					continue
				}
				if !cloned.Field(i).IsZero() {
					t.Fatalf("%s: checker field was copied (%v), want zero", fpath, cloned.Field(i))
				}
				continue
			}
			assertClonedStruct(t, fpath, orig.Field(i), cloned.Field(i))
		}
	default:
		if !reflect.DeepEqual(orig.Interface(), cloned.Interface()) {
			t.Fatalf("%s: got %#v, want %#v", path, cloned.Interface(), orig.Interface())
		}
	}
}

func TestCloneASTReflection(t *testing.T) {
	t.Parallel()
	seq := 0

	typeExprs := []TypeExpr{
		&NamedTypeExpr{},
		&ArrayTypeExpr{},
		&SliceTypeExpr{},
		&SoaArrayTypeExpr{},
		&SoaSliceTypeExpr{},
		&ListTypeExpr{},
		&OptionTypeExpr{},
		&ResultTypeExpr{},
		&PoolTypeExpr{},
		&MapTypeExpr{},
		&HandleTypeExpr{},
	}
	for _, te := range typeExprs {
		fillNonZero(t, reflect.ValueOf(te).Elem(), &seq)
		got := cloneTypeExpr(te)
		name := reflect.TypeOf(te).Elem().Name()
		assertClonedStruct(t, name, reflect.ValueOf(te), reflect.ValueOf(got))
	}

	stmts := []Stmt{
		&Block{},
		&LetDecl{},
		&AssignStmt{},
		&CallStmt{},
		&IfStmt{},
		&ForRangeStmt{},
		&ForCondStmt{},
		&ArenaStmt{},
		&BreakStmt{},
		&ContinueStmt{},
		&ReturnStmt{},
		&MatchStmt{},
		&DeferStmt{},
	}
	for _, st := range stmts {
		fillNonZero(t, reflect.ValueOf(st).Elem(), &seq)
		got := cloneStmt(st)
		name := reflect.TypeOf(st).Elem().Name()
		assertClonedStruct(t, name, reflect.ValueOf(st), reflect.ValueOf(got))
	}

	exprs := []Expr{
		&IntLitExpr{},
		&FloatLitExpr{},
		&BoolLitExpr{},
		&StringLitExpr{},
		&ByteLitExpr{},
		&IdentExpr{},
		&ParenExpr{},
		&UnaryExpr{},
		&BinaryExpr{},
		&FieldExpr{},
		&IndexExpr{},
		&CallExpr{},
		&StructLitExpr{},
		&ArrayLitExpr{},
		&CaseValueExpr{},
		&QuestionExpr{},
		&MoveExpr{},
	}
	for _, e := range exprs {
		fillNonZero(t, reflect.ValueOf(e).Elem(), &seq)
		fillUnexportedCheckerFields(e)
		got := cloneExpr(e)
		name := reflect.TypeOf(e).Elem().Name()
		assertClonedStruct(t, name, reflect.ValueOf(e), reflect.ValueOf(got))
	}
}
