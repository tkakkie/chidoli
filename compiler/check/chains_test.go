package check

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestValueTypeDepth(t *testing.T) {
	var chain strings.Builder
	chain.WriteString("struct S1 {\n    field: u8\n}\n\n")
	for i := 2; i <= 1000; i++ {
		fmt.Fprintf(&chain, "struct S%d {\n    field: S%d\n}\n\n", i, i-1)
	}
	const over = "struct @Over {\n    field: S1000\n}\n\n"
	const main = "fn main() {}\n"
	const value = "    let value: S1000 = zeroed()\n"
	const take = "fn take(values: ref []S1000) {}\n\n"
	for _, tt := range []struct{ name, before, after string }{
		{"1000 structs", "", main},
		{"1001 structs", "", over + main},
		{"deepest field first", "", "struct @Outer {\n    field: S1000\n    other: u8\n}\n\n" + main},
		{"deepest field last", "", "struct @Outer {\n    other: u8\n    field: S1000\n}\n\n" + main},
		{"forward reference", over, main},
		{"outer struct with unknown field size", "struct Outer {\n    field: Over\n}\n\n" + over, main},
		{"array field", "", "struct Outer {\n    field: @[1]S1000\n}\n\n" + main},
		{"array local", "", "fn main() {\n    var array: @[1]S1000\n}\n"},
		{"slice element", "", "fn take(values: ref []@[1]S1000) {}\n\n" + main},
		{"list element", "", "fn take(values: ref List[@[1]S1000]) {}\n\n" + main},
		{"slice of depth 1000", "", take + main},
		{"inferred literal", "", "fn main() {\n" + value + "    let array = @[value, true]\n    print(array + 1)\n}\n"},
		{"literal borrowed as slice", "", take + "fn main() {\n" + value + "    take((@[value, true]))\n}\n"},
		{"mixed at depth 1000", "", "struct Outer {\n    field: [1]S998\n}\n\n" + main},
		{"mixed at depth 1001", "", "struct @Outer {\n    field: [1]S999\n}\n\n" + main},
		{"empty array", "", "fn main() {\n    var array: @[0]S1000\n}\n"},
		{"empty array in struct", "", "struct @Outer {\n    field: [0]S999\n}\n\n" + main},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := tt.before + chain.String() + tt.after
			if !strings.Contains(source, "@") {
				if d := Check(parse(t, source)); d != nil {
					t.Fatal(d.Format("test.chi"))
				}
				return
			}
			source, at := marked(t, source)
			program := parse(t, source)
			want := lexer.Diagnostic{Position: at, Code: "E4012", Message: "type depth exceeds 1,000"}
			if got := Check(program); got == nil || *got != want {
				t.Fatalf("diagnostic = %v, want %v", got, want)
			}
		})
	}
}

func TestExpressionChains(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping near-limit inputs")
	}
	const n = 499_980
	const main = "fn main() {\n"
	const local = main + "    var a: i64 = 1\n"
	const end = ")\n}\n"
	literal := strings.Repeat(" + 1", n)
	tests := []struct {
		name, source  string
		code, message string
		cost          int64
	}{
		{name: "literal", source: main + "    print(1" + literal + end, cost: 256 + 8*(2*n+1)},
		{name: "float", source: main + "    print(1.0" + strings.Repeat(" + 1.0", n) + end, cost: 256 + 8*(2*n+1)},
		{name: "short circuit", source: main + "    print(true" + strings.Repeat(" and true", 220_000) +
			strings.Repeat(" or false", 225_000) + end, cost: 256 + 2*445_000 + 1},
		{name: "shifts", source: main + "    print(1" + strings.Repeat(" << 0", n/2) +
			strings.Repeat(" >> 0", n/2) + end, cost: 256 + 8 + 12*n},
		{name: "mixed precedence", source: local + "    print(a" + strings.Repeat(" + 2 * a - 1", 166_660) + end,
			cost: 256 + 8 + 8 + 8 + 8*6*166_660},
		{name: "bad first operand", source: local + "    print(@missing" + strings.Repeat(" / a", n) + end,
			code: "E3001", message: "undefined name missing"},
		{name: "bad middle operand", source: local + "    print(a" + strings.Repeat(" / a", n/2) + " / @false" +
			strings.Repeat(" / a", n/2-1) + end, code: "E4001", message: "type mismatch"},
		{name: "bad last literal", source: main + "    print(1" + literal + " + @9223372036854775808" + end,
			code: "E4004", message: "literal out of range"},
		{name: "bad field", source: local + "    print(a.@x" + strings.Repeat(".x", n-1) + end,
			code: "E4005", message: "unknown field x"},
		{name: "bad indexed target", source: local + "    a@[0]" + strings.Repeat("[0]", 333_323) + " = 1\n}\n",
			code: "E4006", message: "indexing requires a sequence and an integer index"},
		{name: "constant stop", source: "let total = 1" + literal + " @/ 0\nfn main() {}\n",
			code: "E7001", message: "constant evaluation stops: integer division by zero"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.code != "" {
				source, at := marked(t, tt.source)
				d := Check(parse(t, source))
				if d == nil || d.Code != tt.code || d.Position != at || d.Message != tt.message {
					t.Fatalf("diagnostic = %v, want %s at %v with message %q", d, tt.code, at, tt.message)
				}
				return
			}
			costs, d, err := Translate(parse(t, tt.source), "chain.chi", false, io.Discard)
			if err != nil || d != nil || costs["chdu_main"] != tt.cost {
				t.Fatalf("translate = (%v, %v, %v), want main frame cost %d", costs, d, err, tt.cost)
			}
		})
	}
}

