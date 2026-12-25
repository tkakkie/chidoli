package cgen

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"text/scanner"
)

const columnPragma = "#ifdef __clang__\n#pragma clang loop vectorize(assume_safety)\n#endif\n"

func generatedFunction(t *testing.T, code, name string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^static .* chdu_` + name + `\([^\n]*\) \{\n`)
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
	body := generatedFunction(t, translateConstantData(t, string(source)), "step_columns")
	copies := strings.Split(body, "for (int64_t chdu_i = ")
	if len(copies) != 7 || strings.Count(body, ">= 0 &&") != 3 ||
		strings.Count(body, "<= (int64_t)chdu_ps.len") != 3 {
		t.Fatalf("expected three guarded pairs of loops:\n%s", body)
	}
	for i := range 6 {
		first := i%2 == 0
		copy := copies[i+1]
		if got := strings.Count(copy, "CHD_INDEX("); (first && got != 0) || (!first && got != 2) {
			t.Errorf("copy %d has %d index checks", i, got)
		}
		if got := strings.HasSuffix(copies[i], columnPragma); got != (first && i < 4) {
			t.Errorf("copy %d has adjacent Clang pragma = %t", i, got)
		}
		if first && i < 4 && strings.Contains(copy, "chd_vec_update") {
			t.Errorf("copy %d uses a function-scope vector temporary", i)
		}
		if got := strings.Count(copy, "chd_used += chd_cost_step_one;"); got != i/4 {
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
		name, body string
		copies     int
		pragma     bool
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
			body := generatedFunction(t, translateConstantData(t, source), "step")
			if got := strings.Count(body, "for (int64_t chdu_i = "); got != tc.copies {
				t.Errorf("got %d copies, want %d:\n%s", got, tc.copies, body)
			}
			if got := strings.Contains(body, columnPragma); got != tc.pragma {
				t.Errorf("Clang pragma = %t, want %t:\n%s", got, tc.pragma, body)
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
	// The directive before the pragma differs for a loop on the first lines.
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

func TestColumnLoopPropagationRefusesPragma(t *testing.T) {
	const source = `fn step(ps: mut soa []Vec2, n: i64, value: Option[f32]) -> Option[f32] {
    for i in 0..n {
        ps[i].x = value?
    }
    return value
}

fn main() {}
`
	body := generatedFunction(t, translateConstantData(t, source), "step")
	if strings.Contains(body, columnPragma) || strings.Count(body, "for (int64_t chdu_i = ") != 2 {
		t.Errorf("expected two copies without a pragma:\n%s", body)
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
