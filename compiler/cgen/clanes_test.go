package cgen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

func TestLaneCLayouts(t *testing.T) {
	for name, info := range builtin.Types {
		if info.Lanes == 0 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			source := fmt.Sprintf("fn keep(v: %s) -> %s {\n    return v\n}\n\nfn main() {}\n", name, name)
			var out strings.Builder
			frames, ds, err := Translate(parse(t, source), "lanes.chi", false, &out)
			if ds != nil || err != nil {
				t.Fatalf("translate: %v, %v", ds, err)
			}
			elem := "float"
			if info.Mask {
				elem = "int32_t"
			}
			ctype := "chd_" + name
			for _, want := range []string{
				fmt.Sprintf("typedef struct { %s e[%d]; } %s;", elem, info.Lanes, ctype),
				fmt.Sprintf("_Static_assert(sizeof(%s) == %d && _Alignof(%s) == 4", ctype, 4*info.Lanes, ctype),
				"= chd_args->chdu_v;",
			} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing C %q", want)
				}
			}
			if got, want := frames["chdu_keep"], 256+3*4*info.Lanes; got != want {
				t.Errorf("frame cost = %d, want %d", got, want)
			}
		})
	}
}

func TestLaneCOperations(t *testing.T) {
	code := translateConstantData(t, `fn compute(a: f32x8, b: f32x8) -> f32x8 {
    return a * b + a
}

fn blend(xs: ref []f32, i: u64, a: f32x8, b: f32x8) -> f32x8 {
    let x = load8(xs, i)
    return select(x < a, a, b)
}

fn main() {}
`)
	// Check the actual lowering in function bodies. C evaluates one
	// floating operation per lane in each pass and forms the data pointer
	// only after the single span check.
	for _, sequence := range [][]string{
		{".e[", "] * ", ".e[", "] + "},
		{".len < 8 || ", ".len - 8) chd_stop(\"R0201\"", "__builtin_memcpy(", ".p + (uint64_t)"},
		{"= -(int32_t)(", "] < ", "] != 0 ? ", "] : "},
	} {
		rest := code
		for _, part := range sequence {
			_, tail, found := strings.Cut(rest, part)
			if !found {
				t.Fatalf("missing %q in C sequence %q", part, sequence)
			}
			rest = tail
		}
	}
	if got := strings.Count(code, "__builtin_memcpy("); got != 1 {
		t.Errorf("generated %d lane copies, want 1", got)
	}
	for _, forbidden := range []string{"vector_size(32)", "fmaf("} {
		if strings.Contains(code, forbidden) {
			t.Errorf("found %q in generated C", forbidden)
		}
	}
}

// 21.9 items 1 and 4. A lanes field in the elements and reading a lanes
// parameter prevent the independence claim.
func TestLaneColumnLoop(t *testing.T) {
	for _, tc := range []struct {
		typ, rhs, field string
		pragma          bool
	}{
		{"f32x4", "(v + w)[0]", "f32", false},
		{"f32", "v + w", "f32", true},
		{"f32", "v + w", "f32x4", false},
		{"f32", "v + w", "boolx8", false},
	} {
		t.Run(tc.typ+" "+tc.field, func(t *testing.T) {
			code := translateConstantData(t, fmt.Sprintf(`struct P {
    x: f32
    y: %[3]s
}

fn step(ps: mut soa []P, n: i64, v: %[1]s, w: %[1]s) {
    for i in 0..n {
        ps[i].x = %[2]s
    }
}

fn main() {}
`, tc.typ, tc.rhs, tc.field))
			body := generatedFunction(t, code, "step")
			if strings.Count(body, "for (int64_t chdu_i = ") != 2 || strings.Contains(body, columnPragma) != tc.pragma {
				t.Fatalf("want two loops with pragma = %t:\n%s", tc.pragma, body)
			}
		})
	}
}
