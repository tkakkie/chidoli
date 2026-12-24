package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestGenericFunctionErrors(t *testing.T) {
	for _, test := range []struct{ name, source, code string }{
		{"24.1 casing", "fn f[@bad](v: ref bad) {}\n", "E3004"},
		{"24.1 predeclared", "fn f[@i32](v: i32) {}\n", "E3002"},
		{"24.1 repeated", "fn f[T, @T](v: ref T) {}\n", "E3002"},
		{"24.1 top-level type", "type Other = distinct u8\n\nfn f[@Other](v: ref Other) {}\n", "E3002"},
		{"24.1 unused parameter", "fn f[@T](v: i64) -> Option[T] {\n    return None\n}\n", "E4031"},
		{"24.1 type in expression", "fn f[T](v: T) {\n    print(@T)\n}\n", "E3005"},
		{"4.4 parameter shadows type parameter", "fn f[T](@T: ref T) {}\n", "E3002"},
		{"4.4 local shadows type parameter", "fn f[T](v: ref T) {\n    let @T = 1\n}\n", "E3002"},
		{"4.6 function as global type", "fn f[T](v: ref T) {}\n\nlet x: @f[u8] = 1\n", "E3005"},
		{"4.6 function in global type argument", "fn f[T](v: ref T) {}\n\nlet x: Option[@f[u8]] = 1\n", "E3005"},
		{"24.2 column slice", "fn f[T](v: ref soa []@T) {}\n", "E4020"},
		{"24.3 unused body copy", "fn f[T](v: T) {\n    let x = @v\n}\n", "E6001"},
		{"24.3 unused body conversion", "fn f[T](v: T) {\n    print(@i64(v))\n}\n", "E4014"},
		{"24.3 uninitialized", "fn f[T](v: T) {\n    var x: T\n    let y = copy(@x)\n}\n", "E5001"},
		{"24.3 exclusive", "fn use[T](x: mut T, y: ref T) {}\n\nfn f[T](x: mut T) {\n    use(@mut x, x)\n}\n", "E5009"},
		{"24.3 view escape", "fn f[T](x: ref []T) -> @[]T {\n    return x\n}\n", "E4020"},
		{"24.4 self comparison", "fn f[T, U](x: ref T, y: ref U, z: ref T) {\n    f(y, x, @x)\n}\n", "E4001"},
		{"24.4 non-value", "fn f[T](x: ref T) {}\n\nfn use(x: ref []i64) {\n    f(@x)\n}\n", "E4020"},
		{"24.4 missing mut", "fn f[T](x: mut T) {}\n\nfn use() {\n    var x = 0\n    f(@x)\n}\n", "E4021"},
		{"24.4 inferred mut immutability", "fn f[T](x: mut T) {}\n\nfn use() {\n    let x = 0\n    f(mut @x)\n}\n", "E5003"},
		{"24.4 inferred column parameter with pool rows", "fn f[T](xs: ref soa []Cell[T]) {}\n\nstruct Cell[T] {\n    value: T\n}\n\nfn use(p: ref Pool[Cell[u8]]) {\n    f(p.@rows)\n}\n", "E4029"},
		{"24.4 missing anchor type", "fn f[T](v: ref []T) {}\n\nfn use() {\n    f(@[])\n}\n", "E4009"},
		{"24.6 no use, mixed Some", "struct Mixed[A, B] {\n    data: [2]A\n    other: B\n}\n\nfn f[T](v: ref Mixed[[9000000]u8, T]) {\n    let o = @Some(copy(v.data))\n}\n", "E4012"},
		{"24.6 unused oversized call", "fn pair[T](v: ref T) -> [2]T {\n    return [copy(v), copy(v)]\n}\n\nfn unused[T](v: ref T, big: ref [9000000]u8) {\n    let x = @pair(big)\n}\n", "E4012"},
		{"24.6 oversized slice parameter", "fn f[T](xs: ref [][2]T, v: ref T) {}\n\nfn use(v: ref [9000000]u8) {\n    @f([], v)\n}\n", "E4012"},
		{"24.6 dependent result", "fn pair[T](v: ref T) -> [2]T {\n    return [copy(v), copy(v)]\n}\n\nfn outer[T](v: ref T) {\n    let x = pair(v)\n}\n\nfn use(big: ref [9000000]u8) {\n    @outer(big)\n}\n", "E4012"},
		{"24.6 dependent frame", "fn f[T](x: ref T) {\n    let a = copy(x)\n    let b = copy(x)\n}\n\nfn use(x: ref [16777216]u8) {\n    @f(x)\n}\n", "E4019"},
		{"24.7 first unused cycle", "fn @first[T](x: ref T) {\n    next(Some(copy(x)))\n}\n\nfn next[T](x: ref T) {\n    first(x)\n}\n\nfn other[T](x: ref T) {\n    other(Some(copy(x)))\n}\n", "E4033"},
		{"24.7 growing through unstored type argument", "struct Tag[T] {\n    number: i64\n}\n\nfn @g[T](v: ref Tag[T]) {\n    let next: Tag[Option[T]] = Tag{number: v.number}\n    g(next)\n}\n", "E4033"},
	} {
		t.Run(test.name, func(t *testing.T) {
			genericError(t, test.source+"\nfn main() {}\n", test.code)
		})
	}
	genericError(t, "fn @main[T]() {}\n", "E3006")
}

