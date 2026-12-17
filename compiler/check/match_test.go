package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestMatchAndPropagationDiagnostics(t *testing.T) {
	const prefix = `union Shape {
    Zero
    Round(i32)
    Box
    Empty
}

fn main() {
`
	for _, tt := range []struct{ body, code, help string }{
		{"@match Shape.Zero {\n    Shape.Box {}\n}", "E4026", "`Zero`, `Round`, `Empty`"},
		{"@match Some(1) {}", "E4026", "`None`, `Some`"},
		{"@match ok_or(Some(1), true) {}", "E4026", "`Ok`, `Err`"},
		{"match Shape.Zero {\n    @Round(radius) {}\n}", "E4024", "`Shape.Round(radius) {`"},
		{"match Shape.Zero {\n    @Zero {}\n}", "E4024", "`Shape.Zero {`"},
		{"match Shape.Zero {\n    Shape.@Unknown {}\n}", "E4005", ""},
		{"match Shape.Zero {\n    Shape.@Round {}\n}", "E4007", ""},
		{"match Shape.Zero {\n    Shape.Box {}\n    @Shape.Box {}\n}", "E4025", ""},
		{"match ((@1)) {}", "E4023", ""},
		{"let x = (1)@?", "E4027", ""},
		{"let x = Some(1)@?", "E4028", "make a `Result` of an `Option` with `ok_or`, or write a `match`"},
		{"let x: Option[u8] = checked_rem(1, @256)", "E4004", ""},
		{"let x: i64 = @checked_mul(None, None)", "E4001", ""},
		{"let x = saturating_sub(@true, false)", "E4001", ""},
		{"defer @checked_div(Some(0)?)", "E4017", ""},
		{"defer print(" + strings.Repeat("saturating_add(1, ", 253) + "Some(1)@?" + strings.Repeat(")", 253) + ")", "E5010", ""},
	} {
		source, at := marked(t, prefix+tt.body+"\n}")
		d := Check(parse(t, source))
		if d == nil || d.Code != tt.code || d.Position != at || !strings.Contains(d.Help, tt.help) || tt.help == "" && d.Help != "" {
			t.Errorf("%s: got %+v, want %s at %v with %q", tt.body, d, tt.code, at, tt.help)
		}
	}
}

