package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

// 28.7. Check the selected diagnostic after the other operand is known.
func TestLaneHelp(t *testing.T) {
	const prefix = `fn main() {
    var v: f32x4 = zeroed()
    let m: boolx4 = zeroed()
    let x: f32 = 2.0
    `
	const spread = "Spread the number first: `let all: f32x4 = filled(x)`, with the type of the other operand (`f32x4` or `f32x8`). An integer literal needs a fraction there: `2.0` for `2`."
	const comparison = "A comparison does not give its operands a type. Bind the value first: `let limit: f32x4 = filled(x)`."
	const condition = "A mask has a `bool` for each lane. Ask `any_of(m)` or `all_of(m)`; join masks with `&`, `|` and `~`."
	for _, tc := range []struct{ body, code, help string }{
		{"let w: f32x4 = @x + v", "E4001", spread},
		{"let w: f32 = @v * x", "E4001", spread},
		{"let w: f32x8 = 2.0 / @v", "E4001", spread},
		{"let w = v * @2", "E4001", spread},
		{"let w = x < @v", "E4001", spread},
		{"v += @2.0", "E4001", spread},
		{"let w = @f32x8(x)", "E3005", "Write `let v: f32x8 = filled(x)`, or load the lanes with `load8(xs, i)`."},
		{"let n = @boolx4(true)", "E3005", "Write `let m: boolx4 = filled(x)`, or compare lanes."},
		{"let n = v < @filled(1.0)", "E4009", comparison},
		{"let n = @zeroed() < v", "E4009", comparison},
		{"if @m {}", "E4003", condition},
		{"assert(@m)", "E4001", condition},
		{"let n = m @and m", "E4002", condition},
		{"let n = m @or m", "E4002", condition},
		{"let n = @not m", "E4002", condition},
		{"@v[0] = 1.0", "E5008", "A lane is a value. Write the numbers into an array and load it, or choose lanes with `select`."},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source, at := marked(t, prefix+tc.body+"\n}\n")
			_, ds := analyzeAll(parse(t, source))
			if ds == nil || ds.Code != tc.code || ds.Position != at || ds.Help != tc.help {
				t.Fatalf("want %s at %v with help %q, got %+v", tc.code, at, tc.help, ds)
			}
		})
	}
}

// 6.1, 13.3, 28.4 and 28.5. Check every error before selection by declaration.
func TestLaneDiagnosticDependencies(t *testing.T) {
	for _, tc := range []struct{ expr, code string }{
		{"300 + @u", "E4001"},
		{"@u << 1", "E4001"},
		{"@u + 300", "E4001"},
		{"@300 < u", "E4004"},
		{"@u < 1", "E4001"},
		{"u < @300", "E4004"},
		{"load4(xs, @missing)", "E3001"},
		{"load4(xs, id(@missing))", "E3001"},
		{"load4(@missing, 0)", "E3001"},
		{"load4(xs, @true)", "E4001"},
		{"any_of(@missing)", "E3001"},
		{"any_of(id(@missing))", "E3001"},
		{"any_of(@true)", "E4001"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			source, at := marked(t, `fn id(x: i64) -> i64 {
    return x
}

fn probe(u: u8, xs: ref []f32) {
    let x: i32 = `+tc.expr+"\n}\n\nfn main() {}\n")
			var got []lexer.Diagnostic
			checkDeclarations(parse(t, source), func(d lexer.Diagnostic) { got = append(got, d) })
			if len(got) != 1 || got[0].Code != tc.code || got[0].Position != at {
				t.Fatalf("want only %s at %v, got %+v", tc.code, at, got)
			}
		})
	}
}

// 13.3 and 28.5. An unknown condition without a new error preserves the pair type.
func TestLaneSelectUnknownCondition(t *testing.T) {
	for _, cond := range []string{"~b", "b == 1", "not b"} {
		t.Run(cond, func(t *testing.T) {
			checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    let v: f32x4 = zeroed()
    print(select(`+cond+`, v, v))
}
`, "E3001@1:9 E4001@6:11")
		})
	}
}

// 13.3 and 17.1. A fixed result type survives an unknown argument type.
func TestLaneUnknownArguments(t *testing.T) {
	for _, call := range []string{
		"load4(xs, b)", "load4(xs, b + 1)", "load4(b, 0)",
		"any_of(b)", "any_of(~b)", "all_of(b)", "count_of(b)",
	} {
		t.Run(call, func(t *testing.T) {
			checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    let xs: [4]f32 = zeroed()
    let x: i32 = `+call+"\n}\n", "E3001@1:9 E4001@6:18")
		})
	}
}
