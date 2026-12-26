package main

import (
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

const syntaxFramePrelude = `struct D {
    a: u8
}

struct Wide {
    a: i64
    b: i64
    c: i64
}

struct W {
    f: f32
    rows: soa [2]D
    wide: soa [2]Wide
    grid: [2][2]u8
    b: u8
}

union Choice {
    Present(u8)
    Empty
}

fn ix(x: u8) -> u8 {
    return x
}

fn span(x: i64) -> i64 {
    return x
}

fn yes(x: u8) -> bool {
    return x != 0
}

fn first() -> u8 {
    return 0
}

fn one() -> D {
    return D{a: 1}
}

fn nop() {}

fn sink(x: u8) {}

fn two(x: u8, y: u8) -> u8 {
    return x + y
}

fn fill_cell(x: mut u8, y: u8) {
    x = y
}

fn lane(x: f32x8) -> f32x8 {
    return x
}

`

// Rules 11.3 and 11.8 item 1, at -O0. Separate translation units keep each row within
// the file limits of 12.6 and make failures identify the repeated syntax.
func TestSyntaxFrames(t *testing.T) {
	rows := []struct {
		name, signature, before, repeat, after string
	}{
		// Small operands give these statements little per-repeat frame budget.
		{"parameter-binding", "(k: u8)", "", "    let x@ = k\n", ""},
		{"parameter-assignment", "(x: mut u8, k: u8)", "", "    x = k\n", ""},
		{"empty-if", "(flag: bool)", "", "    if flag {}\n", ""},
		{"loop-with-break", "(flag: bool)", "", "    for flag {\n        break\n    }\n", ""},
		{"index-call-write", "(w: mut []W)", "", "    w[first()].b = first()\n", ""},
		{"index-call-argument", "(xs: ref []u8)", "", "    sink(xs[first()])\n", ""},
		{"index-call-scalar", "(xs: ref []u8, x: mut u8)", "", "    x = two(xs[first()], first())\n", ""},
		{"column-call-write", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].rows[j] = one()\n", ""},
		{"pinned-column-plain-index", "(w: mut []W, v: D, k: u8, j: u8)", "", "    w[ix(k)].rows[j] = v\n", ""},
		{"binding", "(w: ref []W, k: u8)", "", "    let x@ = (w[ix(k)].rows[ix(k)].a)\n", ""},
		{"array-and-struct", "(w: ref []W, k: u8)", "", "    let x@: [2]D = [D{a: w[ix(k)].rows[k].a}, D{a: ix(k)}]\n", ""},
		{"copy-place", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].grid[ix(j)][ix(k)] = w[ix(j)].grid[ix(k)][ix(j)]\n", ""},
		{"column-copy", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].rows[ix(j)] = w[ix(j)].rows[ix(k)]\n", ""},
		{"column-write", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].rows[ix(j)] = D{a: ix(k)}\n", ""},
		{"pinned-column-write", "(w: mut []W, v: D, k: u8, j: u8)", "", "    w[ix(k)].rows[ix(j)] = v\n", ""},
		{"column-mixed-write", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].rows[j] = D{a: ix(k)}\n", ""},
		{"column-read", "(w: ref []W, k: u8, j: u8)", "", "    let x@ = w[ix(k)].rows[ix(j)]\n", ""},
		{"column-helper", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].wide[ix(j)] = w[ix(j)].wide[ix(k)]\n", ""},
		{"field-write", "(w: mut []W, k: u8)", "", "    w[ix(k)].grid[k][k] = ix(k)\n", ""},
		{"compound", "(w: mut []W, k: u8, j: u8)", "", "    w[ix(k)].grid[ix(j)][k] += w[ix(j)].grid[k][ix(j)]\n", ""},
		{"call", "()", "", "    nop()\n", ""},
		{"indexed-argument", "(xs: ref []u8, k: u8)", "", "    sink(xs[ix(k)])\n", ""},
		{"borrow", "(xs: mut []u8, k: u8)", "", "    fill_cell(mut xs[ix(k)], ix(k))\n", ""},
		{"scalar", "(xs: ref []u8, k: u8)", "", "    let x@ = two(xs[ix(k)], ix(ix(k)))\n", ""},
		{"if", "(xs: ref []u8, k: u8)", "", `    if not yes(xs[ix(k)]) and yes(ix(k)) {
        sink(xs[k])
    } else if yes(xs[k]) {
        sink(ix(k))
    } else {
        nop()
    }
`, ""},
		{"range", "(xs: mut []u8, k: u8)", "", `    for i in ix(k)..xs[ix(k)] {
        xs[i] = ix(k)
    }
`, ""},
		{"loop-jumps", "(xs: ref []u8, k: u8)", "    for yes(xs[ix(k)]) {\n", `        if yes(xs[ix(k)]) {
            continue
        }
        if yes(xs[ix(k)]) {
            break
        }
`, "    }\n"},
		{"column-loop", "(ps: mut soa []D, n: i64, v: D, k: u8)", "    for i in 0..n {\n        ps[i].a = 1\n", "        ps[i] = ps[ix(k)]\n", "    }\n"},
		{"arena", "(k: i64)", "", `    arena mem(span(k)) {
        var m: Map[u8, i64] = alloc_map(mut mem, span(k))
        let old = put(mut m, 1, span(k))
        m.values[ix(0)] += span(k)
    }
`, ""},
		{"match", "(xs: ref []u8, k: u8)", "", `    match Choice.Present(xs[ix(k)]) {
        Choice.Present(x) {
            sink(x)
        }
        Choice.Empty {}
    }
`, ""},
		{"return-and-propagate", "(xs: ref []u8, k: u8) -> Option[u8]", "", `    if yes(xs[ix(k)]) {
        let x = Some(xs[ix(k)])?
        return Some(ix(x))
    }
`, "    return None\n"},
		{"defer", "(xs: ref []u8, k: u8)", "", `    if yes(k) {
        defer sink(xs[ix(k)])
    }
`, ""},
		{"lane-arithmetic", "(xs: mut []f32x8, k: u8, b: f32x8)", "", "    xs[ix(k)] += lane(-b) / lane(b)\n", ""},
		{"lane-mask", "(m: mut boolx8, a: f32x8, b: f32x8, n: boolx8)", "", "    m = select(lane(a) < b, m, ~n)\n", ""},
		{"lane-load-store", "(dst: mut []f32, xs: ref []f32, k: u8)", "", "    store4(mut dst, ix(k), filled(sqrt(load4(xs, ix(k)))[1]))\n", ""},
		{"indexed-lanes", "(ps: mut soa []D, xs: mut []f32x8, b: f32x8, n: i64)", "    for i in 0..n {\n        ps[i].a = 1\n", "        xs[i] += b\n", "    }\n"},
		{"indexed-masks", "(ps: mut soa []D, xs: mut []boolx8, b: boolx8, n: i64)", "    for i in 0..n {\n        ps[i].a = 1\n", "        xs[i] &= b\n", "    }\n"},
	}
	all := os.Getenv("CHIDOLI_ALL") == "1"
	if !all {
		t.Log("set CHIDOLI_ALL=1 to extend the sweep to 1600 and 4000 repetitions for every row")
	}
	targets := []struct{ arch, triple string }{{runtime.GOARCH, ""}}
	cc, family := compilerName(), unknownCompiler
	if runtime.GOOS == "darwin" {
		cc, family = "clang", clangCompiler
		targets = []struct{ arch, triple string }{{"arm64", "arm64-apple-macos14"}, {"amd64", "x86_64-apple-macos14"}}
	}
	covered := make(map[string]bool)
	for _, row := range rows {
		source := func(count int) string {
			var src strings.Builder
			src.WriteString(syntaxFramePrelude + "fn work" + row.signature + " {\n" + row.before)
			for i := range count {
				src.WriteString(strings.ReplaceAll(row.repeat, "@", fmt.Sprint(i)))
			}
			src.WriteString(row.after + "}\n\nfn main() {}\n")
			return src.String()
		}
		collectFrameSyntax(t, source(1), covered)
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			// Both counts are past the dedicated call slots. The difference
			// removes the fixed part of the frame budget and the frame itself.
			counts := []int{80, 128}
			if row.name == "call" {
				// An empty call costs nothing, so its limit stays the same
				// however many there are.
				counts = []int{150, 1600}
			}
			if all {
				if row.name != "call" {
					counts = append(counts, 1600)
				}
				counts = append(counts, 4000)
			}
			type measurement struct {
				count       int
				frame, cost int64
			}
			previous := make([]measurement, len(targets))
			for _, count := range counts {
				code, frames := translateStackSource(t, source(count))
				for i, target := range targets {
					t.Run(fmt.Sprintf("%s/%d", target.arch, count), func(t *testing.T) {
						flags := cCompilerFlags(false, family, target.arch)
						if target.triple != "" {
							flags = append(flags, "-target", target.triple)
						}
						frame := checkWorkStackFrame(t, code, frames, true, cc, flags)
						cost := frames.Costs["chdu_work"]
						if prev := previous[i]; prev.count == 0 {
							t.Log("first count of this row: no growth to compare")
						} else {
							growth, limit := frame-prev.frame, 4*(cost-prev.cost)
							if growth > limit {
								t.Errorf("frame grew by %d bytes from %d to %d repetitions, limit %d", growth, prev.count, count, limit)
							}
						}
						previous[i] = measurement{count, frame, cost}
					})
				}
			}
		})
	}
	checkFrameSyntaxCoverage(t, covered)
}

