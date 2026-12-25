package check

import (
	"maps"
	"slices"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestBuiltinTypes(t *testing.T) {
	// The checker resolves named types by lookup and applied types by kind.
	names := make(map[string]int)
	for name := range primitives {
		names[name] = 0
	}
	for name := range namedBuiltinTypes {
		names[name] = 0
	}
	for kind, arity := range map[typeKind]int{
		listKind: 1, poolKind: 1, handleKind: 1, optionKind: 1, resultKind: 2, mapKind: 2,
	} {
		names[(&checkedType{kind: kind}).spellingPrefix()] = arity
	}
	want := make(map[string]int)
	for name, info := range builtin.Types {
		want[name] = info.Arity
	}
	if !maps.Equal(names, want) {
		t.Fatalf("checker types %v, want %v", names, want)
	}

	for _, name := range slices.Sorted(maps.Keys(names)) {
		t.Run(name, func(t *testing.T) {
			mode := "ref"
			if name == ast.ArenaName {
				mode = "mut"
			}
			args := []string{"", "[i32]", "[i32, i32]"}[names[name]]
			tree := parse(t, "fn use(x: "+mode+" "+name+args+") {}\n\nfn main() {}\n")
			program, d := AnalyzeForTranslation(tree)
			if d != nil {
				t.Fatal(d)
			}
			fn := tree.Decls[0].(*ast.Function)
			typ := program.Body(fn).types[fn.Params[0].Type]
			if got := typ.spellingPrefix(); got != name {
				t.Errorf("resolved as %q, want %q", got, name)
			}
			if meta := builtin.Types[name]; meta.Lanes != 0 {
				if typeSpelling(typ, 80) != name || typ.argumentCount() != 0 ||
					typ.length != meta.Lanes || typ.mask() != meta.Mask || typ.size != 4*meta.Lanes || typ.align != 4 || typ.depth != 0 {
					t.Errorf("invalid lane type facts for %s", name)
				}
				c := newChecker(tree, nil)
				if c.copyClass(typ) != copyOrdinary ||
					c.copyClass(c.tagged(lexer.Position{}, typ, nil)) != copyOrdinary {
					t.Errorf("%s requires an explicit copy alone or as an Option payload", name)
				}
			}
		})
	}
}

func TestBuiltinTypeContainment(t *testing.T) {
	// Rule 5.4 rejects containment cycles. Some field types have other errors.
	for _, tt := range []struct {
		field     string
		recursive bool
	}{
		{"Pool[Node]", false},
		{"List[Node]", false},
		{"Map[i32, Node]", false},
		{"Handle[Node]", false},
		{"Option[Node]", true},
		{"Result[Node, i32]", true},
		{"Result[i32, Node]", true},
	} {
		t.Run(tt.field, func(t *testing.T) {
			source := "struct Node {\n    next: " + tt.field + "\n}\n\nfn main() {}\n"
			_, ds := analyzeAll(parse(t, source))
			recursive := ds != nil && (ds.Code == "E4011" ||
				slices.ContainsFunc(ds.Rest, func(d lexer.Diagnostic) bool { return d.Code == "E4011" }))
			if recursive != tt.recursive {
				t.Errorf("E4011 present = %t, want %t (diagnostics: %v)", recursive, tt.recursive, ds)
			}
		})
	}
}
