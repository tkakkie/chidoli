package check

import (
	"fmt"
	"strings"
	"testing"
)

func TestSeveralErrors(t *testing.T) {
	for _, tt := range []struct{ name, source, want string }{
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
			_, ds := analyzeAll(parse(t, tt.source), nil)
			if ds == nil {
				t.Fatal("accepted")
			}
			got := fmt.Sprintf("%s@%d:%d", ds.Code, ds.Line, ds.Column)
			for _, d := range ds.Rest {
				got += fmt.Sprintf(" %s@%d:%d", d.Code, d.Line, d.Column)
			}
			if got != tt.want || ds.More != 0 {
				t.Errorf("got %s, want %s\n%s", got, tt.want, ds.Format("p.chi"))
			}
		})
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
		_, ds := Copies(parse(t, source.String()))
		if ds == nil || ds.Format("p.chi")+"\n" != want.String() {
			t.Errorf("17.3: wrong report for %d errors: %+v", n, ds)
		}
	}
}
