package interp

import (
	"fmt"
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
