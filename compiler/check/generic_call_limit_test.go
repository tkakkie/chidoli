package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func checkBodyBudget(t *testing.T, source string, remaining int) (*checker, *Diagnostics) {
	t.Helper()
	tree := parse(t, source)
	c := newChecker(tree, nil)
	var substitutions int
	c.substituteSteps = &substitutions
	c.problems = make(map[ast.Decl]lexer.Diagnostic)
	c.report = func(d lexer.Diagnostic) {
		if _, ok := c.problems[c.current]; !ok {
			c.problems[c.current] = d
		}
	}
	c.bodyTokens = maxBodyTokens - remaining
	c.declare(tree)
	c.prepare(c.cycles(tree.Decls))
	c.sizeDeclarations(tree)
	c.checkNamedUses(0)
	c.checkBodies(tree)
	return c, c.diagnostics(tree)
}

func TestBodyLimitBeforeMemberSubstitution(t *testing.T) {
	const source = `struct Box[T] {
    field: Handle[Option[T]]
}

union Choice[T] {
    Item(Handle[Option[T]])
}

fn inspect[T](box: ref Box[T], choice: ref Choice[T]) {
    let other = box
    let value = other.field
    match choice {
        Choice.Item(item) {}
    }
}

fn main() {}
`
	c, ds := checkBodyBudget(t, source, 0)
	if ds == nil || ds.Code != "E9001" || ds.Line != 11 || ds.Column != 23 || c.errorCount != 1 {
		t.Fatalf("24.6: want only the field to exceed the limit, got %+v", ds)
	}
	if n := *c.substituteSteps; n != 0 {
		t.Errorf("24.6: copying or inspecting blocked members made %d substitutions", n)
	}
}

func TestBodyLimitRepeatedIncompleteType(t *testing.T) {
	const source = `struct Box[T] {
    n: u8
}

let size: i64 = true

fn inspect(box: ref Box[[size]u8]) {
    let first = box.n
    let second = box.n
}

fn main() {}
`
	// The same instance spends ten tokens again when its argument has an unknown length.
	_, ds := checkBodyBudget(t, source, 10)
	if ds == nil || ds.Code != "E4001" || len(ds.Rest) != 1 ||
		ds.Rest[0].Code != "E9001" || ds.Rest[0].Line != 9 || ds.Rest[0].Column != 22 {
		t.Fatalf("24.6: want E9001 at the second access, got %+v", ds)
	}
}

func TestBodyBudgetInferredComposite(t *testing.T) {
	for _, test := range []struct {
		name, decl, format string
		tokens             int
	}{
		{"struct", "struct One[T] {\n    v: T\n}\n\n", "One{v: %s}", 10},
		{"case", "union One[T] {\n    Item(T)\n}\n\n", "One.Item(%s)", 11},
	} {
		t.Run(test.name+"/body", func(t *testing.T) {
			literal := fmt.Sprintf(test.format, "missing")
			source := test.decl + "fn main() {\n    let x = " + literal + "\n    let y = " + literal + "\n}\n"
			c, ds := checkBodyBudget(t, source, 2*test.tokens)
			if ds == nil || ds.Code != "E3001" || c.errorCount != 2 || c.bodyTokens != maxBodyTokens {
				t.Fatalf("24.6: both unknown lists must count, got %+v (%d errors, %d tokens)", ds, c.errorCount, c.bodyTokens)
			}
		})
		t.Run(test.name+"/global_known", func(t *testing.T) {
			source := test.decl + "let global = " + fmt.Sprintf(test.format, "1") + "\n\nfn main() {}\n"
			c, ds := checkBodyBudget(t, source, 0)
			if ds != nil || c.bodyTokens != maxBodyTokens {
				t.Fatalf("24.6: global initializer must spend no body tokens, got %+v (%d tokens)", ds, c.bodyTokens)
			}
		})
		t.Run(test.name+"/global_unknown", func(t *testing.T) {
			source := test.decl + "let global = " + fmt.Sprintf(test.format, "missing") + "\n\nfn main() {}\n"
			c, ds := checkBodyBudget(t, source, 0)
			if ds == nil || ds.Code != "E3001" || c.errorCount != 1 || c.bodyTokens != maxBodyTokens {
				t.Fatalf("24.6: unknown global list must spend no body tokens, got %+v (%d errors, %d tokens)", ds, c.errorCount, c.bodyTokens)
			}
		})
	}
}