func TestConstantChains(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping near-limit inputs")
	}
	const n = 499_980
	tests := []struct{ name, expression, cValue string }{
		{"arithmetic", "1" + strings.Repeat(" + 1", n), "(int64_t)INT64_C(" + strconv.Itoa(n+1) + ")"},
		{"short circuit", "false" + strings.Repeat(" and true", 445_000) + " and 1 / 0 == 0", "false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			_, d, err := Translate(parse(t, "let total = "+tt.expression+"\nfn main() {}\n"), "chain.chi", false, &out)
			if err != nil || d != nil || !strings.Contains(out.String(), " chdu_total = "+tt.cValue+";") {
				t.Fatalf("translate: %v, %v, want global value %s", d, err, tt.cValue)
			}
		})
	}
}

func TestFlatDeclarationAndBranchChains(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping large declaration and branch chains")
	}
	const n = 100_000
	for _, name := range []string{"constants", "struct places", "indexed places", "calls", "else if"} {
		t.Run(name, func(t *testing.T) {
			var source strings.Builder
			wantCost := int64(256)
			switch name {
			case "constants":
				for i := range n {
					fmt.Fprintf(&source, "let a%d = a%d\n", i, i+1)
				}
				fmt.Fprintf(&source, "let a%d = 1\nfn main() {}\n", n)
			case "struct places":
				const levels = 999
				for i := range levels {
					fmt.Fprintf(&source, "struct A%d {\n    x: A%d\n}\n", i, i+1)
				}
				fmt.Fprintf(&source, "struct A%d {\n    x: i64\n}\n", levels)
				source.WriteString("fn main() {\n    var a: A0 = zeroed()\n    let y = a\n    a")
				source.WriteString(strings.Repeat(".x", levels+1))
				source.WriteString(" = 1\n}\n")
				wantCost += 5 * 8
			case "indexed places":
				const levels = 499
				for i := range levels {
					fmt.Fprintf(&source, "struct A%d {\n    x: [1]A%d\n}\n", i, i+1)
				}
				fmt.Fprintf(&source, "struct A%d {\n    x: i64\n}\n", levels)
				source.WriteString("fn main() {\n    var a: A0 = zeroed()\n    a")
				source.WriteString(strings.Repeat(".x[0]", levels))
				source.WriteString(".x = 1\n}\n")
				wantCost += (3 + levels) * 8
			case "calls":
				for i := range n - 10 {
					fmt.Fprintf(&source, "fn a%d() {\n    a%d()\n}\n", i, i+1)
				}
				fmt.Fprintf(&source, "fn a%d() {}\nfn main() {\n    a0()\n}\n", n-10)
			case "else if":
				source.WriteString("fn main() {\n    if false {}")
				source.WriteString(strings.Repeat(" else if false {}", 166_660))
				source.WriteString("\n}\n")
				wantCost += 166_661
			default:
				t.Fatal("unknown chain")
			}
			costs, d, err := Translate(parse(t, source.String()), "chain.chi", false, io.Discard)
			if err != nil || d != nil || costs["chdu_main"] != wantCost {
				t.Fatalf("translate = (%v, %v, %v), want main frame cost %d", costs, d, err, wantCost)
			}
		})
	}
}

