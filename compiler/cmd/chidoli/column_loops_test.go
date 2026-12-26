package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestColumnLoopBounds(t *testing.T) {
	const source = `struct Row {
    pos: i64
}

fn mark(v: %[1]s, m: i64) -> %[1]s {
    print(m)
    return v
}

fn step(ps: ref soa []Row, lo: %[1]s, hi: %[1]s) {
    for i in mark(lo, 10)..mark(hi, 20) {
        print(ps[i].pos)
    }
}

fn main() {
    let ps: soa [2]Row = filled(Row{pos: 7})
    step(ps, %[2]s, %[3]s)
}
`
	for _, tc := range []struct {
		name, typ, start, end, out, stop string
	}{
		{"end at length", "i64", "0", "2", "7\n7\n", ""},
		{"end past length", "i64", "0", "3", "7\n7\n", "R0201"},
		{"negative start", "i64", "-1", "2", "", "R0201"},
		{"empty then out of bounds", "i64", "3", "3", "", ""},
		{"empty at length", "i64", "2", "2", "", ""},
		{"unsigned first copy", "u64", "0", "2", "7\n7\n", ""},
		{"unsigned second copy", "u64", "0", "3", "7\n7\n", "R0201"},
		{"high unsigned end", "u64", "0", "18446744073709551615", "7\n7\n", "R0201"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(source, tc.typ, tc.start, tc.end), "10\n20\n"+tc.out, tc.stop, "--sanitize")
		})
	}
}

func TestColumnLoopChecksBothLengths(t *testing.T) {
	const source = `struct Row {
    pos: i64
}

fn show(a: ref soa []Row, b: ref soa []Row, n: i64) {
    for i in 0..n {
        print(a[i].pos)
        print(b[i].pos)
    }
}

fn main() {
    let short: soa [1]Row = filled(Row{pos: 11})
    let long: soa [2]Row = filled(Row{pos: 22})
    show(%s, 2)
}
`
	t.Run("short first", func(t *testing.T) {
		runProgram(t, fmt.Sprintf(source, "short, long"), "11\n22\n", "R0201", "--sanitize")
	})
	t.Run("short second", func(t *testing.T) {
		runProgram(t, fmt.Sprintf(source, "long, short"), "22\n11\n22\n", "R0201", "--sanitize")
	})
}

func TestColumnLoopStopMatchesCheckedTranslation(t *testing.T) {
	const source = `struct Row {
    pos: f32
}

fn update(ps: mut soa []Row, n: i64) {
    for i in 0..n {
        let j = i
        ps[i].pos = f32(i)
        print(ps[i].pos)
    }
}

fn main() {
    var ps: soa [3]Row = zeroed()
    update(mut ps, 5)
}
`
	runStop := func(source string) (string, string) {
		exe, path := buildProgram(t, source)
		cmd := exec.Command(exe)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 101 {
			t.Fatalf("run returned %v, stdout %q, stderr %q", err, &stdout, &stderr)
		}
		return stdout.String(), strings.ReplaceAll(stderr.String(), path, "source.chi")
	}
	// An alias of the counter selects the ordinary checked translation
	// at the same source positions as the range-loop translation.
	wantOut, wantErr := runStop(strings.ReplaceAll(source, "ps[i]", "ps[j]"))
	if wantOut != "0\n1\n2\n" || wantErr != "stop[R0201] source.chi:8:11: index out of bounds\n" {
		t.Fatalf("unexpected checked result: %q, %q", wantOut, wantErr)
	}
	if out, err := runStop(source); out != wantOut || err != wantErr {
		t.Fatalf("got %q, %q, want %q, %q", out, err, wantOut, wantErr)
	}
}

func TestColumnLoopCopiedMatchExits(t *testing.T) {
	runProgram(t, `struct Row {
    pos: i64
}

fn show(ps: ref soa []Row, n: i64) {
    defer print(99)
    for i in 0..n {
        defer print(55)
        match Some(ps[i].pos) {
            Some(value) {
                print(value)
                if i == 1 {
                    return
                }
            }
            None {}
        }
    }
}

fn main() {
    let ps: soa [2]Row = filled(Row{pos: 7})
    show(ps, 2)
    show(ps, 3)
}
`, "7\n55\n7\n55\n99\n7\n55\n7\n55\n99\n", "", "--sanitize")
}

func TestColumnLoopCheckAndCopyNotices(t *testing.T) {
	checkAnchors(t, `struct Row {
    values: [2]u8
}

fn step(ps: mut soa []Row, n: i64) {
    for i in 0..n {
        ps|[i] = |copy(ps|[i]) // bounds check / copy of 2 bytes / bounds check
    }
}

fn main() {}
`)
}