func TestBodyLimitAfterCountedMember(t *testing.T) {
	const source = `struct Box[T] {
    n: u8
}

fn main() {
    let b: Box[u8] = zeroed()
    let other: Box[bool] = zeroed()
    let x = b.n
    let blocked = other.n
    let y: i32 = b.n
}
`
	c, ds := checkBodyBudget(t, source, 10)
	if ds == nil || ds.Code != "E9001" || ds.Line != 9 || ds.Column != 25 || c.errorCount != 1 {
		t.Fatalf("24.6: want only E9001 at other.n, got %+v (%d errors)", ds, c.errorCount)
	}
	fn := c.names[declarationKey{name: "main"}].(*ast.Function)
	last := fn.Body.Stmts[4].(*ast.Binding)
	if got := c.bodies[fn].expression(last.Value).typ; got != unknown {
		t.Errorf("24.6: the previously counted access must be unknown after E9001, got %v", got)
	}
}

func TestBodyLimitBeforeExpectedCasePart(t *testing.T) {
	const source = `struct Box[T] {
    n: u8
}

union Choice[T] {
    Item(T)
}

fn main() {
    let b: Box[u8] = zeroed()
    let blocked = b.n
    let y: Choice[u8] = Choice.Item(true)
}
`
	c, ds := checkBodyBudget(t, source, 0)
	if ds == nil || ds.Code != "E9001" || ds.Line != 11 || ds.Column != 21 || c.errorCount != 1 {
		t.Fatalf("24.6: want E9001 without a case payload mismatch, got %+v (%d errors)", ds, c.errorCount)
	}
}

func TestBodyBudgetCompositeLayoutError(t *testing.T) {
	for _, test := range []struct {
		name, decl, literal string
		tokens              int
	}{
		{"struct", "struct In[A, B] {\n    n: bool\n}\n\n", "In{n: part.n}", 12},
		{"case", "union In[A, B] {\n    Item(bool)\n}\n\n", "In.Item(part.n)", 13},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := test.decl + `struct Out[A, B] {
    i: In[[2]A, B]
}

struct Box[T] {
    n: u8
}

fn f[T](part: ref Box[T]) {
    let o: Out[[9000000]u8, T] = Out{i: ` + test.literal + `}
}

fn main() {
    let o: Box[[9]u8] = zeroed()
    let x = o.n
}
`
			// The part's Box comes before In and Out. The later Box has a different list.
			const partTokens, outerTokens, lastTokens = 10, 20, 10
			total := partTokens + test.tokens + outerTokens + lastTokens
			for _, budget := range []struct {
				name      string
				remaining int
				cutoff    bool
			}{
				{"at_limit", total, false},
				{"over_at_field", total - 1, true},
				{"over_at_literal", partTokens + test.tokens - 1, true},
			} {
				t.Run(budget.name, func(t *testing.T) {
					wantErrors, wantTokens := 1, maxBodyTokens
					if budget.cutoff {
						wantErrors++
						wantTokens++
					}
					c, ds := checkBodyBudget(t, source, budget.remaining)
					if ds == nil || ds.Code != "E4012" || ds.Line != 14 || ds.Column != 41 || c.errorCount != wantErrors {
						t.Fatalf("24.6 and 13.3: want E4012 and %d total errors, got %+v (%d errors)", wantErrors, ds, c.errorCount)
					}
					if budget.name == "over_at_field" {
						if len(ds.Rest) != 1 || ds.Rest[0].Code != "E9001" || ds.Rest[0].Line != 19 || ds.Rest[0].Column != 15 {
							t.Fatalf("24.6: want E9001 at o.n, got %+v", ds)
						}
					} else if len(ds.Rest) != 0 {
						t.Fatalf("24.6: want diagnostics only in f, got %+v", ds)
					}
					if c.bodyTokens != wantTokens {
						t.Errorf("24.6: counted %d tokens, want %d", c.bodyTokens, wantTokens)
					}
					fn := c.names[declarationKey{name: "f"}].(*ast.Function)
					outer := fn.Body.Stmts[0].(*ast.Binding).Value.(*ast.StructLiteral)
					inner := outer.Fields[0].Value
					var part ast.Expr
					switch n := inner.(type) {
					case *ast.StructLiteral:
						part = n.Fields[0].Value
					case *ast.CaseValue:
						part = n.Args[0]
					default:
						t.Fatalf("unexpected test expression %T", n)
					}
					body := c.bodies[fn]
					if body.expression(inner).typ != unknown || body.expression(part).typ != primitives["u8"] {
						t.Error("24.6 and 13.3: want the part checked without a bool expectation and the result unknown")
					}
				})
			}
		})
	}
}

