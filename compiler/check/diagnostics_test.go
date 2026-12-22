package check

import (
	"fmt"
	"strings"
	"testing"
)

func TestSeveralErrors(t *testing.T) {
	for _, tt := range []struct{ name, source, want string }{
		{"17.2 borrowed literal with unsized element", `struct Empty {}

struct Wrapper {
    item: Empty
}

fn take(items: ref []Wrapper) {}

fn main() {
    take([true])
}
`, "E4013@1:8"},
		{"17.2 inferred array with unsized element", `struct Empty {}

struct Wrapper {
    item: Empty
}

fn show(item: Wrapper) {
    print([item])
}

fn main() {}
`, "E4013@1:8"},
		{"13.3 unknown argument lengths", `let Size: i64 = 4

fn k(n: [Size]u8) -> i64 {
    return 1
}

fn r(n: ref [Size]u8) -> i64 {
    return 1
}

fn literal() {
    let a: bool = k([1, 2])
}

fn zero() {
    let a: bool = k(zeroed())
}

fn copied(x: [2]u8) {
    let a: bool = k(copy(x))
}

fn bad() {
    let a: bool = k([missing])
}

fn main() {
    let a: bool = r([1, 2])
}
`, "E3003@1:5 E4001@12:19 E4001@16:19 E4001@20:19 E3001@24:22 E4001@28:19"},
		{"13.3 unknown field and payload", `struct E {}

struct S {
    e: E
}

union U {
    A(E)
}

let a: i32 = S{e: 1}
let b: i32 = U.A(1)

fn k(s: S) -> bool {
    return true
}

fn literal() {
    let x: i32 = S{e: 1}
}

fn payload() {
    let x: i32 = U.A(1)
}

fn main() {
    let x: i32 = k(S{e: 1})
}
`, "E4013@1:8 E4001@11:14 E4001@12:14 E4001@19:18 E4001@23:18 E4001@27:18"},
		{"2.6 17.2 doubtful primitive positions", `let List = 1
let Option = 1
let Result = 1

type X = distinct Option[i32]
type Y = distinct Result[i32, Zz]

extern "a" fn a(x: List[i32])

extern "b" fn b(x: List[Zz])

extern "c" fn c() -> Result[i32, bool]

fn main() {}
`, "E3002@1:5 E3002@2:5 E3002@3:5 E3001@6:31 E3001@10:25"},
		{"17.2 invalid and repeated external symbols", `extern "a-b" fn f(x: i32) -> i32

extern "sym" fn first()

extern "sym" fn second()

fn main() {
    let x: i32 = f(true)
}

fn call() {
    second(1)
}
`, "E3007@1:8 E3007@5:8"},
		{"13.3 lengths beyond cutoff", `let a: [16777216]u8 = zeroed()
let b = copy(a)
let c = copy(b)
let d = copy(c)
let e = 0
let n = 1 / 0
let m = 2 / 0
let total = m + 1
let unused = 3 / 0

fn main() {
    var x: [n][total]u8
}
`, "E9001@5:5 E7001@6:11 E7001@7:11"},
		{"6.9 forbidden doubtful calls", `fn f(x: Zz) {}

extern "bad-name" fn ext()

let a = f(yyy)
let b = ext(zzz)
let c = main(missing)

fn use() {
    var x: [f(other)]u8
}
`, "E3006@1:1 E3001@1:9 E3007@3:8 E7002@5:9 E7002@6:9 E7002@7:9 E7002@10:13"},
		{"5.16 doubtful conversion", `type Unit = distinct Missing

let a = Unit(1)
let b = Unit(other)

fn main() {}
`, "E3001@1:22 E3001@4:14"},
		{"13.3 unknown parameter", `fn i32() {}

fn k(n: i32) -> i64 {
    return 1
}

extern "ext" fn ext(n: i32) -> i64

fn call() {
    let a: bool = k(1)
}

fn main() {
    let b: bool = ext(1)
}
`, "E3002@1:4 E4001@10:19 E4001@14:19"},
		{"17.2 primitive positions", `struct str {
    field: i32
}

fn f(x: Missing) {}

let g = missing
type M = distinct str
type N = distinct f
type P = distinct main

extern "ext" fn ext(x: str) -> main

extern "get" fn fetch() -> g
`, "E3006@1:1 E3002@1:8 E3001@5:9 E3001@7:9 E4020@9:19 E4020@14:28"},
		{"17.2 self and independent error", `fn f(x: f) {
    print(missing)
}

fn main() {
    f()
    print(other)
}
`, "E3005@1:9 E3001@7:11"},
		{"17.2 doubtful literal and case", `struct Box {
    item: Missing
}

union Kind {
    Value(Missing)
}

fn main() {
    let a = Box{wrong: 1}
    let b = Kind.Wrong(true)
}

fn use() {
    let a = Box{item: missing}
}

fn other() {
    let b = Kind.Value(missing)
}
`, "E3001@2:11 E3001@6:11 E3001@15:23 E3001@19:24"},
		{"17.2 bracketed names", `fn List() {}

fn Option() {}

fn Result() {}

fn main() {
    let a: List[i32] = true
    let b: Option[i32] = true
    let c: Result[i32, bool] = true
}
`, "E3002@1:4 E3002@3:4 E3002@5:4"},
		{"17.1 example", `struct Point {
    x: f32
    y: f32
}

fn depth(p: Point) -> f32 {
    return p.z
}

fn main() {
    let count = 1
    print(cuont)
}

let limit: i32 = true
`, "E4005@7:14 E3001@12:11 E4001@15:18"},
		{"17.2 example", `struct Box {
    item: Itme
}

fn take(b: Box) {}

fn show(b: Box) {
    print(b.item + 1)
    print(b.missing)
}

fn main() {
    take(1)
    let n: i32 = 1.5
}
`, "E3001@2:11 E4001@14:18"},
		{"17.2 simultaneous", `let a: i32 = true
let b: bool = a

fn main() {
    print(b.missing)
}
`, "E4001@1:14"},
		{"17.2 predeclared", `fn print() {}

fn main() {
    print()
}
`, "E3002@1:4"},
		{"17.2 duplicate", `fn use(x: i32) {}

fn use() {}

fn main() {
    use()
}
`, "E3002@3:4"},
		{"17.2 missing main and local", `fn call() {
    main()
}

fn use() {
    let main = 1
    print(main.missing)
}

let x = missing
`, "E3006@1:1 E4005@7:16 E3001@10:9"},
		{"17.2 field and case", `let data = missing
struct Wrong {}

struct Box {
    data: i32
}

union Kind {
    Wrong
}

fn read(b: Box) -> bool {
    return b.data
}

fn main() {
    let x: i32 = Kind.Wrong
}
`, "E3001@1:12 E4013@2:8 E4001@13:12 E4001@17:18"},
		{"17.2 self", `fn f(x: f) {}

fn main() {
    f()
}
`, "E3005@1:9"},
		{"17.2 fallback", `fn a(x: b) {}

fn b(x: a) {}

fn main() {}
`, "E3005@1:9"},
		{"17.2 earlier body fallback", `fn main() {
    a()
}

fn a(x: b) {}

fn b(x: a) {}
`, "E4007@2:5"},
		{"17.2 body does not hide head", `fn use(x: i32) {
    print(missing)
}

fn main() {
    use(true)
}
`, "E3001@2:11 E4001@6:9"},
		{"17.2 primitive required", `struct Box {}

type Label = distinct Box

extern "send" fn send(x: Box)

fn main() {}
`, "E4013@1:8 E4020@3:23 E4020@5:26"},
		{"17.1 cycle and independent errors", `let a = b
let b = a + missing

struct Box {
    child: Link
}

union Link {
    Value(Box)
}

fn use(x: Link) {
    print(x.missing)
}

fn main() {
    print(b.missing)
    print(other)
}
`, "E7003@1:5 E3001@2:13 E4011@4:8 E3001@18:11"},
		{"17.2 every constant in cycle", `let a: i32 = b
let b: i32 = a

fn main() {
    let x: bool = b
}
`, "E7003@1:5"},
		{"17.1 phase 4 hides flow", `let x = missing

fn main() {
    break
}
`, "E3001@1:9"},
		{"17.1 phase 5 hides flow", `fn f() -> i32 {}

fn main() {
    print(missing)
}
`, "E3001@4:11"},
		{"17.1 phases", `fn f() -> i32 {}

fn g(x: Missing) {
    print(other)
}

fn main() {
    print(no)
    print(another)
}
`, "E3001@3:9 E3001@8:11"},
		{"17.1 flow", `fn f() -> i32 {}

fn main() {
    var a: [2]i32
    a[0] += 1
    break
}
`, "E5005@1:16 E5001@5:5"},
		{"13.3 unknown element", `struct Broken {}

fn take(items: [1]Broken) -> [2]Broken {
    return true
}

fn main() {
    let x: bool = take(false)
}
`, "E4013@1:8"},
		{"13.3 unknown length and size", `let n = 1 / 0
let x: [n]u8 = [1, 2]

fn main() {
    let y: [n]u8 = [1]
}
`, "E7001@1:11"},
		{"13.3 global cutoff", `let a: [16777216]u8 = zeroed()
let b = copy(a)
let c = copy(b)
let d = copy(c)
let e = 1 / 0
let f = 1 / 0

fn main() {
    print(e.missing)
}
`, "E9001@5:5 E4005@9:13"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkDiagnostics(t, tt.source, tt.want)
		})
	}
}

