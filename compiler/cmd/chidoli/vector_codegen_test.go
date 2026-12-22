package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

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