func collectFrameSyntax(t *testing.T, source string, covered map[string]bool) {
	t.Helper()
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d.Format("syntax.chi"))
	}
	program, d := parser.Parse(tokens)
	if d != nil {
		t.Fatal(d.Format("syntax.chi"))
	}
	for _, decl := range program.Decls {
		if fn, ok := decl.(*ast.Function); ok && fn.Name.Text == "work" {
			collectFrameNodes(reflect.ValueOf(fn.Body), covered)
			return
		}
	}
	t.Fatal("missing work function")
}

func collectFrameNodes(value reflect.Value, covered map[string]bool) {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			collectFrameNodes(value.Elem(), covered)
		}
	case reflect.Slice:
		for i := range value.Len() {
			collectFrameNodes(value.Index(i), covered)
		}
	case reflect.Struct:
		typ := value.Type()
		if typ.PkgPath() != reflect.TypeFor[ast.Program]().PkgPath() {
			return
		}
		covered[typ.Name()] = true
		for i := range value.NumField() {
			collectFrameNodes(value.Field(i), covered)
		}
	}
}

func checkFrameSyntaxCoverage(t *testing.T, covered map[string]bool) {
	t.Helper()
	paths, err := filepath.Glob("../../ast/*.go")
	if err != nil || len(paths) == 0 {
		t.Fatalf("find syntax definitions: %v", err)
	}
	fset := token.NewFileSet()
	found := make(map[string]bool)
	for _, path := range paths {
		file, err := goparser.ParseFile(fset, path, nil, goparser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			method, ok := decl.(*goast.FuncDecl)
			if !ok || method.Recv == nil || (method.Name.Name != "stmt" && method.Name.Name != "expr") {
				continue
			}
			found[method.Name.Name] = true
			receiver := method.Recv.List[0].Type
			if pointer, ok := receiver.(*goast.StarExpr); ok {
				receiver = pointer.X
			}
			name, ok := receiver.(*goast.Ident)
			if !ok {
				t.Fatalf("unexpected syntax receiver %T", receiver)
			}
			if !covered[name.Name] {
				t.Errorf("no frame row covers %s", name.Name)
			}
		}
	}
	for _, kind := range []string{"stmt", "expr"} {
		if !found[kind] {
			t.Errorf("no syntax kinds with marker method %s", kind)
		}
	}
}
