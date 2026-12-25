package check

import (
	"maps"
	"slices"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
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
		})
	}
}
