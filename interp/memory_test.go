package interp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"unsafe"
	"weak"
)

func useStandardGC(t *testing.T) {
	t.Helper()
	prev := debug.SetGCPercent(100)
	t.Cleanup(func() {
		debug.SetGCPercent(prev)
	})
}

// TestNestedGlobalArrayLiteralMemory checks 6.9 and 12.6 (D1-2): nested global
// array literals write directly into the outer buffer instead of allocating a
// full copy at every nesting level.
func TestNestedGlobalArrayLiteralMemory(t *testing.T) {
	var b strings.Builder
	b.WriteString("let base: [262144]i64 = zeroed()\nlet g = ")
	for range 24 {
		b.WriteByte('[')
	}
	b.WriteString("copy(base)")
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
	buf.WriteString("chidoli-record v0.1.0\nprogram " + strings.Repeat("0", 64) + "\n")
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
		rec := "chidoli-record v0.1.0\nprogram " + strings.Repeat("0", 64) + "\ncall f " + bad + " =\n"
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
	if stats10.unifyVisits == 0 {
		t.Fatalf("unifyVisits = 0, want > 0")
	}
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
    return copy(p.b)
}

fn f[A, B](a: A, p: Pair[A, B]) -> B {
    return copy(p.b)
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

type weakTestItem struct {
	id  int
	pad [4]int64 // >= 16 bytes so it does not share a tiny-allocator block
}

//go:noinline
func appendWeakDead(s []weak.Pointer[weakTestItem], id int) []weak.Pointer[weakTestItem] {
	return appendWeak(s, &weakTestItem{id: id})
}

// TestAppendWeak checks that appendWeak keeps every live entry, drops
// collected entries, and grows to twice the live length when compaction leaves
// the slice more than half full so appends stay amortized.
func TestAppendWeak(t *testing.T) {
	useStandardGC(t)

	t.Run("grows_when_more_than_half_live", func(t *testing.T) {
		const n = 16
		s := make([]weak.Pointer[weakTestItem], 0, n)
		keep := make([]*weakTestItem, 0, n)
		for i := range n - 1 {
			x := &weakTestItem{id: i}
			keep = append(keep, x)
			s = appendWeak(s, x)
		}
		s = appendWeakDead(s, 999)
		if len(s) != n || cap(s) != n {
			t.Fatalf("before GC: len=%d cap=%d, want %d/%d", len(s), cap(s), n, n)
		}
		runtime.GC()
		runtime.GC()

		extra := &weakTestItem{id: n}
		keep = append(keep, extra)
		s = appendWeak(s, extra)
		wantCap := 2 * (n - 1)
		if len(s) != n {
			t.Fatalf("after appendWeak: len=%d, want %d", len(s), n)
		}
		if cap(s) != wantCap {
			t.Fatalf("after appendWeak: cap=%d, want %d", cap(s), wantCap)
		}
		for i, want := range keep {
			if got := s[i].Value(); got != want {
				t.Fatalf("entry %d after growth = %v, want %v", i, got, want)
			}
		}
		runtime.KeepAlive(keep)
	})

	t.Run("keeps_live_and_drops_dead", func(t *testing.T) {
		const capN = 16
		s := make([]weak.Pointer[weakTestItem], 0, capN)
		keep := make([]*weakTestItem, 0, 8)
		for i := range capN {
			if i%3 == 0 {
				x := &weakTestItem{id: i}
				keep = append(keep, x)
				s = appendWeak(s, x)
			} else {
				s = appendWeakDead(s, 1000+i)
			}
		}
		runtime.GC()
		runtime.GC()

		extra := &weakTestItem{id: 99}
		keep = append(keep, extra)
		s = appendWeak(s, extra)

		if len(s) != len(keep) {
			t.Fatalf("len(s) = %d, want %d (live entries only)", len(s), len(keep))
		}
		if cap(s) != capN {
			t.Fatalf("cap(s) = %d, want %d (compacted in place when <= half full)", cap(s), capN)
		}
		seen := make(map[*weakTestItem]bool, len(keep))
		for _, wp := range s {
			v := wp.Value()
			if v == nil {
				t.Fatalf("dead entry remained after compaction")
			}
			seen[v] = true
		}
		for _, want := range keep {
			if !seen[want] {
				t.Fatalf("live entry %d was dropped", want.id)
			}
		}
		runtime.KeepAlive(keep)
	})
}

// TestSmallArenaPoolsAndMapsReleasedOnClose checks 7.9, 10.10 and 25.2 (D2-3):
// maps and pools of fewer than 256 places release their tables when their arena
// closes, even while the enclosing function stays on the stack, while handles
// and slices of closed arenas keep their exact error/stale behavior.
func TestSmallArenaPoolsAndMapsReleasedOnClose(t *testing.T) {
	useStandardGC(t)

	// Run 1: small pools (capacity 200) across 10,000 nested frames.
	t.Run("pools", func(t *testing.T) {
		src := `fn rec(n: i64) {
    if n == 0 {
        print(0)
        return
    }
    arena a(8192) {
        var p: Pool[i64] = alloc_pool(mut a, 200)
        for i in 0..160 {
            let h = insert(mut p, i)
        }
    }
    rec(n - 1)
}

fn main() {
    rec(10000)
}
`
		cp := mustCheck(t, src)
		runtime.GC()
		runtime.GC()
		var before, atLeaf runtime.MemStats
		runtime.ReadMemStats(&before)
		var out strings.Builder
		sawLeaf := false
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				sawLeaf = true
				runtime.GC()
				runtime.GC()
				runtime.ReadMemStats(&atLeaf)
				return nil
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if !sawLeaf {
			t.Fatalf("leaf WriteLine callback did not run")
		}
		if out.String() != "0\n" {
			t.Fatalf("output = %q, want %q", out.String(), "0\n")
		}
		var delta uint64
		if atLeaf.HeapAlloc > before.HeapAlloc {
			delta = atLeaf.HeapAlloc - before.HeapAlloc
		}
		t.Logf("small pools retained %d bytes", delta)
		const maxRetained = 15 << 20 // new ~5 MiB, old ~40 MiB
		if delta > maxRetained {
			t.Fatalf("closed arenas retained %d bytes for pools, want <= %d", delta, maxRetained)
		}
	})

	// Run 2: very small maps (capacity 8) across 5,000 nested frames (8 maps
	// per frame = 40,000 maps) so any tracking threshold above 8 shows.
	t.Run("maps_cap8", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("fn rec(n: i64) {\n    if n == 0 {\n        print(0)\n        return\n    }\n    arena a(8192) {\n")
		for k := range 8 {
			fmt.Fprintf(&b, "        var m%d: Map[i64, i64] = alloc_map(mut a, 8)\n", k)
			fmt.Fprintf(&b, "        for i in 0..6 {\n            let old = put(mut m%d, i, i * 2)\n        }\n", k)
		}
		b.WriteString("    }\n    rec(n - 1)\n}\n\nfn main() {\n    rec(5000)\n}\n")

		cp := mustCheck(t, b.String())
		runtime.GC()
		runtime.GC()
		var before, atLeaf runtime.MemStats
		runtime.ReadMemStats(&before)
		var out strings.Builder
		sawLeaf := false
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				sawLeaf = true
				runtime.GC()
				runtime.GC()
				runtime.ReadMemStats(&atLeaf)
				return nil
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if !sawLeaf {
			t.Fatalf("leaf WriteLine callback did not run")
		}
		if out.String() != "0\n" {
			t.Fatalf("output = %q, want %q", out.String(), "0\n")
		}
		var delta uint64
		if atLeaf.HeapAlloc > before.HeapAlloc {
			delta = atLeaf.HeapAlloc - before.HeapAlloc
		}
		t.Logf("small maps (cap 8) retained %d bytes", delta)
		const maxRetained = 15 << 20 // new ~10 MiB, old ~21+ MiB
		if delta > maxRetained {
			t.Fatalf("closed arenas retained %d bytes for cap-8 maps, want <= %d", delta, maxRetained)
		}
	})

	// Loop opening and closing an arena with a small map and a small pool,
	// plus a handle from a closed arena used on a new pool in another arena.
	loopSrc := `fn main() {
    var stale: Handle[i64] = zeroed()
    var sum: i64 = 0
    for iter in 0..50 {
        arena a(8192) {
            var m: Map[i64, i64] = alloc_map(mut a, 32)
            var p: Pool[i64] = alloc_pool(mut a, 32)
            let h = insert(mut p, iter + 100)
            let old = put(mut m, iter, iter * 10)
            if iter == 0 {
                stale = h
            } else {
                match get(p, stale) {
                    Some(v) {
                        sum = sum + 1000000
                    }
                    None {}
                }
            }
            match get(m, iter) {
                Some(v) {
                    sum = sum + v
                }
                None {}
            }
            match get(p, h) {
                Some(v) {
                    sum = sum + v
                }
                None {}
            }
        }
    }
    print(sum)
}
`
	// sum = sum_{i=0..49} (10*i + i + 100) = 11*1225 + 5000 = 18475
	if out := runCheckedOutput(t, mustCheck(t, loopSrc)); out != "18475\n" {
		t.Fatalf("loop output = %q, want %q", out, "18475\n")
	}

	// Closing an arena clears every table on its pools and maps (both scalar
	// and handle indexes, plus freeStack) and accessing them after close still
	// stops with "access through closed arena".
	ev := &evaluator{
		allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
		freeArenaMem:  func([]byte) {},
	}
	ar := &arenaObj{capacity: 8192}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 8192)}
	ev.openArenas = append(ev.openArenas, ar)
	p := ev.allocPool(ar, 16, TypeI64, Pos{})
	m := ev.allocMap(ar, 16, TypeI64, TypeI64, Pos{})
	mh := ev.allocMap(ar, 16, NewHandleType(TypeI64), TypeI64, Pos{})
	optI64 := NewOptionType(TypeI64)
	h1 := p.insert(Value{u: 7}, Pos{})
	h2 := p.insert(Value{u: 8}, Pos{})
	_ = p.remove(h1, optI64)
	_ = m.put(Value{u: 1}, Value{u: 2}, optI64, Pos{})
	_ = mh.put(h2, Value{u: 3}, optI64, Pos{})
	if len(p.slots) == 0 || len(p.rowToSlot) == 0 || len(p.freeStack) == 0 {
		t.Fatalf("pool tables not filled before close: slots=%d rowToSlot=%d freeStack=%d", len(p.slots), len(p.rowToSlot), len(p.freeStack))
	}
	if len(m.indexScalar) == 0 || len(mh.indexHandle) == 0 {
		t.Fatalf("map indexes not filled before close: scalar=%d handle=%d", len(m.indexScalar), len(mh.indexHandle))
	}
	sv := p.rowsSlice()
	ev.closeLastArena()
	if p.slots != nil || p.rowToSlot != nil || p.freeStack != nil {
		t.Fatalf("pool tables not nil after close: slots=%v rowToSlot=%v freeStack=%v", p.slots, p.rowToSlot, p.freeStack)
	}
	if m.indexScalar != nil || m.indexHandle != nil {
		t.Fatalf("scalar map indexes not nil after close: scalar=%v handle=%v", m.indexScalar, m.indexHandle)
	}
	if mh.indexScalar != nil || mh.indexHandle != nil {
		t.Fatalf("handle map indexes not nil after close: scalar=%v handle=%v", mh.indexScalar, mh.indexHandle)
	}
	if ar.pools != nil || ar.maps != nil {
		t.Fatalf("arena tracking slices not nil after close")
	}
	expectInternal(t, "small_pool_closed", "access through closed arena", func() {
		checkPool(p)
	})
	expectInternal(t, "small_map_closed", "access through closed arena", func() {
		checkMap(m)
	})
	expectInternal(t, "small_handle_map_closed", "access through closed arena", func() {
		checkMap(mh)
	})
	expectInternal(t, "small_slice_closed", "access through closed arena", func() {
		checkRef(TySlice, sv)
	})
}

