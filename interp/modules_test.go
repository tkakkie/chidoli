package interp

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func runModuleProg(t *testing.T, mainPath string, opts RunOptions) (string, *StopError) {
	t.Helper()
	prog, err := LoadProgram(mainPath)
	if err != nil {
		t.Fatalf("LoadProgram(%q): %v", mainPath, err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check(%q): %v", mainPath, err)
	}
	var out bytes.Buffer
	opts.WriteLine = func(b []byte) error {
		out.Write(b)
		return nil
	}
	stop := Run(cp, opts)
	return out.String(), stop
}

// 23.1: directory part as given in messages, both with a directory prefix and
// with no slash (current directory).
func TestModulesPathAndDirPart(t *testing.T) {
	tmp := t.TempDir()
	writeFiles(t, tmp, map[string]string{
		"game/main.chi":      "import score\n\nfn main() {\n    print(score.total(3, 4))\n}\n",
		"game/score.chi":     "pub fn total(a: i64, b: i64) -> i64 {\n    return a + b\n}\n",
		"game/stop_main.chi": "import fail\n\nfn main() {\n    print(fail.boom(0))\n}\n",
		"game/fail.chi":      "pub fn boom(d: i64) -> i64 {\n    return 10 / d\n}\n",
	})
	t.Chdir(tmp)

	out, stop := runModuleProg(t, "game/main.chi", RunOptions{})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "7\n" {
		t.Fatalf("got %q, want %q", out, "7\n")
	}

	_, stop = runModuleProg(t, "game/stop_main.chi", RunOptions{})
	if stop == nil || stop.Code != "R0102" {
		t.Fatalf("got stop=%+v, want R0102", stop)
	}
	if stop.File != "game/fail.chi" || stop.Pos != (Pos{Line: 2, Col: 15}) {
		t.Fatalf("got %s:%d:%d, want game/fail.chi:2:15", stop.File, stop.Pos.Line, stop.Pos.Col)
	}

	// No directory part: path in messages has no leading slash or "./".
	t.Chdir(filepath.Join(tmp, "game"))
	_, stop = runModuleProg(t, "stop_main.chi", RunOptions{})
	if stop == nil || stop.Code != "R0102" {
		t.Fatalf("got stop=%+v, want R0102", stop)
	}
	if stop.File != "fail.chi" || stop.Pos != (Pos{Line: 2, Col: 15}) {
		t.Fatalf("got %s:%d:%d, want fail.chi:2:15", stop.File, stop.Pos.Line, stop.Pos.Col)
	}
}

// 23.2, 23.7: byte-for-byte directory entry name, symlinks as distinct modules,
// unreadable/directory entry as usage error, missing file and import cycles.
func TestModulesLookupAndErrors(t *testing.T) {
	t.Run("case_mismatch_E3008", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"main.chi":  "import score\n\nfn main() {\n    print(score.val)\n}\n",
			"Score.chi": "pub let val: i64 = 1\n",
		})
		_, err := LoadProgram(filepath.Join(dir, "main.chi"))
		var le *LoadError
		if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3008") {
			t.Fatalf("got err=%v, want non-usage E3008 LoadError", err)
		}
	})

	t.Run("symlinks_are_distinct_modules", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"real.chi": "pub union Tag {\n    Val(i64)\n}\n\npub fn make(n: i64) -> Tag {\n    return Tag.Val(n)\n}\n",
			"main.chi": "import a\nimport b\n\nfn main() {\n    let x: a.Tag = a.make(1)\n    let y: b.Tag = b.make(2)\n    var sum: i64 = 0\n    match x {\n        a.Tag.Val(v) {\n            sum += v\n        }\n    }\n    match y {\n        b.Tag.Val(v) {\n            sum += v\n        }\n    }\n    print(sum)\n}\n",
		})
		if err := os.Symlink(filepath.Join(dir, "real.chi"), filepath.Join(dir, "a.chi")); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		if err := os.Symlink(filepath.Join(dir, "real.chi"), filepath.Join(dir, "b.chi")); err != nil {
			t.Fatal(err)
		}
		out, stop := runModuleProg(t, filepath.Join(dir, "main.chi"), RunOptions{})
		if stop != nil || out != "3\n" {
			t.Fatalf("got out=%q stop=%+v, want 3\\n", out, stop)
		}
		// Matching a.Tag against b.Tag must fail because two names are two modules (23.2, 23.9).
		writeFiles(t, dir, map[string]string{
			"bad.chi": "import a\nimport b\n\nfn main() {\n    let x: a.Tag = a.make(1)\n    match x {\n        b.Tag.Val(v) {\n            print(v)\n        }\n    }\n}\n",
		})
		prog, err := LoadProgram(filepath.Join(dir, "bad.chi"))
		if err != nil {
			t.Fatalf("LoadProgram: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4024") {
			t.Fatalf("got err=%v, want E4024: a.Tag matched against b.Tag", err)
		}
	})

	t.Run("directory_entry_is_usage_error", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"main.chi": "import score\n\nfn main() {}\n",
		})
		if err := os.Mkdir(filepath.Join(dir, "score.chi"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := LoadProgram(filepath.Join(dir, "main.chi"))
		var le *LoadError
		if !errors.As(err, &le) || !le.IsUsage {
			t.Fatalf("got err=%v, want usage LoadError", err)
		}
	})

	t.Run("non_regular_module_is_usage_error", func(t *testing.T) {
		dir := t.TempDir()
		devLink := filepath.Join(dir, "dev.chi")
		if err := os.Symlink("/dev/null", devLink); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		fifoMain := filepath.Join(dir, "pipe.chi")
		if err := syscall.Mkfifo(fifoMain, 0o600); err != nil {
			t.Fatalf("Mkfifo: %v", err)
		}
		for _, tc := range []struct {
			name, path string
		}{
			{"main_device_link", devLink},
			{"main_fifo", fifoMain},
		} {
			_, err := LoadProgram(tc.path)
			var le *LoadError
			if !errors.As(err, &le) || !le.IsUsage {
				t.Errorf("%s: got err=%v, want usage LoadError", tc.name, err)
			}
		}

		// Imported module: symlink to device and FIFO.
		impDevDir := t.TempDir()
		writeFiles(t, impDevDir, map[string]string{
			"main.chi": "import helper\n\nfn main() {}\n",
		})
		if err := os.Symlink("/dev/null", filepath.Join(impDevDir, "helper.chi")); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		if _, err := LoadProgram(filepath.Join(impDevDir, "main.chi")); err == nil {
			t.Errorf("imported device link: accepted")
		} else if varLE := new(*LoadError); !errors.As(err, varLE) || !(*varLE).IsUsage {
			t.Errorf("imported device link: got err=%v, want usage LoadError", err)
		}

		impFifoDir := t.TempDir()
		writeFiles(t, impFifoDir, map[string]string{
			"main.chi": "import helper\n\nfn main() {}\n",
		})
		if err := syscall.Mkfifo(filepath.Join(impFifoDir, "helper.chi"), 0o600); err != nil {
			t.Fatalf("Mkfifo: %v", err)
		}
		if _, err := LoadProgram(filepath.Join(impFifoDir, "main.chi")); err == nil {
			t.Errorf("imported fifo: accepted")
		} else if varLE := new(*LoadError); !errors.As(err, varLE) || !(*varLE).IsUsage {
			t.Errorf("imported fifo: got err=%v, want usage LoadError", err)
		}

		// A symlink to a regular file stays valid (12.3, 23.2).
		realMain := filepath.Join(dir, "real.chi")
		writeFiles(t, dir, map[string]string{"real.chi": "fn main() {\n    print(7)\n}\n"})
		linkMain := filepath.Join(dir, "link.chi")
		if err := os.Symlink(realMain, linkMain); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		out, stop := runModuleProg(t, linkMain, RunOptions{})
		if stop != nil || out != "7\n" {
			t.Errorf("symlink to regular main: got out=%q stop=%+v, want 7\\n", out, stop)
		}
	})

	t.Run("import_cycle_E3009", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"main.chi": "import a\n\nfn main() {}\n",
			"a.chi":    "import b\n",
			"b.chi":    "import a\n",
		})
		_, err := LoadProgram(filepath.Join(dir, "main.chi"))
		var le *LoadError
		if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3009") {
			t.Fatalf("got err=%v, want E3009 LoadError", err)
		}
	})

	t.Run("import_main_E3009", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"main.chi": "import main\n\nfn main() {}\n",
		})
		_, err := LoadProgram(filepath.Join(dir, "main.chi"))
		var le *LoadError
		if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3009") {
			t.Fatalf("got err=%v, want E3009 LoadError", err)
		}
	})
}

