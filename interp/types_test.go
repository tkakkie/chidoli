package interp

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"testing"
)

func TestFieldIndex(t *testing.T) {
	t.Parallel()

	sizes := []int{0, 1, nameIndexMin - 1, nameIndexMin, nameIndexMin + 1, 100}
	for _, n := range sizes {
		t.Run(fmt.Sprintf("n=%d", n), func(t *testing.T) {
			t.Parallel()
			fields := make([]StructField, n)
			for i := range n {
				fields[i] = StructField{Name: fmt.Sprintf("f%d", i), Type: TypeI32}
			}
			st := ComputeStructLayout("S", fields)

			wantMap := n >= nameIndexMin
			if (st.fieldIndex != nil) != wantMap {
				t.Fatalf("fieldIndex != nil is %v, want %v (n=%d, nameIndexMin=%d)",
					st.fieldIndex != nil, wantMap, n, nameIndexMin)
			}
			if wantMap && len(st.fieldIndex) != n {
				t.Fatalf("len(fieldIndex) = %d, want %d", len(st.fieldIndex), n)
			}

			if got := st.FieldIndex("unknown"); got != -1 {
				t.Errorf("FieldIndex(unknown) = %d, want -1", got)
			}
			if n == 0 {
				if got := st.FieldIndex("f0"); got != -1 {
					t.Errorf("FieldIndex(f0) on empty struct = %d, want -1", got)
				}
				return
			}

			checks := []int{0, n / 2, n - 1}
			for _, want := range checks {
				name := fmt.Sprintf("f%d", want)
				if got := st.FieldIndex(name); got != want {
					t.Errorf("FieldIndex(%q) = %d, want %d", name, got, want)
				}
			}
		})
	}
}

func TestCaseIndex(t *testing.T) {
	t.Parallel()

	sizes := []int{1, nameIndexMin - 1, nameIndexMin, nameIndexMin + 1, 100}
	for _, n := range sizes {
		t.Run(fmt.Sprintf("n=%d", n), func(t *testing.T) {
			t.Parallel()
			cases := make([]UnionCase, n)
			for i := range n {
				cases[i] = UnionCase{Name: fmt.Sprintf("C%d", i)}
			}
			ut := NewUnionType("U", cases)

			wantMap := n >= nameIndexMin
			if (ut.caseIndex != nil) != wantMap {
				t.Fatalf("caseIndex != nil is %v, want %v (n=%d, nameIndexMin=%d)",
					ut.caseIndex != nil, wantMap, n, nameIndexMin)
			}
			if wantMap && len(ut.caseIndex) != n {
				t.Fatalf("len(caseIndex) = %d, want %d", len(ut.caseIndex), n)
			}

			if got := ut.CaseIndex("Unknown"); got != -1 {
				t.Errorf("CaseIndex(Unknown) = %d, want -1", got)
			}
			checks := []int{0, n / 2, n - 1}
			for _, want := range checks {
				name := fmt.Sprintf("C%d", want)
				if got := ut.CaseIndex(name); got != want {
					t.Errorf("CaseIndex(%q) = %d, want %d", name, got, want)
				}
			}
		})
	}

	opt := NewOptionType(TypeI32)
	if opt.caseIndex != nil {
		t.Errorf("Option built unexpected caseIndex map")
	}
	if opt.CaseIndex("None") != 0 || opt.CaseIndex("Some") != 1 || opt.CaseIndex("Other") != -1 {
		t.Errorf("Option CaseIndex unexpected: None=%d Some=%d Other=%d",
			opt.CaseIndex("None"), opt.CaseIndex("Some"), opt.CaseIndex("Other"))
	}

	res := NewResultType(TypeI32, TypeU8)
	if res.caseIndex != nil {
		t.Errorf("Result built unexpected caseIndex map")
	}
	if res.CaseIndex("Ok") != 0 || res.CaseIndex("Err") != 1 || res.CaseIndex("Other") != -1 {
		t.Errorf("Result CaseIndex unexpected: Ok=%d Err=%d Other=%d",
			res.CaseIndex("Ok"), res.CaseIndex("Err"), res.CaseIndex("Other"))
	}
}

