package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
)

func TestFlowDiagnostics(t *testing.T) {
	for _, test := range []struct{ name, code, body string }{
		{"8.1 one branch assigns", "E5001", "var x: i32\nif clock_ns() > 0 {\n    x = 1\n}\nprint(@x)"},
		{"8.1 compound reads before writing", "E5001", "var x: i32\n@x += 1"},
		{"read of a grouped field", "E5001", "var p: Point\nprint((@p).x)"},
		{"read of a copied place", "E5001", "var b: Bag\nlet x = copy((@b).items)"},
		{"index in target still reads", "E5001", "var a: [1]i32 = zeroed()\nvar i: i32\na[@i] = 1"},
		{"assignment reads rhs first", "E5001", "var x: i32\nx = @x"},
		{"literal and rhs checked", "E5001", "var x: bool\nif false and @x {}"},
		{"literal or rhs checked", "E5001", "var x: bool\nif true or @x {}"},
		{"literal range may skip", "E5001", "var x: i32\nfor i in 0..1 {\n    x = 1\n}\nprint(@x)"},
		{"literal condition loop may skip", "E5001", "var x: i32\nfor true {\n    x = 1\n}\nprint(@x)"},
		{"break without assigning", "E5001", "var x: i32\nfor {\n    if true {\n        break\n    }\n    x = 1\n    break\n}\nprint(@x)"},
		{"8.2 field assignment", "E5004", "var p: Point\n@p.x = 1"},
		{"8.2 index assignment", "E5004", "var a: [2]i32\n@a[0] = 1"},
		{"8.2 nested field assignment", "E5004", "var a: [2]Point\n@a[0].len = 1"},
		{"8.1 nested compound assignment reads a struct field named len", "E5001", "var a: [2]Point\n@a[0].len += 1"},
		{"lower code on same target", "E5001", "var a: [2]i32\n@a[0] += 1"},
		{"target anchor before index read", "E5004", "var a: [2]i32\nvar i: i32\n@a[i] = 1"},
		{"8.4 twice", "E5002", "let x: i32\nx = 1\n@x = 2\nprint(x)"},
		{"8.4 despite immediate break", "E5002", "let x: i32\nfor i in 0..1 {\n    @x = 1\n    break\n}"},
		{"8.4 despite immediate return", "E5002", "let x: i32\nfor {\n    @x = 1\n    return\n}"},
		{"let in enclosing loop", "E5002", "for {\n    let x: i32\n    for {\n        @x = 1\n        break\n    }\n}"},
		{"let assigned on a possible incoming path", "E5002", "let x: i32\nif true {\n    x = 1\n}\n@x = 2"},
		{"8.6 after empty infinite loop", "E5006", "for {}\n@print(1)"},
		{"8.6 after return", "E5006", "return\n@print(1)"},
		{"8.6 after continue", "E5006", "for {\n    continue\n    @break\n}"},
		{"8.6 after break", "E5006", "for {\n    break\n    @print(1)\n}"},
		{"8.6 after both branches return", "E5006", "if true {\n    return\n} else {\n    return\n}\n@print(1)"},
		{"8.6 inner break does not leave outer loop", "E5006", "for {\n    for {\n        break\n    }\n}\n@print(1)"},
		{"8.6 ignores 8.1 at the same anchor", "E5006", "var x: i32\nreturn\n@x += 1"},
		{"8.6 ignores 8.2 at the same anchor", "E5006", "var p: Point\nreturn\n@p.x = 1"},
		{"8.6 ignores 8.4 at the same anchor", "E5006", "let x: i32\nx = 1\nreturn\n@x = 2"},
		{"7.7 break outside loop", "E5007", "if true {\n    @break\n}"},
		{"7.7 continue outside loop", "E5007", "@continue"},
		{"earlier anchor outranks lower code", "E5007", "if true {\n    @break\n}\nvar x: i32\nprint(x)"},
		{"phase 5 outranks earlier phase 6", "E3001", "var x: i32\nprint(x)\nprint(@missing)"},
		{"immutable compound assignment is phase 5", "E5003", "let x: i32\n@x += 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireFlowError(t, inMain(test.body), test.code)
		})
	}

	t.Run("8.5 missing return at end of function", func(t *testing.T) {
		requireFlowError(t, "fn main() {}\nfn pick(c: bool) -> i32 {\n    if c {\n        return 1\n    }\n@}", "E5005")
	})
}

func requireFlowError(t *testing.T, source, code string) {
	t.Helper()
	text, at := marked(t, source)
	got := Check(parse(t, text))
	if got == nil || got.Code != code || got.Position != at || got.Help != "" {
		t.Fatalf("got %#v, want %s at %v with no help line", got, code, at)
	}
}