func TestBodyLimitInsideExpectedPart(t *testing.T) {
	const source = `struct Box[T] {
    pair: [2]u8
    last: u8
}

fn inspect[T](box: ref Box[T]) {
    let value: Box[T] = Box{pair: [box.last, true], last: true}
}

fn main() {}
`
	// The second element keeps its u8 expectation. The next field loses it.
	for i, pair := range []string{"box.last, 1", "box.last, true"} {
		c, ds := checkBodyBudget(t, strings.Replace(source, "box.last, true", pair, 1), 0)
		if ds == nil || ds.Code != "E9001" || ds.Line != 7 || ds.Column != 40 || c.errorCount != 1+i {
			t.Errorf("24.6: %s: got %+v (%d errors)", pair, ds, c.errorCount)
		}
	}
}

func TestCallHeadLimitIdentityAndRecovery(t *testing.T) {
	const source = `fn keep[T](
    v: ref T,
) -> T {
    return copy(v)
}

fn first[T](v: ref T) {
    let a = keep(v)
    let b = keep(v)
}

fn concrete(v: ref u8) {
    let a = keep(v)
}

fn second[T](v: ref T) {
    let a = keep(v)
}

fn later(v: ref u8) {
    let counted = keep(v)
    let blocked = keep(true)
    let dependent = blocked.missing
    print(missing)
}

fn main() {}
`
	c, ds := checkBodyBudget(t, source, 2*14)
	if ds == nil || ds.Code != "E9001" || ds.Line != 17 || ds.Column != 13 ||
		len(ds.Rest) != 1 || ds.Rest[0].Code != "E3001" || ds.Rest[0].Line != 24 {
		t.Fatalf("24.6 and 17.1: want the first uncounted head and the other declaration's independent error, got %+v", ds)
	}
	fn := c.names[declarationKey{name: "later"}].(*ast.Function)
	body := c.bodies[fn]
	for i := range 3 {
		binding := fn.Body.Stmts[i].(*ast.Binding)
		if got := body.Binding(binding).t; got != unknown {
			t.Errorf("24.6: unexpected type of %s", binding.Name.Text)
		}
	}
	keep := c.generics[c.names[declarationKey{name: "keep"}]]
	if len(keep.instances) != 2 {
		t.Errorf("24.6: interned %d lists, want only the two counted lists", len(keep.instances))
	}
}