func checkDiagnostics(t *testing.T, source, want string) {
	t.Helper()
	_, ds := analyzeAll(parse(t, source), nil)
	if ds == nil {
		t.Fatalf("accepted\n%s", source)
	}
	got := fmt.Sprintf("%s@%d:%d", ds.Code, ds.Line, ds.Column)
	for _, d := range ds.Rest {
		got += fmt.Sprintf(" %s@%d:%d", d.Code, d.Line, d.Column)
	}
	if got != want || ds.More != 0 {
		t.Errorf("got %s, want %s\n%s\n%s", got, want, source, ds.Format("p.chi"))
	}
}

func TestDiagnosticLimit(t *testing.T) {
	for _, n := range []int{20, 21, 22} {
		var source, want strings.Builder
		for i := range n {
			fmt.Fprintf(&source, "fn f%d() {\n    print(missing)\n}\n\n", i)
			if i < 20 {
				fmt.Fprintf(&want, "error[E3001] p.chi:%d:11: undefined name missing\n", 4*i+2)
			}
		}
		source.WriteString("fn main() {}\n")
		if n > 20 {
			fmt.Fprintf(&want, "more errors: %d\n", n-20)
		}
		_, ds := Notices(parse(t, source.String()), nil, false, false)
		if ds == nil || ds.Format("p.chi")+"\n" != want.String() {
			t.Errorf("17.3: wrong report for %d errors: %+v", n, ds)
		}
	}
}

