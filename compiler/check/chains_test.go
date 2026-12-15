package check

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
			code: "E4006", message: "indexing requires an array and an integer index"},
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
				for i := range n {
					fmt.Fprintf(&source, "struct A%d {\n    x: A%d\n}\n", i, i+1)
				}
				fmt.Fprintf(&source, "struct A%d {\n    x: i64\n}\n", n)
				source.WriteString("fn main() {\n    var a: A0 = zeroed()\n    a")
				source.WriteString(strings.Repeat(".x", n+1))
				source.WriteString(" = 1\n}\n")
				wantCost += 3 * 8
			case "indexed places":
				const levels = 60_000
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