// 23.3, 23.14: BFS order of modules, first syntax error in program order,
// global constant order, and multi-module record hash.
func TestModulesOrderAndHash(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"main.chi": "import a\nimport b\n\nlet m_val: i64 = a.a_val + b.b_val\n\nfn main() {\n    print(m_val)\n}\n",
		"a.chi":    "import c\nimport b\n\npub let a_val: i64 = c.c_val + 10\n",
		"b.chi":    "import d\n\npub let b_val: i64 = d.d_val + 20\n",
		"c.chi":    "pub let c_val: i64 = 1\n",
		"d.chi":    "pub let d_val: i64 = 2\n",
	}
	writeFiles(t, dir, files)

	prog, err := LoadProgram(filepath.Join(dir, "main.chi"))
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	wantOrder := []string{"", "a", "b", "c", "d"}
	if len(prog.Modules) != len(wantOrder) {
		t.Fatalf("got %d modules, want %d", len(prog.Modules), len(wantOrder))
	}
	for i, name := range wantOrder {
		if prog.Modules[i].Name != name {
			t.Fatalf("module[%d] = %q, want %q", i, prog.Modules[i].Name, name)
		}
	}

	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	wantGlobals := []string{"m_val", "a_val", "b_val", "c_val", "d_val"}
	if len(cp.Globals) != len(wantGlobals) {
		t.Fatalf("got %d globals, want %d", len(cp.Globals), len(wantGlobals))
	}
	for i, name := range wantGlobals {
		if cp.Globals[i].Name != name {
			t.Fatalf("global[%d] = %q, want %q", i, cp.Globals[i].Name, name)
		}
	}

	var out bytes.Buffer
	stop := Run(cp, RunOptions{WriteLine: func(b []byte) error { out.Write(b); return nil }})
	if stop != nil || out.String() != "33\n" {
		t.Fatalf("got out=%q stop=%+v, want 33\\n", out.String(), stop)
	}

	// Verify 23.14 hash formula explicitly.
	var hashText strings.Builder
	for _, name := range wantOrder {
		fname := "main.chi"
		if name != "" {
			fname = name + ".chi"
		}
		sum := sha256.Sum256([]byte(files[fname]))
		fmt.Fprintf(&hashText, "%x", sum)
		if name != "" {
			hashText.WriteByte(' ')
			hashText.WriteString(name)
		}
		hashText.WriteByte('\n')
	}
	wantHash := sha256.Sum256([]byte(hashText.String()))
	gotHash := RecordProgramHash(prog.Modules)
	if gotHash != wantHash {
		t.Fatalf("RecordProgramHash = %x, want %x", gotHash, wantHash)
	}

	// Syntax error in both a and b: 23.3 reads a before b, so a is reported.
	errDir := t.TempDir()
	writeFiles(t, errDir, map[string]string{
		"main.chi": "import a\nimport b\n\nfn main() {}\n",
		"a.chi":    "fn (\n",
		"b.chi":    "fn (\n",
	})
	_, err = LoadProgram(filepath.Join(errDir, "main.chi"))
	if err == nil || !strings.Contains(err.Error(), "a.chi") {
		t.Fatalf("got err=%v, want error naming a.chi", err)
	}
}

