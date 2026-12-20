package compiler_test

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const compilerPath = "github.com/tkakkie/chidoli/compiler"
const omissionPrefix = "// exhaustiveness: omit "

// TestSwitchExhaustiveness checks type switches on the named node interfaces
// in ast/ast.go and value switches on the checker's typeKind. Single type
// assertions, if chains, and switches over other types are outside this check.
//
// List intentionally omitted kinds on one or more consecutive lines directly
// above the switch, using "// exhaustiveness: omit " followed by names separated
// by spaces. Include the pointer star if applicable. Omissions require a
// default. A node switch that names every kind can omit its default.
func TestSwitchExhaustiveness(t *testing.T) {
	fset := token.NewFileSet()
	loader := compilerSource{
		fset:     fset,
		standard: importer.ForCompiler(fset, "source", nil),
		files:    make(map[string][]*ast.File),
		packages: make(map[string]*types.Package),
		info:     sourceTypes(),
	}
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		match, err := build.Default.MatchFile(filepath.Dir(path), entry.Name())
		if err != nil || !match {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		pkgPath := compilerPath + "/" + filepath.ToSlash(filepath.Dir(path))
		if filepath.Dir(path) == "." {
			pkgPath = compilerPath
		}
		loader.files[pkgPath] = append(loader.files[pkgPath], file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	paths := slices.Sorted(maps.Keys(loader.files))
	for _, path := range paths {
		if _, err := loader.Import(path); err != nil {
			t.Fatal(err)
		}
	}

	astPackage := loader.packages[compilerPath+"/ast"]
	domains := nodeDomains(astPackage, func(obj *types.TypeName) bool {
		return fset.Position(obj.Pos()).Filename == filepath.Join("ast", "ast.go")
	})
	if len(domains) == 0 {
		t.Fatal("no node interfaces found in ast/ast.go")
	}
	enum, kinds := enumDomain(loader.packages[compilerPath+"/check"], "typeKind")
	if len(kinds) == 0 {
		t.Fatal("no checker type kinds found")
	}
	domains[enum] = kinds
	var count switchCounts
	for _, path := range paths {
		for _, file := range loader.files[path] {
			checked, problems := checkSwitches(fset, file, loader.info, domains)
			count.nodes += checked.nodes
			count.kinds += checked.kinds
			for _, problem := range problems {
				t.Error(problem)
			}
		}
	}
	if count.nodes == 0 {
		t.Error("no node kind switches checked")
	}
	if count.kinds == 0 {
		t.Error("no type kind switches checked")
	}
	t.Logf("checked %d node kind switches and %d type kind switches", count.nodes, count.kinds)
}

type compilerSource struct {
	fset     *token.FileSet
	standard types.Importer
	files    map[string][]*ast.File
	packages map[string]*types.Package
	info     *types.Info
}

func (s *compilerSource) Import(path string) (*types.Package, error) {
	if pkg := s.packages[path]; pkg != nil {
		if !pkg.Complete() {
			return nil, fmt.Errorf("import cycle through %q", path)
		}
		return pkg, nil
	}
	if files := s.files[path]; len(files) != 0 {
		pkg := types.NewPackage(path, files[0].Name.Name)
		s.packages[path] = pkg
		conf := types.Config{Importer: s}
		if err := types.NewChecker(&conf, s.fset, pkg, s.info).Files(files); err != nil {
			return nil, err
		}
		return pkg, nil
	}
	// Limit the source importer to GOROOT packages, where it resolves imports
	// in process without calling the Go command.
	dir, err := os.Stat(filepath.Join(build.Default.GOROOT, "src", filepath.FromSlash(path)))
	if err != nil || !dir.IsDir() {
		return nil, fmt.Errorf("no compiler or standard library source for %q", path)
	}
	return s.standard.Import(path)
}

func sourceTypes() *types.Info {
	return &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
	}
}

// A domain maps names in annotations to the identities used to match cases.
type kindDomain map[string]string

func typeKey(typ types.Type) string {
	typ = types.Unalias(typ)
	if ptr, ok := typ.(*types.Pointer); ok {
		return "*" + typeKey(ptr.Elem())
	}
	return types.TypeString(typ, (*types.Package).Path)
}

func nodeDomains(pkg *types.Package, fromASTFile func(*types.TypeName) bool) map[types.Type]kindDomain {
	var declared []*types.TypeName
	for _, name := range pkg.Scope().Names() {
		obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if ok && !obj.IsAlias() && fromASTFile(obj) {
			declared = append(declared, obj)
		}
	}
	node := pkg.Scope().Lookup("Node").Type().Underlying().(*types.Interface)
	domains := make(map[types.Type]kindDomain)
	for _, obj := range declared {
		iface, ok := obj.Type().Underlying().(*types.Interface)
		if !ok || !types.Implements(iface, node) {
			continue
		}
		kinds := make(kindDomain)
		for _, candidate := range declared {
			typ := candidate.Type()
			if types.IsInterface(typ) {
				continue
			}
			if types.Implements(typ, iface) {
				kinds[candidate.Name()] = typeKey(typ)
			}
			ptr := types.NewPointer(typ)
			if types.Implements(ptr, iface) {
				kinds["*"+candidate.Name()] = typeKey(ptr)
			}
		}
		domains[obj.Type()] = kinds
	}
	return domains
}

func enumDomain(pkg *types.Package, name string) (types.Type, kindDomain) {
	enum := pkg.Scope().Lookup(name).Type()
	kinds := make(kindDomain)
	for _, name := range pkg.Scope().Names() {
		if obj, ok := pkg.Scope().Lookup(name).(*types.Const); ok && types.Identical(obj.Type(), enum) {
			kinds[name] = obj.Val().ExactString()
		}
	}
	return enum, kinds
}

type switchCounts struct {
	nodes int
	kinds int
}

func checkSwitches(fset *token.FileSet, file *ast.File, info *types.Info, domains map[types.Type]kindDomain) (switchCounts, []string) {
	omissions := make(map[int][]string)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if names, ok := strings.CutPrefix(comment.Text, omissionPrefix); ok {
				omissions[fset.PositionFor(comment.Pos(), false).Line] = strings.Fields(names)
			}
		}
	}

	var count switchCounts
	var problems []string
	ast.Inspect(file, func(n ast.Node) bool {
		var kinds kindDomain
		var body *ast.BlockStmt
		enumSwitch := false
		switch stmt := n.(type) {
		case *ast.TypeSwitchStmt:
			var guard ast.Expr
			switch assign := stmt.Assign.(type) {
			case *ast.AssignStmt:
				guard = assign.Rhs[0]
			case *ast.ExprStmt:
				guard = assign.X
			default:
				panic("unexpected type switch guard")
			}
			kinds, body = domains[types.Unalias(info.TypeOf(guard.(*ast.TypeAssertExpr).X))], stmt.Body
		case *ast.SwitchStmt:
			if stmt.Tag != nil {
				kinds, body, enumSwitch = domains[types.Unalias(info.TypeOf(stmt.Tag))], stmt.Body, true
			}
		default:
			return true
		}
		if kinds == nil {
			return true
		}
		if enumSwitch {
			count.kinds++
		} else {
			count.nodes++
		}
		pos := fset.PositionFor(n.Pos(), false)
		var omitted []string
		for line := pos.Line - 1; omissions[line] != nil; line-- {
			omitted = append(omitted, omissions[line]...)
		}
		for _, problem := range missingCases(info, body, kinds, omitted, enumSwitch) {
			problems = append(problems, fmt.Sprintf("%s:%d: %s", pos.Filename, pos.Line, problem))
		}
		return true
	})
	return count, problems
}

