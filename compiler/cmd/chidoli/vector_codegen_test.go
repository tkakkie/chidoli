package main

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

// 22.1 rule 3 and 22.3. Negating positive zero flips its sign both
// in global constants and for operands supplied at run time.
func TestVectorNegationSignedZero(t *testing.T) {
	t.Run("run time", func(t *testing.T) {
		linkDir(t)
		testFile(t, "zero.c", "static volatile float value;\nfloat get_zero(void) { return value; }\n", 0600)
		runProgram(t, `extern "get_zero" fn get_zero() -> f32

fn main() {
    let z = get_zero()
    let two = -Vec2{x: 1.0, y: z}
    let three = -Vec3{x: 1.0, y: 2.0, z: z}
    let four = -Vec4{x: 1.0, y: 2.0, z: 3.0, w: z}
    print(two.y)
    print(three.z)
    print(four.w)
}
`, "-0\n-0\n-0\n", "", "--link", "zero.c")
	})
	t.Run("constant", func(t *testing.T) {
		runProgram(t, `let two: Vec2 = zeroed()
let three: Vec3 = zeroed()
let four: Vec4 = zeroed()
let neg_two = -two
let neg_three = -three
let neg_four = -four

fn main() {
    print(neg_two.y)
    print(neg_three.z)
    print(neg_four.w)
}
`, "-0\n-0\n-0\n", "")
	})
}

// 22.3, 22.5 and 22.6. Cancellation exposes changes to dot's
// grouping, and w must participate in both scaling and swizzling.
func TestVec4RuntimeOperations(t *testing.T) {
	runProgram(t, `fn main() {
    let live = f32(clock_ns() + 1)
    let a = Vec4{x: 1.0e20, y: 1.0, z: -1.0e20, w: 3.0}
    let b = Vec4{x: live, y: live, z: live, w: live}
    print(dot(a, b))
    let scaled = a * (live + 1.0)
    let ends = scaled.wx
    print(ends.x)
    print(ends.y == 2.0e20)
}
`, "3\n6\ntrue\n", "")
}

// 22.3 and 6.18. Read a scalar from the old vector before
// writing any result components.
func TestVectorCompoundSelfRead(t *testing.T) {
	runProgram(t, `fn main() {
    let live = f32(clock_ns() + 2)
    var a = Vec2{x: live, y: 6.0}
    a /= a.x
    print(a.x)
    print(a.y)
    var v = Vec4{x: 1.0, y: live, z: 3.0, w: 4.0}
    v *= v.y
    print(v.x)
    print(v.y)
    print(v.z)
    print(v.w)
}
`, "1\n3\n2\n4\n6\n8\n", "")
}

// 11.3 and 14.7. Each compound assignment counts only its RHS.
// A swizzle counts its result, but its receiver is a place.
func TestVectorCompoundStackFrame(t *testing.T) {
	const assignments = 500
	var source, main strings.Builder
	stmts := strings.Repeat("    a *= s\n", assignments)
	fmt.Fprintf(&source, "fn scale(a: mut Vec4, s: f32) {\n%s}\n\n", stmts)
	fmt.Fprintf(&source, "fn scale_ref(a: mut Vec4, s: ref f32) {\n%s}\n\n", stmts)
	main.WriteString(`fn main() {
    var a: Vec4 = zeroed()
    scale(mut a, 1.0)
    scale_ref(mut a, 1.0)
`)
	wantCosts := map[string]int64{
		"chdu_scale":     256 + 16 + 4 + assignments*4,
		"chdu_scale_ref": 256 + 16 + 16 + assignments*4,
	}
	for _, widths := range [][2]int{{2, 4}, {2, 3}, {3, 4}} {
		dst, src := widths[0], widths[1]
		fmt.Fprintf(&main, "    var a%d%d: Vec%d = zeroed()\n    let v%d%d: Vec%d = zeroed()\n",
			dst, src, dst, dst, src, src)
		for _, op := range []struct{ name, token string }{{"add", "+="}, {"sub", "-="}} {
			name := fmt.Sprintf("%s%d%d", op.name, dst, src)
			stmts := strings.Repeat(fmt.Sprintf("    a %s v.%s\n", op.token, "xyz"[:dst]), assignments)
			fmt.Fprintf(&source, "fn %s() {\n    var a: Vec%d = zeroed()\n    let v: Vec%d = zeroed()\n%s}\n\n",
				name, dst, src, stmts)
			fmt.Fprintf(&source, "fn %s_ref(a: mut Vec%d, v: ref Vec%d) {\n%s}\n\n", name, dst, src, stmts)
			fmt.Fprintf(&main, "    %s()\n    %s_ref(mut a%d%d, v%d%d)\n", name, name, dst, src, dst, src)
			wantCosts["chdu_"+name] = int64(256 + 2*4*(dst+src) + assignments*4*dst)
			wantCosts["chdu_"+name+"_ref"] = int64(256 + 2*16 + assignments*4*dst)
		}
	}
	main.WriteString("}\n")
	source.WriteString(main.String())
	tokens, d := lexer.Scan([]byte(source.String()))
	if d != nil {
		t.Fatal(d.Format("vectors.chi"))
	}
	tree, d := parser.Parse(tokens)
	if d != nil {
		t.Fatal(d.Format("vectors.chi"))
	}
	var code bytes.Buffer
	frames, ds, err := cgen.Recording{}.Translate(tree, "vectors.chi", false, nil, &code)
	if ds != nil || err != nil {
		t.Fatalf("translate: %v, %v", ds, err)
	}
	for name, want := range wantCosts {
		if got := frames.Costs[name]; got != want {
			t.Errorf("%s frame cost = %d, want %d", name, got, want)
		}
	}
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "vectors.c"), code.String(), 0600)
	args := append(cCompilerFlags(false, unknownCompiler, runtime.GOARCH), "-O0", "-c", path, "-o", filepath.Join(dir, "vectors.o"))
	if out, err := exec.Command(compilerName(), args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	// This also rejects a missing report for any function in costs.
	failures, err := checkStackReports(frames, path, filepath.Join(dir, "vectors.su"))
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range failures {
		t.Error(failure.err)
	}
}

