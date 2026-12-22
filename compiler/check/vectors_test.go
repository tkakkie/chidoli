package check

import (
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
			c.bodyInfo = newBodyInfo(tree)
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
	if got, want := p.FrameCost(fn), int64(256+12+12+16+8); got != want {
		t.Fatalf("frame cost = %d, want %d", got, want)
	}
}
