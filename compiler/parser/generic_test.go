package parser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestTypeParameterLimit(t *testing.T) {
	var names []string
	for i := range 64 {
		names = append(names, fmt.Sprintf("T%d", i))
	}
	params := strings.Join(names, ", ")
	for _, decl := range []struct{ prefix, suffix string }{
		{"fn f[", "](v: ref T0) {}\n"},
		{"struct S[", "] {}\n"},
		{"union U[", "] {\n    Empty\n}\n"},
	} {
		for _, extra := range []string{"", ", T64"} {
			tokens, d := lexer.Scan([]byte(decl.prefix + params + extra + decl.suffix))
			if d != nil {
				t.Fatal(d)
			}
			_, d = Parse(tokens)
			column := int32(len(decl.prefix) + len(params) + 3)
			if extra == "" && d != nil || extra != "" && (d == nil || d.Code != "E9001" || d.Line != 1 || d.Column != column) {
				t.Errorf("24.1: %s with extra %q gave %+v", decl.prefix, extra, d)
			}
		}
	}
}

func TestGenericTypeSyntax(t *testing.T) {
	const source = `struct Box[T] {
    value: T
}

union Either[A, B] {
    First(Box[A])
    Second(B)
}

fn keep[T](x: T) -> T {
    return copy(x)
}

fn main() {}
`
	tokens, d := lexer.Scan([]byte(source))
	if d != nil {
		t.Fatal(d)
	}
	tree, d := Parse(tokens)
	if d != nil {
		t.Fatal(d)
	}
	box := tree.Decls[0].(*ast.Struct)
	either := tree.Decls[1].(*ast.Union)
	keep := tree.Decls[2].(*ast.Function)
	if len(box.TypeParams) != 1 || box.TypeParams[0].Text != "T" || box.Tokens != 10 ||
		len(either.TypeParams) != 2 || either.TypeParams[1].Text != "B" {
		t.Fatalf("incorrect generic declarations: %+v and %+v", box, either)
	}
	if len(keep.TypeParams) != 1 || keep.TypeParams[0].Text != "T" || keep.Tokens != 19 {
		t.Fatalf("incorrect generic function: %+v", keep)
	}
	applied := either.Cases[0].Payload.(*ast.AppliedType)
	if applied.Name.Text != "Box" || len(applied.Args) != 1 || applied.Args[0].(*ast.NamedType).Name.Text != "A" {
		t.Fatalf("incorrect type application: %+v", applied)
	}
}

func TestGenericTypeSyntaxErrors(t *testing.T) {
	const help = "A call has no types in brackets; they follow from the arguments."
	for _, tc := range []struct{ source, help string }{
		{"struct Box[@] {}\n", ""},
		{"union Box[T,@] {}\n", ""},
		{"fn use(a: Box[@]) {}\n", ""},
		{"fn use(a: Box[T,@]) {}\n", ""},
		{"fn f[@](x: T) {}\n", ""},
		{"fn main() {\n    f[u8]@(1)\n}\n", help},
	} {
		t.Run(tc.source, func(t *testing.T) {
			left, right, _ := strings.Cut(tc.source, "@")
			tokens, d := lexer.Scan([]byte(left + right))
			if d != nil {
				t.Fatal(d)
			}
			_, d = Parse(tokens)
			line := int32(strings.Count(left, "\n") + 1)
			column := int32(len(left) - strings.LastIndexByte(left, '\n'))
			if d == nil || d.Code != "E2001" || d.Line != line || d.Column != column || d.Help != tc.help {
				t.Fatalf("got %+v, want E2001 at %d:%d with help %q", d, line, column, tc.help)
			}
		})
	}
}