func TestNestedDeclarationChains(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping near-limit inputs")
	}
	const unaryCount = 4000
	const structCount = 70000
	for _, tt := range []struct {
		name    string
		count   int
		link    func(int) string
		end     func(int) string
		prefix  string
		main    string
		reverse bool
		code    string
		message string
	}{
		{name: "unary", count: unaryCount, link: constantLinks("- ", 240, "", -1), end: constantEnd("1")},
		{name: "unary cycle", count: unaryCount, link: constantLinks("- ", 240, "", unaryCount-1),
			end:  func(i int) string { return fmt.Sprintf("let a%d = a%d\n", i, i-1) },
			code: "E7003", message: "cycle among global constants"},
		{name: "length stop", count: 16000, prefix: "let root: [a0]u8 = zeroed()\n",
			link: constantLinks("- ", 4, "", -1), end: constantEnd("1 @/ 0"),
			code: "E7001", message: "constant evaluation stops: integer division by zero"},
		{name: "brackets reversed", count: 400, link: constantLinks("(", 240, ")", -1), end: constantEnd("1"), reverse: true},
		{name: "literal helpers", count: 499,
			link: func(i int) string {
				return fmt.Sprintf("struct A%d {\n    x: [1]A%d\n}\nlet a%d = A%d{x: [copy(a%d)]}\n", i, i+1, i, i, i+1)
			},
			end: func(i int) string {
				return fmt.Sprintf("struct A%d {\n    x: [1]i64\n}\nlet a%d = A%d{x: [1]}\n", i, i, i)
			}},
		{name: "nested layout and copy", count: 7,
			link: func(i int) string {
				array := ""
				if i%2 == 0 {
					array = strings.Repeat("[1]", 240)
				}
				return fmt.Sprintf("struct A%d {\n    x: %sA%d\n}\n", i, array, i+1)
			},
			end:  func(i int) string { return fmt.Sprintf("struct A%d {\n    x: i64\n}\n", i) },
			main: "fn main() {\n    let x: A0 = zeroed()\n    let y = copy(x)\n}\n"},
		{name: "layout error reversed", count: 60000,
			link:    func(i int) string { return fmt.Sprintf("struct A%d {\n    x: [1]A%d\n}\n", i, i+1) },
			end:     func(i int) string { return fmt.Sprintf("struct A%d {\n    x: @Missing\n}\n", i) },
			reverse: true, code: "E3001", message: "undefined name Missing"},
		{name: "struct cycle", count: structCount,
			link: func(i int) string {
				name := fmt.Sprintf("A%d", i)
				if i == structCount-1 {
					name = "@" + name
				}
				return fmt.Sprintf("struct %s {\n    x: A%d\n}\n", name, i+1)
			},
			end:  func(i int) string { return fmt.Sprintf("struct A%d {\n    x: A%d\n}\n", i, i-1) },
			code: "E4011", message: "recursive struct"},

		{name: "shared fill", count: 4095,
			link: func(i int) string { return fmt.Sprintf("let a%d = copy(a%d)\n", i, i+1) },
			end:  func(i int) string { return fmt.Sprintf("let a%d: [16384]u8 = filled(7)\n", i) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var source strings.Builder
			source.WriteString(tt.prefix)
			if tt.reverse {
				source.WriteString(tt.end(tt.count))
				for i := tt.count - 1; i >= 0; i-- {
					source.WriteString(tt.link(i))
				}
			} else {
				for i := range tt.count {
					source.WriteString(tt.link(i))
				}
				source.WriteString(tt.end(tt.count))
			}
			if tt.main == "" {
				source.WriteString("fn main() {}\n")
			} else {
				source.WriteString(tt.main)
			}
			if tt.code != "" {
				assertChainDiagnostic(t, source.String(), tt.code, tt.message)
				return
			}
			_, diagnostic, err := Translate(parse(t, source.String()), "chain.chi", false, io.Discard)
			if diagnostic != nil || err != nil {
				t.Fatalf("translate = (%v, %v)", diagnostic, err)
			}
		})
	}
}

