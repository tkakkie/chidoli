package cgen

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"text/scanner"
)

const loopDefinition = `static inline __attribute__\(\(always_inline\)\) void `

func loopFunctionNames(code, owner string) []string {
	pattern := regexp.MustCompile(`(?m)^` + loopDefinition + `(chdg_[0-9]+_chdu_` + owner + `)\(`)
	var names []string
	for _, match := range pattern.FindAllStringSubmatch(code, -1) {
		names = append(names, match[1])
	}
	return names
}

func generatedFunction(t *testing.T, code, name string) string {
	t.Helper()
	return generatedSymbol(t, code, "chdu_"+name)
}

func generatedSymbol(t *testing.T, code, name string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^static .* ` + name + `\([^\n]*\) \{\n`)
	loc := pattern.FindStringIndex(code)
	if loc == nil {
		t.Fatalf("missing definition of %s", name)
	}
	body := code[loc[1]:]
	var tokens scanner.Scanner
	tokens.Init(strings.NewReader(body))
	tokens.Mode = scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
	depth := 1
	for token := tokens.Scan(); token != scanner.EOF; token = tokens.Scan() {
		switch token {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return body[:tokens.Position.Offset]
			}
		}
	}
	t.Fatalf("missing end of %s", name)
	return ""
}

func TestColumnLoopWorkloadShape(t *testing.T) {
	source, err := os.ReadFile("../../bench/runtime/workloads/particles_columns.chi")
	if err != nil {
		t.Fatal(err)
	}
	code := translateConstantData(t, string(source))
	body := generatedFunction(t, code, "step_columns")
	names := loopFunctionNames(code, "step_columns")
	if len(names) != 2 {
		t.Fatalf("expected two loop functions, got %v", names)
	}
	for _, name := range names {
		helper := generatedSymbol(t, code, name)
		if strings.Count(body, name+"(") != 1 || strings.Count(helper, "for (int64_t chdu_i = ") != 1 ||
			strings.Contains(helper, "CHD_INDEX(") || strings.Contains(helper, "chd_vec_update") {
			t.Errorf("unexpected first copy in %s:\n%s", name, helper)
		}
	}
	copies := strings.Split(body, "for (int64_t chdu_i = ")
	if len(copies) != 5 || strings.Count(body, ">= 0 &&") != 3 ||
		strings.Count(body, "<= (int64_t)chdu_ps.len") != 3 {
		t.Fatalf("expected three guarded pairs of loops:\n%s", body)
	}
	for i := range 4 {
		first := i == 2
		copy := copies[i+1]
		if got := strings.Count(copy, "CHD_INDEX("); (first && got != 0) || (!first && got != 2) {
			t.Errorf("copy %d has %d index checks", i, got)
		}
		if got := strings.Count(copy, "chd_used += chd_cost_step_one;"); got != i/2 {
			t.Errorf("copy %d has %d step_one charges", i, got)
		}
	}
}

func TestColumnLoopEligibility(t *testing.T) {
	const header = `type Metres = distinct f32

struct Row {
    pos: f32
}

fn touch(x: mut f32) {}

fn step(ps: mut soa []Row, other: ref soa []Row, a: ref soa [2]Row, n: i64, scalar: mut f32, borrowed: ref f32) {
    var sum: f32 = 0.0
`
	for _, tc := range []struct {
		name, body   string
		copies       int
		loopFunction bool
	}{
		{"independent", "ps[(i)].pos += 1.0", 2, true},
		{"local assignment and safe conversions", "var v = f32(i)\n        v += f32(ps.len)\n        ps[i].pos = v", 2, true},
		{"two slices", "ps[i].pos = other[i].pos", 2, false},
		{"nested loop", "ps[i].pos = 1.0\n        if true {\n            for false {}\n        }", 1, false},
		{"column array", "let x = a[i].pos", 1, false},
		{"not the counter", "ps[0].pos = 1.0", 1, false},
		{"local slice", "arena mem(32) {\n            var local: soa []Row = alloc_zeroed(mut mem, 2)\n            local[i].pos = 1.0\n        }", 1, false},
		{"only proved checks", "ps[i].pos = 1.0", 1, false},
		{"some proved checks", "ps[i].pos = other[i].pos", 2, false},
		{"floating sum", "sum += ps[i].pos", 2, false},
		{"predecessor", "ps[i].pos = ps[i - 1].pos", 2, false},
		{"mut parameter read", "ps[i].pos += scalar", 2, false},
		{"ref parameter read", "ps[i].pos += borrowed", 2, false},
		{"outside struct read", "ps[i].pos = outside.pos", 2, false},
		{"other slice length", "ps[i].pos = f32(other.len)", 2, false},
		{"array field", "ps[i].pos = 1.0", 2, false},
		{"call", "touch(mut ps[i].pos)", 2, false},
		{"builtin", "ps[i].pos = sqrt(ps[i].pos)", 2, false},
		{"break", "ps[i].pos += 1.0\n        break", 2, false},
		{"continue", "ps[i].pos += 1.0\n        continue", 2, false},
		{"return", "ps[i].pos += 1.0\n        return", 2, false},
		{"conversion check", "ps[i].pos = f32(i32(i))", 2, false},
		{"proved integer check", "ps[i].pos = f32(i + 0)", 2, true},
		{"integer check", "ps[i].pos = f32(i + 2)", 2, false},
		{"condition", "if scalar > 0.0 {\n            ps[i].pos = 1.0\n        }", 2, false},
		{"then branch", "if i > 0 {\n            sum += ps[i].pos\n        }", 2, false},
		{"else if branch", "if i > 0 {\n            ps[i].pos = 1.0\n        } else if i < 0 {\n            sum += ps[i].pos\n        }", 2, false},
		{"else branch", "if i > 0 {\n            ps[i].pos = 1.0\n        } else {\n            sum += ps[i].pos\n        }", 2, false},
		{"binding", "let v = scalar\n        ps[i].pos = v", 2, false},
		{"right operand", "ps[i].pos = 1.0 + scalar", 2, false},
		{"struct literal", "ps[i] = Row{pos: scalar}", 2, false},
		{"proved unary integer check", "ps[i].pos = f32(-i)", 2, true},
		{"unary integer check", "ps[i].pos = f32(-n)", 2, false},
		{"match", "match Some(ps[i].pos) {\n            Some(v) {\n                ps[i].pos = v\n            }\n            None {}\n        }", 2, false},
		{"defer", "defer touch(mut sum)\n        ps[i].pos = 1.0", 2, false},
		{"option field", "ps[i].pos = 1.0", 2, false},
		{"nested array field", "ps[i].pos = 1.0", 2, false},
		{"nested plain field", "ps[i].pos = 1.0", 2, true},
		{"independent branches", "if i > 0 {\n            ps[i] = Row{pos: 1.0}\n        } else {\n            ps[i].pos = -ps[i].pos\n        }", 2, true},
		{"most calls", strings.Repeat("touch(mut ps[i].pos)\n        ", 8), 2, false},
		{"many conversions", strings.Repeat("ps[i].pos = f32(Metres(ps[i].pos))\n        ", 17), 2, true},
		{"most arguments", "touch_all(mut ps[i].pos, " + strings.Repeat("1.0, ", 13) + "1.0)", 2, false},
		{"too many arguments", "touch_all(mut ps[i].pos, " + strings.Repeat("1.0, ", 14) + "1.0)", 1, false},
		{"most compound assignments", "ps[i].pos = 1.0\n        " + strings.Repeat("sum /= 3.0\n        ", 16), 2, false},
		{"too many compound assignments", "ps[i].pos = 1.0\n        " + strings.Repeat("sum /= 3.0\n        ", 17), 1, false},
		{"many divisions and updates of the element", strings.Repeat("ps[i].pos = ps[i].pos / 3.0\n        ps[i].pos /= 3.0\n        ", 17), 2, true},
		{"too many updates with a narrow index", "ps[i].pos = 1.0\n        " + strings.Repeat("ps[narrow].pos /= 3.0\n        ", 17), 1, false},
		{"too many swizzles", "ps[i].pos = 1.0\n        " + strings.Repeat("sum = Vec3{x: 1.0, y: 2.0, z: 3.0}.xy.x\n        ", 17), 1, false},
		{"too many arguments of an external function", "outside(" + strings.Repeat("ps[i].pos, ", 15) + "1.0)", 1, false},
		{"loop after a refused one", strings.Repeat("touch(mut ps[i].pos)\n        ", 9) + "ps[i].pos = 1.0\n    }\n    for i in 0..n {\n        touch(mut ps[i].pos)", 3, false},
		{"field of a later constant", "ps[i].pos += table.pos", 2, false},
		{"field of a vector constant", "ps[i].pos += direction.x", 2, false},
		{"too many calls", strings.Repeat("touch(mut ps[i].pos)\n        ", 9), 1, false},
		{"most calls of two loops", strings.Repeat("touch(mut ps[i].pos)\n        ", 7) + "ps[i].pos = 1.0\n    }\n    for i in 0..n {\n        touch(mut ps[i].pos)", 4, false},
		{"too many calls of two loops", strings.Repeat("touch(mut ps[i].pos)\n        ", 8) + "ps[i].pos = 1.0\n    }\n    for i in 0..n {\n        touch(mut ps[i].pos)", 3, false},
		{"proved compound integer check", "var k = i\n        k += 0\n        ps[i].pos = f32(k)", 2, true},
		{"compound integer check", "var k = i\n        k += 1\n        ps[i].pos = f32(k)", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, end := header, "n"
			switch tc.name {
			case "only proved checks", "some proved checks":
				end = "ps.len"
			case "too many updates with a narrow index":
				source += "    let narrow: u8 = 0\n"
			case "outside struct read":
				source += "    let outside = Row{pos: 1.0}\n"
			case "array field":
				source = strings.Replace(source, "    pos: f32\n", "    pos: f32\n    extra: [2]u8\n", 1)
			case "option field":
				source = strings.Replace(source, "    pos: f32\n", "    pos: f32\n    extra: Option[f32]\n", 1)
			case "nested array field":
				source = "struct Inner {\n    values: [2]u8\n}\n\n" + strings.Replace(source, "    pos: f32\n", "    pos: f32\n    extra: Inner\n", 1)
			case "nested plain field":
				source = "struct Inner {\n    value: Vec2\n}\n\n" + strings.Replace(source, "    pos: f32\n", "    pos: f32\n    extra: Inner\n", 1)
			}
			source += "    for i in 0.." + end + " {\n        " + tc.body + "\n    }\n}\n\nfn main() {}\n"
			switch tc.name {
			case "most arguments", "too many arguments":
				source += "\nfn touch_all(x: mut f32"
				for i := range strings.Count(tc.body, "1.0") {
					source += fmt.Sprintf(", a%d: f32", i)
				}
				source += ") {}\n"
			case "too many arguments of an external function":
				source += "\nextern \"outside\" fn outside(a0: f32"
				for i := range 15 {
					source += fmt.Sprintf(", a%d: f32", i+1)
				}
				source += ")\n"
			case "field of a later constant":
				source += "\nlet table = Row{pos: 1.0}\n"
			case "field of a vector constant":
				source += "\nlet direction = Vec2{x: 1.0, y: 2.0}\n"
			}
			code := translateConstantData(t, source)
			body := generatedFunction(t, code, "step")
			names := loopFunctionNames(code, "step")
			for _, name := range names {
				body += generatedSymbol(t, code, name)
			}
			if got := strings.Count(body, "for (int64_t chdu_i = "); got != tc.copies {
				t.Errorf("got %d copies, want %d:\n%s", got, tc.copies, body)
			}
			if got := len(names) != 0; got != tc.loopFunction {
				t.Errorf("loop function = %t, want %t:\n%s", got, tc.loopFunction, body)
			}
			if tc.name == "two slices" && !strings.Contains(body, "<= (int64_t)chdu_ps.len &&") {
				t.Errorf("missing guard for ps:\n%s", body)
			}
			if tc.name == "two slices" && !strings.Contains(body, "<= (int64_t)chdu_other.len") {
				t.Errorf("missing guard for other:\n%s", body)
			}
			if tc.name == "predecessor" && strings.Count(body, "CHD_INDEX(") != 3 {
				t.Errorf("predecessor needs checks in both copies:\n%s", body)
			}
			if tc.name == "some proved checks" && (strings.Count(body, "CHD_INDEX(") != 1 ||
				!strings.Contains(body, "CHD_INDEX(chdu_i, chdu_other.len") ||
				!strings.Contains(body, "<= (int64_t)chdu_ps.len")) {
				t.Errorf("expected a guard for both slices and a check for other:\n%s", body)
			}
		})
	}
}

func TestColumnLoopSourceLines(t *testing.T) {
	const source = `fn step(ps: mut soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 9123.0
    }
}

fn main() {}
`
	for before := range 4 {
		var headers, stores int
		moved := strings.Repeat("\n", before) + source
		scanSourceLines(t, translateConstantData(t, moved), "constants.chi", func(line int, code string, _ bool) {
			if strings.Contains(code, "for (int64_t chdu_i = ") {
				headers++
				if line != before+2 {
					t.Errorf("loop header mapped to line %d, want %d", line, before+2)
				}
			}
			if strings.Contains(code, "= 0x1.1d18p+13f") {
				stores++
				if line != before+3 {
					t.Errorf("loop store mapped to line %d, want %d", line, before+3)
				}
			}
		})
		if headers != 2 || stores != 2 {
			t.Errorf("got %d loop headers and %d stores, want two each", headers, stores)
		}
	}
}

// Rule 21.9. A match exit makes the body stream on a second pass, which
// must keep using the helpers emitted during buffering.
func TestColumnLoopFunctionsWithMatchExit(t *testing.T) {
	const source = `fn main() {}

fn step(ps: mut soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
    }
    for j in 0..n {
        defer print(55)
        match Some(ps[j].x) {
            Some(value) {
                if value > 0.0 {
                    return
                }
            }
            None {}
        }
    }
    for k in 0..n {
        ps[k].y = 2.0
    }
}
`
	code := translateConstantData(t, source)
	names := loopFunctionNames(code, "step")
	if len(names) != 2 {
		t.Fatalf("expected two loop function definitions, got %v", names)
	}
	body := generatedFunction(t, code, "step")
	for _, name := range names {
		if got := strings.Count(body, name+"("); got != 1 {
			t.Errorf("step calls %s %d times, want 1", name, got)
		}
	}
	if got := strings.Count(body, "for (int64_t chdu_j = "); got != 2 {
		t.Errorf("got %d copies of the loop with a match exit, want 2", got)
	}
	// The helpers change the source position in the output stream.
	signature := regexp.MustCompile(`(?m)^#line 3 "constants\.chi"\nstatic [^\n]*\bchdu_step\([^\n]*\) \{$`)
	if !signature.MatchString(code) {
		t.Error("missing #line 3 with the source path immediately before the step definition")
	}
}