func TestGenericFunctionHelp(t *testing.T) {
	const parameter = "The function must hold for every `T`, so it can only store, pass, return and copy a `T`."
	const zero = "There is no zero of every `T`. Use a value that you have: `filled(copy(v))` for an array, `alloc_filled` for a slice; or `None` for an `Option`."
	for _, test := range []struct{ statement, code, help string }{
		{"let a = v == v", "E4002", parameter},
		{"let a = not v", "E4002", parameter},
		{"let a = v << 1", "E4002", parameter},
		{"let a = v / Vec2{x: 1.0, y: 1.0}", "E4002", parameter},
		{"print(v)", "E4001", parameter},
		{"let a = v.missing", "E4005", parameter},
		{"let a: Option[T] = zeroed()", "E4020", zero},
		{"arena a(64) {\n        var xs: []T = alloc_zeroed(mut a, 1)\n    }", "E4020", zero},
	} {
		t.Run(test.statement, func(t *testing.T) {
			d := Check(parse(t, "fn f[T](v: ref T) {\n    "+test.statement+"\n}\n\nfn main() {}\n"))
			if d == nil || d.Code != test.code || d.Help != test.help {
				t.Fatalf("want %s and help %q, got %+v", test.code, test.help, d)
			}
		})
	}
}

func TestGenericFunctionDoesNotSettleAfterAnError(t *testing.T) {
	const source = `fn f[A, B](prior: ref A, attempt: Result[A, B], later: B, again: B, check: A) {}

fn use() {
    let known: u8 = 3
    f(known, missing, known, true, 256)
}

fn main() {}
`
	tree := parse(t, source)
	var codes []string
	c := newChecker(tree, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	c.sizeDeclarations(tree)
	c.checkBodies(tree)
	if !slices.Equal(codes, []string{"E3001", "E4004"}) {
		t.Fatalf("diagnostics = %v, want undefined name and overflow of the previously settled u8", codes)
	}
	fn := c.names[declarationKey{name: "use"}].(*ast.Function)
	call := fn.Body.Stmts[1].(*ast.CallStmt).Call
	body := c.bodies[fn]
	if body.Call(call).use != nil {
		t.Fatal("an erroneous call produced a specialization")
	}
}

func TestGenericFunctionFrameBoundary(t *testing.T) {
	const caller = "\nfn use(v: ref %s) {\n    %s\n}\n\nfn main() {}\n"
	for _, test := range []struct {
		name, signature, body, input, call string
		base                               int64
	}{
		{"parameter", "(v: T)", "", "[64]u8", "f(copy(v))", 256 + 64},
		{"result", "(v: ref T) -> T", "    return copy(v)\n", "[64]u8", "let value = f(v)", 256 + 16 + 64 + 64},
		{"local", "(v: ref T)", "    let local: T\n", "[64]u8", "f(v)", 256 + 16 + 64},
		{"payload", "(v: ref Option[T])", "    match copy(v) {\n        Some(value) {}\n        None {}\n    }\n", "Option[[64]u8]", "f(v)", 256 + 16 + 68 + 64},
		{"temporary", "(v: ref T)", "    borrow(copy(v))\n", "[64]u8", "f(v)", 256 + 16 + 16 + 64},
	} {
		t.Run(test.name, func(t *testing.T) {
			// 11.3 and 24.6. Three uninitialized locals each use 16 MiB.
			// The last local brings the cost up to the exact budget.
			source := func(extra int64) string {
				return "fn borrow[T](v: ref T) {}\n\nfn f[T]" + test.signature + " {\n" +
					"    let pad0: [16777216]u8\n    let pad1: [16777216]u8\n    let pad2: [16777216]u8\n" +
					fmt.Sprintf("    let pad3: [%d]u8\n", stackBudget-3*maxTypeSize-test.base+extra) +
					test.body + "}\n" + fmt.Sprintf(caller, test.input, test.call)
			}
			c, d := analyzeAll(parse(t, source(0)))
			if d != nil {
				t.Fatalf("at the stack budget: %+v", d)
			}
			var found bool
			for fn, body := range c.FunctionUses() {
				if fn.Name.Text == "f" {
					found = true
					if got := body.FrameCost(); got != stackBudget {
						t.Errorf("frame = %d, want %d", got, stackBudget)
					}
				}
			}
			if !found {
				t.Fatal("missing specialization of f")
			}
			genericError(t, strings.Replace(source(1), test.call, strings.Replace(test.call, "f(", "@f(", 1), 1), "E4019")
		})
	}
}

func TestGenericFunctionEarlierLayoutError(t *testing.T) {
	// The array in Deep has depth 999. The record and one more array
	// take the depth to 1,001, although their size is only one byte.
	const source = `fn grow[T](v: ref T) {
    let bigger: [2]T
}

fn deeper[T](v: ref T) {
    let nested: [1]T
}

fn use(deep: ref Deep, big: ref [9000000]u8) {
    %s
    %s
}

fn main() {}
`
	record := "struct Deep {\n    value: " + strings.Repeat("[1]", 999) + "u8\n}\n\n"
	for _, test := range []struct{ first, second, message string }{
		{"@deeper(deep)", "grow(big)", "type depth exceeds 1,000"},
		{"@grow(big)", "deeper(deep)", "type exceeds 16 MiB"},
	} {
		program, at := marked(t, record+fmt.Sprintf(source, test.first, test.second))
		d := Check(parse(t, program))
		if d == nil || d.Code != "E4012" || d.Position != at || d.Message != test.message {
			t.Fatalf("want E4012 %q at %+v, got %+v", test.message, at, d)
		}
	}
}

func TestGenericCallGivenLayoutErrorOrder(t *testing.T) {
	const source = `fn check[T, U](v: ref T, w: ref U, %s) {}

fn use(big: ref [9000000]u8, deep: ref Deep) {
    @check(big, deep, zeroed(), zeroed())
}

fn main() {}
`
	record := "struct Deep {\n    value: " + strings.Repeat("[1]", 999) + "u8\n}\n\n"
	const size = "size: ref Handle[[2]T]"
	const depth = "depth: ref Handle[[1]U]"
	for _, test := range []struct{ params, message string }{
		{size + ", " + depth, "type depth exceeds 1,000"},
		{depth + ", " + size, "type exceeds 16 MiB"},
	} {
		program, at := marked(t, record+fmt.Sprintf(source, test.params))
		d := Check(parse(t, program))
		if d == nil || d.Code != "E4012" || d.Position != at || d.Message != test.message {
			t.Fatalf("want E4012 %q at %+v, got %+v", test.message, at, d)
		}
	}
}

func TestUnusedGenericCallsDoNotLeadToBodies(t *testing.T) {
	var source strings.Builder
	source.WriteString("struct Two[A, B] {\n    value: u8\n}\n\n")
	for i := range 10 {
		fmt.Fprintf(&source, "fn step%d[T](v: ref T) {\n", i)
		if i < 9 {
			fmt.Fprintf(&source, "    let next: Two[T, T] = Two{value: 0}\n    step%d(next)\n", i+1)
		}
		source.WriteString("}\n\n")
	}
	source.WriteString("fn unused[T](v: ref T) {\n    let n: u8 = 0\n    step0(n)\n}\n\n")
	if d := Check(parse(t, source.String()+"fn main() {}\n")); d != nil {
		t.Fatalf("24.6 unused call: %+v", d)
	}
	genericError(t, source.String()+"fn main() {\n    let n: u8 = 0\n    @step0(n)\n}\n", "E9001")
}

func TestUnusedGenericCallsCountGivenTypes(t *testing.T) {
	var types strings.Builder
	for i := range 20 {
		fmt.Fprintf(&types, "union S%d[T] {\n    A(S%d[[1]T])\n    B(S%d[[0]T])\n}\n\n", i, i+1, i+1)
	}
	types.WriteString("struct S20[T] {\n    value: u8\n}\n\n")
	for _, test := range []struct{ name, callee, call string }{
		{"result", "fn give[T](n: ref T) -> Handle[S0[T]] {\n    return zeroed()\n}\n", "let h = @give(n)"},
		{"parameter", "fn take[T](n: ref T, h: ref Handle[S0[T]]) {}\n", "@take(n, zeroed())"},
		{"partly open result", "fn give[T, U](n: ref T, v: ref U) -> Result[Handle[S0[T]], U] {\n    for {}\n}\n", "let h = @give(n, v)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			genericError(t, types.String()+test.callee+"\nfn unused[T](v: ref T) {\n    let n: u8 = 0\n    "+test.call+"\n}\n\nfn main() {}\n", "E9001")
		})
	}
}