func constantLinks(prefix string, depth int, suffix string, markAt int) func(int) string {
	prefix = strings.Repeat(prefix, depth)
	suffix = strings.Repeat(suffix, depth)
	return func(i int) string {
		mark := ""
		if i == markAt {
			mark = "@"
		}
		return fmt.Sprintf("let %sa%d = %sa%d%s\n", mark, i, prefix, i+1, suffix)
	}
}

func constantEnd(value string) func(int) string {
	return func(i int) string { return fmt.Sprintf("let a%d = %s\n", i, value) }
}

func assertChainDiagnostic(t *testing.T, source, code, message string) {
	t.Helper()
	source, at := marked(t, source)
	d := Check(parse(t, source))
	if d == nil || d.Code != code || d.Position != at || d.Message != message || d.Help != "" {
		t.Fatalf("diagnostic = %#v, want %s at %v with message %q and no help", d, code, at, message)
	}
}

func TestDeclarationDependencyDiagnosticOrder(t *testing.T) {
	for _, tt := range []struct{ source, want string }{
		{"let a = A{x: 1 / 0, y: missing}\nstruct A {\n    x: Missing\n    y: i64\n}\n", "E3001@1:24 E3001@3:8"},
		{"let b = a\nlet a: A = zeroed()\nstruct A {\n    x: Missing\n    y: [1]i64\n}\n", "E3001@4:8"},
		{"struct S0 {\n    f0: Missing\n    f1: i64\n    f2: Missing\n}\nlet c0: u8 = 1\n", "E3001@2:9"},
		{"let a = clock_ns(b)\nlet b = missing\n", "E7002@1:9 E3001@2:9"},
		{"let a = 1 / 0\nlet b = missing\n", "E7001@1:11 E3001@2:9"},
		{"let a: [b]i64 = zeroed()\nlet b = 1 / 0\nlet c = missing\n", "E7001@2:11 E3001@3:9"},
		{"let a = b + other\nlet c = another\nlet b = missing\n", "E3001@1:13 E3001@2:9 E3001@3:9"},
		// An invalid A suppresses the field shape error. A valid A exposes it.
		{"let a = A{y: b}\nstruct A {\n    x: Missing\n}\nlet b = other\n", "E3001@3:8 E3001@5:9"},
		{"let a = A{y: b}\nstruct A {\n    x: i64\n}\nlet b = other\n", "E4008@1:9 E3001@5:9"},
		{"let a: [16777216]u8 = zeroed()\nlet b = copy(a)\nlet c = copy(b)\nlet d = copy(c)\nlet e = 1 / 0\n", "E9001@5:5"},
	} {
		checkDiagnostics(t, tt.source+"fn main() {}\n", tt.want)
	}
}

