package check

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// 22.4. Capture every diagnostic to test suppression before the
// per-declaration selection of 13.3.
func TestVectorOperatorTyping(t *testing.T) {
	const prefix = `fn main() {
    var a: Vec2 = zeroed()
    let b: Vec2 = zeroed()
    let c: Vec3 = zeroed()
    var s: f32 = 1.0
    let d: f64 = 1.0
    `
	for _, tt := range []struct{ expression, code string }{
		{"let v = a + b - -a", ""},
		{"let v = a * 2.0 / sqrt(2.0)", ""},
		{"let v: Vec2 = (-0.5 * a) + s * b", ""},
		{"let v = a * zeroed()", ""},
		{"let v = a / (1.0 + 2.0)", ""},
		{"a *= sqrt(2.0)", ""},
		{"a /= 2.0", ""},
		{"let v = a * @2", "E4001"},
		{"let v = a * @d", "E4001"},
		{"let v = @d * a", "E4001"},
		{"let v = @sqrt(2.0) * a", "E4001"},
		{"let v: Vec2 = @zeroed() * 2.0", "E4009"},
		{"let v: Vec3 = @a * 2.0", "E4001"},
		{"let v: Vec2 = @s * s", "E4001"},
		{"let v: Vec3 = @a * 2.0 + c", "E4001"},
		{"let v: Vec2 = @s * s + a", "E4001"},
		{"let v: Vec2 = s * @1", "E4001"},
		{"let x: f32 = s * @a", "E4001"},
		{"let x: i32 = 2.0 * @a", "E4001"},
		{"let x: i32 = @s * a", "E4001"},
		{"let v = a * -@b", "E4001"},
		{"let v = a * (@b + b)", "E4001"},
		{"let v = a * sqrt(@b)", "E4001"},
		{"let x: f32 = @a * b", "E4001"},
		{"let v = a @* c", "E4002"},
		{"let v = a @/ c", "E4002"},
		{"let v = true @/ a", "E4002"},
		{"let v = 1 @/ a", "E4002"},
		{"let x: f32 = 1.0 @/ a", "E4002"},
		{"let x: f32 = s @/ a", "E4002"},
		{"let x: f32 = 1.0 / -@a", "E4001"},
		{"let v = @missing * a", "E3001"},
		{"let v = @missing / a", "E3001"},
		{"let v = a * @missing", "E3001"},
		{"let v: Vec3 = a * @missing", "E3001"},
		{"let v: f32 = @a * 1", "E4001"},
		{"a @/= c", "E4002"},
		{"a *= -@b", "E4001"},
		{"s *= @a", "E4001"},
		{"s /= @a", "E4001"},
	} {
		t.Run(tt.expression, func(t *testing.T) {
			source := prefix + tt.expression + "\n}\n"
			var at lexer.Position
			if tt.code != "" {
				source, at = marked(t, source)
			}
			tree := parse(t, source)
			var got []lexer.Diagnostic
			c := newChecker(tree, func(d lexer.Diagnostic) { got = append(got, d) })
			c.declare(tree)
			c.sizeDeclarations(tree)
			c.checkBodies(tree)
			if tt.code == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected diagnostics: %+v", got)
				}
			} else if len(got) != 1 || got[0].Code != tt.code || got[0].Position != at {
				t.Fatalf("got %+v, want only %s at %v", got, tt.code, at)
			}
		})
	}
}

// 17.2. Source lookups of predeclared names become unknown without
// suppressing independent errors in expressions that use them.
func TestDoubtfulVectorNames(t *testing.T) {
	checkDiagnostics(t, `struct Vec2 {
    x: f32
}
fn sqrt(x: f64) -> f64 {
    return x
}
fn a(x: Vec2) {
    let v: Vec3 = x * 2.0
}
fn b() {
    let v = Vec2{x: 1.0, y: 2.0}
    let x: f32 = 1.0 / v
}
fn c(v: Vec3) {
    let x: f32 = v * sqrt(2.0)
}
fn main() {
    let x = sqrt(missing)
}
`, "E3002@1:8 E3002@4:4 E4001@15:18 E3001@18:18")
}