// 23.4, 23.9: qualified function, type, constant, union case value, pattern,
// array length, distinct type; same names in multiple modules; field/local/payload
// named after a module.
func TestModulesQualifiedNamesAndIdentity(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.chi": `pub let limit: i64 = 3
pub type Meters = distinct i64
pub struct Point {
    x: i64
    y: i64
}
pub let origin: Point = Point{x: 10, y: 20}
pub union Shape {
    Dot
    Circle(i64)
}
pub fn add(x: i64, y: i64) -> i64 {
    return x + y
}
`,
		"b.chi": `import a

pub struct Point {
    x: i64
    y: i64
}
pub fn show_a(p: a.Point) -> i64 {
    return p.x + p.y
}
pub fn local_named_after_module() -> i64 {
    // Module b imports a, but not c; local and payload named c are ordinary names.
    let c = Point{x: 4, y: 5}
    return c.x + payload_named_after_module()
}
fn payload_named_after_module() -> i64 {
    let o: Option[Point] = Some(Point{x: 6, y: 7})
    match o {
        Some(c) {
            return c.x + c.y
        }
        None {
            return 0
        }
    }
}
`,
		"main.chi": `import a
import b

let limit: i64 = 1
struct Point {
    a: i64
}
union Shape {
    Circle(i64)
}

fn add(x: i64, y: i64) -> i64 {
    return x * y
}

fn main() {
    let p_main = Point{a: 99}
    let p_a: a.Point = a.Point{x: 1, y: 2}
    let p_b: b.Point = b.Point{x: 3, y: 4}
    let arr: [a.limit]i32 = [10, 20, 30]
    let m: a.Meters = a.Meters(5)
    let sh: a.Shape = a.Shape.Circle(7)
    var r: i64 = 0
    match sh {
        a.Shape.Dot {
            r = 0
        }
        a.Shape.Circle(v) {
            r = v
        }
    }
    let local_sh: Shape = Shape.Circle(8)
    var lr: i64 = 0
    match local_sh {
        Shape.Circle(v) {
            lr = v
        }
    }
    print(p_main.a)
    print(add(3, 4))
    print(a.add(3, 4))
    print(b.show_a(p_a))
    print(p_b.x + p_b.y)
    print(a.origin.x + i64(arr[2]) + i64(m) + limit)
    print(r)
    print(lr)
    print(b.local_named_after_module())
}
`,
	})

	out, stop := runModuleProg(t, filepath.Join(dir, "main.chi"), RunOptions{})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "99\n12\n7\n3\n7\n46\n7\n8\n17\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}

	// 23.9: a.Point and b.Point are different types, and matching a.Shape against
	// main's Shape fails with E4024.
	writeFiles(t, dir, map[string]string{
		"bad_match.chi": "import a\n\nunion Shape {\n    Circle(i64)\n}\n\nfn main() {\n    let sh: a.Shape = a.Shape.Circle(1)\n    match sh {\n        Shape.Circle(v) {\n            print(v)\n        }\n    }\n}\n",
	})
	prog, err := LoadProgram(filepath.Join(dir, "bad_match.chi"))
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4024") {
		t.Fatalf("got err=%v, want E4024: a.Shape matched against main's Shape", err)
	}
}

// 24: generic declarations of another module resolve names in their own module,
// keep apart types of the same name from different modules, and report stops in
// the generic module's file.
func TestModulesGenerics(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.chi": `pub struct Tag {
    v: i64
}
`,
		"b.chi": `pub struct Tag {
    lo: i64
    hi: i64
}
`,
		"gen.chi": `let bias: i64 = 100

struct Local {
    n: i64
}

fn helper(x: i64) -> i64 {
    let l = Local{n: bias}
    return x + l.n
}

pub struct Pair[A, B] {
    first: A
    second: B
}

pub union Boxed[T] {
    Empty
    Full(T)
}

pub fn id[T](x: T) -> T {
    let h = helper(1)
    if h == 0 {
        return copy(x)
    }
    return copy(x)
}

pub fn swap[A, B](p: ref Pair[A, B]) -> Pair[B, A] {
    return Pair{first: copy(p.second), second: copy(p.first)}
}

pub fn with_bias[T](x: T, extra: i64) -> i64 {
    let keep = copy(x)
    return helper(extra)
}

pub fn fail_inside[T](x: T, d: i64) -> i64 {
    let keep = copy(x)
    return 1 / d
}

pub fn same[T](x: T, y: T) -> T {
    let keep = copy(y)
    return copy(x)
}
`,
		"main.chi": `import a
import b
import gen

let bias: i64 = 999

fn helper(x: i64) -> i64 {
    return x + bias
}

fn main() {
    let ta: a.Tag = gen.id(a.Tag{v: 11})
    let tb: b.Tag = gen.id(b.Tag{lo: 20, hi: 2})
    let p: gen.Pair[a.Tag, b.Tag] = gen.Pair{first: ta, second: tb}
    let q: gen.Pair[b.Tag, a.Tag] = gen.swap(p)
    let bx: gen.Boxed[a.Tag] = gen.Boxed.Full(a.Tag{v: 33})
    var bv: i64 = 0
    match bx {
        gen.Boxed.Empty {
            bv = 0
        }
        gen.Boxed.Full(t) {
            bv = t.v
        }
    }
    print(q.first.lo + q.first.hi)
    print(q.second.v)
    print(bv)
    print(gen.with_bias(ta, 5))
    print(helper(5))
}
`,
		"stop_gen.chi": "import a\nimport gen\n\nfn main() {\n    print(gen.fail_inside(a.Tag{v: 1}, 0))\n}\n",
		"bad_gen.chi":  "import a\nimport b\nimport gen\n\nfn main() {\n    let t = gen.same(a.Tag{v: 1}, b.Tag{lo: 1, hi: 2})\n    print(t.v)\n}\n",
	})
	t.Chdir(dir)

	out, stop := runModuleProg(t, "main.chi", RunOptions{})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "22\n11\n33\n105\n1004\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}

	// Stop inside generic function body reports gen.chi.
	_, stop = runModuleProg(t, "stop_gen.chi", RunOptions{})
	if stop == nil || stop.Code != "R0102" {
		t.Fatalf("got stop=%+v, want R0102", stop)
	}
	if stop.File != "gen.chi" || stop.Pos != (Pos{Line: 41, Col: 14}) {
		t.Fatalf("got %s:%d:%d, want gen.chi:41:14", stop.File, stop.Pos.Line, stop.Pos.Col)
	}

	// Uses must keep a.Tag and b.Tag apart (same name, different layouts).
	prog, err := LoadProgram("bad_gen.chi")
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4001") {
		t.Fatalf("got err=%v, want E4001: gen.same with a.Tag and b.Tag", err)
	}
}

// 11.2, 11.3, 11.5, 12.5, 23.12: R0401 at a qualified call reports the second
// name and the caller's path within a valid main frame, while a slightly
// smaller valid main frame succeeds; arena and pool stops in another module
// report that module's path and line; constant eval stop in another module
// names that module.
func TestModulesStopLocations(t *testing.T) {
	tmp := t.TempDir()
	writeFiles(t, tmp, map[string]string{
		"pkg/stack.chi": `pub fn big(n: i64) {
    let buf: [1048576]i64 = zeroed()
    if n > 0 {
        big(n - 1)
    }
    let keep = buf[0]
}
`,
		"pkg/r0401_main.chi": `import stack

fn main() {
    let a: [4194304]i32 = zeroed()
    let b: [2097152]i32 = zeroed()
    let keep = a[0] + b[0]
    stack.big(0)
}
`,
		"pkg/r0401_ok_main.chi": `import stack

fn main() {
    let a: [4194304]i32 = zeroed()
    let b: [2097000]i32 = zeroed()
    let keep = a[0] + b[0]
    stack.big(0)
}
`,
		"pkg/mem.chi": `pub fn over_arena() {
    arena a(1073741825) {
    }
}

pub fn full_pool() {
    arena a(4096) {
        var p: Pool[i64] = alloc_pool(mut a, 1)
        let h1 = insert(mut p, 10)
        let h2 = insert(mut p, 20)
    }
}
`,
		"pkg/arena_main.chi": "import mem\n\nfn main() {\n    mem.over_arena()\n}\n",
		"pkg/pool_main.chi":  "import mem\n\nfn main() {\n    mem.full_pool()\n}\n",
		"pkg/badc.chi":       "pub let bad: i8 = 100 + 100\n",
		"pkg/const_main.chi": "import badc\n\nfn main() {\n    print(badc.bad)\n}\n",
	})
	t.Chdir(tmp)

	// R0401 at stack.big(0) on line 7: "    stack.big(0)" -> "big" starts at col 11.
	_, stop := runModuleProg(t, "pkg/r0401_main.chi", RunOptions{})
	if stop == nil || stop.Code != "R0401" {
		t.Fatalf("got stop=%+v, want R0401", stop)
	}
	if stop.File != "pkg/r0401_main.chi" || stop.Pos != (Pos{Line: 7, Col: 11}) {
		t.Fatalf("got %s:%d:%d, want pkg/r0401_main.chi:7:11", stop.File, stop.Pos.Line, stop.Pos.Col)
	}

	// Nearby valid main frame whose cost plus stack.big fits within 64 MiB.
	out, stop := runModuleProg(t, "pkg/r0401_ok_main.chi", RunOptions{})
	if stop != nil || out != "" {
		t.Fatalf("got out=%q, stop=%+v; want empty output and nil stop", out, stop)
	}

	// R0502 in pkg/mem.chi at line 2 col 5 (`arena`).
	_, stop = runModuleProg(t, "pkg/arena_main.chi", RunOptions{})
	if stop == nil || stop.Code != "R0502" {
		t.Fatalf("got stop=%+v, want R0502", stop)
	}
	if stop.File != "pkg/mem.chi" || stop.Pos != (Pos{Line: 2, Col: 5}) {
		t.Fatalf("got %s:%d:%d, want pkg/mem.chi:2:5", stop.File, stop.Pos.Line, stop.Pos.Col)
	}

	// R0506 in pkg/mem.chi at line 10 col 18 (`insert`).
	_, stop = runModuleProg(t, "pkg/pool_main.chi", RunOptions{})
	if stop == nil || stop.Code != "R0506" {
		t.Fatalf("got stop=%+v, want R0506", stop)
	}
	if stop.File != "pkg/mem.chi" || stop.Pos != (Pos{Line: 10, Col: 18}) {
		t.Fatalf("got %s:%d:%d, want pkg/mem.chi:10:18", stop.File, stop.Pos.Line, stop.Pos.Col)
	}

	// Constant eval stop in pkg/badc.chi names pkg/badc.chi:1:23.
	prog, err := LoadProgram("pkg/const_main.chi")
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	_, err = Check(prog)
	if err == nil || !strings.Contains(err.Error(), "pkg/badc.chi:1:23") {
		t.Fatalf("got err=%v, want error naming pkg/badc.chi:1:23", err)
	}
}

// 23.10, 18, 23.14: one external function declared in two modules, replay with
// matching and non-matching multi-module hash, R0601 at second name and R0602.
func TestModulesExternAndReplay(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.chi": "pub extern \"abs\" fn absolute(x: i32) -> i32\n",
		"b.chi": "pub extern \"abs\" fn size_of(n: i32) -> i32\n",
		"main.chi": `import a
import b

fn main() {
    print(a.absolute(-3))
    print(b.size_of(-4))
}
`,
	})
	t.Chdir(dir)

	prog, err := LoadProgram("main.chi")
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	// Without replay, calling a.absolute stops with IsExtern at second name `absolute` (5:13).
	stop := Run(cp, RunOptions{WriteLine: func([]byte) error { return nil }})
	if stop == nil || !stop.IsExtern || stop.File != "main.chi" || stop.Pos != (Pos{Line: 5, Col: 13}) {
		t.Fatalf("got stop=%+v, want IsExtern at main.chi:5:13", stop)
	}

	hash := fmt.Sprintf("%x", RecordProgramHash(prog.Modules))
	recPath := filepath.Join(dir, "ok.rec")
	if err := os.WriteFile(recPath, []byte(fmt.Sprintf("chidoli-record v0.1.0\nprogram %s\ncall abs -3 = 3\ncall abs -4 = 4\n", hash)), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, err := OpenRecord(recPath, nil)
	if err != nil {
		t.Fatalf("OpenRecord: %v", err)
	}
	defer rec.Close()
	rec.SetProgramHash(RecordProgramHash(prog.Modules))
	var out bytes.Buffer
	stop = Run(cp, RunOptions{Replay: rec, WriteLine: func(b []byte) error { out.Write(b); return nil }})
	if stop != nil || out.String() != "3\n4\n" {
		t.Fatalf("got out=%q stop=%+v, want 3\\n4\\n", out.String(), stop)
	}

	// Mismatched second call with matching hash: R0601 at `size_of` (6:13), no "not the one" note.
	badCallPath := filepath.Join(dir, "bad_call.rec")
	if err := os.WriteFile(badCallPath, []byte(fmt.Sprintf("chidoli-record v0.1.0\nprogram %s\ncall abs -3 = 3\ncall abs -9 = 9\n", hash)), 0o644); err != nil {
		t.Fatal(err)
	}
	rec2, err := OpenRecord(badCallPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rec2.Close()
	rec2.SetProgramHash(RecordProgramHash(prog.Modules))
	stop = Run(cp, RunOptions{Replay: rec2, WriteLine: func([]byte) error { return nil }})
	if stop == nil || stop.Code != "R0601" || stop.File != "main.chi" || stop.Pos != (Pos{Line: 6, Col: 13}) {
		t.Fatalf("got stop=%+v, want R0601 at main.chi:6:13", stop)
	}
	if strings.Contains(stop.Msg, "not the one") {
		t.Fatalf("matching hash should not mention other program: %q", stop.Msg)
	}

	// Changing imported module b.chi changes the program hash -> R0601 mentions other program.
	writeFiles(t, dir, map[string]string{
		"b.chi": "// changed\npub extern \"abs\" fn size_of(n: i32) -> i32\n",
	})
	prog2, err := LoadProgram("main.chi")
	if err != nil {
		t.Fatal(err)
	}
	cp2, err := Check(prog2)
	if err != nil {
		t.Fatal(err)
	}
	rec3, err := OpenRecord(badCallPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rec3.Close()
	rec3.SetProgramHash(RecordProgramHash(prog2.Modules))
	stop = Run(cp2, RunOptions{Replay: rec3, WriteLine: func([]byte) error { return nil }})
	if stop == nil || stop.Code != "R0601" || !strings.Contains(stop.Msg, "not the one") {
		t.Fatalf("got stop=%+v, want R0601 mentioning other program", stop)
	}
}

// 23.4, 23.9, 24: every type, constant, signature and body resolves names in the
// module that declares it, also when another module is the first to need it. The
// modules declare the same names with other contents (tail has no Node), so that
// a name looked up in the wrong module changes the output or fails the check.
func TestModulesResolveWhereDeclared(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.chi": `pub let size: i64 = 2
pub type Id = distinct i32
pub struct Inner {
    v: i64
    w: i64
}
pub struct Outer {
    inner: Inner
    data: [size]i64
}
pub union Wrap {
    Full(Inner)
    Empty
}
pub struct Node {
    v: i64
    next: Option[Handle[Node]]
}
pub struct Box[X] {
    item: X
    inner: Inner
}
pub union Maybe[X] {
    Both(Box[X])
    Only(Inner)
}
pub struct T {
    t: i64
}
pub fn value() -> i64 {
    return 7
}
pub fn pick[X](x: X) -> i64 {
    let keep = copy(x)
    return value() + size
}
pub fn mix[X](x: X, i: Inner) -> i64 {
    let keep = copy(x)
    return i.v + i.w
}
pub fn boxed[X](x: X) -> Box[X] {
    return Box{item: copy(x), inner: Inner{v: 5, w: 6}}
}
pub fn twice[X](x: X) -> X {
    let keep = copy(x)
    return copy(keep)
}
`,
		// The last module in program order: the current module after the loops.
		"tail.chi": `pub let size: i64 = 5
pub type Id = distinct i64
pub struct Inner {
    z: bool
}
pub struct Box[T] {
    z: bool
    item: T
}
pub union Maybe[T] {
    Nothing
    Just(T)
}
pub fn value() -> i64 {
    return 70
}
pub fn pick[T](x: T) -> i64 {
    let keep = copy(x)
    return value() + size
}
`,
		"main.chi": `import lib
import tail

let size: i64 = 3
type Id = distinct i64
struct Inner {
    a: i32
}
struct Node {
    a: i32
}
union Wrap {
    Full(i64)
    Empty
}
struct Box[T] {
    a: i64
    item: T
}
struct Holder {
    outer: lib.Outer
    wrap: lib.Wrap
    node: lib.Node
}

fn value() -> i64 {
    return 700
}

fn wrapped[X](x: X, w: lib.Wrap) -> i64 {
    let keep = copy(x)
    let again: lib.Wrap = lib.Wrap.Full(lib.Inner{v: lib.size, w: 40})
    var sum: i64 = 0
    match w {
        lib.Wrap.Full(i) {
            sum += i.v
        }
        lib.Wrap.Empty {
            sum += 1000
        }
    }
    match again {
        lib.Wrap.Full(i) {
            sum += i.v + i.w
        }
        lib.Wrap.Empty {
            sum += 1000
        }
    }
    return sum
}

fn qualified[T](x: lib.T, y: T) -> i64 {
    let keep = copy(y)
    return x.t
}

fn main() {
    let h = Holder{outer: lib.Outer{inner: lib.Inner{v: 1, w: 2}, data: [3, 4]}, wrap: lib.Wrap.Full(lib.Inner{v: 8, w: 9}), node: lib.Node{v: 12, next: None}}
    print(h.outer.inner.w + h.outer.data[1])
    print(wrapped(true, h.wrap))

    arena world(512) {
        var pool: Pool[lib.Node] = alloc_pool(mut world, 4)
        let first = insert(mut pool, h.node)
        let second = insert(mut pool, lib.Node{v: 13, next: Some(first)})
        match get(pool, second) {
            Some(n) {
                match n.next {
                    Some(p) {
                        match get(pool, p) {
                            Some(m) {
                                print(m.v + n.v)
                            }
                            None {
                                print(-1)
                            }
                        }
                    }
                    None {
                        print(-2)
                    }
                }
            }
            None {
                print(-3)
            }
        }
    }

    print(lib.pick(true))
    print(tail.pick(true))
    print(lib.mix(1.5, lib.Inner{v: 20, w: 3}))
    print(qualified(lib.T{t: 31}, true))

    let lb: lib.Box[Inner] = lib.boxed(Inner{a: 41})
    let tb: tail.Box[Inner] = tail.Box{z: true, item: Inner{a: 42}}
    let mb: Box[Inner] = Box{a: 1, item: Inner{a: 43}}
    let ob: lib.Box[lib.Inner] = lib.boxed(lib.Inner{v: 44, w: 45})
    print(i64(lb.item.a) + lb.inner.w)
    print(tb.item.a)
    print(mb.item.a)
    print(ob.item.w)

    let my: lib.Maybe[Inner] = lib.Maybe.Both(lb)
    let ty: tail.Maybe[Inner] = tail.Maybe.Just(Inner{a: 52})
    match my {
        lib.Maybe.Both(b) {
            print(i64(b.item.a) + b.inner.v)
        }
        lib.Maybe.Only(i) {
            print(i.v)
        }
    }
    match ty {
        tail.Maybe.Nothing {
            print(-4)
        }
        tail.Maybe.Just(i) {
            print(i.a)
        }
    }

    let small: lib.Id = lib.twice(lib.Id(61))
    let large: tail.Id = lib.twice(tail.Id(5000000000))
    print(i32(small))
    print(i64(large))
}
`,
	})
	out, stop := runModuleProg(t, filepath.Join(dir, "main.chi"), RunOptions{})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "6\n50\n25\n9\n75\n23\n31\n47\n42\n43\n45\n46\n52\n61\n5000000000\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

// 23.3: a program has at most 1,024 modules, the main module included.
func TestModulesLimit(t *testing.T) {
	for _, tc := range []struct {
		imports int
		ok      bool
	}{{1023, true}, {1024, false}} {
		dir := t.TempDir()
		files := make(map[string]string, tc.imports+1)
		var main strings.Builder
		for i := 0; i < tc.imports; i++ {
			fmt.Fprintf(&main, "import m%d\n", i)
			files[fmt.Sprintf("m%d.chi", i)] = "pub let one: i64 = 1\n"
		}
		main.WriteString("\nfn main() {\n    print(m0.one)\n}\n")
		files["main.chi"] = main.String()
		writeFiles(t, dir, files)
		_, err := LoadProgram(filepath.Join(dir, "main.chi"))
		var le *LoadError
		if tc.ok && err != nil {
			t.Fatalf("%d imports: %v", tc.imports, err)
		}
		if !tc.ok && (!errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E9001")) {
			t.Fatalf("%d imports: got err=%v, want E9001", tc.imports, err)
		}
	}
}

// 23.12: a stop in a deferred call names the module of the called function, and
// a stop after a call has returned names the caller's module again.
func TestModulesStopAfterCall(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.chi":   "pub fn div(d: i64) {\n    print(10 / d)\n}\n",
		"defer.chi": "import lib\n\nfn main() {\n    defer lib.div(0)\n    print(1)\n}\n",
		"after.chi": "import lib\n\nfn main() {\n    lib.div(5)\n    let xs = [0]\n    print(1 / xs[0])\n}\n",
	})
	t.Chdir(dir)
	for _, tc := range []struct {
		main, out, file string
		pos             Pos
	}{
		{"defer.chi", "1\n", "lib.chi", Pos{Line: 2, Col: 14}},
		{"after.chi", "2\n", "after.chi", Pos{Line: 6, Col: 13}},
	} {
		out, stop := runModuleProg(t, tc.main, RunOptions{})
		if stop == nil || stop.Code != "R0102" || stop.File != tc.file || stop.Pos != tc.pos || out != tc.out {
			t.Errorf("%s: got out=%q stop=%+v, want %q and R0102 at %s:%+v", tc.main, out, stop, tc.out, tc.file, tc.pos)
		}
	}
}
