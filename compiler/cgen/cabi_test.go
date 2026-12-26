package cgen

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

// 27.6. Test every listed word and both suffix rules, including their overlap.
func TestABIFieldAndParameterNames(t *testing.T) {
	const words = `alignas alignof and_eq asm assert auto bitand bitor bool break case char compl complex const constexpr continue default do double else enum errno extern false float for fpclassify goto if imaginary inline int
isfinite isgreater isgreaterequal isinf isless islessequal islessgreater isnan isnormal isunordered kill_dependency linux long math_errhandling noreturn not_eq nullptr offsetof or_eq register restrict return
setjmp short signbit signed sizeof static static_assert stderr stdin stdout struct switch thread_local true typedef typeof typeof_unqual union unix unsigned va_arg va_copy va_end va_start void volatile while xor xor_eq`
	type names struct{ reserved, suffix, neighbor string }
	cases := []names{
		{"atomic_flag", "__", "atomix_flag"},
		{"atomic_size_t", "__", "atomic"},
		{"uint8_t", "_", "uint8_t0"},
	}
	for _, word := range strings.Fields(words) {
		cases = append(cases, names{word, "_", word + "0"})
	}
	for _, tc := range cases {
		if got, want := abiName(tc.reserved), tc.reserved+tc.suffix; got != want {
			t.Errorf("abiName(%q) = %q, want %q", tc.reserved, got, want)
		}
		if got := abiName(tc.neighbor); got != tc.neighbor {
			t.Errorf("abiName(%q) = %q, want unchanged", tc.neighbor, got)
		}
	}
}

func TestFeatureMacrosBeforeHeaders(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"with external", "extern \"send\" fn send(x: i32)\n\nfn main() {}\n"},
		{"without external", "fn main() {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if _, d, err := Translate(parse(t, tc.source), "features.chi", false, &out); d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			code := "\n" + out.String()
			firstInclude := strings.Index(code, "#include ")
			if firstInclude < 0 {
				t.Fatal("generated C has no includes")
			}
			for _, macro := range []string{"_POSIX_C_SOURCE", "_DEFAULT_SOURCE", "_DARWIN_C_SOURCE"} {
				define := "\n#define " + macro + " "
				if count := strings.Count(code, define); count != 1 {
					t.Errorf("%s is defined %d times, want 1", macro, count)
				}
				if !strings.Contains(code[:firstInclude], define) {
					t.Errorf("%s is missing before the first include", macro)
				}
			}
		})
	}
}

// 14.3, 14.16, 22.8 and 27.5. An unrelated external declaration must
// leave internal fields, array storage and vector tags unchanged.
func TestInternalLayouts(t *testing.T) {
	const source = `struct Grid {
    cells: [2][2]i32
}

let small = Grid{cells: [[1, 2], [3, 4]]}
let big: [17]Grid = filled(copy(small))

fn main() {
    arena a(1024) {
        var p: Pool[[2][2]i32] = alloc_pool(mut a, 2)
        var m: Map[i32, [2][2]i32] = alloc_map(mut a, 2)
        let h = insert(mut p, copy(big[16].cells))
        let old = put(mut m, 1, copy(p.rows[0]))
        print(m.values[0][1][0])
    }
}
`
	for _, prefix := range []string{"", "extern \"send\" fn send(x: i32)\n\n"} {
		code := translateConstantData(t, prefix+source)
		for _, want := range []string{
			"struct Vec2 {", "struct Vec3 {", "struct Vec4 {",
			"typedef struct chdu__Grid {",
			"typedef int32_t chd_arr_0_data[2];",
			"typedef chd_arr_0_data chd_arr_1_data[2];",
			"chd_arr_1_data chdu_cells;",
			"CHD_DEFINE_POOL(chd_pool_0, chd_arr_1_data, chd_arr_1)",
			"CHD_DEFINE_MAP(chd_map_0, int32_t, chd_arr_1_data, chd_map_short_home, CHD_MAP_EQUAL)",
			".chdu_cells[1][0] = (int32_t)INT64_C(3)",
			"chd_init_0(&chdu_big.e);",
		} {
			if strings.Count(code, want) != 1 {
				t.Errorf("prefix %q: expected one occurrence of %q", prefix, want)
			}
		}
		// 27.5. Macros of the system headers must not reach the program.
		program, headers := strings.Index(code, "chdu_main(void) {"), strings.Index(code, "#include <errno.h>")
		if program < 0 || headers < program {
			t.Errorf("prefix %q: main at %d, system headers at %d", prefix, program, headers)
		}
		if strings.Contains(code, "#define chd_stringify_raw") != (prefix != "") {
			t.Errorf("prefix %q: unexpected external symbol macro selection", prefix)
		}
	}
}