func TestGivenTypesVisitSharedChainsOnce(t *testing.T) {
	const length = 512
	for _, open := range []bool{true, false} {
		t.Run(fmt.Sprint("open=", open), func(t *testing.T) {
			var source strings.Builder
			if open {
				source.WriteString("fn unused[T](v: ref T) {\n    let a0 = Some(copy(v))\n")
			} else {
				source.WriteString("fn up[T](v: ref Option[T]) -> Option[Handle[Option[T]]] {\n    return None\n}\n\n")
				source.WriteString("fn caller() {\n    let a0: Option[u8] = None\n")
			}
			for i := 1; i <= length; i++ {
				if open {
					fmt.Fprintf(&source, "    let a%d = Some(copy(a%d))\n", i, i-1)
				} else {
					fmt.Fprintf(&source, "    let a%d = up(a%d)\n", i, i-1)
				}
			}
			source.WriteString("}\n\nfn main() {}\n")
			tree := parse(t, source.String())
			c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
			var given, copies int
			c.givenTypeSteps, c.copyTypeSteps = &given, &copies
			c.declare(tree)
			c.prepare(c.cycles(tree.Decls))
			c.sizeDeclarations(tree)
			c.checkBodies(tree)
			if given < length || given > 6*length {
				t.Errorf("visited %d given types for %d chain links", given, length)
			}
			if open {
				body := c.bodies[c.names[declarationKey{name: "unused"}].(*ast.Function)]
				if len(body.layouts) != length+2 || copies < length || copies > 4*length {
					t.Errorf("noted %d layouts and visited %d copy types for %d chain links", len(body.layouts), copies, length)
				}
				if d := c.collectUses(); d != nil {
					t.Fatalf("unused open chain: %+v", d)
				}
			} else {
				c.checkFlow(tree)
				if d := c.collectUses(); d == nil || d.Code != "E9001" || d.Line != 263 || d.Column != 16 {
					t.Fatalf("want first overlong use at 263:16, got %+v", d)
				}
			}
		})
	}
}