func TestArrayLengthFlow(t *testing.T) {
	t.Run("6.11 unassigned places", func(t *testing.T) {
		source := `struct Bag {
    items: [5]i32
}

fn main() {
    var a: [4]i32
    var grid: [2][3]i32
    var b: Bag
    print(a.len)
    print(grid[0].len)
    print(b.items.len)
}`
		if got := Check(parse(t, source)); got != nil {
			t.Fatal(got.Format("test.chi"))
		}
	})

	t.Run("6.11 length in larger expressions and control flow", func(t *testing.T) {
		source := `fn main() {
    var a: [4]i32
    var grid: [2][3]i32
    let n = (a).len + 1
    for i in grid[0].len..a.len {
        print(i)
    }
    if grid[0].len < n {
        print(a.len + 1)
    }
    for a.len < n {
        break
    }
}`
		if got := Check(parse(t, source)); got != nil {
			t.Fatal(got.Format("test.chi"))
		}
	})

	t.Run("6.11 unassigned index", func(t *testing.T) {
		requireFlowError(t, `fn main() {
    var grid: [2][3]i32
    var i: i64
    print(grid[@i].len)
}`, "E5001")
	})

	t.Run("6.11 unassigned argument in receiver call", func(t *testing.T) {
		requireFlowError(t, `fn make_array(n: i64) -> [1]i64 {
    return [n]
}

fn main() {
    var n: i64
    print(make_array(@n).len)
}`, "E5001")
	})

	t.Run("6.11 unassigned element in array temporary", func(t *testing.T) {
		requireFlowError(t, inMain("var n: i64\nprint([@n].len)"), "E5001")
	})

	t.Run("6.11 struct field named len still reads the place", func(t *testing.T) {
		requireFlowError(t, inMain("var p: Point\nprint(@p.len)"), "E5001")
	})
}

func TestAcceptedFlow(t *testing.T) {
	for _, body := range []string{
		"let x: i32\nif clock_ns() > 0 {\n    x = 1\n} else {\n    x = 2\n}\nprint(x)",
		"var p: Point\np = Point{x: 0, len: 0}\np.x = 1",
		"for {\n    break\n}\nprint(1)",
		"for {\n    if true {\n        break\n    }\n}",
		"let x: i32\nif true {\n    x = 1\n    return\n}\nx = 2\nprint(x)",
		"var x: i32\nfor {\n    if true {\n        x = 1\n        break\n    } else if false {\n        continue\n    } else {\n        return\n    }\n}\nprint(x)",
		"for i in 0..1 {\n    let x: i64\n    x = i\n    print(x)\n}",
		"assert(false)\nprint(1)",
	} {
		if got := Check(parse(t, inMain(body))); got != nil {
			t.Errorf("%s\n%s", body, got.Format("test.chi"))
		}
	}

	source := `fn pick(c: bool) -> i32 {
    if c {
        return 1
    } else {
        return 2
    }
}
fn spin() -> i32 {
    for {}
}
fn main() {}`
	if got := Check(parse(t, source)); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
}

func TestFlowBindingCountsPerFunction(t *testing.T) {
	functions := []struct {
		name  string
		count int
	}{
		{"main", 0},
		{"one", 1},
		{"two", 2},
		{"three", 3},
		{"four", 4},
		{"seven", 7},
		{"eight", 8},
		{"one_again", 1},
	}
	source := func(unassigned string) string {
		var out strings.Builder
		for _, fn := range functions {
			if fn.count == 0 {
				fmt.Fprintf(&out, "fn %s() {}\n", fn.name)
				continue
			}
			fmt.Fprintf(&out, "fn %s() {\n", fn.name)
			for i := 0; i < fn.count; i++ {
				fmt.Fprintf(&out, "    var v%d: i64\n", i)
				if fn.name == unassigned && i == fn.count-1 {
					fmt.Fprintf(&out, "    print(@v%d)\n", i)
				} else {
					fmt.Fprintf(&out, "    v%d = 1\n    print(v%d)\n", i, i)
				}
			}
			out.WriteString("}\n")
		}
		return out.String()
	}

	t.Run("all assigned", func(t *testing.T) {
		if got := Check(parse(t, source(""))); got != nil {
			t.Fatal(got.Format("test.chi"))
		}
	})
	// Rule 8.1 applies to the last binding of each nonempty function.
	for _, fn := range functions[1:] {
		t.Run(fn.name, func(t *testing.T) {
			requireFlowError(t, source(fn.name), "E5001")
		})
	}
}

