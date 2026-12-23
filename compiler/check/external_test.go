package check

import (
	"fmt"
	"testing"
)

// 13.3, 17.2 and 27.1. Unknown fields, sizes and lengths propagate through
// each C parameter shape without adding an error to the external declaration.
func TestExternalUnknownShapes(t *testing.T) {
	for _, tc := range []struct {
		name, declarations, parameter, code string
	}{
		{"fields", "struct T {\n    a: Nope\n}\n", "T", "E3001"},
		{"recursive", "struct T {\n    a: T\n}\n", "T", "E4011"},
		{"empty", "struct T {}\n", "T", "E4013"},
		{"oversized", "struct T {\n    a: [16777216]u8\n    b: u8\n}\n", "T", "E4012"},
		{"duplicate", "struct T {\n    a: f32\n}\nstruct T {\n    a: f32\n}\n", "T", "E3002"},
		{"generic", "struct P[T] {\n    a: Nope\n}\n", "P[f32]", "E3001"},
		{"undefined length", "let n: i32 = nope\n", "[n]f32", "E3001"},
		{"stopped length", "let n: i32 = 1 / 0\n", "[n]f32", "E7001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decls := tc.declarations + "\nstruct S {\n    a: " + tc.parameter + "\n}\n"
			signatures := []string{"ref S", "mut []S", "mut [2]S"}
			if tc.parameter == "[n]f32" {
				signatures = append(signatures, "ref [n]f32", "mut [n][2]f32", "mut [2][n]f32")
			}
			source := decls
			for i, typ := range signatures {
				source += fmt.Sprintf("\nextern \"f%d\" fn f%d(x: %s)\n", i, i, typ)
			}
			tree := parse(t, source+"\nfn main() {}\n")
			c, d := analyzeAll(tree)
			if d == nil || d.Code != tc.code || len(d.Rest) != 0 || d.More != 0 {
				t.Fatalf("want only %s, got %+v", tc.code, d)
			}
			for _, ext := range c.externs {
				if c.types[ext.Params[0].Type] != unknown {
					t.Errorf("parameter of %s is still known", ext.Name.Text)
				}
			}
		})
	}
}

func TestExternalBoolInFirstField(t *testing.T) {
	const records = `struct Item {
    flag: bool
    value: f32
}

struct Nested {
    item: Item
    value: f32
}

struct Rows {
    items: [2]Item
    value: f32
}

`
	const help = "C could write bytes that are no value. Pass numbers and convert them."
	for _, name := range []string{"Item", "Nested", "Rows"} {
		t.Run(name, func(t *testing.T) {
			source := records + fmt.Sprintf(`extern "read" fn read(x: ref %s)

extern "write" fn write(x: mut %s)

fn main() {}
`, name, name)
			_, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != "E4020" || d.Line != 18 || d.Help != help || len(d.Rest) != 0 {
				t.Fatalf("want only E4020 on the mut parameter with help %q, got %+v", help, d)
			}
		})
	}
}

func TestExternalKnownBadPartWithUnknown(t *testing.T) {
	checkDiagnostics(t, `struct D {
    a: Nope
}

struct S {
    a: D
    b: bool
}

extern "read" fn read(x: ref S)

extern "write" fn write(x: mut S)

fn main() {}
`, "E3001@2:8 E4020@12:32")
}

func TestExternalCycleShapeOrder(t *testing.T) {
	const records = `struct A {
    b: B
}

struct B {
    a: A
}

struct S {
    a: A
    flag: bool
}

`
	for _, types := range [][2]string{{"A", "B"}, {"B", "A"}} {
		source := records + fmt.Sprintf(`extern "read_first" fn read_first(x: ref %s)

extern "read_second" fn read_second(x: ref %s)

extern "write" fn write(x: mut S)

fn main() {}
`, types[0], types[1])
		checkDiagnostics(t, source, "E4011@1:8 E4020@18:32")
	}
}

func TestExternalDoubtfulWholeType(t *testing.T) {
	checkDiagnostics(t, `struct Box {}

struct P[T] {
    a: Nope
}

extern "send" fn send(x: Box)

extern "send_pair" fn send_pair(x: P[f32])

extern "read_pair" fn read_pair() -> P[f32]

fn main() {}
`, "E4013@1:8 E3001@4:8 E4020@7:26 E4020@9:36 E4020@11:38")

	checkDiagnostics(t, `let Option = 1

extern "send" fn send(x: Option[i32])

extern "read" fn read() -> Option[i32]

fn main() {}
`, "E3002@1:5")
}

func TestExternalNoModeHelp(t *testing.T) {
	for _, tc := range []struct{ typ, help string }{
		{"List[i32]", "C cannot use it. Let the C function take a slice, `ref []T` or `mut []T`."},
		{"Item", "Pass it with `ref`: C gets a pointer."},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			source := "struct Item {\n    value: f32\n}\n\nextern \"send\" fn send(x: " + tc.typ + ")\n\nfn main() {}\n"
			_, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != "E4020" || d.Help != tc.help || len(d.Rest) != 0 {
				t.Fatalf("want only E4020 with help %q, got %+v", tc.help, d)
			}
		})
	}
}