// Each declaration has at most one reportable error (13.3). Compare
// anchors relative to their declarations for all six source orders.
func TestDiagnosticDeclarationOrder(t *testing.T) {
	for _, tt := range []struct {
		name  string
		decls [3]string
		want  [3]string
	}{
		{"6.10 typed constant", [3]string{"let a: f32 = b", "let b: i64 = b", `fn main() {
    let x: bool = a
}`}, [3]string{"", "E7003@1:5", ""}},
		{"6.10 length", [3]string{`struct S {
    x: [g]u8
}`, "let g: bool = g", `fn main() {
    let x: S = true
}`}, [3]string{"", "E7003@1:5", ""}},
		{"17.1 record in constant cycle", [3]string{`struct Outer {
    inner: Inner
}`, `struct Inner {
    data: [n]u8
    x: Missing
}`, "let n = Outer{inner: zeroed()}"}, [3]string{"", "E3001@3:8", "E7003@1:5"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
				source := ""
				for _, i := range order {
					source += tt.decls[i] + "\n\n"
				}
				if !strings.Contains(source, "fn main") {
					source += "fn main() {\n    let x: Inner = true\n}\n"
				}
				p := parse(t, source)
				c, ds := analyzeAll(p, nil)
				var got [3]string
				count := 0
				for j, i := range order {
					decl := p.Decls[j]
					if d, ok := c.problems[decl]; ok {
						count++
						got[i] = fmt.Sprintf("%s@%d:%d", d.Code, d.Line-decl.Position().Line+1, d.Column)
					}
				}
				if ds == nil || len(ds.Rest)+1 != count || got != tt.want {
					t.Errorf("order %v: got %q, want %q, report %+v", order, got, tt.want, ds)
				}
			}
		})
	}
}

