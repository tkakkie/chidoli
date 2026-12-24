package check

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

const pendingBox = `struct Box[T] {
    v: T
}

`

// Rules 5.14, 6.16 and 24.5. Check both type identity and evaluation.
func TestPendingLayoutConstants(t *testing.T) {
	c := checkedV003(t, pendingBox+`union Tree[T] {
    Node(T)
}

let a = Some(Box{v: 1})
let b = [Box{v: 7}]
let nested = Some([Box{v: 1}])
let items = [Some(Box{v: 1})]
let tree = Some(Tree.Node(1))
let forward = later
let later = Some(Box{v: true})
let flag: Option[Box[bool]] = None
let success: Result[Box[i64], Tree[i64]] = Ok(Box{v: 1})
let failure: Result[Box[i64], Tree[i64]] = Err(Tree.Node(1))
let option: Option[Box[i64]] = None
let boxes: [1]Box[i64] = zeroed()
let wrapped: Option[[1]Box[i64]] = None
let options: [1]Option[Box[i64]] = [None]
let node: Option[Tree[i64]] = None

fn main() {
    print(b[0].v)
    let result = ok_or(a, Tree.Node(1))
}
`)
	g := func(name string) *global {
		return c.globals[c.names[declarationKey{name: name}].(*ast.Binding)]
	}
	for _, pair := range [][2]string{
		{"forward", "flag"}, {"a", "option"}, {"b", "boxes"},
		{"nested", "wrapped"}, {"items", "options"}, {"tree", "node"},
		{"success", "failure"},
	} {
		got := g(pair[0])
		if got.typ != g(pair[1]).typ || got.value == nil {
			t.Errorf("%s: expected type of %s and an evaluated value", pair[0], pair[1])
		}
	}
	main := c.names[declarationKey{name: "main"}].(*ast.Function)
	result := main.Body.Stmts[1].(*ast.Binding)
	if c.Body(main).bindings[result].typ != g("success").typ {
		t.Error("ok_or lost the inferred Result type")
	}
}

func TestPendingLayoutDiagnostics(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"let a = Some(Box{v: 1})\nlet c: i32 = a", "E4001@6:14"},
		{"let a = [Box{v: 1}]\nlet c = a", "E6001@6:9"},
		{"let a = Some(Box{v: 1 / 0})", "E7001@5:23"},
		{"let a = [[Box{v: 1}], []]", "E4018@5:23"},
		{"let a = [Some(Box{v: 1}), true]", "E4001@5:27"},
		{"let a = Ok(Box{v: 1})", "E4009@5:9"},
		{"let a = Err(Box{v: 1})", "E4009@5:9"},
		{"let a = Some(Box{v: 1})\n\nfn f() {\n    let r: i32 = ok_or(a, true)\n}", "E4001@8:18"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			checkDiagnostics(t, pendingBox+tc.source+"\n\nfn main() {}\n", tc.want)
		})
	}
}

func TestPendingLayoutLimits(t *testing.T) {
	const big = `union Big[T] {
    Value(T)
    Padding([16777212]u8)
}

`
	checkDiagnostics(t, big+"let a = Some(Big.Value(true))\n\nfn main() {}\n", "E4012@6:9")
	checkDiagnostics(t, big+`let a = [Big.Value(true)]
let b = [Big.Value(true)]
let c = [Big.Value(true)]
let d = [Big.Value(true)]
let e = 1

fn main() {}
`, "E9001@10:5")
}

func TestPendingLayoutImportedConstant(t *testing.T) {
	p := parse(t, `import data

let x = data.a

fn main() {}
`)
	tokens, d := lexer.ScanFile([]byte("pub "+pendingBox+"pub let a = Some(Box{v: 1})\n"), 1)
	if d != nil {
		t.Fatal(d)
	}
	module, d := parser.ParseModule(tokens, p.ExprCount, nil)
	if d != nil {
		t.Fatal(d)
	}
	p.Modules = []ast.Module{{}, {Name: "data"}}
	p.Imports = map[*ast.Import]ast.ImportTarget{p.Decls[0].(*ast.Import): {File: 1}}
	p.Public = module.Public
	p.Decls = append(p.Decls, module.Decls...)
	p.ExprCount = module.ExprCount
	p.TokenCount += module.TokenCount
	c, d := analyze(p)
	if d != nil {
		t.Fatal(d)
	}
	x := c.globals[p.Decls[1].(*ast.Binding)]
	if x.typ.kind != optionKind || x.value == nil {
		t.Error("lost imported Option constant")
	}
}