func TestInvalidViewElementDeclarationDependencies(t *testing.T) {
	// A name beneath a forbidden view can close a global constant cycle.
	assertChainDiagnostic(t, `let @n: [][1]Box = zeroed()
struct Box {
    data: [n]u8
}
fn main() {}
`, "E7003", "cycle among global constants")

	// An invalid initializer does not hide the cycle.
	assertChainDiagnostic(t, `let @n: [][1]Box = zeroed(1)
struct Box {
    data: [n]u8
}
fn main() {}
`, "E7003", "cycle among global constants")

	// The forbidden view precedes the error in the length dependency.
	checkDiagnostics(t, `struct Owner {
    bad: [][1]Box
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

func TestGlobalCycleThroughInvalidView(t *testing.T) {
	for _, view := range []string{"[][1]Box", "List[Box]"} {
		t.Run(view, func(t *testing.T) {
			checkDiagnostics(t, `let b: i64 = copy(a)
let a: `+view+` = zeroed()

struct Box {
    data: [b]u8
}

fn main() {}
`, "E7003@1:5 E4020@2:8")
		})
	}
}

func TestUnknownCopyKindChain(t *testing.T) {
	var source strings.Builder
	source.WriteString("let b = a\nlet a: S39 = zeroed()\nstruct S0 {\n    x: @Missing\n}\n")
	source.WriteString("struct S1 {\n    x: S0\n}\nstruct S2 {\n    x: S1\n    y: S0\n}\n")
	for i := 3; i < 40; i++ {
		fmt.Fprintf(&source, "struct S%d {\n    x: S%d\n    y: S%d\n    z: S%d\n}\n", i, i-1, i-2, i-3)
	}
	source.WriteString("fn main() {}\n")
	assertChainDiagnostic(t, source.String(), "E3001", "undefined name Missing")
}

func TestStructLiteralLengthChain(t *testing.T) {
	const n = 3800
	unary := strings.Repeat("- ", 240)
	var source strings.Builder
	for i := range n {
		ops := unary
		if i == 0 {
			ops = unary[:len(unary)-2] + "@- "
		}
		fmt.Fprintf(&source, "struct A%d {\n    x: [%sA%d{x: 0}]u8\n}\n", i, ops, (i+1)%n)
	}
	source.WriteString("fn main() {}\n")
	assertChainDiagnostic(t, source.String(), "E4002", "operator not defined for the operand type")

	source.Reset()
	unary = strings.Repeat("- ", 235)
	for i := range n {
		ops := unary
		if i == 0 {
			ops = unary[:len(unary)-2] + "@- "
		}
		fmt.Fprintf(&source, "struct A%d {\n    x: [%s[A%d{x: 0}]]u8\n}\n", i, ops, (i+1)%n)
	}
	source.WriteString("fn main() {}\n")
	assertChainDiagnostic(t, source.String(), "E4002", "operator not defined for the operand type")
}

func TestStructLiteralLengths(t *testing.T) {
	for _, wrapper := range []struct{ name, length, code, message string }{
		{"literal", "@A{x: 1}", "E4010", "array length must be an integer"},
		{"conversion", "@i64(A{x: 1})", "E4014", "invalid conversion"},
		{"operator", "A{x: 1} @+ A{x: 2}", "E4002", "operator not defined for the operand type"},
		{"select", "@select(true, 1, A{x: 1})", "E7002", "not allowed in a constant expression"},
		{"copy", "copy(@A{x: 1})", "E7002", "not allowed in a constant expression"},
		{"array literal", "@[A{x: 1}]", "E4010", "array length must be an integer"},
		{"field access", "A{x: 1}@.x", "E7002", "not allowed in a constant expression"},
		{"comparison", "A{x: 1} @== A{x: 2}", "E4002", "operator not defined for the operand type"},
		{"parentheses", "(@A{x: 1})", "E4010", "array length must be an integer"},
		{"field shape", "@A{y: 1}", "E4008", "struct literal must list all fields in declaration order"},
	} {
		for _, context := range []struct{ name, source string }{
			{"field", "struct A {\n    x: [%s]i64\n}\nfn main() {}\n"},
			{"global", "struct A {\n    x: i64\n}\nlet a: [%s]i64 = zeroed()\nfn main() {}\n"},
			{"body", "struct A {\n    x: i64\n}\nfn main() {\n    var a: [%s]i64\n}\n"},
			{"parameter", "struct A {\n    x: i64\n}\nfn f(a: [%s]i64) {}\nfn main() {}\n"},
			{"result", "struct A {\n    x: i64\n}\nfn f() -> [%s]i64 {\n    return zeroed()\n}\nfn main() {}\n"},
		} {
			t.Run(wrapper.name+"/"+context.name, func(t *testing.T) {
				assertChainDiagnostic(t, fmt.Sprintf(context.source, wrapper.length), wrapper.code, wrapper.message)
			})
		}
	}
	assertChainDiagnostic(t, "struct A {\n    x: [@i64(A{x: 1})]i64\n}\nlet a: A = zeroed()\nfn main() {}\n",
		"E4014", "invalid conversion")
	checkDiagnostics(t, "struct A {\n    x: [select(true, 1, A{x: a})]i64\n}\nlet a: A = zeroed()\nfn main() {}\n",
		"E7002@2:9 E7003@4:5")
	assertChainDiagnostic(t, "struct A {\n    x: i64\n}\nlet @a: [A{x: b}]i64 = zeroed()\nlet b = a\nfn main() {}\n",
		"E7003", "cycle among global constants")
	assertChainDiagnostic(t, "struct A {\n    x: [@B{y: b}]u8\n}\nstruct B {\n    y: [a]u8\n}\nlet a: A = zeroed()\nlet b = 1\nfn main() {}\n",
		"E4010", "array length must be an integer")
}