// 6.10, 13.3, 17.2. Only a length error independent of the cyclic
// values makes S doubtful. The first constant owns the cycle diagnostic.
func TestCyclicLengthTypes(t *testing.T) {
	for _, tc := range []struct {
		typ, length string
		mismatch    bool
	}{
		{"bool", "g", false},
		{"f32", "1 + g", false},
		{"i64", "copy(g)", false},
		{"i64", "g", true},
		{"", "g", true},
	} {
		for _, indirect := range []bool{false, true} {
			g := "let g"
			if tc.typ != "" {
				g += ": " + tc.typ
			}
			decls := []string{g + " = copy(h)", "let h: S = zeroed()", "struct S {\n    x: [" + tc.length + "]u8\n}"}
			if indirect {
				decls[1] = "let h: T = zeroed()"
				decls = append(decls, "struct T {\n    s: S\n}")
			}
			var permute func(int)
			permute = func(i int) {
				if i < len(decls) {
					for j := i; j < len(decls); j++ {
						decls[i], decls[j] = decls[j], decls[i]
						permute(i + 1)
						decls[i], decls[j] = decls[j], decls[i]
					}
					return
				}
				src := strings.Join(decls, "\n\n") + "\n\nfn main() {\n    let x: S = true\n}\n"
				line := strings.Count(src[:strings.Index(src, "let ")], "\n") + 1
				want := fmt.Sprintf("E7003@%d:5", line)
				if tc.mismatch {
					want += fmt.Sprintf(" E4001@%d:16", strings.Count(src, "\n")-1)
				}
				checkDiagnostics(t, src, want)
			}
			permute(0)
		}
	}
}

// 12.6, 13.3. Every operand is needed even if another one stops.
func TestLengthNeedsAllInputs(t *testing.T) {
	for _, sum := range []string{"k + n", "n + k"} {
		for _, length := range []string{sum, "total"} {
			source := `let a: [16777216]u8 = zeroed()
let b = copy(a)
let c = copy(b)
let d = copy(c)
let e = 0
let k: i64 = 1 / 0
let n: i64 = 1 / 0
let total = ` + sum + `

fn main() {
    var x: [` + length + `]u8
}
`
			checkDiagnostics(t, source, "E9001@5:5 E7001@6:16 E7001@7:16")
		}
	}
}

// 13.3. Resolving the forbidden list element needs Box's layout. The
// mismatch in n must still be found using Payload's field type.
func TestForbiddenListElementAfterPreparation(t *testing.T) {
	checkDiagnostics(t, `struct Owner {
    bad: List[[1]Box]
}
struct Box {
    data: [n]u8
}
let n = Payload{data: true}
struct Payload {
    data: i64
}
fn main() {}
`, "E4020@2:10 E4001@7:23")
}

// 17.1. The forbidden slice and its undefined element both belong to S.
func TestDeferredViewElementDiagnosticOwner(t *testing.T) {
	checkDiagnostics(t, `struct S {
    x: [][1]Missing
}
let k: i64 = 1
fn main() {}
`, "E4020@2:8")
}

const globalsPastSizeLimit = `let big1: [16777216]u8 = zeroed()
let big2: [16777216]u8 = zeroed()
let big3: [16777216]u8 = zeroed()
let big4: [16777216]u8 = zeroed()
let big5: [1]u8 = zeroed()
let n: i64 = 1 / 0

`

// 5.2. A discarded field still needs its length after the global size cutoff.
func TestDiscardedFieldLength(t *testing.T) {
	for _, typ := range []string{"i32", "S"} {
		checkDiagnostics(t, globalsPastSizeLimit+`struct S {
    x: `+typ+`
    x: [n]u8
}

fn main() {}
`, "E9001@5:5 E7001@6:16 E3002@10:5")
	}
	for _, view := range []string{"[][n]u8", "List[[n]u8]"} {
		t.Run(view, func(t *testing.T) {
			checkDiagnostics(t, globalsPastSizeLimit+`struct S {
    y: `+view+`
}

fn main() {}
`, "E9001@5:5 E7001@6:16 E4020@9:8")
		})
	}
}

// 13.3. A forbidden slice checked after preparation still needs its length input.
func TestSliceElementOutsidePreparation(t *testing.T) {
	t.Run("discarded slice field", func(t *testing.T) {
		checkDiagnostics(t, globalsPastSizeLimit+`struct S {
    x: i32
    x: [][n]u8
}

fn main() {}
`, "E9001@5:5 E7001@6:16 E3002@10:5")
	})
	t.Run("slice nested in parameter type", func(t *testing.T) {
		checkDiagnostics(t, globalsPastSizeLimit+`fn f(p: [2][][n]u8) {}

fn main() {}
`, "E9001@5:5 E7001@6:16 E4020@8:12")
	})
}