func TestZeroedStoredParameterWork(t *testing.T) {
	const depth, assignments = 256, 1024
	for _, test := range []struct{ base, code string }{
		{"Handle[T]", ""},
		{"T", "E4020"},
	} {
		t.Run(test.base, func(t *testing.T) {
			var source strings.Builder
			fmt.Fprintf(&source, "fn up[T](v: ref T) -> Option[T] {\n    return None\n}\n\nfn use[T](a0: ref %s) {\n", test.base)
			for i := 1; i <= depth; i++ {
				fmt.Fprintf(&source, "    let a%d = up(a%d)\n", i, i-1)
			}
			if test.code == "" {
				fmt.Fprintf(&source, "    var z = a%d\n", depth-1)
			} else {
				fmt.Fprintf(&source, "    var z = copy(a%d)\n", depth-1)
			}
			for range assignments {
				source.WriteString("    z = zeroed()\n")
			}
			source.WriteString("}\n\nfn main() {}\n")
			tree := parse(t, source.String())
			var diagnostics int
			c := newChecker(tree, func(d lexer.Diagnostic) {
				if d.Code != test.code {
					t.Fatal(d)
				}
				diagnostics++
			})
			var steps int
			c.storedTypeSteps = &steps
			c.declare(tree)
			c.prepare(c.cycles(tree.Decls))
			c.sizeDeclarations(tree)
			c.checkBodies(tree)
			if test.code != "" && diagnostics != assignments {
				t.Fatalf("got %d diagnostics, want %d", diagnostics, assignments)
			}
			if steps < assignments || steps > assignments+3*depth {
				t.Fatalf("inspected %d stored types for %d wrappers and %d zeroed calls", steps, depth, assignments)
			}
		})
	}
}

