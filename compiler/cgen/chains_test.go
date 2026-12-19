package cgen

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
)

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
		name, source string
		cost         int64
	}{
		{name: "literal", source: main + "    print(1" + literal + end, cost: 256 + 8*(2*n+1)},
		{name: "float", source: main + "    print(1.0" + strings.Repeat(" + 1.0", n) + end, cost: 256 + 8*(2*n+1)},
		{name: "short circuit", source: main + "    print(true" + strings.Repeat(" and true", 220_000) +
			strings.Repeat(" or false", 225_000) + end, cost: 256 + 2*445_000 + 1},
		{name: "shifts", source: main + "    print(1" + strings.Repeat(" << 0", n/2) +
			strings.Repeat(" >> 0", n/2) + end, cost: 256 + 8 + 12*n},
		{name: "mixed precedence", source: local + "    print(a" + strings.Repeat(" + 2 * a - 1", 166_660) + end,
			cost: 256 + 8 + 8 + 8 + 8*6*166_660},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
	for _, tt := range []struct {
		name    string
		count   int
		link    func(int) string
		end     func(int) string
		main    string
		reverse bool
	}{
		{name: "unary", count: unaryCount, link: constantLinks("- ", 240, "", -1), end: constantEnd("1")},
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
		{name: "shared fill", count: 4095,
			link: func(i int) string { return fmt.Sprintf("let a%d = copy(a%d)\n", i, i+1) },
			end:  func(i int) string { return fmt.Sprintf("let a%d: [16384]u8 = filled(7)\n", i) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var source strings.Builder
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