func TestParseTypeDeepPrefixChain(t *testing.T) {
	// Not parallel: measures goroutine stack growth via runtime.MemStats.
	const depth = 50000
	tokens := make([]Token, 0, depth*2+2)
	for i := range depth {
		tokens = append(tokens,
			Token{Kind: TokLBracket, Pos: Pos{Line: 1, Col: i + 1}},
			Token{Kind: TokRBracket, Pos: Pos{Line: 1, Col: i + 1}},
		)
	}
	tokens = append(tokens,
		Token{Kind: TokIdent, Text: "i64", Pos: Pos{Line: 1, Col: depth + 1}},
		Token{Kind: TokEOF, Pos: Pos{Line: 1, Col: depth + 2}},
	)

	var before, after runtime.MemStats
	runtime.GC()
	// A collection would shrink the stack before it is measured.
	prev := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(prev) })
	runtime.ReadMemStats(&before)

	p := &parser{tokens: tokens}
	got := p.parseType()

	runtime.ReadMemStats(&after)
	// Recursive parseType holds one stack frame per prefix (tens of MB of stack
	// for 50,000 prefixes); iterative parseType keeps stack usage flat.
	const maxStackDelta = 4 << 20
	if after.StackInuse > before.StackInuse && after.StackInuse-before.StackInuse > maxStackDelta {
		t.Fatalf("parseType grew StackInuse by %d bytes (limit %d)", after.StackInuse-before.StackInuse, maxStackDelta)
	}

	cur := got
	for i := range depth {
		st, ok := cur.(*SliceTypeExpr)
		if !ok {
			t.Fatalf("depth %d: got %T, want *SliceTypeExpr", i, cur)
		}
		if st.Pos.Col != i+1 {
			t.Fatalf("depth %d: pos col = %d, want %d", i, st.Pos.Col, i+1)
		}
		cur = st.Elem
	}
	named, ok := cur.(*NamedTypeExpr)
	if !ok || named.Name != "i64" || named.Pos.Col != depth+1 {
		t.Fatalf("innermost type = %#v, want NamedTypeExpr i64 at col %d", cur, depth+1)
	}

	// Verify mixed prefix kinds preserve node types, lengths and positions, from the
	// outermost inwards.
	mixed := []Token{
		{Kind: TokSoa, Pos: Pos{Line: 1, Col: 1}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 5}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 6}},
		{Kind: TokSoa, Pos: Pos{Line: 1, Col: 8}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 12}},
		{Kind: TokInt, Text: "3", Pos: Pos{Line: 1, Col: 13}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 14}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 15}},
		{Kind: TokInt, Text: "2", Pos: Pos{Line: 1, Col: 16}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 17}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 18}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 19}},
		{Kind: TokIdent, Text: "u8", Pos: Pos{Line: 1, Col: 20}},
		{Kind: TokEOF, Pos: Pos{Line: 1, Col: 22}},
	}
	mt := (&parser{tokens: mixed}).parseType()
	s0, ok := mt.(*SoaSliceTypeExpr)
	if !ok || s0.Pos.Col != 1 {
		t.Fatalf("mixed[0] = %#v, want SoaSliceTypeExpr at col 1", mt)
	}
	s1, ok := s0.Elem.(*SoaArrayTypeExpr)
	if !ok || s1.Pos.Col != 12 {
		t.Fatalf("mixed[1] = %#v, want SoaArrayTypeExpr at col 12", s0.Elem)
	}
	if n, ok := s1.Len.(*IntLitExpr); !ok || n.Text != "3" {
		t.Fatalf("mixed[1] has length %#v, want 3", s1.Len)
	}
	s2, ok := s1.Elem.(*ArrayTypeExpr)
	if !ok || s2.Pos.Col != 15 {
		t.Fatalf("mixed[2] = %#v, want ArrayTypeExpr at col 15", s1.Elem)
	}
	if n, ok := s2.Len.(*IntLitExpr); !ok || n.Text != "2" {
		t.Fatalf("mixed[2] has length %#v, want 2", s2.Len)
	}
	s3, ok := s2.Elem.(*SliceTypeExpr)
	if !ok || s3.Pos.Col != 18 {
		t.Fatalf("mixed[3] = %#v, want SliceTypeExpr at col 18", s2.Elem)
	}
	s4, ok := s3.Elem.(*NamedTypeExpr)
	if !ok || s4.Name != "u8" || s4.Pos.Col != 20 {
		t.Fatalf("mixed[4] = %#v, want NamedTypeExpr u8 at col 20", s3.Elem)
	}
}