func TestColumnLoopPropagationRefusesLoopFunction(t *testing.T) {
	const source = `fn step(ps: mut soa []Vec2, n: i64, value: Option[f32]) -> Option[f32] {
    for i in 0..n {
        ps[i].x = value?
    }
    return value
}

fn main() {}
`
	code := translateConstantData(t, source)
	body := generatedFunction(t, code, "step")
	if len(loopFunctionNames(code, "step")) != 0 || strings.Count(body, "for (int64_t chdu_i = ") != 2 {
		t.Errorf("expected two copies without a loop function:\n%s", body)
	}
}

func TestColumnLoopCallSlots(t *testing.T) {
	source := `fn noop() {}

fn take(x: f32) {}

fn step(ps: ref soa []Vec2, n: i64) {
` + strings.Repeat("    noop()\n", dedicatedParameterCalls-1) + `    for i in 0..n {
        take(ps[i].x)
    }
    take(0.0)
}

fn main() {}
`
	body := generatedFunction(t, translateConstantData(t, source), "step")
	copies := strings.Split(body, "for (int64_t chdu_i = ")
	declaration := regexp.MustCompile(`chd_params_take chdt_[0-9a-z]+;`)
	if len(copies) != 3 || !declaration.MatchString(copies[0]) ||
		!declaration.MatchString(copies[1]) || !declaration.MatchString(copies[2]) {
		t.Errorf("expected a shared slot and two loop-local slots:\n%s", body)
	}
}