// 27.6. Check both reserved tags and nearby names that keep their spelling.
func TestExternalStructTags(t *testing.T) {
	for _, tc := range []struct{ reserved, neighbor string }{
		{"BUFSIZ", "BUFSIZE"},
		{"EOF", "Eof"},
		{"I", "Ii"},
		{"INFINITY", "Infinity"},
		{"NAN", "NaN"},
		{"NULL", "Null"},
		{"WEOF", "WEOFX"},
		{"E0", "E"},
		{"EA", "Ea"},
		{"SIGA", "SIGa"},
		{"SIGZ", "SIG"},
		{"PRIX", "PRIY"},
		{"PRIX", "PRIA"},
		{"PRIX", "PRIW"},
		{"PRIa", "PRI0"},
		{"SCNX", "SCNY"},
		{"SCNX", "SCNA"},
		{"SCNX", "SCNW"},
		{"SCNz", "SCNZ"},
	} {
		t.Run(tc.reserved+"/"+tc.neighbor, func(t *testing.T) {
			source := fmt.Sprintf(`struct %[1]s {
    value: f32
}

struct %[2]s {
    value: f32
}

extern "send" fn send(x: ref %[1]s, y: ref %[2]s)

fn main() {}
`, tc.reserved, tc.neighbor)
			tree := parse(t, source)
			var out, header strings.Builder
			if _, d, err := Translate(tree, "tags.chi", false, &out); d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			if d, err := WriteHeader(tree, &header); d != nil || err != nil {
				t.Fatalf("header: %v, %v", d, err)
			}
			for _, tag := range []string{"struct_" + tc.reserved, tc.neighbor} {
				for _, c := range []string{out.String(), header.String()} {
					if !strings.Contains(c, "\nstruct "+tag+" {\n") ||
						!strings.Contains(c, "const struct "+tag+" *") {
						t.Errorf("missing definition or external parameter for struct %s", tag)
					}
				}
			}
		})
	}
}