func TestColumnLoopBuildIsSilent(t *testing.T) {
	var fields strings.Builder
	for i := range 17 {
		fmt.Fprintf(&fields, "    f%d: f32\n", i)
	}
	source := "struct Row {\n" + fields.String() + `}

fn step(ps: mut soa []Row, n: i64) {
    for i in 0..n {
        var p = ps[i]
        p.f1 += 1.0
        ps[i] = p
    }
}

fn main() {
    var ps: soa [9]Row = zeroed()
    step(mut ps, 9)
    print(ps[8].f1)
}
`
	dir := t.TempDir()
	path := filepath.Join(dir, "source.chi")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{nil, {"--sanitize"}} {
		var stderr bytes.Buffer
		args := append([]string{"build", path, "-o", filepath.Join(dir, "program")}, flags...)
		if code := recoverInternal(&stderr, func() int { return run(args, &stderr) }); code != 0 || stderr.Len() != 0 {
			t.Errorf("build %v exited %d: %s", flags, code, stderr.String())
		}
	}
}

// Rule 21.9. Each generic use needs its own loop function, with the range
// start, both captures, and all columns of the swizzle passed to it.
func TestColumnLoopGenericUpdates(t *testing.T) {
	runProgram(t, `fn step[T](ps: mut soa []Vec4, v: ref T, n: i64, by: f32, up: f32) {
    for i in 1..n {
        ps[i].x = ps[i].wz.x * by - up
    }
}

fn main() {
    var ds: soa [21]Vec4 = filled(Vec4{x: 1.0, y: 2.0, z: 3.0, w: 7.0})
    step(mut ds, 1, 21, 2.0, 0.5)
    step(mut ds, true, 20, 3.0, 0.5)
    for i in 0..21 {
        print(ds[i].x)
    }
}
`, "1\n"+strings.Repeat("20.5\n", 19)+"13.5\n", "", "--no-cache")
}

// Columns after a narrower one start at a padded address (14.3, 21.3).
func TestColumnLoopPaddedColumns(t *testing.T) {
	for _, tc := range []struct{ name, fields, initial, others string }{
		{"one padding", "    a: u8\n    b: f32\n", "a: 1, b: 2.0", "ps[i].a == 1"},
		{"two paddings", "    a: u8\n    c: i64\n    d: u8\n    b: f32\n", "a: 1, c: 9, d: 4, b: 2.0",
			"ps[i].a == 1 and ps[i].c == 9 and ps[i].d == 4"},
	} {
		for _, args := range [][]string{{"--no-cache"}, {"--sanitize"}} {
			t.Run(tc.name+args[0], func(t *testing.T) {
				var source strings.Builder
				fmt.Fprintf(&source, `struct P {
%s}

fn step(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].b += 1.0
    }
}

fn check(ps: ref soa []P) {
    for i in 0..ps.len {
        assert(ps[i].b == 3.0 and %s)
    }
}

fn main() {
`, tc.fields, tc.others)
				for _, size := range []int{1, 2, 3, 5} {
					fmt.Fprintf(&source, "    var p%d: soa [%d]P = filled(P{%s})\n    step(mut p%d, %d)\n    check(p%d)\n",
						size, size, tc.initial, size, size, size)
				}
				source.WriteString("}\n")
				runProgram(t, source.String(), "", "", args...)
			})
		}
	}
}

func TestColumnLoopOptimizedUpdates(t *testing.T) {
	for _, tc := range []struct {
		name, fields, initial, body, want string
		size                              int
	}{
		{"scalar and nested updates", "", "",
			"ps[i].v.y += 1.0\n        ps[i].a += 1.0\n        ps[i].v.x += ps[i].v.y",
			"assert(ps[i].a == 3.0 and ps[i].v.x == 8.0 and ps[i].v.y == 5.0)", 16},
		{"snapshot and nested updates", "    b: f32\n", ", b: 5.0",
			"let old = ps[i].v\n        ps[i].v = Vec2{x: old.y, y: old.x}\n        ps[i].b *= 3.0\n        ps[i].v.x -= ps[i].v.y",
			"assert(ps[i].v.x == 1.0 and ps[i].v.y == 3.0 and ps[i].b == 15.0)", 19},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(`struct P {
    a: f32
    v: Vec2
%s}

fn step(ps: mut soa []P, n: i64) {
    for i in 0..n {
        %s
    }
}

fn main() {
    var ps: soa [%d]P = filled(P{a: 2.0, v: Vec2{x: 3.0, y: 4.0}%s})
    let n = ps.len
    step(mut ps, n)
    for i in 0..ps.len {
        %s
    }
}
`, tc.fields, tc.body, tc.size, tc.initial, tc.want), "", "", "--no-cache")
		})
	}
}