func TestMatchSuppression(t *testing.T) {
	for _, tt := range []struct{ body, codes string }{
		{"match missing {\n    Wrong(x) {\n        print(x)\n    }\n}", "E3001"},
		{"match 1 {\n    Wrong(x) {}\n}", "E4023"},
		{"match Some(1) {\n    Wrong(x) {}\n    Wrong {}\n}", "E4024 E4024"},
		{"match Some(1) {\n    None(x) {\n        print(x)\n    }\n}", "E4007 E4026"},
		{"match Some(1) {\n    Some {}\n    Some(y) {}\n}", "E4007 E4025 E4026"},
		{"let x: bool = Some(1)?", "E4028"},
		{"let x = missing?", "E3001"},
		{"defer print(missing?)", "E3001 E5010"},
		{"defer checked_add(missing?)", "E4017"},
		{"let x: bool = checked_add(None, None)", "E4001"},
	} {
		p := parse(t, "fn main() {\n"+tt.body+"\n}")
		var codes []string
		c := newChecker(p, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
		c.declare(p)
		c.bodyInfo = newBodyInfo(p)
		c.checkBodies(p)
		if got := strings.Join(codes, " "); got != tt.codes {
			t.Errorf("%s: got %s, want %s", tt.body, got, tt.codes)
		}
	}
}

func TestMatchLimits(t *testing.T) {
	var src strings.Builder
	src.WriteString("union U {\n")
	for i := range 65536 {
		fmt.Fprintf(&src, "    C%d\n", i)
	}
	src.WriteString("}\n\nfn main() {\n    match U.C0 {\n")
	for i := range 65536 {
		fmt.Fprintf(&src, "        U.C%d {}\n", 65535-i)
	}
	src.WriteString("    }\n}\n")
	checkedV003(t, src.String())
	requireFlowError(t, strings.Replace(src.String(), "U.C0 {}", "@U.C1 {}", 1), "E4025")

	// 127 matches and arms, the function body and one call open 256 brackets.
	src.Reset()
	src.WriteString("fn main() {\n")
	for i := range 127 {
		indent := strings.Repeat("    ", 2*i+1)
		fmt.Fprintf(&src, "%smatch Some(1) {\n%s    None {}\n%s    Some(x%d) {\n", indent, indent, indent, i)
	}
	src.WriteString(strings.Repeat("    ", 255) + "defer print(x126)\n")
	for i := 254; i >= 0; i-- {
		src.WriteString(strings.Repeat("    ", i) + "}\n")
	}
	checkedV003(t, src.String())
}

func TestPropagationFlow(t *testing.T) {
	const valid = `fn take(x: mut i64, y: i64) {}

fn work(o: Option[i64]) -> Option[i64] {
    var v: i64
    for {
        arena a(64) {
            defer print(1)
            match o {
                None {
                    continue
                }
                Some(n) {
                    v = n + o?
                    defer print(v)
                    break
                }
            }
        }
    }
    return Some(v)
}

fn main() {}
`
	checkedV003(t, valid)
	checkedV003(t, strings.Replace(valid, "print(v)", "take(mut v, n)", 1))
	conflict, at := marked(t, strings.Replace(valid, "print(v)", "take(@mut v, v)", 1))
	if d := Check(parse(t, conflict)); d == nil || d.Code != "E5009" || d.Position != at || !strings.Contains(d.Help, "Bind the value") {
		t.Errorf("want overlapping deferred borrow at %v, got %+v", at, d)
	}
	requireFlowError(t, strings.Replace(valid, "print(1)", "take(mut @v, 0)", 1), "E5001")
	requireFlowError(t, strings.Replace(valid, "print(v)", "take(mut @n, v)", 1), "E5003")
	requireFlowError(t, strings.Replace(valid, "print(v)", "take(mut v, o@?)", 1), "E5010")
	requireFlowError(t, strings.Replace(valid, "print(1)", "print(@v)", 1), "E5001")
	requireFlowError(t, strings.Replace(strings.Replace(valid, "break", "continue", 1), "return Some(v)", "@return Some(v)", 1), "E5006")
	requireFlowError(t, strings.Replace(valid, "v = n + o?", "let x = @v + o?", 1), "E5001")
	requireFlowError(t, strings.Replace(valid, "defer print(v)", "return None\n                    @defer print(v)", 1), "E5006")
}

func TestMatchFrameCost(t *testing.T) {
	const source = `fn f(o: Option[i64]) -> Option[i64] {
    match o {
        Some(n) {
            defer print(n)
            return Some(o?)
        }
        None {
            return None
        }
    }
}

fn main() {}
`
	c := checkedV003(t, source)
	// Base, parameter, result, match operand, payload, deferred argument,
	// Some, propagation result, propagation operand, None.
	const want = 256 + 16 + 16 + 16 + 8 + 8 + 16 + 8 + 16 + 16
	if got := c.bodyInfo.frameCosts[c.names["f"].(*ast.Function)]; got != want {
		t.Fatalf("cost %d, want %d", got, want)
	}
	const chunk = stackBudget / 4
	padded := func(extra int) string {
		locals := fmt.Sprintf("    var a: [%d]u8\n    var b: [%d]u8\n    var c: [%d]u8\n    var d: [%d]u8\n", chunk, chunk, chunk, chunk-want+extra)
		return strings.Replace(source, "    match", locals+"    match", 1)
	}
	checkedV003(t, padded(0))
	requireFlowError(t, strings.Replace(padded(1), "fn f", "fn @f", 1), "E4019")
}

func TestDistinctArithmeticPropagation(t *testing.T) {
	const source = `type Count = distinct u8

fn f(n: Count) -> Result[bool, Count] {
    let value: Option[Count] = checked_add(1, 2)
    let next = saturating_mul(2, n)
    let x: Count = ok_or(value, next)?
    return Ok(x == n)
}

fn main() {}
`
	checkedV003(t, source)
	mismatch := strings.Replace(source, "bool, Count", "bool, u8", 1)
	sourceText, at := marked(t, strings.Replace(mismatch, "next)?", "next)@?", 1))
	if d := Check(parse(t, sourceText)); d == nil || d.Code != "E4028" || d.Position != at {
		t.Fatalf("got %+v, want E4028 at %v", d, at)
	}
}