func TestColumnLoopFunctionParameterLimit(t *testing.T) {
	for _, fields := range []int{29, 30} {
		t.Run(fmt.Sprint(fields+3), func(t *testing.T) {
			var source strings.Builder
			source.WriteString("struct Row {\n")
			for i := range fields {
				fmt.Fprintf(&source, "    f%d: f32\n", i)
			}
			source.WriteString(`}

fn step(ps: mut soa []Row, n: i64) {
    for i in 0..n {
        var old = ps[i]
        old.f0 += f32(ps.len)
        ps[i] = old
    }
}

fn main() {}
`)
			code := translateConstantData(t, source.String())
			names := loopFunctionNames(code, "step")
			if fields == 30 {
				body := generatedFunction(t, code, "step")
				if len(names) != 0 || strings.Count(body, "for (int64_t chdu_i = ") != 2 {
					t.Fatal("33 parameters should leave both copies in step")
				}
			} else if len(names) != 1 || strings.Count(code, "*restrict ") != fields {
				t.Fatalf("expected one loop function with %d column parameters, got %v", fields, names)
			}
		})
	}
}

// Two bounds, one column and the captured names count towards 32 (21.9).
func TestColumnLoopFunctionCaptureLimit(t *testing.T) {
	for captures, want := range map[int]int{29: 1, 30: 0} {
		var parameters, sum []string
		for i := range captures {
			parameters = append(parameters, fmt.Sprintf("c%d: f32", i))
			sum = append(sum, fmt.Sprintf("c%d", i))
		}
		code := translateConstantData(t, fmt.Sprintf(`struct Row {
    x: f32
}

fn step(ps: mut soa []Row, n: i64, %s) {
    for i in 0..n {
        ps[i].x = %s
    }
}

fn main() {}
`, strings.Join(parameters, ", "), strings.Join(sum, " + ")))
		if names := loopFunctionNames(code, "step"); len(names) != want {
			t.Errorf("%d captured names: got the loop functions %v, want %d", captures, names, want)
		}
	}
}

