package interp

import (
	"bytes"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGenericDeclTokenCount(t *testing.T) {
	t.Parallel()

	// 24.6: tokens from fn, struct or union to its last }, without NL.
	src := `struct Box[T] {
    // comment ignored
    val: T
}

union Maybe[T] {
    None
    Some(T)
}

fn id[T](x: T) -> T {
    return copy(x)
}

fn main() {}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// struct Box [ T ] { val : T } = 10 tokens
	if got := prog.Structs[0].TokenCount; got != 10 {
		t.Fatalf("struct Box TokenCount = %d, want 10", got)
	}
	// union Maybe [ T ] { None Some ( T ) } = 12 tokens
	if got := prog.Unions[0].TokenCount; got != 12 {
		t.Fatalf("union Maybe TokenCount = %d, want 12", got)
	}
	// fn id [ T ] ( x : T ) -> T { return copy ( x ) } = 19 tokens
	if got := prog.Funcs[0].TokenCount; got != 19 {
		t.Fatalf("fn id TokenCount = %d, want 19", got)
	}
}

func TestGenericUseTokenLimitBoundary(t *testing.T) {
	t.Parallel()

	// 24.6: at most 1,000,000 declaration tokens across all uses; each use
	// counts once however often it is written.
	mkProg := func(tokCount int, extraUse bool) *Program {
		src := `struct Box[T] {
    val: T
}

fn main() {
    let a: Box[u8] = Box{val: 1}
    let b: Box[u8] = Box{val: 2}
    let c: Box[i32] = Box{val: 3}
`
		if extraUse {
			src += "    let d: Box[i64] = Box{val: 4}\n"
		}
		src += "}\n"
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		prog.Structs[0].TokenCount = tokCount
		return prog
	}

	// Two distinct uses (Box[u8] written twice + Box[i32]) * 500,000 = 1,000,000: accepted.
	if _, err := Check(mkProg(500_000, false)); err != nil {
		t.Fatalf("exact 1,000,000 tokens (with repeated use): unexpected err=%v", err)
	}

	// Two distinct uses * 500,001 = 1,000,002 > 1,000,000: stops with E9001.
	if _, err := Check(mkProg(500_001, false)); err == nil || !strings.Contains(err.Error(), "E9001") {
		t.Fatalf("1,000,002 tokens: got err=%v, want E9001", err)
	}

	// Exact 1,000,001 via checkUseLimit: 1,000,000 accepted, +1 stops with E9001.
	c := &checker{}
	c.checkUseLimit("A[u8]", maxGenericUseTokens, Pos{Line: 1, Col: 1})
	if c.useTokens != maxGenericUseTokens {
		t.Fatalf("useTokens = %d, want %d", c.useTokens, maxGenericUseTokens)
	}
	var gotErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ie, ok := r.(interpErr); ok {
					gotErr = ie.err
					return
				}
				panic(r)
			}
		}()
		c.checkUseLimit("A[i32]", 1, Pos{Line: 1, Col: 1})
	}()
	if gotErr == nil || !strings.Contains(gotErr.Error(), "E9001") {
		t.Fatalf("1,000,001 tokens: got err=%v, want E9001", gotErr)
	}
}

func nestedResultType(depth int, leaf string) string {
	if depth == 0 {
		return leaf
	}
	sub := nestedResultType(depth-1, leaf)
	return "Result[" + sub + ", " + sub + "]"
}

func addChainExpr(additions int) string {
	var b strings.Builder
	b.Grow(1 + 4*additions)
	b.WriteByte('1')
	for range additions {
		b.WriteString(" + 0")
	}
	return b.String()
}

func checkSrcWithStats(t *testing.T, src string) (*CheckedProgram, checkStats) {
	t.Helper()
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, stats, err := checkWithStats(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return cp, stats
}

func runCheckedOutput(t *testing.T, cp *CheckedProgram) string {
	t.Helper()
	var out bytes.Buffer
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(line []byte) error {
			out.Write(line)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	return out.String()
}

func TestGenericFormalTypeReuseNestedResult(t *testing.T) {
	t.Parallel()

	// 24.4: formal parameter without type parameters (Result nested 9 deep)
	// must be resolved once for its declaration, not once per call.
	deepFixed := nestedResultType(9, "i32")
	mkFixed := func(calls int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "fn take[T](x: T, data: ref %s) -> T {\n    return copy(x)\n}\n\nfn main() {\n    var acc: i64 = 0\n", deepFixed)
		for range calls {
			b.WriteString("    acc += take(1, zeroed())\n")
		}
		b.WriteString("    print(acc)\n}\n")
		return b.String()
	}

	cp500, stats500 := checkSrcWithStats(t, mkFixed(500))
	cp2000, stats2000 := checkSrcWithStats(t, mkFixed(2000))
	if stats2000.typesMade != stats500.typesMade {
		t.Fatalf("fixed formal type grew with calls: 500 calls made %d types, 2000 calls made %d types", stats500.typesMade, stats2000.typesMade)
	}
	// Verify every call's zeroed() shares the same resolved *Type pointer.
	var firstTyp *Type
	for _, st := range cp2000.Main.Body.Stmts {
		as, ok := st.(*AssignStmt)
		if !ok {
			continue
		}
		call := as.Value.(*CallExpr)
		zt := call.Args[1].GetType()
		if firstTyp == nil {
			firstTyp = zt
		} else if zt != firstTyp {
			t.Fatalf("call zeroed() did not reuse formal *Type pointer")
		}
	}
	if firstTyp == nil {
		t.Fatal("expected at least one call")
	}
	if got := runCheckedOutput(t, cp500); got != "500\n" {
		t.Fatalf("500 calls output = %q, want %q", got, "500\n")
	}
	if got := runCheckedOutput(t, cp2000); got != "2000\n" {
		t.Fatalf("2000 calls output = %q, want %q", got, "2000\n")
	}

	// Formal parameter WITH a type parameter (Result nested 9 deep over T)
	// must also be resolved once per distinct type argument.
	deepDep := nestedResultType(9, "T")
	mkDep := func(calls int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "fn take[T](x: T, data: ref %s) -> T {\n    return copy(x)\n}\n\nfn main() {\n    let one: i64 = 1\n    var acc: i64 = 0\n", deepDep)
		for range calls {
			b.WriteString("    acc += take(one, zeroed())\n")
		}
		b.WriteString("    print(acc)\n}\n")
		return b.String()
	}

	_, depStats500 := checkSrcWithStats(t, mkDep(500))
	depCP2000, depStats2000 := checkSrcWithStats(t, mkDep(2000))
	if depStats2000.typesMade != depStats500.typesMade {
		t.Fatalf("dependent formal type grew with calls: 500 calls made %d types, 2000 calls made %d types", depStats500.typesMade, depStats2000.typesMade)
	}
	if got := runCheckedOutput(t, depCP2000); got != "2000\n" {
		t.Fatalf("dependent 2000 calls output = %q, want %q", got, "2000\n")
	}
}

func TestGenericFormalArrayLenEvaluatedOnce(t *testing.T) {
	t.Parallel()

	// 24.4: array length in a formal parameter is evaluated once for its declaration,
	// even with 2,000 additions and 2,000 calls (and across different type arguments).
	lenExpr := addChainExpr(2000)

	var single strings.Builder
	fmt.Fprintf(&single, "fn take[T](xs: ref [%s]T) -> T {\n    return copy(xs[0])\n}\n\nfn main() {\n    let a = [1]\n    var acc: i64 = 0\n", lenExpr)
	for range 2000 {
		single.WriteString("    acc += take(a)\n")
	}
	single.WriteString("    print(acc)\n}\n")

	cp, stats := checkSrcWithStats(t, single.String())
	if stats.arrayLenEvals != 1 {
		t.Fatalf("arrayLenEvals = %d, want 1", stats.arrayLenEvals)
	}
	if got := runCheckedOutput(t, cp); got != "2000\n" {
		t.Fatalf("output = %q, want %q", got, "2000\n")
	}

	// Alternating two different element types must still evaluate the formal array length once.
	var alt strings.Builder
	fmt.Fprintf(&alt, "fn take[T](xs: ref [%s]T) -> T {\n    return copy(xs[0])\n}\n\nfn main() {\n    let a = [1]\n    let b = [true]\n    var acc: i64 = 0\n", lenExpr)
	for range 1000 {
		alt.WriteString("    acc += take(a)\n")
		alt.WriteString("    if take(b) {\n        acc += 1\n    }\n")
	}
	alt.WriteString("    print(acc)\n}\n")

	altCP, altStats := checkSrcWithStats(t, alt.String())
	if altStats.arrayLenEvals != 1 {
		t.Fatalf("alternating arrayLenEvals = %d, want 1", altStats.arrayLenEvals)
	}
	if got := runCheckedOutput(t, altCP); got != "2000\n" {
		t.Fatalf("alternating output = %q, want %q", got, "2000\n")
	}
}

func TestGenericFormalTypeAlternatingArgs(t *testing.T) {
	t.Parallel()

	// Two uses with different type arguments in alternation must never share a type,
	// and each use must reuse its own resolved type across calls.
	deepDep := nestedResultType(9, "T")
	mkAlt := func(pairs int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "fn take[T](x: T, data: ref %s) -> T {\n    return copy(x)\n}\n\nfn main() {\n    let a: i32 = 1\n    let b: i64 = 2\n    var s32: i32 = 0\n    var s64: i64 = 0\n", deepDep)
		for range pairs {
			b.WriteString("    s32 += take(a, zeroed())\n")
			b.WriteString("    s64 += take(b, zeroed())\n")
		}
		b.WriteString("    print(s32)\n    print(s64)\n}\n")
		return b.String()
	}

	_, stats500 := checkSrcWithStats(t, mkAlt(250))
	cp2000, stats2000 := checkSrcWithStats(t, mkAlt(1000))
	if stats2000.typesMade != stats500.typesMade {
		t.Fatalf("alternating calls grew types: 500 calls made %d, 2000 calls made %d", stats500.typesMade, stats2000.typesMade)
	}

	var t32, t64 *Type
	idx := 0
	for _, st := range cp2000.Main.Body.Stmts {
		as, ok := st.(*AssignStmt)
		if !ok {
			continue
		}
		call := as.Value.(*CallExpr)
		zt := call.Args[1].GetType()
		if idx%2 == 0 {
			if t32 == nil {
				t32 = zt
			} else if zt != t32 {
				t.Fatalf("i32 call %d did not reuse i32 formal type", idx)
			}
		} else {
			if t64 == nil {
				t64 = zt
			} else if zt != t64 {
				t.Fatalf("i64 call %d did not reuse i64 formal type", idx)
			}
		}
		idx++
	}
	if t32 == nil || t64 == nil {
		t.Fatalf("expected both i32 and i64 calls")
	}
	if t32 == t64 || t32.Equal(t64) {
		t.Fatalf("i32 and i64 uses must never share a type")
	}
	if got := runCheckedOutput(t, cp2000); got != "1000\n2000\n" {
		t.Fatalf("output = %q, want %q", got, "1000\n2000\n")
	}

	// A formal type depending only on A in fn f[A, B] must be shared when A is
	// the same and B differs, and distinct when A differs.
	depOnA := nestedResultType(5, "A")
	srcAB := fmt.Sprintf(`fn take2[A, B](a: A, b: B, data: ref %s) -> A {
    return copy(a)
}

fn main() {
    let a32: i32 = 1
    let a64: i64 = 2
    let b1: bool = true
    let b2: f64 = 3.0
    let r1 = take2(a32, b1, zeroed())
    let r2 = take2(a32, b2, zeroed())
    let r3 = take2(a64, b1, zeroed())
    print(r1 + r2)
    print(r3)
}
`, depOnA)
	cpAB, _ := checkSrcWithStats(t, srcAB)
	var calls []*CallExpr
	for _, st := range cpAB.Main.Body.Stmts {
		if ld, ok := st.(*LetDecl); ok {
			if ce, ok := ld.Init.(*CallExpr); ok {
				calls = append(calls, ce)
			}
		}
	}
	if len(calls) != 3 {
		t.Fatalf("got %d calls, want 3", len(calls))
	}
	ty0, ty1, ty2 := calls[0].Args[2].GetType(), calls[1].Args[2].GetType(), calls[2].Args[2].GetType()
	if ty0 != ty1 {
		t.Fatalf("calls with same A and different B did not share formal type")
	}
	if ty0 == ty2 || ty0.Equal(ty2) {
		t.Fatalf("calls with different A must not share formal type")
	}
	if got := runCheckedOutput(t, cpAB); got != "2\n2\n" {
		t.Fatalf("output = %q, want %q", got, "2\n2\n")
	}
}

func TestGenericFormalTypeOtherModule(t *testing.T) {
	t.Parallel()

	deepFixed := nestedResultType(9, "Item")
	deepDep := nestedResultType(9, "T")
	lenExpr := addChainExpr(2000)

	libSrc := fmt.Sprintf(`pub struct Item {
    v: i32
}

pub fn take_fixed[T](x: T, data: ref %s) -> T {
    return copy(x)
}

pub fn take_dep[T](x: T, data: ref %s) -> T {
    return copy(x)
}

pub fn take_arr[T](xs: ref [%s]T) -> T {
    return copy(xs[0])
}
`, deepFixed, deepDep, lenExpr)

	mkMain := func(pairs int) string {
		var b strings.Builder
		b.WriteString("import lib\n\nfn main() {\n    let a: i32 = 1\n    let b: i64 = 2\n    let arr = [1]\n    var sf: i64 = 0\n    var s32: i32 = 0\n    var s64: i64 = 0\n    var sa: i64 = 0\n")
		for range pairs {
			b.WriteString("    sf += lib.take_fixed(1, zeroed())\n")
			b.WriteString("    s32 += lib.take_dep(a, zeroed())\n")
			b.WriteString("    s64 += lib.take_dep(b, zeroed())\n")
			b.WriteString("    sa += lib.take_arr(arr)\n")
		}
		b.WriteString("    print(sf)\n    print(s32)\n    print(s64)\n    print(sa)\n}\n")
		return b.String()
	}

	loadAndCheck := func(pairs int) (*CheckedProgram, checkStats) {
		tmp := t.TempDir()
		writeFiles(t, tmp, map[string]string{
			"lib.chi":  libSrc,
			"main.chi": mkMain(pairs),
		})
		prog, err := LoadProgram(filepath.Join(tmp, "main.chi"))
		if err != nil {
			t.Fatalf("LoadProgram: %v", err)
		}
		cp, stats, err := checkWithStats(prog)
		if err != nil {
			t.Fatalf("checkWithStats: %v", err)
		}
		return cp, stats
	}

	_, stats500 := loadAndCheck(250)
	cp2000, stats2000 := loadAndCheck(1000)

	if stats2000.typesMade != stats500.typesMade {
		t.Fatalf("other-module calls grew types: 250 iters made %d, 1000 iters made %d", stats500.typesMade, stats2000.typesMade)
	}
	if stats2000.arrayLenEvals != 1 {
		t.Fatalf("other-module arrayLenEvals = %d, want 1", stats2000.arrayLenEvals)
	}
	if got := runCheckedOutput(t, cp2000); got != "1000\n1000\n2000\n1000\n" {
		t.Fatalf("output = %q, want %q", got, "1000\n1000\n2000\n1000\n")
	}
}

// TestGenericFormalTypeErrorPlaces checks that an error in a formal type of
// another module names a line there, not the call (13.3, 24.4).
func TestGenericFormalTypeErrorPlaces(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, lib, call, want string }{
		{"type_of_parameter", "pub fn f[T](x: T, d: ref soa []T) {}\n", "lib.f(one, zeroed())", "E4020: column slice element type must be a value struct at 1:"},
		{"length_with_stop", "pub fn f[T](x: T, d: ref [1 / 0]T) {}\n", "lib.f(one, zeroed())", "lib.chi:1:29"},
		{"caller_argument", "pub fn f[T](x: T, d: ref [2]T) {}\n", "lib.f(1, zeroed())", "at 5:14"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{
				"lib.chi":  tc.lib,
				"main.chi": "import lib\n\nfn main() {\n    let one: i64 = 1\n    " + tc.call + "\n    print(one)\n}\n",
			})
			prog, err := LoadProgram(filepath.Join(dir, "main.chi"))
			if err != nil {
				t.Fatalf("LoadProgram: %v", err)
			}
			if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// TestGenericFormalTypeSecondArgument checks uses that agree in the first type
// argument and differ in the second (24.2, 24.4).
func TestGenericFormalTypeSecondArgument(t *testing.T) {
	t.Parallel()
	cp, _ := checkSrcWithStats(t, `struct Pair[A, B] {
    first: A
    second: B
}

fn mk[A, B](a: A, b: B) -> Pair[A, B] {
    return Pair{first: copy(a), second: copy(b)}
}

fn failed[A, B](a: A, b: B, r: Result[A, B]) -> B {
    match copy(r) {
        Ok(v) {
            return copy(b)
        }
        Err(e) {
            return copy(e)
        }
    }
}

fn count[A, B](a: A, b: B, m: ref Map[Handle[A], B]) -> B {
    return copy(b)
}

fn main() {
    let x: i32 = 1
    let r1: Result[i32, bool] = Err(true)
    let r2: Result[i32, u8] = Err(8)
    print(failed(x, false, r1))
    print(failed(x, u8(0), r2))
    arena a(256) {
        let m1: Map[Handle[i32], bool] = alloc_map(mut a, 2)
        let m2: Map[Handle[i32], u8] = alloc_map(mut a, 2)
        print(count(x, true, m1))
        print(count(x, u8(9), m2))
    }
    print(mk(x, true).second)
    print(mk(x, u8(7)).second)
    print(mk(x, 1.5).second)
}
`)
	if got, want := runCheckedOutput(t, cp), "true\n8\ntrue\n9\ntrue\n7\n1.5\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestGenericFormalTypeNoCacheOnCycleOrError(t *testing.T) {
	t.Parallel()

	// 1. A type resolved while deferHandleDepth > 0 or while resolving a struct
	// cycle must not be stored in the formal type cache.
	mod := &Module{
		Name:      "",
		structs:   make(map[string]*StructDecl),
		unions:    make(map[string]*UnionDecl),
		distincts: make(map[string]*DistinctDecl),
		resources: make(map[string]*ResourceDecl),
	}
	sd := &StructDecl{Name: "Node", Mod: mod}
	mod.structs["Node"] = sd
	fn := &FnDecl{Name: "f", Mod: mod, TypeParams: []string{"T"}}
	fixedTE := &OptionTypeExpr{Elem: &NamedTypeExpr{Name: "i32"}}
	depTE := &SoaSliceTypeExpr{Elem: &NamedTypeExpr{Name: "T"}}
	tpSet := map[string]bool{"T": true}

	c := &checker{
		curMod:           mod,
		resolvingStructs: map[*StructDecl]bool{sd: true},
		resolvingUnions:  make(map[*UnionDecl]bool),
		resolvingInsts:   make(map[string]bool),
		arrayLens:        make(map[Expr]int64),
		formalTypes:      make(map[formalTypeKey]*formalTypeEntry),
	}

	// While resolving a struct (potential cycle), fixed formal type must not be stored.
	got := c.resolveFormalType(fn, mod, fn.TypeParams, tpSet, fixedTE, nil)
	if got == nil {
		t.Fatal("expected non-nil type")
	}
	entry := c.formalTypes[formalTypeKey{decl: fn, te: fixedTE}]
	if entry == nil || entry.fixed != nil {
		t.Fatalf("formal type was cached while resolving a struct cycle: %+v", entry)
	}

	// Same when deferHandleDepth > 0.
	delete(c.resolvingStructs, sd)
	c.deferHandleDepth = 1
	c.resolveFormalType(fn, mod, fn.TypeParams, tpSet, fixedTE, nil)
	if entry.fixed != nil {
		t.Fatalf("formal type was cached while deferHandleDepth > 0")
	}

	// Once neither cycle nor deferred handle is active, it caches normally.
	c.deferHandleDepth = 0
	t1 := c.resolveFormalType(fn, mod, fn.TypeParams, tpSet, fixedTE, nil)
	t2 := c.resolveFormalType(fn, mod, fn.TypeParams, tpSet, fixedTE, nil)
	if entry.fixed == nil || t1 != t2 {
		t.Fatalf("formal type failed to cache when safe")
	}

	// 2. A formal type that errors (soa []i32 -> E4020) must not be stored.
	var gotErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ie, ok := r.(interpErr); ok {
					gotErr = ie.err
					return
				}
				panic(r)
			}
		}()
		c.resolveFormalType(fn, mod, fn.TypeParams, tpSet, depTE, map[string]*Type{"T": TypeI32})
	}()
	if gotErr == nil || !strings.Contains(gotErr.Error(), "E4020") {
		t.Fatalf("expected E4020 for soa []i32, got %v", gotErr)
	}
	depEntry := c.formalTypes[formalTypeKey{decl: fn, te: depTE}]
	if depEntry == nil || depEntry.byArgs["i32"] != nil {
		t.Fatalf("errored formal type was cached for i32")
	}

	// 3. An array length that errors (negative length) must not be stored.
	negLen := &IntLitExpr{Text: "1", Neg: true, Pos: Pos{Line: 1, Col: 1}}
	c.constEv = newConstEvaluator(0)
	gotErr = nil
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ie, ok := r.(interpErr); ok {
					gotErr = ie.err
					return
				}
				panic(r)
			}
		}()
		c.resolveArrayLen(negLen, Pos{Line: 1, Col: 1})
	}()
	if gotErr == nil || !strings.Contains(gotErr.Error(), "negative array length") {
		t.Fatalf("expected negative array length error, got %v", gotErr)
	}
	if _, stored := c.arrayLens[negLen]; stored {
		t.Fatalf("errored array length was cached")
	}
}

func TestGenericStringLitShared(t *testing.T) {
	// 24.4: instantiating a generic function 64 times with a 512 KiB string literal
	// must share the literal bytes rather than copying 32 MiB.
	const uses = 64
	const litSize = 512 * 1024

	var b strings.Builder
	for i := range uses {
		fmt.Fprintf(&b, "type T%d = distinct i64\n", i)
	}
	b.WriteString("fn show[T](x: T) -> i64 {\n    let s = \"")
	b.WriteString(strings.Repeat("a", litSize))
	b.WriteString("\"\n    return s.len\n}\n\nfn main() {\n    var total: i64 = 0\n")
	for i := range uses {
		fmt.Fprintf(&b, "    let v%d: T%d = T%d(0)\n    total += show(v%d)\n", i, i, i, i)
	}
	b.WriteString("    print(total)\n}\n")

	toks, err := Lex([]byte(b.String()))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cp, err := Check(prog)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	allocDelta := after.TotalAlloc - before.TotalAlloc
	t.Logf("64 uses of 512 KiB string literal: Check TotalAlloc delta = %d bytes (%.2f MiB)", allocDelta, float64(allocDelta)/(1024*1024))

	const maxAlloc = 4 * 1024 * 1024
	if allocDelta >= maxAlloc {
		t.Fatalf("Check allocated %d bytes (%.2f MiB), want < %d bytes", allocDelta, float64(allocDelta)/(1024*1024), maxAlloc)
	}

	var out bytes.Buffer
	stop := Run(cp, RunOptions{
		WriteLine: func(line []byte) error {
			out.Write(line)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := fmt.Sprintf("%d\n", uses*litSize)
	if out.String() != want {
		t.Fatalf("stdout = %q, want %q", out.String(), want)
	}
}