// TestSmallLocalCompositesFrameStorage checks 5.4, 5.9 and 12.6 (D3-3): small
// local arrays and structs share one frame block instead of allocating a
// separate buffer and header each, while keeping borrows, slices and recursion
// isolated and valid.
func TestSmallLocalCompositesFrameStorage(t *testing.T) {
	useStandardGC(t)

	var b strings.Builder
	b.WriteString("struct Pair {\n    a: i32\n    b: i32\n}\n\nfn rec(n: i64) -> i64 {\n    if n == 0 {\n        print(0)\n        return 0\n    }\n")
	for i := range 256 {
		fmt.Fprintf(&b, "    let p%d: Pair = Pair{a: i32(n), b: %d}\n", i, i)
		fmt.Fprintf(&b, "    let a%d: [2]i32 = [i32(n), %d]\n", i, i)
	}
	b.WriteString("    return rec(n - 1) + i64(p0.a) + i64(a255[1])\n}\n\nfn main() {\n    let r = rec(1000)\n    print(r)\n}\n")

	cp := mustCheck(t, b.String())
	runtime.GC()
	runtime.GC()
	var before, atLeaf runtime.MemStats
	runtime.ReadMemStats(&before)
	var out strings.Builder
	sawLeaf := false
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(line []byte) error {
			out.Write(line)
			if !sawLeaf {
				sawLeaf = true
				runtime.GC()
				runtime.GC()
				runtime.ReadMemStats(&atLeaf)
			}
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if !sawLeaf {
		t.Fatalf("leaf WriteLine callback did not run")
	}
	// sum_{n=1..1000} (n + 255) = 500500 + 255000 = 755500
	if out.String() != "0\n755500\n" {
		t.Fatalf("output = %q, want %q", out.String(), "0\n755500\n")
	}
	var delta uint64
	if atLeaf.HeapAlloc > before.HeapAlloc {
		delta = atLeaf.HeapAlloc - before.HeapAlloc
	}
	t.Logf("small local composites retained %d bytes", delta)
	const maxRetained = 15 << 20 // new ~5 MiB, old ~60 MiB
	if delta > maxRetained {
		t.Fatalf("small local composites retained %d bytes, want <= %d", delta, maxRetained)
	}

	// Slice of a local array held while other locals are made, plus recursion
	// with local arrays lent down (verifying frames never share locals).
	borrowSrc := `struct Box {
    lo: i64
    hi: i64
}

fn fill_and_check(dst: mut []i64, tag: i64) -> i64 {
    let b0 = Box{lo: tag, hi: tag + 1}
    let b1 = Box{lo: tag + 2, hi: tag + 3}
    var tmp: [4]i64 = [b0.lo, b0.hi, b1.lo, b1.hi]
    var sum: i64 = 0
    for i in 0..dst.len {
        dst[i] = dst[i] + tmp[i]
        sum = sum + dst[i]
    }
    return sum
}

fn recurse_lend(depth: i64, parent: ref []i64) -> i64 {
    var local: [4]i64 = [depth, depth * 2, depth * 3, depth * 4]
    var check: i64 = 0
    for i in 0..parent.len {
        check = check + parent[i]
    }
    if depth == 0 {
        return check
    }
    let below = recurse_lend(depth - 1, local)
    // Verify our own local was untouched by the recursive call.
    assert(local[0] == depth)
    assert(local[3] == depth * 4)
    return check + below
}

fn main() {
    var a: [4]i64 = [10, 20, 30, 40]
    let guard = Box{lo: 777, hi: 888}
    let s = fill_and_check(mut a, 1)
    assert(guard.lo == 777)
    assert(guard.hi == 888)
    assert(a[0] == 11)
    assert(a[3] == 44)
    let r = recurse_lend(10, a)
    print(s)
    print(r)
}
`
	// s = (10+1)+(20+2)+(30+3)+(40+4) = 110
	// r = 110 + sum_{d=1..10} (d + 2d + 3d + 4d) = 110 + 10*55 = 660
	if out := runCheckedOutput(t, mustCheck(t, borrowSrc)); out != "110\n660\n" {
		t.Fatalf("borrow/recursion output = %q, want %q", out, "110\n660\n")
	}
}

// TestPoolStructBorrowVisitsFieldsOnce checks 12.6, 20.2 and 20.4 (D2-4):
// borrowing a struct with pools visits its pool fields once (not once per
// check/conflict/add pass), while preserving every borrow conflict check.
func TestPoolStructBorrowVisitsFieldsOnce(t *testing.T) {
	t.Parallel()
	const numPools = 32
	const numScalars = 32
	var b strings.Builder
	b.WriteString("struct World {\n")
	for i := range numPools {
		fmt.Fprintf(&b, "    p%d: Pool[i64]\n", i)
	}
	for i := range numScalars {
		fmt.Fprintf(&b, "    x%d: i64\n", i)
	}
	b.WriteString("}\n\nfn read_world(w: ref World) -> i64 {\n    return w.x0\n}\n\n")
	b.WriteString("fn edit_world(w: mut World) {\n    w.x0 = w.x0 + 1\n}\n\n")
	b.WriteString("fn read_twice(a: ref World, b: ref World) -> i64 {\n    return a.x0 + b.x0\n}\n\n")
	b.WriteString("fn main() {\n    arena a(65536) {\n        var w = World{\n")
	for i := range numPools {
		fmt.Fprintf(&b, "            p%d: alloc_pool(mut a, 4),\n", i)
	}
	for i := range numScalars {
		fmt.Fprintf(&b, "            x%d: %d,\n", i, i)
	}
	b.WriteString("        }\n        let r1 = read_world(w)\n        edit_world(mut w)\n        let r2 = read_twice(w, w)\n        edit_world(mut w)\n        print(r1 + r2)\n    }\n}\n")

	cp := mustCheck(t, b.String())
	var out strings.Builder
	stop, st := runWithAllStats(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(line []byte) error {
			out.Write(line)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out.String() != "2\n" {
		t.Fatalf("output = %q, want %q", out.String(), "2\n")
	}
	// 4 calls: read_world (32), edit_world (32), read_twice (32 on first ref, 0
	// on second), edit_world (32) = 128. The last one conflicts if read_twice
	// leaves a borrow behind. A separate arena pass in checkPoolStruct would
	// add 32 for each of the five arguments.
	const wantVisits = 128
	if st.poolFieldVisits != wantVisits {
		t.Fatalf("poolFieldVisits = %d, want %d", st.poolFieldVisits, wantVisits)
	}

	// Verify borrow conflicts and valid borrows involving a pool struct.
	conflictHead := `struct W {
    p0: Pool[i64]
    p1: Pool[i64]
    x: i64
}

fn f_mut_ref(a: mut W, b: ref W) {}
fn f_ref_mut(a: ref W, b: mut W) {}
fn f_mut_mut(a: mut W, b: mut W) {}
fn f_mut_pool(a: mut W, b: ref Pool[i64]) {}
fn f_ref_mutpool(a: ref W, b: mut Pool[i64]) {}
fn f_pool_mut(a: ref Pool[i64], b: mut W) {}
fn f_mutpool_ref(a: mut Pool[i64], b: ref W) {}
fn f_mutpool_mut(a: mut Pool[i64], b: mut W) {}
fn f_mut_row(a: mut W, b: ref i64) {}
fn f_mutrow_ref(a: mut i64, b: ref W) {}
fn f_refrow_mut(a: ref i64, b: mut W) {}
fn f_mut_field(a: mut W, b: ref i64) {}
fn f_mutfield_ref(a: mut i64, b: ref W) {}
fn f_reffield_mut(a: ref i64, b: mut W) {}
fn f_mutk_mutw(a: mut i64, b: mut W) {}
fn f_two_pools(a: mut Pool[i64], b: mut Pool[i64]) {}
`
	for _, tc := range []struct {
		name string
		call string
		want bool // true = must stop with conflicting borrows
		none bool // both pools of w have capacity 0: no rows can overlap
	}{
		{"mut_and_ref_whole", "f_mut_ref(mut w, w)", true, false},
		{"ref_and_mut_whole", "f_ref_mut(w, mut w)", true, false},
		{"mut_and_mut_whole", "f_mut_mut(mut w, mut w)", true, false},
		{"mut_whole_and_pool0", "f_mut_pool(mut w, w.p0)", true, false},
		{"ref_whole_and_mut_pool0", "f_ref_mutpool(w, mut w.p0)", true, false},
		{"pool0_then_mut_whole", "f_pool_mut(w.p0, mut w)", true, false},
		{"pool1_then_mut_whole", "f_pool_mut(w.p1, mut w)", true, false},
		{"mut_pool0_then_ref_whole", "f_mutpool_ref(mut w.p0, w)", true, false},
		{"mut_pool1_then_ref_whole", "f_mutpool_ref(mut w.p1, w)", true, false},
		{"mut_pool0_then_mut_whole", "f_mutpool_mut(mut w.p0, mut w)", true, false},
		{"mut_pool1_then_mut_whole", "f_mutpool_mut(mut w.p1, mut w)", true, false},
		{"mut_whole_and_row0", "f_mut_row(mut w, w.p0.rows[0])", true, false},
		{"mut_row0_then_ref_whole", "f_mutrow_ref(mut w.p0.rows[0], w)", true, false},
		{"mut_row1_then_ref_whole", "f_mutrow_ref(mut w.p1.rows[0], w)", true, false},
		{"ref_row0_then_mut_whole", "f_refrow_mut(w.p0.rows[0], mut w)", true, false},
		{"ref_row1_then_mut_whole", "f_refrow_mut(w.p1.rows[0], mut w)", true, false},
		{"mut_whole_and_scalar_field", "f_mut_field(mut w, w.x)", true, false},
		{"mut_field_then_ref_whole", "f_mutfield_ref(mut w.x, w)", true, false},
		{"ref_field_then_mut_whole", "f_reffield_mut(w.x, mut w)", true, false},
		{"empty_mut_pool0_then_ref_whole", "f_mutpool_ref(mut w.p0, w)", true, true},
		{"empty_mut_pool1_then_ref_whole", "f_mutpool_ref(mut w.p1, w)", true, true},
		{"empty_mut_pool1_then_mut_whole", "f_mutpool_mut(mut w.p1, mut w)", true, true},
		{"disjoint_pools_ok", "f_two_pools(mut w.p0, mut w.p1)", false, false},
		{"other_mut_scalar_and_mut_whole_ok", "f_mutk_mutw(mut k, mut w)", false, false},
		{"distinct_pool_structs_ok", "f_mut_ref(mut w, w2)", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capacity, inserts := "4", `let h0 = insert(mut w.p0, 99)
        let h1 = insert(mut w.p1, 100)
        `
			if tc.none {
				capacity, inserts = "0", ""
			}
			prog := conflictHead + `fn main() {
    arena a(8192) {
        var k: i64 = 10
        var w = W{p0: alloc_pool(mut a, ` + capacity + `), p1: alloc_pool(mut a, ` + capacity + `), x: 1}
        var w2 = W{p0: alloc_pool(mut a, 4), p1: alloc_pool(mut a, 4), x: 2}
        ` + inserts + tc.call + `
    }
}
`
			stop := Run(mustCheck(t, prog), RunOptions{VirtualClock: true})
			if tc.want {
				if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "conflicting borrows") {
					t.Fatalf("got stop=%+v, want conflicting borrows", stop)
				}
			} else if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
		})
	}

	// Pool struct with a pool whose arena closed: test directly via evaluator
	// for both pool index 0 and pool index 1.
	for _, closedIdx := range []int{0, 1} {
		t.Run(fmt.Sprintf("closed_arena_pool_%d", closedIdx), func(t *testing.T) {
			ev := &evaluator{
				allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
				freeArenaMem:  func([]byte) {},
			}
			ar0 := &arenaObj{capacity: 4096}
			ar0.mem = &memObj{arena: ar0, buf: make([]byte, 4096)}
			ar1 := &arenaObj{capacity: 4096}
			ar1.mem = &memObj{arena: ar1, buf: make([]byte, 4096)}
			ev.openArenas = append(ev.openArenas, ar0, ar1)
			p0 := ev.allocPool(ar0, 4, TypeI64, Pos{})
			p1 := ev.allocPool(ar1, 4, TypeI64, Pos{})
			psTyp := ComputeStructLayout("W", []StructField{
				{Name: "p0", Type: NewPoolType(TypeI64)},
				{Name: "p1", Type: NewPoolType(TypeI64)},
				{Name: "x", Type: TypeI64},
			})
			ps := &poolStructObj{
				typ:   psTyp,
				mem:   &memObj{buf: make([]byte, psTyp.Size)},
				pools: []*poolObj{p0, p1, nil},
			}
			if closedIdx == 0 {
				ar0.closed = true
			} else {
				ar1.closed = true
			}
			expectInternal(t, "pool_struct_closed_arena", "access through closed arena", func() {
				ev.pushPoolStructBorrow(poolStructBorrowRec(ps, false), "f")
			})
		})
	}
}

// TestFrameBytesLimit checks that a function caps frame.bytes at maxFrameBytes,
// spills further small byte-stored locals to frame.locals, and does not reserve
// memory for many locals in an unentered branch.
func TestFrameBytesLimit(t *testing.T) {
	useStandardGC(t)

	// Both sides of the limit in one function (16 * 256 = 4096 bytes in
	// frame.bytes, then initialized, uninitialized, and match-bound locals
	// spilling to frame.locals).
	t.Run("both_sides_in_one_function", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("struct Small {\n    a: i64\n    b: i64\n}\n\nfn main() {\n")
		for i := range 16 {
			fmt.Fprintf(&b, "    var in%d: [256]u8 = zeroed()\n    in%d[0] = u8(%d)\n", i, i, i+1)
		}
		b.WriteString(`    var over1: [256]u8 = zeroed()
    over1[0] = u8(100)
    let over2: [256]u8
    over2 = over1
    let opt: Option[Small] = Some(Small{a: 20, b: 30})
    var sum: i64 = i64(in0[0]) + i64(in15[0]) + i64(over1[0]) + i64(over2[0])
    match opt {
        Some(s) {
            sum = sum + s.a + s.b
        }
        None {}
    }
    print(sum)
}
`)
		cp := mustCheck(t, b.String())
		if cp.Main.FrameBytes != maxFrameBytes {
			t.Fatalf("Main.FrameBytes = %d, want %d", cp.Main.FrameBytes, maxFrameBytes)
		}
		var inCount, overCount, armCount int
		for _, st := range cp.Main.Body.Stmts {
			switch s := st.(type) {
			case *LetDecl:
				if strings.HasPrefix(s.Name, "in") {
					if !s.IsBytes {
						t.Fatalf("%s.IsBytes = false, want true", s.Name)
					}
					inCount++
				} else if strings.HasPrefix(s.Name, "over") {
					if s.IsBytes {
						t.Fatalf("%s.IsBytes = true, want false", s.Name)
					}
					overCount++
				}
			case *MatchStmt:
				for _, arm := range s.Arms {
					if arm.Binding != "s" {
						continue
					}
					if arm.IsBytes {
						t.Fatalf("match binding s.IsBytes = true, want false after limit")
					}
					armCount++
				}
			}
		}
		if inCount != 16 || overCount != 2 || armCount != 1 {
			t.Fatalf("checked inCount=%d overCount=%d armCount=%d, want 16, 2 and 1", inCount, overCount, armCount)
		}
		// sum = 1 + 16 + 100 + 100 + 20 + 30 = 267
		if out := runCheckedOutput(t, cp); out != "267\n" {
			t.Fatalf("output = %q, want %q", out, "267\n")
		}
	})

	// 1,000 locals of [256]u8 in an unentered branch, 240 calls deep.
	t.Run("unentered_branch_memory", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("fn rec(n: i64, take: bool) {\n    if n == 0 {\n        print(0)\n        return\n    }\n    if take {\n")
		for i := range 1000 {
			fmt.Fprintf(&b, "        let b%d: [256]u8\n", i)
		}
		b.WriteString("    }\n    rec(n - 1, take)\n}\n\nfn main() {\n    rec(240, false)\n}\n")

		cp := mustCheck(t, b.String())
		runtime.GC()
		runtime.GC()
		var before, atLeaf runtime.MemStats
		runtime.ReadMemStats(&before)
		var out strings.Builder
		sawLeaf := false
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				sawLeaf = true
				runtime.GC()
				runtime.GC()
				runtime.ReadMemStats(&atLeaf)
				return nil
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if !sawLeaf {
			t.Fatalf("leaf WriteLine callback did not run")
		}
		if out.String() != "0\n" {
			t.Fatalf("output = %q, want %q", out.String(), "0\n")
		}
		var delta uint64
		if atLeaf.HeapAlloc > before.HeapAlloc {
			delta = atLeaf.HeapAlloc - before.HeapAlloc
		}
		t.Logf("unentered branch 240 calls retained %d bytes", delta)
		const maxRetained = 15 << 20 // capped ~10 MiB, uncapped ~59 MiB
		if delta > maxRetained {
			t.Fatalf("unentered branch retained %d bytes, want <= %d", delta, maxRetained)
		}
	})
}

