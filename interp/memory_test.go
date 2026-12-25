package interp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNestedGlobalArrayLiteralMemory checks 6.9 and 12.6 (D1-2): nested global
// array literals write directly into the outer buffer instead of allocating a
// full copy at every nesting level.
func TestNestedGlobalArrayLiteralMemory(t *testing.T) {
	var b strings.Builder
	b.WriteString("let base: [262144]i64 = zeroed()\nlet g = ")
	for range 24 {
		b.WriteByte('[')
	}
	b.WriteString("base")
	for range 24 {
		b.WriteByte(']')
	}
	b.WriteString("\nfn main() {\n    print(g")
	for range 25 {
		b.WriteString("[0]")
	}
	b.WriteString(")\n}\n")

	tokens, err := Lex([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := Parse(tokens)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m1)
	cp, err := Check(prog)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m2)
	gotBytes := m2.TotalAlloc - m1.TotalAlloc
	const maxBytes = 25 << 20 // new ~10 MiB, old ~56 MiB
	if gotBytes > maxBytes {
		t.Fatalf("Check allocated %d bytes, want <= %d", gotBytes, maxBytes)
	}
	if out := runCheckedOutput(t, cp); out != "0\n" {
		t.Fatalf("output = %q, want %q", out, "0\n")
	}
}