func TestZeroedStoredArguments(t *testing.T) {
	const source = `struct Box[A, B] {
    value: Result[A, B]
}

struct Phantom[T] {
    n: u8
}

fn use[T](x: ref T) {
    let ok: Box[Handle[T], Phantom[T]] = zeroed()
    arena scratch(64) {
        let values: []Box[Handle[T], Phantom[T]] = alloc_zeroed(mut scratch, 1)
    }
}

fn main() {}
`
	checkedV003(t, source)
	for _, test := range []struct{ old, replacement string }{
		{"= zeroed()", "= @zeroed()"},
		{"= alloc_zeroed(", "= @alloc_zeroed("},
	} {
		changed := strings.Replace(source, test.old, test.replacement, 1)
		i := strings.Index(changed, "@")
		start := strings.LastIndex(changed[:i], "\n")
		changed = changed[:start] + strings.Replace(changed[start:], "Box[Handle[T], Phantom[T]]", "Box[Handle[T], [0]T]", 1)
		genericError(t, changed, "E4020")
	}
}

func TestWideInferenceWork(t *testing.T) {
	const width, sites = 63, 512
	var params, args []string
	for i := 1; i <= width; i++ {
		params = append(params, fmt.Sprintf("A%d", i))
		args = append(args, fmt.Sprintf("[%d]T", i))
	}
	wide := "W[" + strings.Join(args, ", ") + "]"
	partial := strings.Replace(wide, "[1]T", "[1]A", 1)
	missing := "union Holder[" + strings.Join(params, ", ") + ", Missing] {\n    Item(W[" + strings.Join(params, ", ") + "])\n}"
	for _, test := range []struct {
		name, decl, signature, stmt string
	}{
		{"inferred", "fn f[T](w: ref " + wide + ") {}", "w: ref " + wide, "f(w)"},
		{"partial", "fn f[A, T](v: ref A, w: ref " + partial + ") {}", "v: ref T, w: ref " + wide, "f(v, w)"},
		{"settled", "fn f[T](v: ref T, w: ref " + wide + ", o: ref Option[" + wide + "]) {}", "v: ref T, w: ref " + wide + ", o: ref Option[" + wide + "]", "f(v, w, o)"},
		{"literal", "struct Holder[T] {\n    value: " + wide + "\n}", "w: ref " + wide, "let a%d = Holder{value: w}"},
		{"case", "union Holder[T] {\n    Item(" + wide + ")\n}", "w: ref " + wide, "let a%d = Holder.Item(w)"},
		{"missing", missing, "w: ref " + wide, "let a%d = Holder.Item(w)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var source strings.Builder
			fmt.Fprintf(&source, "struct W[%s] {\n    n: u8\n}\n\n%s\n\nfn use[T](%s) {\n", strings.Join(params, ", "), test.decl, test.signature)
			for i := range sites {
				stmt := strings.Replace(test.stmt, "%d", fmt.Sprint(i), 1)
				fmt.Fprintf(&source, "    %s\n", stmt)
			}
			source.WriteString("}\n\nfn main() {}\n")
			tree := parse(t, source.String())
			var errors int
			c := newChecker(tree, func(d lexer.Diagnostic) {
				if test.name != "missing" || d.Code != "E4009" {
					t.Fatal(d)
				}
				errors++
			})
			var inference, substitutions int
			c.inferenceSteps, c.substituteSteps = &inference, &substitutions
			c.declare(tree)
			c.prepare(c.cycles(tree.Decls))
			c.sizeDeclarations(tree)
			c.checkBodies(tree)
			if test.name == "missing" && errors != sites {
				t.Fatalf("got %d missing type argument errors, want %d", errors, sites)
			}
			if inference < width || inference > 3*width+sites+8 {
				t.Errorf("visited %d inference types for width %d and %d sites", inference, width, sites)
			}
			if test.name == "settled" && (substitutions < width || substitutions > 3*width+8) {
				t.Errorf("made %d substitutions for width %d and %d sites", substitutions, width, sites)
			}
		})
	}
}