func TestCallHeadLimitNested(t *testing.T) {
	const source = `fn keep[T](v: ref T) -> T {
    return copy(v)
}

fn wrap[T](v: ref T, flag: bool) -> T {
    return copy(v)
}

fn caller(flag: i64) {
    let result = wrap(keep(true), flag)
}

fn main() {}
`
	c, ds := checkBodyBudget(t, source, 0)
	if ds == nil || ds.Code != "E9001" || ds.Line != 10 || ds.Column != 23 || len(ds.Rest) != 0 || c.errorCount != 1 {
		t.Errorf("24.6: want only the inner call's E9001, got %+v (%d errors)", ds, c.errorCount)
	}
	_, ds = checkBodyBudget(t, strings.Replace(source, "keep(true), flag", "keep(true), true", 1), 13)
	if ds == nil || ds.Code != "E9001" || ds.Line != 10 || ds.Column != 18 || len(ds.Rest) != 0 {
		t.Errorf("24.6: want the outer call's E9001 after counting the inner one, got %+v", ds)
	}
}

func TestCallHeadLimitSettledLists(t *testing.T) {
	const source = `fn take[T](v: ref T, flag: bool) {}

fn unknown_type() {
    take(missing, true)
}

fn settled(v: ref u8) {
    take(v, 1)
}

fn main() {
    take(true, true)
}
`
	_, ds := checkBodyBudget(t, source, 30)
	if ds == nil || ds.Code != "E3001" || ds.Line != 4 || len(ds.Rest) != 2 ||
		ds.Rest[0].Code != "E4001" || ds.Rest[0].Line != 8 ||
		ds.Rest[1].Code != "E9001" || ds.Rest[1].Line != 12 || ds.Rest[1].Column != 5 {
		t.Fatalf("24.4 and 24.6: want both the unknown and settled lists to spend the remaining tokens, got %+v", ds)
	}
}

func TestCallHeadLimitParameterTypes(t *testing.T) {
	const source = `fn take[A, B](v: ref B, xs: ref []Option[B], flag: bool, last: ref A) {}

fn paid(v: ref u8, last: ref u8) {
    take(v, [], true, last)
}

fn overflow(v: ref u8, last: ref bool) {
    take(v, [], 1, last)
}

fn blocked(v: ref u8, last: ref bool, flag: i64) {
    take(v, [], flag, last)
}

fn check_paid_again(v: ref u8, last: ref u8, flag: i64) {
    take(v, [], flag, last)
}

fn check_independent_error(v: ref u8, last: ref bool) {
    take(v, [], missing, last)
}

fn main() {}
`
	c, ds := checkBodyBudget(t, source, 32)
	if ds == nil || ds.Code != "E4001" || ds.Line != 8 || ds.Column != 17 || len(ds.Rest) != 1 ||
		ds.Rest[0].Code != "E3001" || ds.Rest[0].Line != 20 || c.errorCount != 3 {
		t.Fatalf("24.6 and 13.3: want the exceeding call's argument error and a later independent error, got %+v (%d errors)", ds, c.errorCount)
	}
}

func TestCallHeadLimitInsideInvalidStatement(t *testing.T) {
	const source = `fn keep[T](v: ref T) -> T {
    return copy(v)
}

fn outer(v: bool) -> bool {
    return v
}

fn discard() {
    outer(keep(true))
}

fn target() {
    var a: [1]u8 = zeroed()
    a.len[keep(1)] = 0
}

fn main() {
    let result = keep(2)
    let blocked = keep(false)
}
`
	c, ds := checkBodyBudget(t, source, 13)
	if ds == nil || ds.Code != "E4017" || ds.Line != 10 || len(ds.Rest) != 2 ||
		ds.Rest[0].Code != "E5008" || ds.Rest[0].Line != 15 ||
		ds.Rest[1].Code != "E9001" || ds.Rest[1].Line != 20 {
		t.Fatalf("7.4, 13.3 and 24.6: want the call in the index to spend the remaining tokens, got %+v", ds)
	}
	fn := c.names[declarationKey{name: "main"}].(*ast.Function)
	body := c.bodies[fn]
	for i, want := range []*checkedType{primitives["i64"], unknown} {
		binding := fn.Body.Stmts[i].(*ast.Binding)
		if got := body.Binding(binding).t; got != want {
			t.Errorf("24.6: unexpected type of %s", binding.Name.Text)
		}
	}
}