// TestFrameBytesStates checks uninitialized, loop-reset, match-bound,
// shadowed, boundary-size (256/257), and generic locals in frame.bytes.
func TestFrameBytesStates(t *testing.T) {
	t.Parallel()

	t.Run("uninit_between_inits_read_before_set", func(t *testing.T) {
		src := `struct Pair {
    a: i64
    b: i64
}

fn main() {
    let before = Pair{a: 1, b: 2}
    let mid: Pair
    let after = Pair{a: 3, b: 4}
    print(before.a + mid.b + after.a)
}
`
		stop := Run(mustCheck(t, src), RunOptions{VirtualClock: true})
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("got stop=%+v, want read of uninitialized memory", stop)
		}
	})

	t.Run("uninit_between_inits_set_later", func(t *testing.T) {
		src := `struct Pair {
    a: i64
    b: i64
}

fn main() {
    let before = Pair{a: 1, b: 2}
    let mid: Pair
    let after = Pair{a: 3, b: 4}
    mid = Pair{a: 10, b: 20}
    print(before.a + mid.a + mid.b + after.b)
}
`
		if out := runCheckedOutput(t, mustCheck(t, src)); out != "35\n" {
			t.Fatalf("output = %q, want %q", out, "35\n")
		}
	})

	t.Run("uninit_reset_in_loop", func(t *testing.T) {
		src := `struct Pair {
    a: i64
    b: i64
}

fn main() {
    for i in 0..2 {
        let before = Pair{a: i, b: i + 1}
        let mid: Pair
        let after = Pair{a: i + 2, b: i + 3}
        if i == 0 {
            mid = Pair{a: 10, b: 20}
            print(before.a + mid.a + after.b)
        } else {
            print(mid.a)
        }
    }
}
`
		var out strings.Builder
		stop := Run(mustCheck(t, src), RunOptions{
			VirtualClock: true,
			WriteLine: func(line []byte) error {
				out.Write(line)
				return nil
			},
		})
		if out.String() != "13\n" {
			t.Fatalf("first turn output = %q, want %q", out.String(), "13\n")
		}
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "read of uninitialized memory") {
			t.Fatalf("second turn got stop=%+v, want read of uninitialized memory", stop)
		}
	})

	t.Run("match_bound_small_struct", func(t *testing.T) {
		src := `struct Pair {
    a: i64
    b: i64
}

fn main() {
    let opt: Option[Pair] = Some(Pair{a: 12, b: 30})
    match opt {
        Some(p) {
            print(p.a + p.b)
        }
        None {
            print(0)
        }
    }
}
`
		if out := runCheckedOutput(t, mustCheck(t, src)); out != "42\n" {
			t.Fatalf("output = %q, want %q", out, "42\n")
		}
	})

	t.Run("shadowed_names", func(t *testing.T) {
		src := `struct Pair {
    a: i64
    b: i64
}

fn main() {
    let x = Pair{a: 1, b: 2}
    if true {
        let x = Pair{a: 10, b: 20}
        print(x.a + x.b)
    }
    print(x.a + x.b)
}
`
		if out := runCheckedOutput(t, mustCheck(t, src)); out != "30\n3\n" {
			t.Fatalf("output = %q, want %q", out, "30\n3\n")
		}
	})

	t.Run("sizes_256_and_257", func(t *testing.T) {
		src := `fn main() {
    var a: [256]u8 = zeroed()
    var b: [257]u8 = zeroed()
    a[0] = u8(7)
    a[255] = u8(8)
    b[0] = u8(9)
    b[256] = u8(10)
    print(i64(a[0]) + i64(a[255]) + i64(b[0]) + i64(b[256]))
}
`
		cp := mustCheck(t, src)
		var sawA, sawB bool
		for _, st := range cp.Main.Body.Stmts {
			ld, ok := st.(*LetDecl)
			if !ok {
				continue
			}
			if ld.Name == "a" {
				sawA = true
				if !ld.IsBytes {
					t.Fatalf("a ([256]u8) IsBytes = false, want true")
				}
			}
			if ld.Name == "b" {
				sawB = true
				if ld.IsBytes {
					t.Fatalf("b ([257]u8) IsBytes = true, want false")
				}
			}
		}
		if !sawA || !sawB {
			t.Fatalf("missing a or b in Main")
		}
		if out := runCheckedOutput(t, cp); out != "34\n" {
			t.Fatalf("output = %q, want %q", out, "34\n")
		}
	})

	t.Run("generic_each_side_of_256", func(t *testing.T) {
		src := `fn dup[T](x: T) -> T {
    let tmp: T = copy(x)
    return copy(tmp)
}

fn main() {
    var a: [256]u8 = zeroed()
    a[0] = u8(11)
    a[255] = u8(22)
    let ra = dup(copy(a))

    var b: [257]u8 = zeroed()
    b[0] = u8(33)
    b[256] = u8(44)
    let rb = dup(copy(b))

    print(i64(ra[0]) + i64(ra[255]) + i64(rb[0]) + i64(rb[256]))
}
`
		cp := mustCheck(t, src)
		var sawInBytes, sawOutside bool
		for _, st := range cp.Main.Body.Stmts {
			ld, ok := st.(*LetDecl)
			if !ok {
				continue
			}
			ce, ok := ld.Init.(*CallExpr)
			if !ok || ce.Fn == nil {
				continue
			}
			if ld.Name == "ra" {
				sawInBytes = ce.Fn.FrameBytes == 256
			} else if ld.Name == "rb" {
				sawOutside = ce.Fn.FrameBytes == 0
			}
		}
		if !sawInBytes || !sawOutside {
			t.Fatalf("generic instances: sawInBytes=%v sawOutside=%v, want both true", sawInBytes, sawOutside)
		}
		if out := runCheckedOutput(t, cp); out != "110\n" {
			t.Fatalf("output = %q, want %q", out, "110\n")
		}
	})
}