func TestWideLayoutHelpInferenceWork(t *testing.T) {
	const width, sites = 63, 512
	var params, args []string
	for i := 1; i <= width; i++ {
		params = append(params, fmt.Sprintf("A%d", i))
		args = append(args, fmt.Sprintf("[%d]T", i))
	}
	wide := strings.Join(args, ", ")
	var source strings.Builder
	fmt.Fprintf(&source, `struct W[%s] {
    n: u8
}

struct Holder[T] {
    xs: [2]W[%s]
}

let saved: soa [2]W[%s] = zeroed()
`, strings.Join(params, ", "), wide, strings.ReplaceAll(wide, "T", "u8"))
	for i := range sites {
		fmt.Fprintf(&source, "let a%d = Holder{xs: saved}\n", i)
	}
	source.WriteString("\nfn main() {}\n")
	tree := parse(t, source.String())
	var errors, steps int
	c := newChecker(tree, func(d lexer.Diagnostic) {
		if d.Code != "E4001" || d.Help != sequenceLayoutHelp {
			t.Fatalf("diagnostic = %+v, want E4001 with layout help", d)
		}
		errors++
	})
	c.inferenceSteps = &steps
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	if errors != sites {
		t.Fatalf("got %d layout mismatch errors, want %d", errors, sites)
	}
	// The element comparison for 21.7 is shared by all global initializers.
	if steps < width || steps > 3*width+8 {
		t.Fatalf("visited %d inference types for width %d and %d global initializers", steps, width, sites)
	}
}

func TestPrepareReusesOrdinaryGenericCopy(t *testing.T) {
	const width, sites = 64, 512
	var params, args []string
	for i := range width {
		params = append(params, fmt.Sprintf("A%d", i))
		args = append(args, "u8")
	}
	var source strings.Builder
	fmt.Fprintf(&source, "union W[%s] {\n", strings.Join(params, ", "))
	for i, name := range params {
		fmt.Fprintf(&source, "    C%d(%s)\n", i, name)
	}
	fmt.Fprintf(&source, "}\n\nlet saved: W[%s] = zeroed()\n", strings.Join(args, ", "))
	for i := range sites {
		fmt.Fprintf(&source, "let a%d = saved\n", i)
	}
	source.WriteString("\nfn main() {}\n")
	tree := parse(t, source.String())
	c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
	var steps int
	c.copyTypeSteps = &steps
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	if steps < width || steps > 3*width {
		t.Fatalf("visited %d copy types for width %d and %d global initializers", steps, width, sites)
	}
}