// 22.1, 22.3, 22.5 and 22.8. The exact product 4097*4097 is
// 16785409, but rounds to 16785408 in f32 before the subtraction.
// Converting the decimal through f64 would round it to the wrong f32.
func TestVectorAndScalarRounding(t *testing.T) {
	const source = `let midpoint: f32 = 1.000000059604644775390626
let a: Vec2 = Vec2{x: 4097.0, y: -0.0}
let b: Vec2 = a * 4097.0 - Vec2{x: 16785408.0, y: 0.0}
let many: [17]Vec2 = filled(b)
let x: f64 = 1.1
let square = x * x
let difference = x * x - square

fn main() {
    let live = f32(clock_ns() + 1)
    let f: f32 = 4097.0 * live
    let local: f32 = 1.000000059604644775390626 * live
    let at_midpoint: f64 = 1.000000059604644775390626
    print(midpoint == local)
    print(local > f32(at_midpoint))
    print(b.x)
    print(b.y)
    print(many[16].y)
    print(difference)
    print(f * f - 16785408.0)
    print(dot(Vec2{x: f, y: -16785408.0}, Vec2{x: f, y: live}))
    let c = cross(Vec3{x: 0.0, y: f, z: 16785408.0}, Vec3{x: 0.0, y: live, z: f})
    print(c.x)
    print(dot(Vec3{x: 1.0e20, y: -1.0e20, z: 3.0}, Vec3{x: live, y: live, z: live}))
}
`
	runProgram(t, source, "true\ntrue\n0\n-0\n-0\n0\n0\n0\n0\n3\n", "", "--no-cache", "--sanitize")
}

// 17.2 and 22.4–22.7. Check and build report the same diagnosed
// vector misuse, including help and suppression of doubtful types.
func TestVectorDiagnosticsCommands(t *testing.T) {
	const source = `struct Vec4 {
    x: f32
}

fn hidden_type(x: Vec4) {
    let y: Vec2 = x * 1.0
}

fn invalid_target(v: mut Vec2) {
    v.xy.x = 1.0
}

fn main() {
    let a: Vec2 = zeroed()
    let b = a * a
}
`
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "vectors.chi"), source, 0600)
	var checked, built bytes.Buffer
	if code := run([]string{"check", path}, &checked); code != 1 {
		t.Fatalf("check exited %d: %s", code, &checked)
	}
	if code := run([]string{"build", path, "-o", filepath.Join(dir, "program")}, &built); code != 1 {
		t.Fatalf("build exited %d: %s", code, &built)
	}
	if !bytes.Equal(checked.Bytes(), built.Bytes()) {
		t.Fatalf("check and build disagree:\n%s\n%s", &checked, &built)
	}
	report := checked.String()
	for _, expected := range []string{"error[E3002]", "error[E5008]", "error[E4002]",
		"A swizzle is a value. Assign the fields one by one.", "Write `dot(a, b)` for the dot product"} {
		if !strings.Contains(report, expected) {
			t.Errorf("missing %q in:\n%s", expected, report)
		}
	}
	if strings.Count(report, "error[") != 3 {
		t.Errorf("unexpected additional diagnostics:\n%s", report)
	}
}