func missingCases(info *types.Info, body *ast.BlockStmt, kinds kindDomain, omitted []string, enumSwitch bool) []string {
	handled := make(map[string]bool)
	hasDefault := false
	for _, stmt := range body.List {
		clause := stmt.(*ast.CaseClause)
		hasDefault = hasDefault || clause.List == nil
		for _, expr := range clause.List {
			if tv := info.Types[expr]; enumSwitch && tv.Value != nil {
				handled[tv.Value.ExactString()] = true
			} else if tv.IsType() {
				handled[typeKey(tv.Type)] = true
			}
		}
	}

	var problems []string
	if enumSwitch && !hasDefault {
		problems = append(problems, "type kind switch requires a default")
	} else if len(omitted) != 0 && !hasDefault {
		problems = append(problems, "omitted kinds require a default")
	}
	excluded := make(map[string]bool)
	for _, name := range omitted {
		key, ok := kinds[name]
		switch {
		case !ok:
			problems = append(problems, "unknown omitted kind "+name)
		case handled[key]:
			problems = append(problems, "omitted kind also handled: "+name)
		case excluded[key]:
			problems = append(problems, "duplicate omitted kind "+name)
		default:
			excluded[key] = true
		}
	}

	var missing []string
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		key := kinds[name]
		if !handled[key] && !excluded[key] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		problems = append(problems, "missing kinds: "+strings.Join(missing, ", "))
	}
	return problems
}

