package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

// Rules 25.1 to 25.3 and 13.3. Capture raw errors before the compiler
// selects one for its declaration.
func TestMapDiagnosticDependencies(t *testing.T) {
	const prefix = `fn change(xs: mut []u8) {}

fn number(n: mut i64) {}

fn view(xs: ref []u8) {}

fn probe(m: mut Map[u8, [1]u8], a: mut Arena, input: ref [1]u8) {
`
	for _, tc := range []struct{ body, code, help string }{
		{"let wrong: Map[@f32, u8] = alloc_map(mut a, 0)", "E4020",
			"A key is an integer, a `bool`, a handle, or a distinct type of an integer or a `bool`."},
		{"let wrong: Map[u8, @[]u8] = alloc_map(mut a, 0)", "E4020", ""},
		{"var @empty: Map[u8, u8]", "E4022", "Write `var m: Map[K, V] = alloc_map(mut a, n)`."},
		{"let other = @m", "E6003", "Pass it with `ref` or `mut`."},
		{"let n = m.@len", "E4005", "The number of entries is `m.keys.len`."},
		{"let keys = m.@keys", "E4029", ""},
		{"m.@values = zeroed()", "E4029", ""},
		{"@m.keys.len = zeroed()", "E5008", ""},
		{"number(mut @m.values.len)", "E5008", ""},
		{"@m.keys[0] = zeroed()", "E5003", ""},
		{"change(mut @m.keys)", "E5003", ""},
		{"number(mut @m.keys)", "E5003", ""},
		{"number(mut @m.keys[0])", "E5003", ""},
		{"view(@mut m.keys)", "E4021", "The function does not change this argument. Write it without `mut`."},
		{"view(@mut m.keys.len)", "E4021", "The function does not change this argument. Write it without `mut`."},
		{"change(@m.keys)", "E4021", "The function changes this argument. Write `mut x`."},
		{"let old = put(@m, 300, input)", "E4021", "The function changes this argument. Write `mut x`."},
		{"let old = put(mut @a, 300, input)", "E4001", ""},
		{"let old = put(mut m, 8, @input)", "E6001", "Write `copy(x)` to copy it."},
		{"let old = @put(m, 300)", "E4007", ""},
		{"@put(m, 300, input)", "E4017", ""},
		{"let other = @alloc_map(mut a, 0)", "E4009", ""},
		{"let other: i64 = @alloc_map(mut a, 0)", "E4001", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source, at := marked(t, prefix+"    "+tc.body+"\n}\n\nfn main() {}\n")
			tree := parse(t, source)
			var diagnostics []lexer.Diagnostic
			c := newChecker(tree, func(d lexer.Diagnostic) { diagnostics = append(diagnostics, d) })
			c.declare(tree)
			c.prepare(c.cycles(tree.Decls))
			c.sizeDeclarations(tree)
			c.checkBodies(tree)
			if len(diagnostics) != 1 || diagnostics[0].Code != tc.code || diagnostics[0].Position != at ||
				tc.help != "" && diagnostics[0].Help != tc.help {
				t.Fatalf("got %+v, want only %s at %v, help %q", diagnostics, tc.code, at, tc.help)
			}
		})
	}
}

// Rules 20.3 and 25.3. Each builtin accepts only its declared container kinds.
func TestMapBuiltinArgumentKinds(t *testing.T) {
	const prefix = `fn probe(p: mut Pool[i64], m: mut Map[u8, i64], n: mut i64) {
`
	for _, tc := range []struct{ body, message string }{
		{"clear(mut @p)", ""},
		{"let h = insert(mut @m, 1)", "expected a pool"},
		{"let old = set(mut @m, 1, 1)", "expected a pool"},
		{"let h = handle_at(@m, 1)", "expected a pool"},
		{"let value = get(@n, 1)", "expected a pool or a map"},
		{"let old = remove(mut @n, 1)", "expected a pool or a map"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source, at := marked(t, prefix+"    "+tc.body+"\n}\n\nfn main() {}\n")
			got := Check(parse(t, source))
			if got == nil || got.Code != "E4001" || got.Position != at || tc.message != "" && got.Message != tc.message {
				t.Fatalf("got %+v, want E4001 at %v, message %q", got, at, tc.message)
			}
		})
	}
}

// Rule 25.5. Both row fields use the ordinary borrow paths.
func TestMapBorrows(t *testing.T) {
	const prefix = `fn write(m: mut Map[u8, u8]) {}

fn fill(to: mut []u8, from: ref []u8) {}

fn probe(m: mut Map[u8, u8], other: mut Map[u8, u8]) {
`
	for _, tc := range []struct{ body, code string }{
		{"let old = put(@mut m, m.keys[0], 1)", "E5009"},
		{"let old = put(@mut m, 1, m.values[0])", "E5009"},
		{"fill(@mut m.values, m.values)", "E5009"},
		{"fill(mut m.values, m.keys)", ""},
		{"for i in 0..(m.values.len - 1) {\n        clear(@mut m)\n    }", "E5011"},
		{"for i in 0..m.keys.len {\n        let old = remove(@mut m, 1)\n    }", "E5011"},
		{"for i in 0..m.keys.len {\n        let old = put(@mut m, 1, 2)\n    }", "E5011"},
		{"for i in 0..m.keys.len {\n        defer write(@mut m)\n    }", "E5011"},
		{"for i in 0..m.keys.len {\n        fill(mut m.values, m.keys)\n        clear(mut other)\n    }", ""},
		{"let end = m.values.len\n    for i in 0..end {\n        clear(mut m)\n    }", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source := prefix + "    " + tc.body + "\n}\n\nfn main() {}\n"
			var at lexer.Position
			if tc.code != "" {
				source, at = marked(t, source)
			}
			got := Check(parse(t, source))
			if tc.code == "" {
				if got != nil {
					t.Fatal(got)
				}
			} else if got == nil || got.Code != tc.code || got.Position != at {
				t.Fatalf("got %+v, want %s at %v", got, tc.code, at)
			} else if tc.code == "E5011" && got.Help != "Collect the keys in a list first, or end the loop with a number read before it." {
				t.Errorf("E5011 help = %q", got.Help)
			}
		})
	}
}

func TestMapIncompleteTypeComparisonsAreBounded(t *testing.T) {
	const depth = 512
	var steps int
	c := checker{typeMatchSteps: &steps}
	deepMap := func() *checkedType {
		elem := c.array(lexer.Position{}, -1, primitives["i32"])
		for range depth - 1 {
			elem = c.array(lexer.Position{}, 1, elem)
		}
		return c.internComposite(checkedType{kind: mapKind, keyType: primitives["u8"], elem: elem, size: 40})
	}
	a, b := deepMap(), deepMap()
	for range 1024 {
		if got := c.matchTypes(a, b); got != undetermined {
			t.Fatalf("incomplete map comparison = %d, want undetermined", got)
		}
		a, b = b, a
	}
	if steps > depth+3 {
		t.Errorf("1,024 map type comparisons took %d structural steps", steps)
	}
}