// 27.5 and 27.6. Check layouts in program C and declarations in the header.
func TestExternalStructLayoutAssertions(t *testing.T) {
	const source = `import wire

struct Padded {
    kind: u8
    long: i32
    flags: u16
}

struct Wrapper {
    version: u16
    payload: Padded
    tail: u8
}

struct Internal {
    value: i32
}

extern "inspect" fn inspect(packet: ref Wrapper, remote: ref wire.Imported)

fn main() {}
`
	const imported = `pub struct Imported {
    kind: u8
    serial: u64
}
`
	tree := parse(t, source)
	tokens, diagnostic := lexer.ScanFile([]byte(imported), 1)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("wire.chi"))
	}
	module, diagnostic := parser.ParseModule(tokens, tree.ExprCount, nil)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("wire.chi"))
	}
	tree.Modules = []ast.Module{{Path: "layout.chi"}, {Name: "wire", Path: "wire.chi", Lines: tokens[len(tokens)-1].Line}}
	tree.Imports = map[*ast.Import]ast.ImportTarget{tree.Decls[0].(*ast.Import): {File: 1}}
	tree.Decls = append(tree.Decls, module.Decls...)
	tree.Public = module.Public
	tree.ExprCount = module.ExprCount
	tree.TokenCount += module.TokenCount

	var out strings.Builder
	if _, d, err := Translate(tree, "layout.chi", false, &out); d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	assertions := make(map[string]int)
	for line := range strings.SplitSeq(out.String(), "\n") {
		if !strings.HasPrefix(line, "_Static_assert(") {
			continue
		}
		assertions[line]++
		// Internal still gets the ordinary layout check on its compiler typedef.
		if strings.Contains(line, "struct Internal") {
			t.Errorf("unexpected ABI layout assertion for Internal: %s", line)
		}
	}
	for _, line := range []string{
		// 27.5: A program with an external function emits all vector layouts.
		`_Static_assert(sizeof(struct Vec2) == 8 && _Alignof(struct Vec2) == 4, "layout of Vec2");`,
		`_Static_assert(__builtin_offsetof(struct Vec2, x) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec2, y) == 4, "field offset");`,
		`_Static_assert(sizeof(struct Vec3) == 12 && _Alignof(struct Vec3) == 4, "layout of Vec3");`,
		`_Static_assert(__builtin_offsetof(struct Vec3, x) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec3, y) == 4, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec3, z) == 8, "field offset");`,
		`_Static_assert(sizeof(struct Vec4) == 16 && _Alignof(struct Vec4) == 4, "layout of Vec4");`,
		`_Static_assert(__builtin_offsetof(struct Vec4, x) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec4, y) == 4, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec4, z) == 8, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Vec4, w) == 12, "field offset");`,
		// 5.5: Padded has gaps before long and after flags, rounding 10 up to 12.
		`_Static_assert(sizeof(struct Padded) == 12 && _Alignof(struct Padded) == 4, "layout of Padded");`,
		`_Static_assert(__builtin_offsetof(struct Padded, kind) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Padded, long_) == 4, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Padded, flags) == 8, "field offset");`,
		// Wrapper aligns its 12-byte payload to 4 and rounds 17 up to 20.
		`_Static_assert(sizeof(struct Wrapper) == 20 && _Alignof(struct Wrapper) == 4, "layout of Wrapper");`,
		`_Static_assert(__builtin_offsetof(struct Wrapper, version) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Wrapper, payload) == 4, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct Wrapper, tail) == 16, "field offset");`,
		// Imported aligns serial to 8 and ends at 16.
		`_Static_assert(sizeof(struct wire_Imported) == 16 && _Alignof(struct wire_Imported) == 8, "layout of wire_Imported");`,
		`_Static_assert(__builtin_offsetof(struct wire_Imported, kind) == 0, "field offset");`,
		`_Static_assert(__builtin_offsetof(struct wire_Imported, serial) == 8, "field offset");`,
	} {
		if count := assertions[line]; count != 1 {
			t.Errorf("found %d copies of %q in program C, want 1", count, line)
		}
	}

	const wantHeader = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct Padded {
    uint8_t kind;
    int32_t long_;
    uint16_t flags;
};
struct Wrapper {
    uint16_t version;
    struct Padded payload;
    uint8_t tail;
};
struct wire_Imported {
    uint8_t kind;
    uint64_t serial;
};
void inspect(const struct Wrapper *packet, const struct wire_Imported *remote);
#endif
`
	var header strings.Builder
	if d, err := WriteHeader(tree, &header); d != nil || err != nil {
		t.Fatalf("header: %v, %v", d, err)
	}
	if got := header.String(); got != wantHeader {
		t.Errorf("header = %q, want %q", got, wantHeader)
	}
}

// The hash of a map follows the size of its keys: a hash of 32 bits would let
// keys of 8 bytes collide that differ in the high half only.
func TestMapHomeByKey(t *testing.T) {
	const source = `type Id = distinct u16

fn f(
    a: ref Map[u8, i64],
    b: ref Map[i16, i64],
    c: ref Map[u32, i64],
    d: ref Map[bool, i64],
    e: ref Map[Id, i64],
    g: ref Map[i64, i64],
    h: ref Map[u64, i64],
    i: ref Map[Handle[u8], i64],
) {}

fn main() {}
`
	code := translateConstantData(t, source)
	for home, want := range map[string]int{"chd_map_short_home": 5, "CHD_MAP_INTEGER_HOME": 2, "CHD_MAP_HANDLE_HOME": 1} {
		if got := strings.Count(code, ", int64_t, "+home+", "); got != want {
			t.Errorf("%d maps use %s, want %d", got, home, want)
		}
	}
}