// The C of a program must not change from one build to the next.
func TestColumnLoopFunctionColumnOrder(t *testing.T) {
	const source = `struct Row {
    a: f32
    b: f32
    c: f32
    d: f32
    e: f32
    f: f32
}

fn step(ps: mut soa []Row, n: i64) {
    for i in 0..n {
        ps[i].f = ps[i].d + ps[i].e
        ps[i].b = ps[i].c + ps[i].a
    }
}

fn main() {}
`
	code := translateConstantData(t, source)
	names := loopFunctionNames(code, "step")
	if len(names) != 1 {
		t.Fatalf("expected one loop function, got %v", names)
	}
	last := -1
	for i := range 6 {
		at := strings.Index(code, fmt.Sprintf("*restrict chd_col%d", i))
		if at <= last {
			t.Fatalf("column %d is not in the order of the fields:\n%s", i, generatedSymbol(t, code, names[0]))
		}
		last = at
	}
}

func TestColumnLoopFunctionCapturesAndRetry(t *testing.T) {
	const source = `let scale: f32 = 2.0

struct Inner {
    p: Vec2
}

struct Row {
    inner: Inner
    extra: f32
}

fn step(ps: mut soa []Row, n: i64, delta: Vec2) {
    let by = delta.y
    for i in 1..(n - 1) {
        ps[i].inner.p.x += delta.x * scale + by + f32(ps.len)
    }
}

fn main() {}
`
	translate := func(retry map[string]bool) string {
		var out strings.Builder
		frames, diagnostic, err := (Recording{}).Translate(parse(t, source), "loop.chi", false, retry, &out)
		if diagnostic != nil || err != nil {
			t.Fatalf("translate: %v, %v", diagnostic, err)
		}
		for _, name := range loopFunctionNames(out.String(), "step") {
			if _, ok := frames.Costs[name]; ok || frames.Columns[name] || frames.Runtime[name] || frames.Inline[name] {
				t.Errorf("loop function %s appears in stack accounting", name)
			}
		}
		return out.String()
	}
	code := translate(nil)
	names := loopFunctionNames(code, "step")
	if len(names) != 1 {
		t.Fatalf("expected one loop function, got %v", names)
	}
	symbol := names[0]
	body := generatedFunction(t, code, "step")
	helper := generatedSymbol(t, code, symbol)
	signature := symbol + "(int64_t chd_s, int64_t chd_e, int64_t chd_len, chd_vec2 chd_capture0, float chd_capture1, chdu_Inner *restrict chd_col0)"
	// The bound expression is checked in the caller, before the guarded call.
	call := regexp.MustCompile(`if \([^)]* < (chdt_[0-9a-z]+)\) ` + symbol + `\([^,]*, (chdt_[0-9a-z]+), chdu_ps.len,`)
	match := call.FindStringSubmatch(body)
	if !strings.Contains(code, signature) || !strings.Contains(helper, "chdu_scale") ||
		!strings.Contains(helper, ".chdu_p.x") ||
		strings.Contains(helper, "chdu_ps") || strings.Contains(helper, "chd_args") ||
		len(match) == 0 || match[1] != match[2] || strings.Count(body, "CHD_SUB(") != 1 {
		t.Fatalf("unexpected captures or bounds:\n%s\n%s", body, helper)
	}
	if regexp.MustCompile(`(?m)^#pragma[^\n]*\bloop\b`).MatchString(code) || strings.Contains(code, "-Wpass-failed") {
		t.Error("unexpected loop pragma or warning suppression in generated C")
	}
	retry := translate(map[string]bool{"chdu_step": true})
	if strings.Contains(retry, "restrict") || len(loopFunctionNames(retry, "step")) != 0 ||
		strings.Count(generatedFunction(t, retry, "step"), "CHD_INDEX(") != 1 {
		t.Fatal("stack retry should emit only the checked loop")
	}
	if strings.Count(code, "restrict") != 1 {
		t.Fatal("only the used column should have a restrict parameter")
	}
}