// 22.4, 22.5, 13.3 and 17.2. A doubtful operand leaves its partner
// with an unknown expectation, which reaches the arguments of sqrt.
func TestDoubtfulVectorOperatorPartners(t *testing.T) {
	for _, stmt := range []string{
		"let w = v * zeroed()",
		"let w = v / zeroed()",
		"let w = v * sqrt(zeroed())",
		"let w: Vec3 = v * zeroed()",
	} {
		t.Run(stmt, func(t *testing.T) {
			checkDiagnostics(t, `struct Vec2 {
    x: f32
}

fn f(v: Vec2) {
    `+stmt+`
}

fn main() {}
`, "E3002@1:8")
		})
	}
}

// 17.2 and 22.2.
func TestDoubtfulVectorCall(t *testing.T) {
	checkDiagnostics(t, `struct Vec2 {
    x: f32
}

fn main() {
    let v = Vec2(1.0)
}
`, "E3002@1:8")
}

// 22.7. Check the help text as well as the error code and anchor.
func TestVectorOperatorHelp(t *testing.T) {
	for _, tc := range []struct{ expr, code, help string }{
		{"a @/ b", "E4002", "Divide the components one by one."},
		{"1.0 @/ a", "E4002", "Divide the components one by one."},
		{"@Vec3(1.0, 0.0, 0.0)", "E3005", "Name the components: `Vec3{x: 1.0, y: 0.0, z: 0.0}`."},
		{"a @* v", "E4002", ""},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			source, at := marked(t, `fn f(a: Vec2, b: Vec2, v: Vec3) {
    let result = `+tc.expr+`
}

fn main() {}
`)
			got := Check(parse(t, source))
			if got == nil || got.Code != tc.code || got.Position != at {
				t.Fatalf("got %#v, want %s at %v", got, tc.code, at)
			}
			if tc.help == "" {
				if strings.Contains(got.Help, "dot") {
					t.Fatalf("unexpected dot help for different vector types: %q", got.Help)
				}
			} else if got.Help != tc.help {
				t.Fatalf("got %#v, want %s at %v with help %q", got, tc.code, at, tc.help)
			}
		})
	}
}

// 22.6, 8.1 and 8.7. Reading a field of the swizzled value still
// reads the original vector place for initialization and borrow checks.
func TestSwizzleFieldReads(t *testing.T) {
	checkDiagnostics(t, `fn hit(x: mut f32, y: f32) {}

fn overlap(v: mut Vec3) {
    hit(mut v.x, v.yz.x)
}

fn main() {
    var v: Vec3
    print(v.xy.x)
}
`, "E5009@4:9 E5001@9:11")
}

func TestDoubtfulSwizzleTargets(t *testing.T) {
	checkDiagnostics(t, `struct Vec3 {
    x: f32
}
fn change(x: mut f32) {}
fn assign(a: ref Vec3) {
    a.xy.x = 1.0
}
fn borrow(a: ref Vec3) {
    change(mut a.yx.x)
}
fn ordinary(a: ref Vec3) {
    a.x = 1.0
}
fn main() {}
`, "E3002@1:8 E5003@12:5")
}

func TestVectorConstantDiagnostics(t *testing.T) {
	checkDiagnostics(t, `let v: Vec2 = zeroed()
let bad = v.yx
fn main() {}
`, "E7002@2:12")
	checkDiagnostics(t, `fn main() {
    var a: [Vec2{x: true, y: 2.0} * 1.0]i32
}
`, "E4001@2:21")
}

// 22.6 and 11.3. The receiver place does not count, while a swizzle
// passed by ref counts both its value and the mode's 16-byte charge.
func TestSwizzleFrameCost(t *testing.T) {
	tree := parse(t, `fn read(v: ref Vec2) {}

fn main() {
    let v: Vec3 = zeroed()
    read(v.yx)
}
`)
	p, d := AnalyzeForTranslation(tree)
	if d != nil {
		t.Fatal(d)
	}
	fn := tree.Decls[1].(*ast.Function)
	if got, want := p.Body(fn).FrameCost(), int64(256+12+12+16+8); got != want {
		t.Fatalf("frame cost = %d, want %d", got, want)
	}
}