func TestSwitchExhaustivenessFixtures(t *testing.T) {
	const declarations = `package sample
type Node interface { position() }
type Expr interface { Node; expr() }
type First struct{}
func (*First) position() {}
func (*First) expr() {}
type Second struct { First }
type Alias = Second
type Kind uint8
const ( firstKind Kind = iota; secondKind )
`
	tests := []struct {
		name, body string
		want       []string
	}{
		{"missing node", `switch x.(type) { case *First: default: }`, []string{"missing kinds: *Second"}},
		{"complete without default", `switch x.(type) { case *First, *Alias: }`, nil},
		{"incomplete without default", `switch x.(type) { case *First: }`, []string{"missing kinds: *Second"}},
		{"stale node", "// exhaustiveness: omit *Old *Second\nswitch x.(type) { case *First: default: }",
			[]string{"unknown omitted kind *Old"}},
		{"omission without default", "// exhaustiveness: omit *Second\nswitch n := x.(type) { case *First: _ = n }",
			[]string{"omitted kinds require a default"}},
		{"intentional omission", "// exhaustiveness: omit *Second\nswitch x.(type) { case *First: default: }", nil},
		{"handled omission", "// exhaustiveness: omit *Second\nswitch x.(type) { case *First, *Second: default: }",
			[]string{"omitted kind also handled: *Second"}},
		{"missing enum kind", "switch k { case firstKind: default: }", []string{"missing kinds: secondKind"}},
		{"enum requires default", "switch k { case firstKind, secondKind: }", []string{"type kind switch requires a default"}},
		{"intentional enum omission", "// exhaustiveness: omit secondKind\nswitch k { case firstKind: default: }", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset := token.NewFileSet()
			prefix := declarations + "func visit(x Expr, k Kind) {\n"
			source := prefix + tt.body + "\n}"
			file, err := parser.ParseFile(fset, "sample.go", source, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			info := sourceTypes()
			var conf types.Config
			pkg, err := conf.Check("sample", fset, []*ast.File{file}, info)
			if err != nil {
				t.Fatal(err)
			}
			domains := nodeDomains(pkg, func(*types.TypeName) bool { return true })
			enum, kinds := enumDomain(pkg, "Kind")
			domains[enum] = kinds
			count, got := checkSwitches(fset, file, info, domains)
			want := slices.Clone(tt.want)
			for i, message := range want {
				line := 1 + strings.Count(prefix+tt.body[:strings.Index(tt.body, "switch")], "\n")
				want[i] = fmt.Sprintf("sample.go:%d: %s", line, message)
			}
			wantCount := switchCounts{nodes: 1}
			if strings.Contains(tt.body, "switch k ") {
				wantCount = switchCounts{kinds: 1}
			}
			if count != wantCount || !slices.Equal(got, want) {
				t.Fatalf("checked %+v switches, got %q, want %+v switches with %q", count, got, wantCount, want)
			}
		})
	}
}
