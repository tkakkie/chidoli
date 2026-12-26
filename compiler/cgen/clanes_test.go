package cgen

import (
	"fmt"
	"regexp"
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
    return -(a * b + a - b) / b
}

fn blend(xs: ref []f32, i: u64, a: f32x8, b: f32x8) -> f32x8 {
    let x = load8(xs, i)
    let m = (x < a) & (x <= b) | ~(a == b)
    let n = (x > a) | (x >= b) & (a != b)
    return select(m & n, a, b)
}

fn main() {}
`)
	// 28.2 and 28.6. Neither function needs a loop or a pointer cast.
	loop := regexp.MustCompile(`\b(for|while)\s*\(`)
	pointerCast := regexp.MustCompile(`\(\s*(const\s+)?\w+\s*\*\s*\)`)
	for _, tc := range []struct {
		name    string
		vectors int
	}{{"compute", 2}, {"blend", 5}, {"main", 0}} {
		body := generatedFunction(t, code, tc.name)
		if strings.Count(body, "vector_size(16)") != tc.vectors || loop.MatchString(body) || pointerCast.MatchString(body) {
			t.Errorf("expected %d local vectors without loops or pointer casts in %s:\n%s", tc.vectors, tc.name, body)
		}
	}
	// Form the data pointer only after the span check.
	body := generatedFunction(t, code, "blend")
	before, after, ok := strings.Cut(body, ".len - 8) chd_stop(\"R0201\"")
	if !ok || !strings.Contains(before, ".len < 8 || ") || strings.Contains(before, ".p +") ||
		!strings.Contains(after, "__builtin_memcpy(") || !strings.Contains(after, ".p + (uint64_t)") {
		t.Error("missing checked load")
	}
	for _, expr := range []string{"chd_fx * chd_fy", "chd_fx + chd_fy", "chd_fx < chd_fy", "(chd_im & chd_ix) | (~chd_im & chd_iy)"} {
		if got := strings.Count(code, "= "+expr+";"); got != 2 {
			t.Errorf("got %d groups for %q, want 2", got, expr)
		}
	}
	for _, forbidden := range []string{"vector_size(32)", "fmaf("} {
		if strings.Contains(code, forbidden) {
			t.Errorf("found %q in generated C", forbidden)
		}
	}
}

// 28.6 and 11.8. Repeating lane expressions adds straight-line work
// without adding C loops, assignments of single lanes, whose subscripts a
// sanitizer checks, or growing the function's vector scratch.
func TestLaneCRepeatedExpressions(t *testing.T) {
	for _, count := range []int{8, 64} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			code := translateConstantData(t, "fn work(a: mut f32x8, b: f32x8) {\n"+
				strings.Repeat("    a = sqrt(a) + filled(b[1])\n", count)+
				"}\n\nfn main() {}\n")
			body := generatedFunction(t, code, "work")
			loop := regexp.MustCompile(`\b(for|while)\s*\(`)
			if got := len(loop.FindAllStringIndex(body, -1)); got != 0 {
				t.Errorf("got %d C loops, want 0", got)
			}
			if got := len(regexp.MustCompile(`\.e\[\w+\] = `).FindAllString(body, -1)); got != 0 {
				t.Errorf("got %d assignments of single lanes, want 0", got)
			}
			if got := strings.Count(body, "vector_size(16)"); got != 2 {
				t.Errorf("got %d vector scratch declarations, want 2", got)
			}
			if got := strings.Count(body, "__builtin_sqrtf("); got != 8*count {
				t.Errorf("got %d scalar square roots, want %d", got, 8*count)
			}
		})
	}
}

// 21.9 items 1, 2 and 4 exclude lanes fields, calls producing lanes and
// reads of lanes parameters from loop functions.
func TestLaneColumnLoop(t *testing.T) {
	for _, tc := range []struct {
		typ, rhs, field string
		loopFunction    bool
	}{
		{"f32x4", "(v + w)[0]", "f32", false},
		{"f32", "(make_lanes(v) + make_lanes(w))[0]", "f32", false},
		{"f32", "v + w", "f32", true},
		{"f32", "v + w", "f32x4", false},
		{"f32", "v + w", "boolx8", false},
	} {
		t.Run(tc.typ+" "+tc.field+" "+tc.rhs, func(t *testing.T) {
			code := translateConstantData(t, fmt.Sprintf(`struct P {
    x: f32
    y: %[3]s
}

fn make_lanes(x: f32) -> f32x4 {
    return filled(x)
}

fn step(ps: mut soa []P, n: i64, v: %[1]s, w: %[1]s) {
    for i in 0..n {
        ps[i].x = %[2]s
    }
}

fn main() {}
`, tc.typ, tc.rhs, tc.field))
			body := generatedFunction(t, code, "step")
			if strings.Count(code, "for (int64_t chdu_i = ") != 2 || (len(loopFunctionNames(code, "step")) != 0) != tc.loopFunction {
				t.Fatalf("want two loop copies with loop function = %t:\n%s", tc.loopFunction, body)
			}
		})
	}
}