// TestFrameBytesMovedState checks 26.5 for resources stored as bytes that lie
// side by side in frame.bytes: a move marks its own local and no neighbor, and
// a local declared again in a loop is not moved in the next turn.
func TestFrameBytesMovedState(t *testing.T) {
	const head = `resource File

extern "close_f" fn close_f(f: move File)

fn drop_res(r: move Result[File, i64]) {
    match move r {
        Ok(f) {
            close_f(move f)
        }
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    let r0: Result[File, i64] = Err(1)
    let r1: Result[File, i64] = Err(2)
    let r2: Result[File, i64] = Err(3)
    drop_res(move r1)
`
	for _, tc := range []struct {
		name, body, out string
		moved           bool
	}{
		{"neighbors_stay", "    drop_res(move r0)\n    drop_res(move r2)\n", "2\n1\n3\n", false},
		{"middle_again", "    drop_res(move r1)\n", "2\n", true},
		{"first_twice", "    drop_res(move r0)\n    drop_res(move r0)\n", "2\n1\n", true},
		{"loop_declares_again", `    for i in 0..3 {
        let a: Result[File, i64] = Err(10 + i)
        let b: Result[File, i64] = Err(20 + i)
        drop_res(move a)
        drop_res(move b)
    }
    drop_res(move r2)
    drop_res(move r0)
`, "2\n10\n20\n11\n21\n12\n22\n3\n1\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stop, _ := runCollect(t, head+tc.body+"}\n")
			if out != tc.out {
				t.Errorf("output = %q, want %q", out, tc.out)
			}
			if tc.moved {
				if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
					t.Fatalf("stop = %+v, want the internal error of a moved resource", stop)
				}
			} else if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
		})
	}
}

// TestInstrSize holds the size of a lowered VM instruction below 100 bytes.
func TestInstrSize(t *testing.T) {
	t.Parallel()
	const maxInstrBytes = 99
	if got := unsafe.Sizeof(instr{}); got > maxInstrBytes {
		t.Fatalf("sizeof(instr) = %d bytes, want <= %d", got, maxInstrBytes)
	} else {
		t.Logf("sizeof(instr) = %d bytes", got)
	}
}

// TestZeroLenFilledZeroedNoAlloc checks that an array of length 0 filled with
// filled(zeroed()) in a constant does not build its element.
func TestZeroLenFilledZeroedNoAlloc(t *testing.T) {
	const src = `let empty: [0][1400][1400]i64 = filled(filled(zeroed()))

fn main() {
    print(empty.len)
}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := Parse(toks)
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
	const maxBytes = 5 << 20 // the element alone takes 15 MiB
	if gotBytes > maxBytes {
		t.Fatalf("Check allocated %d bytes, want <= %d", gotBytes, maxBytes)
	}
	if out := runCheckedOutput(t, cp); out != "0\n" {
		t.Fatalf("output = %q, want %q", out, "0\n")
	}
}