// TestHandleTypeClearsElemKey checks 5.9 and 24.2 (D1-3): once a deferred
// Handle[T] resolves its element type, it drops its elemKey spelling.
func TestHandleTypeClearsElemKey(t *testing.T) {
	t.Parallel()
	src := "struct Node {\n    next: Handle[Node]\n}\n\nstruct Box[T] {\n    val: T\n    next: Handle[Box[T]]\n}\n\nfn main() {\n    let n: Node = zeroed()\n    let b: Box[i64] = zeroed()\n    let hx = n.next\n    let hy = b.next\n}\n"
	tokens, err := Lex([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := Parse(tokens)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, st := range cp.Main.Body.Stmts {
		ld, ok := st.(*LetDecl)
		if !ok || (ld.Name != "n" && ld.Name != "b") {
			continue
		}
		for _, f := range ld.ResolvedType.Fields {
			if f.Type.Kind == TyHandle {
				checked++
				if f.Type.Elem == nil {
					t.Fatalf("%s.%s has nil Elem after Check", ld.Name, f.Name)
				}
				if f.Type.elemKey != "" {
					t.Fatalf("%s.%s kept elemKey=%q after resolution", ld.Name, f.Name, f.Type.elemKey)
				}
			}
		}
	}
	if checked != 2 {
		t.Fatalf("checked %d handle fields, want 2", checked)
	}
}

// TestLoadModuleAvoidsFullDirRead checks 23.2 (D1-4): loading a module does not
// read the whole directory when not needed, while preserving exact case checks.
func TestLoadModuleAvoidsFullDirRead(t *testing.T) {
	dir := t.TempDir()
	for i := range 4000 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f_%04d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mainPath := filepath.Join(dir, "main.chi")
	if err := os.WriteFile(mainPath, []byte("import missing\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m1)
	_, err := LoadProgram(mainPath)
	runtime.ReadMemStats(&m2)
	var le *LoadError
	if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3008") {
		t.Fatalf("got err=%v, want E3008 LoadError", err)
	}
	gotBytes := m2.TotalAlloc - m1.TotalAlloc
	const maxBytes = 100 << 10 // new ~5 KiB, old ~790 KiB
	if gotBytes > maxBytes {
		t.Fatalf("LoadProgram allocated %d bytes, want <= %d", gotBytes, maxBytes)
	}

	// A module that exists is found without the directory as well, where the
	// file system tells its case apart.
	if err := os.WriteFile(filepath.Join(dir, "found.chi"), []byte("pub let v: i64 = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "found.CHI")); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(mainPath, []byte("import found\nfn main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		_, err := LoadProgram(mainPath)
		runtime.ReadMemStats(&m2)
		if err != nil {
			t.Fatal(err)
		}
		if gotBytes := m2.TotalAlloc - m1.TotalAlloc; gotBytes > maxBytes {
			t.Fatalf("existing module: LoadProgram allocated %d bytes, want <= %d", gotBytes, maxBytes)
		}
	}

	// A name that no file can have is a missing module (23.2).
	long := strings.Repeat("a", 253)
	if err := os.WriteFile(mainPath, []byte("import "+long+"\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadProgram(mainPath)
	if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3008") {
		t.Fatalf("long name: got err=%v, want E3008 LoadError", err)
	}

	// Exact case check must still reject Score.chi for `import score`.
	if err := os.WriteFile(filepath.Join(dir, "Score.chi"), []byte("pub let v: i64 = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte("import score\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadProgram(mainPath)
	if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3008") {
		t.Fatalf("case mismatch: got err=%v, want E3008 LoadError", err)
	}

	// It must also reject it after a module with the right case.
	if err := os.WriteFile(mainPath, []byte("import found\nimport score\nfn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadProgram(mainPath)
	if !errors.As(err, &le) || le.IsUsage || !strings.Contains(le.Msg, "E3008") || !strings.Contains(le.Msg, "score") {
		t.Fatalf("second module: got err=%v, want E3008 LoadError", err)
	}
}

// TestLoadUnreadableDirectory checks 23.2: a directory that cannot be read is
// a usage error, whether or not it holds the module.
func TestLoadUnreadableDirectory(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	dir := t.TempDir()
	for name, src := range map[string]string{"main.chi": "import score\nfn main() {}\n", "gone.chi": "import missing\nfn main() {}\n", "alone.chi": "fn main() {}\n", "score.chi": "pub let v: i64 = 1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	for _, name := range []string{"main.chi", "gone.chi"} {
		_, err := LoadProgram(filepath.Join(dir, name))
		var le *LoadError
		if !errors.As(err, &le) || !le.IsUsage {
			t.Fatalf("%s: got err=%v, want a usage error", name, err)
		}
	}
	if _, err := LoadProgram(filepath.Join(dir, "alone.chi")); err != nil {
		t.Fatalf("no import: got err=%v", err)
	}
}

// TestCheckRecordNoValueAllocs checks 18.4 (D3-5): checking a record does not
// allocate per boolean, float or integer value.
func TestCheckRecordNoValueAllocs(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("chidoli-record v0.0.7\nprogram " + strings.Repeat("0", 64) + "\n")
	for range 10000 {
		buf.WriteString("call f true false 0x3f800000 0x3ff0000000000000 -42 18446744073709551615 #7 none = nan\n")
	}
	data := buf.Bytes()
	allocs := testing.AllocsPerRun(5, func() {
		if _, err := checkRecord(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	})
	const maxAllocs = 100 // new ~6, old ~400,000
	if allocs > maxAllocs {
		t.Fatalf("checkRecord did %.0f allocs/run, want <= %d", allocs, maxAllocs)
	}
	// Verify invalid forms are still rejected.
	for _, bad := range []string{"0x7fc00000", "0x3F800000", "0x7ff8000000000000", "-0", "#0", "#9223372036854775808", "18446744073709551616", "-9223372036854775809"} {
		rec := "chidoli-record v0.0.7\nprogram " + strings.Repeat("0", 64) + "\ncall f " + bad + " =\n"
		if _, err := checkRecord(strings.NewReader(rec)); err == nil {
			t.Fatalf("checkRecord accepted invalid value %q", bad)
		}
	}
}

// TestGenericInferCachesByArgTypes checks 24.4 (R-D1): repeated calls to a
// generic function with seen argument types reuse cached inference instead of
// re-walking the formal type.
func TestGenericInferCachesByArgTypes(t *testing.T) {
	t.Parallel()
	deepT := nestedResultType(8, "T")
	deepI32 := nestedResultType(8, "i32")
	deepI64 := nestedResultType(8, "i64")
	mkProg := func(calls int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "fn take[T](data: ref %s, y: T) -> i64 {\n    return 1\n}\n\nfn main() {\n    let x: %s = zeroed()\n    let z: %s = zeroed()\n    var acc: i64 = 0\n", deepT, deepI32, deepI64)
		for range calls {
			b.WriteString("    acc += take(x, 1)\n    acc += take(z, 2)\n")
		}
		b.WriteString("    print(acc)\n}\n")
		return b.String()
	}

	_, stats10 := checkSrcWithStats(t, mkProg(10))
	cp200, stats200 := checkSrcWithStats(t, mkProg(200))
	if stats200.unifyVisits != stats10.unifyVisits {
		t.Fatalf("unifyVisits grew with calls: 10 pairs = %d, 200 pairs = %d", stats10.unifyVisits, stats200.unifyVisits)
	}
	if out := runCheckedOutput(t, cp200); out != "400\n" {
		t.Fatalf("output = %q, want %q", out, "400\n")
	}

	// Mismatched open/concrete argument must still fail with E4001.
	bad := fmt.Sprintf("fn take[T](data: ref %s, y: T) -> i64 {\n    return 1\n}\n\nfn main() {\n    let x: %s = zeroed()\n    let a = take(x, 1)\n    let b = take(x, true)\n}\n", deepT, deepI32)
	tokens, err := Lex([]byte(bad))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := Parse(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4001") {
		t.Fatalf("got err=%v, want E4001", err)
	}
}

// TestNestedLiteralOffsets checks 6.9 and 12.6: the parts of a nested literal
// that are written in place land where the layout puts them, in order.
func TestNestedLiteralOffsets(t *testing.T) {
	t.Parallel()
	cp, _ := checkSrcWithStats(t, `struct In {
    a: u8
    b: i64
}

struct Out {
    c: u8
    ins: [2]In
    d: i32
}

fn next(n: mut i64) -> i64 {
    n += 1
    return n
}

fn main() {
    var n: i64 = 0
    let xs = [
        Out{c: 1, ins: [In{a: 2, b: next(mut n)}, (In{a: 3, b: next(mut n) * 10})], d: 4},
        Out{c: 5, ins: ([In{a: 6, b: next(mut n) * 100}, In{a: 7, b: next(mut n) * 1000}]), d: 8},
    ]
    for i in 0..2 {
        print(xs[i].c)
        print(xs[i].d)
        for j in 0..2 {
            print(xs[i].ins[j].a)
            print(xs[i].ins[j].b)
        }
    }
}
`)
	if out, want := runCheckedOutput(t, cp), "1\n4\n2\n1\n3\n20\n5\n8\n6\n300\n7\n4000\n"; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

// TestCachedInferenceBindings checks 24.4: what a seen argument type settles
// is given to the right type parameters and still compared with the ones that
// an earlier argument settled.
func TestCachedInferenceBindings(t *testing.T) {
	t.Parallel()
	const head = `struct Pair[A, B] {
    a: A
    b: B
}

fn second[A, B](p: Pair[A, B]) -> B {
    return p.b
}

fn f[A, B](a: A, p: Pair[A, B]) -> B {
    return p.b
}

fn main() {
    let p: Pair[i32, f64] = Pair{a: 1, b: 2.5}
    let i: i32 = 7
    let x = second(p)
    let y = second(p)
    let v = f(i, p)
    let w = f(i, p)
`
	cp, _ := checkSrcWithStats(t, head+"    print(x + y + v + w)\n}\n")
	if out := runCheckedOutput(t, cp); out != "10\n" {
		t.Fatalf("output = %q, want 10", out)
	}
	// The type of j is known, so it settles A before p is typed.
	for _, bad := range []string{"let z = f(true, p)", "let j: i64 = 7\n    let z = f(j, p)"} {
		tokens, err := Lex([]byte(head + "    " + bad + "\n}\n"))
		if err != nil {
			t.Fatal(err)
		}
		prog, err := Parse(tokens)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4001: argument type mismatch") {
			t.Fatalf("%s: got err=%v, want E4001", bad, err)
		}
	}
}