func TestFlowLoopDepthPerFunction(t *testing.T) {
	const nested = `fn nested() {
    for i in 0..1 {
        for j in 0..1 {
            let y: i64
            y = i + j
            print(y)
        }
    }
}
`
	const outside = `fn outside() {
    let x: i64
    for i in 0..1 {
        @x = i
    }
}
`
	// Rule 8.4 uses the declaration depth in the current function.
	for _, test := range []struct{ name, source string }{
		{"nested first", nested + outside},
		{"outside first", outside + nested},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireFlowError(t, test.source+"fn main() {}\n", "E5002")
		})
	}
}

func TestFrameCostExamples(t *testing.T) {
	one := "    let a: [4194304]i32 = zeroed()\n"
	two := one + "    let b: [4194304]i32 = zeroed()\n"
	requireFlowError(t, "fn @big() {\n"+two+"}\nfn main() {}", "E4019")
	if got := Check(parse(t, "fn big() {\n"+one+"}\nfn main() {}")); got != nil {
		t.Fatal(got.Format("test.chi"))
	}
	flowError := "    var x: i32\n    print(x)\n"
	requireFlowError(t, "fn @big() {\n"+flowError+two+"}\nfn main() {}", "E4019")
	requireFlowError(t, "fn first() {\n    var x: i32\n    print(@x)\n}\nfn big() {\n"+two+"}\nfn main() {}", "E5001")
	requireFlowError(t, "fn big() {\n"+two+"}\nfn main() {\n    print(@missing)\n}", "E3001")
	requireFlowError(t, "fn @big() {\n    return\n"+two+"}\nfn main() {}", "E4019")
}

func TestFrameCostAtBudget(t *testing.T) {
	for _, test := range []struct {
		name, prelude, params, result, body string
		extra                               int
	}{
		{"place exclusions", "", "", "", `    var a: [4]i32 = zeroed()
    var x: i32 = 0
    x = x + 1
    a[0] += x
    print((a)[0])
    let b = copy((a))
    let c = b.len
`, 124},
		{"nested assignment targets", `struct Item {
    x: i32
    len: i32
}

struct Bag {
    items: [2]Item
}

`, "", "", `    var b: Bag = zeroed()
    b.items[0].x = 4
    b.items[0].x += 3
    b.items[1].len = 9
    b.items[1].len += 1
    print(b.items[0].x)
    print(b.items[1].len)
`, 104}, // Two Bags and six index/value pairs.
		{"temporary receivers", "fn grid() -> [2][3]i32 {\n    return zeroed()\n}\n", "", "", `    print(((grid()))[0][0])
    let n = grid().len
`, 96},
		{"signature range and folded minus", "", "p: i32", " -> i64", `    for i in p..1 {
        if true {
            break
        }
    }
    return -1
`, 33},
		{"parenthesized literal under unary minus", "", "", "", "    print(-(1))\n", 16},
		{"zero length and struct padding", "struct Pair {\n    empty: [0]i32\n    value: i64\n}\n", "", "", "    let p: Pair = zeroed()\n", 32},
		{"copy with indexed operand", "", "", "", `    let a: [2][3]i32 = zeroed()
    let b = copy(a[0])
`, 80},
	} {
		t.Run(test.name, func(t *testing.T) {
			const maxSize = 16 * 1024 * 1024
			padding := stackBudget - 3*maxSize - 256 - test.extra
			source := test.prelude + "fn %s(" + test.params + ")" + test.result + " {\n" +
				strings.Repeat("    var pad%s: [16777216]u8\n", 3) +
				"    var pad_d: [%d]u8\n" + test.body + "}\nfn main() {}"
			exact := fmt.Sprintf(source, "big", "_a", "_b", "_c", padding)
			if got := Check(parse(t, exact)); got != nil {
				t.Fatalf("exactly at budget: %s", got.Format("test.chi"))
			}
			requireFlowError(t, fmt.Sprintf(source, "@big", "_a", "_b", "_c", padding+1), "E4019")
		})
	}
}

func TestUnaryResultAtFrameBudget(t *testing.T) {
	// 11.3 counts the 256-byte base, the one-byte parameter, the read of
	// x and each unary result. The uninitialized locals contribute only
	// their declared sizes.
	const source = `fn %s(x: u8) {
    var pad_a: [16777216]u8
    var pad_b: [16777216]u8
    var pad_c: [16777216]u8
    var pad_d: [16776957]u8
    print(%sx)
}

fn main() {}
`
	program := parse(t, fmt.Sprintf(source, "big", "~"))
	c, diagnostic := analyze(program)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	if cost := c.Body(c.names[declarationKey{name: "big"}].(*ast.Function)).FrameCost(); cost != 64*1024*1024 {
		t.Errorf("frame cost = %d, want 64 MiB", cost)
	}
	requireFlowError(t, fmt.Sprintf(source, "@big", "~~"), "E4019")
}