func TestInferenceReusePreservesContext(t *testing.T) {
	const source = `struct Pair[A, B] {
    first: A
    second: B
}

fn f[A, B](a: ref A, p: ref Pair[A, B], opt: ref Option[B], xs: ref []B, b: B) {}

fn main() {
    let small: u8 = 1
    let wide: u32 = 2
    let p = Pair{first: wide, second: small}
    let q = Pair{first: wide, second: wide}
    f(wide, p, None, [], 1)
    f(wide, q, None, [], 256)
    f(wide, p, Some(255), [1, 2], 255)
    f(wide, p, None, [], 1)
}
`
	checkedV003(t, source)
	genericError(t, strings.Replace(source, "    f(wide, p, Some(255), [1, 2], 255)", "    f(small, @p, Some(255), [1, 2], 255)", 1), "E4001")
	genericError(t, strings.Replace(source, "    f(wide, p, Some(255), [1, 2], 255)", "    f(wide, p, None, [], @256)", 1), "E4004")
}

func TestGenericFunctionLists(t *testing.T) {
	const source = `struct Row[T] {
    value: T
}

fn read[T](v: ref T, index: i64) -> T {
    var cols: soa [2]Row[T] = filled(Row{value: copy(v)})
    let other: soa [10]Row[T] = filled(Row{value: copy(v)})
    return copy(cols[index].value)
}

fn unused[T](v: ref T, divisor: i64) {
    let x = copy(v)
    let n = 1 / divisor
    let rows: soa [3]Row[u8] = zeroed()
}

fn main() {
    let small: u8 = 1
    let wide: u32 = 2
    print(read(small, 0))
    print(read(wide, 1))
}
`
	tree := parse(t, source)
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d)
	}
	notices, diagnostic := Notices(tree, tokens, true, true)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("uses.chi"))
	}
	var got []string
	for _, n := range notices {
		if !strings.HasPrefix(n.Text, "  ") {
			got = append(got, fmt.Sprintf("%d:%d %s", n.Line, n.Column, n.Text))
		}
	}
	want := []string{
		"1:8 struct Row[u8]: size 1, alignment 1, padding 0",
		"1:8 struct Row[u32]: size 4, alignment 4, padding 0",
		"6:49 copy of 4 bytes",
		"7:51 copy of 4 bytes",
		"8:12 copy of 4 bytes",
		"8:21 bounds check",
		"13:15 overflow check",
		"13:15 zero check",
		"14:15 soa [3]Row[u8]: size 3, alignment 1, padding 0",
		"20:11 soa [10]Row[u8]: size 10, alignment 1, padding 0",
		"20:11 soa [2]Row[u8]: size 2, alignment 1, padding 0",
		"21:11 soa [10]Row[u32]: size 40, alignment 4, padding 0",
		"21:11 soa [2]Row[u32]: size 8, alignment 4, padding 0",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGenericFunctionTokenLimitAcrossOrigins(t *testing.T) {
	var source strings.Builder
	// Each specialization has 1,000 tokens. The declaration and a blank
	// line do not contribute a use.
	source.WriteString("fn pad[T](x: ref T) {\n")
	for i := range 245 {
		fmt.Fprintf(&source, "    let a%d = 0\n", i)
	}
	source.WriteString("    assert(not false and true)\n}\n\n")
	for i := range 1000 {
		fmt.Fprintf(&source, "fn call%d(x: ref [%d]u8) {\n    pad(x)\n}\n\n", i, i)
	}
	if ds := Check(parse(t, source.String()+"fn main() {}\n")); ds != nil {
		t.Fatalf("1,000,000 tokens: %+v", ds)
	}
	genericError(t, source.String()+"fn overflow(x: ref [1000]u8) {\n    @pad(x)\n}\n\nfn main() {}\n", "E9001")
}