func TestCallHeadLimitBoundsSubstitution(t *testing.T) {
	const prefix = `fn give[T](v: ref T) -> Option[[2]T] {
    return None
}

`
	const atLimit = "    let first = give(v)\n"
	const extra = `    let second = give(1)
    let third = give(true)
`
	const end = "}\n\nfn main() {}\n"
	for _, head := range []string{"fn calls[T](v: ref T) {\n", "fn calls(v: ref u8) {\n"} {
		before, ds := checkBodyBudget(t, prefix+head+atLimit+end, 19)
		if ds != nil || *before.substituteSteps == 0 {
			t.Fatalf("24.6: expected one admitted result specialization, got %+v", ds)
		}
		after, ds := checkBodyBudget(t, prefix+head+atLimit+extra+end, 19)
		if ds == nil || ds.Code != "E9001" || ds.Line != 7 || ds.Column != 18 || len(ds.Rest) != 0 {
			t.Fatalf("24.6: want E9001 at the second call, got %+v", ds)
		}
		if *after.substituteSteps != *before.substituteSteps {
			t.Errorf("24.6: rejected calls increased substitution work from %d to %d",
				*before.substituteSteps, *after.substituteSteps)
		}
	}
}

func TestCallHeadLimitOneTokenOverAndPhase7(t *testing.T) {
	const prefix = `struct Two[A, B] {
    n: u8
}

fn both[T](v: ref T) -> Two[T, T] {
    let result: Two[T, T] = zeroed()
    return result
}

`
	const calls = 55_554 // 999,972 head tokens before the last call.
	var body strings.Builder
	for i := 1; i <= calls; i++ {
		fmt.Fprintf(&body, "    let a%d = both(a%d)\n", i, i-1)
	}
	fmt.Fprintf(&body, "    let end = last(a%d)\n}\n\nfn main() {}\n", calls)
	for _, head := range []string{"fn chain[T](a0: ref T) {\n", "fn chain(a0: ref u8) {\n"} {
		for i, result := range []string{"Two[T, Two[T, Two[T, T]]]", "Two[T, Two[T, Option[Option[T]]]]"} {
			over := i == 1
			source := prefix + "fn last[T](v: ref T) -> " + result + " {\n    for {}\n}\n\n" + head + body.String()
			if over {
				source += `
fn phase_four(v: Missing) {}

fn phase_five() {
    print(missing)
}

fn phase_six() {
    var v: u8
    print(v)
}
`
			}
			tree := parse(t, source)
			tokens := calls*tree.Decls[1].(*ast.Function).HeadTokens + tree.Decls[2].(*ast.Function).HeadTokens
			if tokens != 1_000_000+i {
				t.Fatalf("24.6: fixture has %d head tokens, want %d", tokens, 1_000_000+i)
			}
			_, ds := analyzeAll(tree)
			switch {
			case over:
				if ds == nil || ds.Code != "E9001" || ds.Line != calls+15 || ds.Column != 15 ||
					ds.Message != "generic call heads exceed the token limit" {
					t.Errorf("24.6 and 13.3: %s with %d calls should have the phase 5 error, got %+v", strings.TrimSpace(head), calls+1, ds)
				}
				if ds == nil || len(ds.Rest) != 2 || ds.Rest[0].Code != "E3001" || ds.Rest[1].Code != "E3001" {
					t.Errorf("13.3 and 17.1: want phase 4 and 5 errors in other declarations, got %+v", ds)
				}
			case strings.Contains(head, "[T]"):
				if ds != nil {
					t.Errorf("24.6: accepted example with %d calls got %+v", calls, ds)
				}
			default:
				if ds == nil || ds.Code != "E9001" || ds.Line >= 10+calls ||
					ds.Message != "generic uses exceed the token or name limit" || len(ds.Rest) != 0 {
					t.Errorf("24.6 and 13.3: want the earlier phase 7 use origin, got %+v", ds)
				}
			}
		}
	}
}
