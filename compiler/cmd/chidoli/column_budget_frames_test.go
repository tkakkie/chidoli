package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// Rules 11.3, 11.8 and 21.9. Both copies must fit beside the dedicated call slots.
func TestColumnBudgetFrames(t *testing.T) {
	type row struct{ name, typ, init, stmt, rhs string }
	var rows []row
	for _, kind := range []struct{ typ, init, op, cond string }{
		{"u8", "1", "+=", "flag"},
		{"Vec2", "Vec2{x: 1.0, y: 2.0}", "+=", "flag"},
		{"Vec3", "Vec3{x: 1.0, y: 2.0, z: 3.0}", "+=", "flag"},
		{"Vec4", "Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}", "+=", "flag"},
		{"f32x4", "filled(1.0)", "+=", "mask4"},
		{"f32x8", "filled(1.0)", "+=", "mask8"},
		{"boolx4", "filled(true)", "|=", "mask4"},
		{"boolx8", "filled(true)", "|=", "mask8"},
	} {
		form := "literal"
		if strings.HasPrefix(kind.init, "filled(") {
			form = "filled"
		}
		for _, rhs := range [][2]string{{"parameter", "p"}, {"local", "l"}, {"global", "GLOBAL"},
			{"select", "select(" + kind.cond + ", p, GLOBAL)"}, {"call", "VALUE()"}, {form, kind.init}} {
			add := func(name, stmt string) {
				rows = append(rows, row{kind.typ + "/" + name + "/" + rhs[0], kind.typ, kind.init, stmt, rhs[1]})
			}
			add("column", "ps[i].v "+kind.op+" RHS")
			add("checked-column", "ps[k].v "+kind.op+" RHS")
			if kind.typ == "u8" {
				add("number", "x += RHS")
				add("element", "xs[i] += RHS")
			}
			if rhs[0] == "filled" {
				add("constant-index", "ps[1].v "+kind.op+" RHS")
			}
			if kind.typ == "Vec2" {
				add("swizzle", "ps[i].v = (RHS).yx")
			}
		}
		if strings.HasPrefix(kind.typ, "Vec") {
			rows = append(rows, row{kind.typ + "/scale", kind.typ, kind.init, "ps[i].v *= RHS", "2.0"})
		}
	}

	rows = append(rows, row{"narrow-swizzle", "Vec2", "Vec2{x: 1.0, y: 2.0}", "ps[i].v = wide.xy", ""})

	const prelude = `let wide: Vec4 = Vec4{x: 1.0, y: 2.0, z: 3.0, w: 4.0}

fn nop() {}

fn take1(a: u8) {}

fn take3(a: u8, b: u8, c: u8) {}

fn take_lanes(a: boolx8) {}

fn take_mixed(a: u8, b: boolx8, c: f32x8) {}

extern "ext0" fn ext0()

extern "ext1" fn ext1(a: u8)

extern "ext3" fn ext3(a: u8, b: u8, c: u8)

`
	// The calls before the loop use up the dedicated slots, so calls in the loop
	// hardly change the frame. These rows only sample frames:
	// TestColumnLoopEligibility guards the counts and TestColumnLoopCallSlots
	// the slots.
	for _, stmt := range []string{"nop()", "ext0()"} {
		rows = append(rows, row{stmt, "u8", "1", stmt, ""})
	}
	for _, stmt := range []string{"take1(RHS)", "take3(RHS, RHS, RHS)", "ext1(RHS)", "ext3(RHS, RHS, RHS)"} {
		for _, rhs := range []string{"p", "l", "GLOBAL", "1", "select(flag, p, GLOBAL)", "VALUE()", "ps[i].a"} {
			rows = append(rows, row{stmt + "/" + rhs, "u8", "1", stmt, rhs})
		}
	}
	for _, rhs := range []string{"p", "l", "GLOBAL", "filled(true)", "select(mask8, p, GLOBAL)", "VALUE()"} {
		rows = append(rows, row{"take_lanes/" + rhs, "boolx8", "filled(true)", "take_lanes(RHS)", rhs},
			row{"take_mixed/" + rhs, "boolx8", "filled(true)", "take_mixed(ps[i].a, RHS, filled(1.0))", rhs})
	}

	loop := regexp.MustCompile(`for \(uint(8|64)_t chdu_i = `)
	const budget = 16
	var source strings.Builder
	source.WriteString(prelude)
	type measurement struct {
		name    string
		repeats int
	}
	var measurements []measurement
	for _, index := range []string{"u8", "u64"} {
		for _, r := range rows {
			id := len(measurements)
			header := fmt.Sprintf(`struct D%[1]d {
    a: u8
    v: %[2]s
}

let g%[1]d: %[2]s = %[3]s

fn value%[1]d() -> %[2]s {
    return g%[1]d
}

`, id, r.typ, r.init)
			stmt := strings.ReplaceAll(r.stmt, "RHS", r.rhs)
			params := fmt.Sprintf("ps: mut soa []D%d, n: %s", id, index)
			for _, param := range [][2]string{{"k", index}, {"p", r.typ}, {"xs", "mut []u8"},
				{"flag", "bool"}, {"mask4", "boolx4"}, {"mask8", "boolx8"}} {
				if regexp.MustCompile(`\b`+param[0]+`\b`).MatchString(stmt) || param[0] == "p" && r.rhs == "l" {
					params += ", " + param[0] + ": " + param[1]
				}
			}
			header += fmt.Sprintf("fn work%d(%s) {\n", id, params)
			if strings.HasPrefix(r.stmt, "x +=") {
				header += "    var x: u8 = 0\n"
			}
			if r.rhs == "l" {
				header += "    let l = p\n"
			}
			header += strings.Repeat("    nop()\n", dedicatedCallCount)
			header += "    for i in 0..n {\n        ps[i].a = 1\n"
			rename := strings.NewReplacer("GLOBAL", fmt.Sprint("g", id), "VALUE", fmt.Sprint("value", id))
			stmt = "        " + rename.Replace(stmt) + "\n"
			body := func(n int) string { return header + strings.Repeat(stmt, n) + "    }\n}\n\n" }
			copied := func(n int) bool {
				code, _ := translateStackSource(t, prelude+body(n)+"fn main() {}\n")
				return len(loop.FindAllStringIndex(code, -1)) == 2
			}
			n := budget
			if !copied(n) {
				lo, hi := 0, n
				for hi-lo > 1 {
					mid := (lo + hi) / 2
					if copied(mid) {
						lo = mid
					} else {
						hi = mid
					}
				}
				n = lo
			} else if copied(n + 1) {
				// Wide-index scalar and vector updates can have zero cost
				// in this budget. Sample those beyond the charged boundary.
				n = 4 * budget
				if !copied(n) {
					t.Fatalf("%s/%s: expected an uncharged update to be copied", index, r.name)
				}
			}
			if n == 0 {
				t.Fatalf("%s/%s: no repeated statement fits", index, r.name)
			}
			source.WriteString(body(n))
			measurements = append(measurements, measurement{index + "/" + r.name, n})
		}
	}

	code, frames := translateStackSource(t, source.String()+"fn main() {}\n")
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "column_budget.c"), code, 0600)
	targets := []struct{ arch, triple string }{{runtime.GOARCH, ""}}
	cc, family := compilerName(), unknownCompiler
	if runtime.GOOS == "darwin" {
		cc, family = "clang", clangCompiler
		targets = []struct{ arch, triple string }{{"arm64", "arm64-apple-macos14"}, {"amd64", "x86_64-apple-macos14"}}
	}
	for _, target := range targets {
		t.Run(target.arch, func(t *testing.T) {
			flags := cCompilerFlags(false, family, target.arch)
			if target.triple != "" {
				flags = append(flags, "-target", target.triple)
			}
			object := filepath.Join(dir, target.arch+".o")
			if out, err := exec.Command(cc, append(flags, "-O0", "-c", path, "-o", object)...).CombinedOutput(); err != nil {
				t.Fatalf("compile: %v: %s", err, out)
			}
			usage := make(map[string]stackUsage)
			if err := checkStackReport(strings.TrimSuffix(object, ".o")+".su", path, frames, usage); err != nil {
				t.Fatal(err)
			}
			for i, row := range measurements {
				symbol := fmt.Sprintf("chdu_work%d", i)
				u := usage[symbol]
				if !u.exact || u.err != nil {
					t.Errorf("%s (%d repeats): exact=%t, %v", row.name, row.repeats, u.exact, u.err)
				} else {
					t.Logf("%s (%d repeats): %d / %d", row.name, row.repeats, u.total, 4*frames.Costs[symbol])
				}
			}
		})
	}
}
