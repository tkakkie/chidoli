package cgen

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"text/scanner"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func Translate(program *ast.Program, path string, virtualClock bool, out io.Writer) (map[string]int64, *check.Diagnostics, error) {
	frames, diagnostic, err := Recording{}.Translate(program, path, virtualClock, nil, out)
	return frames.Costs, diagnostic, err
}

func TestHandleSignatureDoesNotEmitPayloadTypedefs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		signature string
	}{
		{"parameter", "fn keep(h: Handle[[3]i64]) {}"},
		{"result", "fn keep() -> Handle[Option[[5]Row]] {\n    return zeroed()\n}"},
		{"columns", "fn keep(h: Handle[soa [5]Row]) {}"},
		{"option", "fn keep(h: Option[Handle[[3]i64]]) {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "struct Row {\n    value: i64\n}\n\n" + tc.signature +
				"\n\nfn main() {\n    let a: [2]u8 = [1, 2]\n    print(a.len)\n}\n"
			var out strings.Builder
			if _, diagnostic, err := Translate(parse(t, source), "signature.chi", false, &out); diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			const want = "typedef uint8_t chd_arr_0_data[2];"
			c := out.String()
			if !strings.Contains(c, want) || !strings.Contains(c, "typedef struct { chd_arr_0_data e; } chd_arr_0;") || strings.Contains(c, "chd_arr_1") || strings.Contains(c, "chd_soa_") {
				t.Errorf("expected only the body array typedef %q", want)
			}
		})
	}
}

func TestCStaticConstantTable(t *testing.T) {
	const source = `let table: [16]i32 = filled(7)
let larger: [17]i32 = filled(8)

fn main() {
    print(table[0])
    print(larger[0])
}
`
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "table.chi", false, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	for _, line := range []string{
		"static const chd_arr_0 chdu_table = {",
		".e[15] = (int32_t)INT64_C(7)",
		"static chd_arr_1 chdu_larger;",
		"chd_init_0(&chdu_larger.e);",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing generated C %q", line)
		}
	}
	if strings.Contains(out.String(), "(&chdu_table.e)") {
		t.Error("static table still has a startup initializer")
	}
}

func TestCConstantExpansion(t *testing.T) {
	const source = `let row: [16]u8 = filled(9)
let square: [16][16]u8 = filled(copy(row))
let plane: [256][16][16]u8 = filled(copy(square))
let huge: [256][256][16][16]u8 = filled(copy(plane))
let alias = copy(huge)

fn main() {
    print(alias[255][255][15][15])
}
`
	var empty, out strings.Builder
	for _, test := range []struct {
		source string
		out    *strings.Builder
	}{{"fn main() {}\n", &empty}, {source, &out}} {
		_, diagnostic, err := Translate(parse(t, test.source), "size.chi", false, test.out)
		if diagnostic != nil || err != nil {
			t.Fatalf("translate: %v, %v", diagnostic, err)
		}
	}
	if size := out.Len() - empty.Len(); size > 25*len(source) {
		t.Errorf("generated %d bytes beyond the runtime for %d bytes of source", size, len(source))
	}
	for _, name := range []string{"square", "plane", "huge", "alias"} {
		if !strings.Contains(out.String(), "(&chdu_"+name+".e);") {
			t.Errorf("%s did not use a startup initializer", name)
		}
	}
}

func translateConstantData(t *testing.T, source string) string {
	t.Helper()
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "constants.chi", false, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	return out.String()
}

func checkConstantStorage(t *testing.T, code, name string, static, startup bool) {
	t.Helper()
	if got := strings.Contains(code, " chdu_"+name+" = {"); got != static {
		t.Errorf("%s has static initializer = %t, want %t", name, got, static)
	}
	if !static && !strings.Contains(code, " chdu_"+name+";\n") {
		t.Errorf("%s has no uninitialized declaration", name)
	}
	if got := strings.Contains(code, "(&chdu_"+name+");") || strings.Contains(code, "(&chdu_"+name+".e);"); got != startup {
		t.Errorf("%s has startup initializer = %t, want %t", name, got, startup)
	}
}

func TestCConstantEntryLimit(t *testing.T) {
	const source = `let nested: [2][8]bool = filled(filled(true))
let wide: [3][8]bool = [filled(true), filled(true), zeroed()]
let at_limit: Option[[15]bool] = Some(filled(true))
let over_limit: Option[[16]bool] = Some(filled(true))

fn main() {}
`
	code := translateConstantData(t, source)
	for _, name := range []string{"nested", "at_limit"} {
		checkConstantStorage(t, code, name, true, false)
	}
	for _, name := range []string{"wide", "over_limit"} {
		checkConstantStorage(t, code, name, false, true)
	}
}

func TestCConstantInitializerByteLimit(t *testing.T) {
	field := strings.Repeat("f", 255)
	const suffix = " = (uint8_t)UINT64_C(1), }"
	nameBytes := 1024 - len("{") - 3*len(".chdu_"+field) - len(".chdu_") - len(suffix)
	for _, extra := range []int{0, 1} {
		leaf := strings.Repeat("f", nameBytes+extra)
		source := fmt.Sprintf(`struct Leaf {
    %s: u8
}
struct First {
    %[2]s: Leaf
}
struct Second {
    %[2]s: First
}
struct Third {
    %[2]s: Second
}

let data = Third{%[2]s: Second{%[2]s: First{%[2]s: Leaf{%[1]s: 1}}}}

fn main() {
    let result = data.%[2]s.%[2]s.%[2]s.%[1]s
    print(result == 1)
}
`, leaf, field)
		code := translateConstantData(t, source)
		checkConstantStorage(t, code, "data", extra == 0, extra != 0)
		if extra == 0 {
			want := " chdu_data = {" + strings.Repeat(".chdu_"+field, 3) + ".chdu_" + leaf + suffix
			if !strings.Contains(code, want+";\n") {
				t.Fatal("missing the 1024-byte initializer")
			}
		}
	}
}

func TestCConstantProgramByteLimit(t *testing.T) {
	for _, tail := range []int{98, 99} {
		source := fmt.Sprintf(`struct Data {
    head: u8
    tail: [%d]u8
}

let a: [16]i64 = filled(7000)
let b: [16]bool = filled(true)
let c = Data{head: 7, tail: zeroed()}
let d: [1]i64 = [9]

fn main() {
    print(a[0])
}
`, tail)
		// The 1032-byte budget leaves 136 bytes after a and b.
		// c uses 37 bytes of initializer text and 99 or 100 of storage.
		code := translateConstantData(t, source)
		checkConstantStorage(t, code, "a", true, false)
		checkConstantStorage(t, code, "b", true, false)
		fits := tail == 98
		checkConstantStorage(t, code, "c", fits, !fits)
		checkConstantStorage(t, code, "d", !fits, fits)
	}
}

func TestCConstantObjectByteLimit(t *testing.T) {
	const source = `struct Small {
    head: u8
    tail: [4095]u8
}
struct Large {
    head: u8
    tail: [4096]u8
}

let small = Small{head: 7, tail: zeroed()}
let large = Large{head: 8, tail: zeroed()}
let zeros: [16000000]u8 = zeroed()
let nested_zeros = Large{head: 0, tail: filled(0)}
let negative_zero = [-0.0]
let some_zero: Option[u8] = Some(0)

fn main() {
%s}
`
	// Supply enough tokens for the full 4096-byte object and its initializer.
	code := translateConstantData(t, fmt.Sprintf(source, strings.Repeat("    assert(true)\n", 60)))
	for _, name := range []string{"small", "negative_zero", "some_zero"} {
		checkConstantStorage(t, code, name, true, false)
	}
	checkConstantStorage(t, code, "large", false, true)
	for _, name := range []string{"zeros", "nested_zeros"} {
		checkConstantStorage(t, code, name, false, false)
	}
	for _, declaration := range []string{"static chd_arr_2 chdu_zeros;", "static chdu_Large chdu_nested_zeros;"} {
		if !strings.Contains(code, declaration) {
			t.Errorf("missing %q", declaration)
		}
	}
}

func TestCConstantZeroPayloadDepth(t *testing.T) {
	const source = `struct Record {
    deep: %[2]su8
    head: u8
}

let at_limit: Option[%[1]su8] = Some(zeroed())
let over_limit: Option[%[2]su8] = Some(zeroed())
let record = Record{deep: zeroed(), head: 7}

fn main() {}
`
	code := translateConstantData(t, fmt.Sprintf(source, strings.Repeat("[1]", 16), strings.Repeat("[1]", 17)))
	checkConstantStorage(t, code, "at_limit", true, false)
	checkConstantStorage(t, code, "over_limit", false, true)
	if !strings.Contains(code, " chdu_at_limit = {.tag = 1, .u.e1 = {0}, };") {
		t.Error("missing the explicit zero payload")
	}
	if !strings.Contains(code, "static const chdu_Record chdu_record = {.chdu_head = (uint8_t)UINT64_C(7), };") {
		t.Error("expected a static record initializer that omits the deep zero field")
	}
}

func TestCConstantCopyExpansion(t *testing.T) {
	var deep strings.Builder
	deep.WriteString("let b0: [16]i64 = filled(7)\n")
	field := strings.Repeat("f", 60)
	memberType := "[16]i64"
	for i := 1; i <= 100; i++ {
		record := fmt.Sprintf("B%d", i)
		fmt.Fprintf(&deep, "struct %s {\n    %s: %s\n}\nlet b%d = %s{%s: copy(b%d)}\n",
			record, field, memberType, i, record, field, i-1)
		memberType = record
	}
	const arrays = `let row: [2]i64 = filled(7)
let square: [2][2]i64 = filled(copy(row))
let cube: [2][2][2]i64 = filled(copy(square))
let a: [2][2][2][2]i64 = filled(copy(cube))
`
	const main = "\nfn main() {}\n"
	empty := translateConstantData(t, main)
	for _, test := range []struct{ name, source, copyOf string }{
		{"deep", deep.String(), "b100"},
		{"arrays", arrays, "a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var source strings.Builder
			source.WriteString(test.source)
			for i := range 500 {
				fmt.Fprintf(&source, "let c%d = copy(%s)\n", i, test.copyOf)
			}
			source.WriteString(main)
			code := translateConstantData(t, source.String())
			if size := len(code) - len(empty); size >= 25*source.Len() {
				t.Errorf("generated %d bytes beyond the runtime for %d bytes of source", size, source.Len())
			}
			if code != translateConstantData(t, source.String()) {
				t.Fatal("C output differs across translations")
			}
		})
	}
}

func TestCBodyTypedefs(t *testing.T) {
	const source = `fn first() {
    var local: [2][0]u8
    print([1, 2, 3][0])
}
fn main() {
    print([4, 5, 6][0])
    let values = [[7, 8, 9, 10][0], 11]
    print(values[0])
}
`
	tree := parse(t, source)
	var previous string
	for range 2 {
		var out strings.Builder
		_, diagnostic, err := Translate(tree, "types.chi", false, &out)
		if diagnostic != nil || err != nil {
			t.Fatalf("translate: %v, %v", diagnostic, err)
		}
		output := out.String()
		header, _, found := strings.Cut(output, "#line 1 \"types.chi\"")
		if !found {
			t.Fatal("missing source line directive for the first function")
		}
		for _, declaration := range []string{
			"typedef struct { char unused; } chd_arr_0;",
			"typedef chd_arr_0 chd_arr_1_data[2];",
			"typedef struct { chd_arr_1_data e; } chd_arr_1;",
			"typedef int64_t chd_arr_2_data[3];",
			"typedef struct { chd_arr_2_data e; } chd_arr_2;",
			"typedef int64_t chd_arr_3_data[4];",
			"typedef struct { chd_arr_3_data e; } chd_arr_3;",
			"typedef int64_t chd_arr_4_data[2];",
			"typedef struct { chd_arr_4_data e; } chd_arr_4;",
		} {
			if count := strings.Count(header, declaration); count != 1 {
				t.Errorf("found %d copies of %q before the function bodies, want 1", count, declaration)
			}
		}
		if previous != "" && output != previous {
			t.Fatal("C output differs across translations")
		}
		previous = output
	}
}

// 14.3 and 21.2. Each emitted type definition has one size and
// alignment assertion, and each nonempty column has an offset assertion.
func TestCTypeLayoutAssertions(t *testing.T) {
	const source = `type Distance = distinct i16

struct Row {
    kind: u8
    value: u32
}

union Choice {
    Empty
    Value(Distance)
}

fn inspect(
    option: ref Option[[0]u8],
    result: ref Result[Row, Choice],
    pool: ref Pool[Row],
    slice: ref []u8,
    list: ref List[Row],
    columns: ref soa []Row,
    array: ref [3]Row,
    rows: ref soa [3]Row,
    empty: ref soa [0]Row,
) {}

fn again(pool: ref Pool[Row], rows: ref soa [1 + 2]Row) {}

fn main() {}
`
	var out strings.Builder
	if _, diagnostic, err := Translate(parse(t, source), "layout.chi", false, &out); diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	checkLine := func(line string) {
		t.Helper()
		if count := strings.Count(out.String(), line+"\n"); count != 1 {
			t.Errorf("found %d copies of %q, want 1", count, line)
		}
	}
	for _, tc := range []struct {
		name        string
		size, align int
		definition  string
	}{
		// Distinct types use the base C type.
		{"int16_t", 2, 2, ""},
		{"chdu_Row", 8, 4, "} chdu_Row;"},
		{"chdu_Choice", 8, 4, "} chdu_Choice;"},
		{"chd_arr_0", 1, 1, "typedef struct { char unused; } chd_arr_0;"},
		{"chd_opt_0", 8, 4, "} chd_opt_0;"},
		{"chd_res_1", 12, 4, "} chd_res_1;"},
		{"chd_pool_0", 40, 8, "CHD_DEFINE_POOL(chd_pool_0, chdu_Row, chdu_Row)"},
		{"chd_slice_0", 16, 8, "} chd_slice_0;"},
		{"chd_list_1", 24, 8, "} chd_list_1;"},
		{"chd_cols_0", 16, 8, "} chd_cols_0;"},
		{"chd_arr_1", 24, 4, "} chd_arr_1;"},
		{"chd_soa_2", 16, 4, "} chd_soa_2;"},
		{"chd_soa_3", 2, 1, "typedef struct { char unused[2]; } chd_soa_3;"},
	} {
		if tc.definition != "" {
			checkLine(tc.definition)
		}
		checkLine(fmt.Sprintf("_Static_assert(sizeof(%s) == %d && _Alignof(%s) == %d, \"layout of %s\");",
			tc.name, tc.size, tc.name, tc.align, tc.name))
	}
	checkLine(`_Static_assert(__builtin_offsetof(chd_soa_2, chdu_kind) == 0, "column offset");`)
	checkLine(`_Static_assert(__builtin_offsetof(chd_soa_2, chdu_value) == 4, "column offset");`)
}

func TestCDedicatedParameterSlots(t *testing.T) {
	const source = `fn one(x: i64) -> i64 {
    return x
}

fn pair(x: i64, y: i64) -> i64 {
    return x + y
}

fn main() {
    print(pair(one(one(1)), pair(2, 3)))
}
`
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "slots.chi", false, &out)
	if err != nil || diagnostic != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	for _, callee := range []string{"one", "pair"} {
		if got := strings.Count(out.String(), "chd_params_"+callee+" chdt_"); got != 2 {
			t.Errorf("found %d %s structs, want one for each of the two calls", got, callee)
		}
	}
}

type cWriteFunc func([]byte) (int, error)

func (write cWriteFunc) Write(p []byte) (int, error) { return write(p) }

func TestCOutputErrors(t *testing.T) {
	writeError := errors.New("write failed")
	failed := false
	writer := cWriteFunc(func(p []byte) (int, error) {
		if failed {
			t.Fatal("wrote more C after the write error")
		}
		if strings.HasPrefix(string(p), "#line 1 \"test.chi\"") {
			failed = true
			return 0, writeError
		}
		return len(p), nil
	})
	costs, diagnostic, err := Translate(parse(t, "fn main() {}\n"), "test.chi", false, writer)
	if !failed || err != writeError || diagnostic != nil || costs["chdu_main"] != 256 {
		t.Fatalf("translate = (%v, %v, %v), want main cost 256 and the body write error", costs, diagnostic, err)
	}

	rejectWriter := cWriteFunc(func([]byte) (int, error) {
		t.Fatal("wrote C for a rejected program")
		return 0, nil
	})
	costs, diagnostic, err = Translate(parse(t, "fn main() {\n    let x: i32\n    print(x)\n}\n"), "test.chi", false, rejectWriter)
	if costs != nil || diagnostic == nil || err != nil {
		t.Fatalf("translate = (%v, %v, %v), want only a diagnostic", costs, diagnostic, err)
	}
}

func TestScalarOperands(t *testing.T) {
	const source = `let limit: i64 = 8

fn inspect(arg: i64, borrowed: ref i64, changed: mut i64) {
    let stable = 2
    let late: i64
    late = 3
    var changing = 4
    let data: [2]i64 = [10, 20]
    for i in 0..data.len {
        match Some(1) {
            Some(payload) {
                print(stable + arg + limit + i + payload + changing + late + borrowed + changed + 7)
                print(data[changing])
                print(data[1])
            }
            None {}
        }
    }
}

fn accept(flag: bool, fraction: f32) {}

fn main() {
    accept(true, 0.5)
}
`
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "operands.chi", false, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	code := out.String()
	for _, name := range []string{"stable", "arg", "limit", "i", "payload"} {
		if regexp.MustCompile(`int64_t chdt_\w+ = chdu_` + name + `;`).MatchString(code) {
			t.Errorf("immutable scalar %s was copied into a temporary", name)
		}
		if !strings.Contains(code, "CHD_ADD(chdu_"+name+",") && !strings.Contains(code, ", chdu_"+name+",") {
			t.Errorf("immutable scalar %s missing from addition", name)
		}
	}
	for _, name := range []string{"chdu_changing", "chdu_late", "(*chdu_borrowed)", "(*chdu_changed)"} {
		if !regexp.MustCompile(`int64_t chdt_\w+ = ` + regexp.QuoteMeta(name) + `;`).MatchString(code) {
			t.Errorf("expected a temporary for %s", name)
		}
	}
	for _, fragment := range []string{
		", (int64_t)INT64_C(7),", "chdu_data.e[(int64_t)INT64_C(1)]",
		".chdu_flag = (bool)true;", ".chdu_fraction = 0x1p-01f;",
	} {
		if !strings.Contains(code, fragment) {
			t.Errorf("literal missing at use site: %s", fragment)
		}
	}
	if !regexp.MustCompile(`int64_t chdt_\w+ = chdu_changing; CHD_INDEX\(chdt_\w+, 2, 1,`).MatchString(code) {
		t.Error("expected the mutable index to be loaded before the bounds check")
	}
}

func TestCSourceLines(t *testing.T) {
	const path = "mapping.chi"
	const source = `fn bump(value: i32) -> i32 {
    return value + 1
}
fn main() {
    var total: i32 = 1
    let values: [2]i32 = filled(total)
    let added = total + 2
    let indexed = values[total]
    let divided = added / indexed
    let narrowed = i8(divided)
    let called = bump(
        i32(narrowed),
    )
    total += called
    if total > 0 and
        indexed / total > 0 {
        for i in 0..total + 1 {
            total += values[i]
        }
    } else if called > 0 {
        print(called)
    } else {
        print(total)
    }
}
`
	var emitted strings.Builder
	_, diagnostic, err := Translate(parse(t, source), path, false, &emitted)
	if err != nil {
		t.Fatal(err)
	}
	if diagnostic != nil {
		t.Fatal(diagnostic.Format(path))
	}

	// Count whitespace-separated C fields in each consecutive source-line
	// group, including guards and stop calls. How the
	// fragments are packed on physical lines does not change the counts.
	groups := []struct{ line, count int }{
		{1, 13},  // bump signature, parameter copy and void cast
		{2, 9},   // checked addition and return
		{3, 2},   // unreachable and closing brace
		{4, 6},   // main signature
		{5, 8},   // literal and binding
		{6, 22},  // argument, temporary, fill loop and binding
		{7, 15},  // variable load, checked addition and binding
		{8, 17},  // index load, bounds guard, element load and binding
		{9, 20},  // zero guard, division and binding
		{10, 34}, // operand, two conversion guards, cast and binding
		{11, 2},  // parameter struct declaration
		{12, 8},  // argument load and widening cast
		{11, 29}, // member store, budget guard, charge, call, release and binding
		{14, 14}, // variable load, checked addition and assignment
		{15, 18}, // left comparison, short-circuit temporary and jump
		{16, 38}, // right comparison, including checked division
		{15, 8},  // short-circuit result, join label and the source if
		{17, 25}, // range bounds (including checked addition) and for header
		{18, 23}, // indexed load, checked addition and assignment
		{19, 1},  // loop closing brace
		{20, 12}, // first arm's jump and closing brace, then else-if condition and header
		{21, 1},  // print
		{22, 3},  // else header
		{23, 5},  // load and print
		{24, 3},  // closing brace and branch join label
		{25, 1},  // main closing brace
	}
	var want []int
	for _, group := range groups {
		for range group.count {
			want = append(want, group.line)
		}
	}

	checked := 0
	scanSourceLines(t, emitted.String(), path, func(line int, code string, _ bool) {
		for range strings.Fields(code) {
			if checked == len(want) || line != want[checked] {
				t.Fatalf("unexpected C at source line %d after %d fields: %q", line, checked, code)
			}
			checked++
		}
	})
	if checked != len(want) {
		t.Errorf("checked %d fields of user code, want %d", checked, len(want))
	}
}

// scanSourceLines expands the C preprocessor's line and file positions. The
// callback also receives whether a directive immediately preceded the line.
func scanSourceLines(t *testing.T, output, path string, visit func(int, string, bool)) {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(output))
	line, physical := 1, 0
	var file string
	sourceFile := strconv.Quote(path)
	var directed bool
	for scanner.Scan() {
		code := scanner.Text()
		physical++
		if directive, ok := strings.CutPrefix(code, "#line "); ok {
			number, filename, hasFilename := strings.Cut(directive, " ")
			target, err := strconv.Atoi(number)
			if err != nil {
				t.Fatalf("C line %d: invalid directive %q", physical, code)
			}
			if hasFilename {
				file = filename
			}
			line, directed = target, true
			continue
		}
		if file == sourceFile {
			visit(line, code, directed)
		}
		line++
		directed = false
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

// Rule 14.12. Both body passes start at the same source position.
func TestCFunctionBodySourceLines(t *testing.T) {
	const path = "body.chi"
	const index = "fn index() -> i64 {\n    return 0\n}\n\n"
	for _, test := range []struct {
		name, prelude, params, body, storage string
	}{
		{name: "blank_line"},
		{name: "blank_line_with_parameter", params: "value: i64"},
		{
			name: "live_mut", prelude: index,
			body:    "    var items: [1][1]i64 = zeroed()\n    items[index()][index()] = 1\n",
			storage: "void *volatile chd_mut[1];",
		},
		{
			name: "live_ref", prelude: index,
			body:    "    let items: [1][1]i64 = zeroed()\n    print(items[index()][index()])\n",
			storage: "const void *volatile chd_ref[1];",
		},
		{
			name: "shared_parameters", prelude: "fn consume(value: i64) {}\n\n",
			body:    strings.Repeat("    consume(0)\n", 65),
			storage: "chd_params_consume chdt_",
		},
	} {
		for _, mode := range []string{"buffered", "streamed"} {
			t.Run(test.name+"/"+mode, func(t *testing.T) {
				streamed := mode == "streamed"
				prefix := test.prelude + "fn probe(" + test.params + ") {\n"
				signatureLine := strings.Count(prefix, "\n")
				gap := "\n"
				if test.storage != "" {
					// Force a directive at the start of the body, even when streamed.
					gap = strings.Repeat("\n", 20)
				}
				middle := "    print(91001)\n"
				if streamed {
					middle += strings.Repeat("    print(\""+strings.Repeat("a", 3072)+"\")\n", 360)
				}
				middle += test.body
				start := signatureLine + len(gap) + 1
				end := start + strings.Count(middle, "\n")
				source := prefix + gap + middle + "    print(91002)\n}\n\nfn main() {}\n"

				var out strings.Builder
				_, diagnostic, err := Translate(parse(t, source), path, false, &out)
				if diagnostic != nil || err != nil {
					t.Fatalf("translate: %v, %v", diagnostic, err)
				}
				markers := []struct {
					text       string
					want, seen int
				}{{"INT64_C(91001)", start, 0}, {"INT64_C(91002)", end, 0}}
				var storageFound bool
				scanSourceLines(t, out.String(), path, func(line int, code string, _ bool) {
					if line == signatureLine && test.storage != "" && strings.Contains(code, test.storage) {
						storageFound = true
					}
					for i := range markers {
						marker := &markers[i]
						if count := strings.Count(code, marker.text); count != 0 {
							if line != marker.want {
								t.Errorf("%s maps to source line %d, want %d", marker.text, line, marker.want)
							}
							marker.seen += count
						}
					}
				})
				if test.storage != "" && !storageFound {
					t.Errorf("missing %q on signature line %d", test.storage, signatureLine)
				}
				for _, marker := range markers {
					if marker.seen != 1 {
						t.Fatalf("found %d copies of %s, want 1", marker.seen, marker.text)
					}
				}
				bodyBytes := strings.Index(out.String(), markers[1].text) - strings.Index(out.String(), markers[0].text)
				if bodyBytes <= 0 || (bodyBytes > 1<<20) != streamed {
					t.Errorf("%s body emitted %d bytes between markers (buffer limit is 1 MiB)", mode, bodyBytes)
				}
			})
		}
	}
}

func TestCFunctionLineBoundaries(t *testing.T) {
	source := "fn value() -> i64 {\n    return 1\n}\n" +
		strings.Repeat("\n", 20) + "fn main() {}\n"
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "boundaries.chi", false, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}

	code := out.String()
	for line := range strings.SplitSeq(code, "\n") {
		if strings.Index(line, "#line ") > 0 {
			t.Errorf("directive inside a physical C line: %q", line)
		}
	}
	if !strings.Contains(code, "__builtin_unreachable(); }") {
		t.Error("expected the unreachable statement and closing brace on the same C line")
	}
	functions, _, found := strings.Cut(code, cStart)
	if !found || !strings.HasSuffix(functions, "}\n") {
		t.Error("expected the last function to end with a newline before the runtime")
	}
}

func TestCPackedSourceLines(t *testing.T) {
	const path = "packed.chi"
	const operands = 200
	source := "fn main() {\n    print(202)\n\n    print(404)\n" +
		strings.Repeat("\n", 20) +
		"    print(2525)\n    if 2626 <\n        2727 + 0 {\n        print(2828" +
		strings.Repeat(" + 2828", operands-1) + ")\n    }\n}\n"
	tree := parse(t, source)
	for _, mode := range []struct {
		name  string
		trace Recording
	}{
		{"ordinary", Recording{}},
		{"record", Recording{Hash: strings.Repeat("a", 64)}},
		{"replay", Recording{Hash: strings.Repeat("a", 64), Replay: true}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var out strings.Builder
			_, diagnostic, err := mode.trace.Translate(tree, path, false, nil, &out)
			if diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}

			markers := []struct {
				text             string
				line, want, seen int
			}{
				{"INT64_C(202)", 2, 1, 0},
				{"INT64_C(404)", 4, 1, 0},
				{"INT64_C(2525)", 25, 1, 0},
				{"INT64_C(2626)", 26, 1, 0},
				{"INT64_C(2727)", 27, 1, 0},
				{"INT64_C(2828)", 28, operands, 0},
			}
			var previousLine, previousBytes, lastDirective, wraps int
			var backward bool
			wantPrints := []int{2, 4, 25, 28}
			wantCloses := []int{29, 30}
			scanSourceLines(t, out.String(), path, func(line int, code string, directed bool) {
				if len(code) > cLineLimit {
					t.Errorf("source line %d has a C line of %d bytes, want at most %d", line, len(code), cLineLimit)
				}
				if directed {
					if line == lastDirective {
						// Every emitted fragment in this fixture is shorter
						// than 128 bytes, so a wrap must be near the limit.
						if line != previousLine || previousBytes < cLineLimit-128 {
							t.Errorf("unnecessary repeated directive for source line %d", line)
						}
						wraps++
					}
					lastDirective = line
				}
				if strings.Contains(code, " < ") {
					if line != 26 || previousLine != 27 || !directed {
						t.Errorf("comparison maps to %d after %d, want backward directive to 26 from 27", line, previousLine)
					}
					backward = true
				}
				for i := range markers {
					marker := &markers[i]
					if count := strings.Count(code, marker.text); count != 0 {
						if line != marker.line {
							t.Errorf("%s maps to source line %d, want %d", marker.text, line, marker.line)
						}
						marker.seen += count
					}
				}
				if strings.Contains(code, "INT64_C(404)") && directed {
					t.Error("the short gap should use a blank line")
				}
				if strings.Contains(code, "INT64_C(404)") && !strings.Contains(code, "chd_print_i64(") {
					t.Error("the argument and print call should share a physical line")
				}
				if strings.Contains(code, "INT64_C(2525)") && !directed {
					t.Error("the large gap should use a directive")
				}
				if strings.Contains(code, "chd_print_i64(") {
					if len(wantPrints) == 0 || line != wantPrints[0] {
						t.Fatalf("unexpected print at source line %d, remaining print lines %v", line, wantPrints)
					}
					wantPrints = wantPrints[1:]
				}
				if code == "}" {
					if len(wantCloses) == 0 || line != wantCloses[0] {
						t.Fatalf("unexpected closing brace at source line %d, remaining closing lines %v", line, wantCloses)
					}
					wantCloses = wantCloses[1:]
				}
				previousLine, previousBytes = line, len(code)
			})
			if len(wantPrints) != 0 || len(wantCloses) != 0 {
				t.Errorf("missing prints at %v or closing braces at %v", wantPrints, wantCloses)
			}
			for _, marker := range markers {
				if marker.seen != marker.want {
					t.Errorf("found %d copies of %s, want %d", marker.seen, marker.text, marker.want)
				}
			}
			if wraps == 0 {
				t.Error("the long source line did not exercise the C line limit")
			}
			if !backward {
				t.Error("missing the comparison with a backward source-line transition")
			}
		})
	}
}

func TestCMatchJumps(t *testing.T) {
	const arms = 1024
	var source strings.Builder
	source.WriteString("union Big {\n")
	for i := range arms {
		fmt.Fprintf(&source, "    C%d\n", i)
	}
	source.WriteString("}\n\nfn main() {\n    let b: Big = Big.C1\n    match b {\n")
	for i := range arms {
		fmt.Fprintf(&source, "        Big.C%d {}\n", i)
	}
	source.WriteString("    }\n}\n")

	var output strings.Builder
	_, diagnostic, err := Translate(parse(t, source.String()), "match.chi", false, &output)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	labels := make(map[string]bool)
	var entries, forwardEntries, forwardJumps int
	jumps := regexp.MustCompile(`\bchdt_[a-z0-9]+:|\b(?:case [0-9]+: |default: )?goto chdt_[a-z0-9]+;`)
	for _, code := range jumps.FindAllString(output.String(), -1) {
		if label, ok := strings.CutSuffix(code, ":"); ok {
			labels[label] = true
			continue
		}
		kind, target, _ := strings.Cut(code, "goto ")
		forward := !labels[strings.TrimSuffix(target, ";")]
		if forward {
			forwardJumps++
		}
		if kind != "" {
			entries++
			if forward {
				forwardEntries++
			}
		}
	}
	if entries != arms || forwardEntries != 0 || forwardJumps > 2 {
		t.Fatalf("match emits %d dispatch jumps (%d forward) and %d total forward jumps, want %d backward dispatch jumps and at most two forward jumps",
			entries, forwardEntries, forwardJumps, arms)
	}
}

func TestCBracketDepth(t *testing.T) {
	nest := func(header func(int) string, levels, outer int, body string) string {
		var source strings.Builder
		for i := range levels {
			fmt.Fprintln(&source, strings.Repeat("    ", outer+i+1)+header(i))
		}
		fmt.Fprintln(&source, strings.Repeat("    ", outer+levels+1)+body)
		for i := levels; i > 0; i-- {
			fmt.Fprintln(&source, strings.Repeat("    ", outer+i)+"}")
		}
		return source.String()
	}
	function := "fn check(t: bool, a: i64) {\n"
	main := "}\n\nfn main() {\n    check(true, 1)\n}\n"
	checked := nest(func(int) string { return "if t {" }, 255, 0, "let n = a + 1") + main
	shortCircuit := nest(func(int) string { return "if t {" }, 255, 0, "let b = t or t and a + 1 == 2") + main
	elseIf := "    if t {}" + strings.Repeat(" else if a + 1 == 2 {}", 512) + "\n"
	arenasAndLoops := nest(func(i int) string {
		switch (i + 1) % 3 {
		case 0:
			return fmt.Sprintf("arena a%d(a + 1) {", i)
		case 1:
			return fmt.Sprintf("for index%d in 0..a + 1 {", i)
		default:
			return "for false {"
		}
	}, 255, 0, `let text = "({[)]}"`) + main
	columnLoop := "fn step(ps: mut soa []Vec2, n: i64, t: bool) {\n" +
		"    for i in 0..n {\n        ps[i].x = 1.0\n" +
		nest(func(int) string { return "if t {" }, 254, 1, "let flag = t") +
		"    }\n}\n\nfn main() {}\n"
	deepExpressions := "fn id(x: i64) -> i64 {\n    return x\n}\n\nfn main() {\n" +
		"    print(" + strings.Repeat("(", 254) + "1" + strings.Repeat(")", 254) + ")\n" +
		"    print(" + strings.Repeat("id(", 254) + "1" + strings.Repeat(")", 254) + ")\n}\n"
	// The else-if and parentheses-and-calls cases guard shapes already within the limit.
	for _, tc := range []struct {
		name, source string
	}{
		{"checked", function + checked},
		{"short circuit", function + shortCircuit},
		{"else if", function + elseIf + main},
		{"arenas and loops", function + arenasAndLoops},
		{"versioned column loop", columnLoop},
		{"parentheses and calls", deepExpressions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output strings.Builder
			_, diagnostic, err := Translate(parse(t, tc.source), "depth.chi", false, &output)
			if diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			var c scanner.Scanner
			c.Init(strings.NewReader(output.String()))
			c.Mode = scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
			var depth [3]int
			for token := c.Scan(); token != scanner.EOF; token = c.Scan() {
				if i := strings.IndexRune("{([", token); i >= 0 {
					depth[i]++
					if depth[i] > 256 {
						t.Fatalf("more than 256 %q open at generated C line %d", token, c.Line)
					}
				}
				if i := strings.IndexRune("})]", token); i >= 0 {
					depth[i]--
				}
			}
			if depth != [3]int{} || c.ErrorCount != 0 {
				t.Fatalf("C scan ended at depth %v with %d errors", depth, c.ErrorCount)
			}
		})
	}
}

func TestCParameterCopies(t *testing.T) {
	const source = `struct Pair {
    value: i64
}

fn bytes(data: ref []u8) {
    print(data.len)
}

fn check(
    number: i64,
    flag: bool,
    ref_flag: ref bool,
    mut_flag: mut bool,
    dest: mut i64,
    source: ref i64,
    slice: mut []i64,
    text: ref str,
    list: mut List[i64],
    pair: Pair,
    array: [1]i64,
    unused: i64,
    length_only: ref [1]i64,
    empty: ref [0]u8,
) {
    assert(flag)
    mut_flag = ref_flag
    dest = number + source
    print(slice.len)
    print(text.len)
    print(list.len)
    print(pair.value)
    print(array[0])
    print(length_only.len)
    bytes(empty)
}

fn ignore(array: [1]i64, pair: Pair) {}

fn main() {}
`
	var output strings.Builder
	_, diagnostic, err := Translate(parse(t, source), "params.chi", false, &output)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	code := output.String()
	for _, want := range []string{
		"int64_t const chdu_number = chd_args->chdu_number;",
		" = chd_args->chdu_flag;",
		"const bool * const chdu_ref_flag = chd_args->chdu_ref_flag;",
		"bool * const chdu_mut_flag = chd_args->chdu_mut_flag;",
		"int64_t * const chdu_dest = chd_args->chdu_dest;",
		"const int64_t * const chdu_source = chd_args->chdu_source;",
		" const chdu_slice = chd_args->chdu_slice;",
		"chd_str const chdu_text = chd_args->chdu_text;",
		" * const chdu_list = chd_args->chdu_list;",
		"int64_t const chdu_unused = chd_args->chdu_unused;",
		" * const chdu_length_only = chd_args->chdu_length_only;",
		" * const chdu_empty = chd_args->chdu_empty;",
		"(*chdu_list).len",
		"chd_args->chdu_pair.chdu_value",
		"chd_args->chdu_array.e[",
		"(void)chd_args;",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, name := range []string{"data", "number", "ref_flag", "mut_flag", "dest", "source", "slice", "text", "list", "unused", "length_only", "empty"} {
		if want := "(void)chdu_" + name + ";"; !strings.Contains(code, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(code, "bool const chdu_flag") {
		t.Error("by-value flag was copied into a const local")
	}
}

func parse(t *testing.T, source string) *ast.Program {
	t.Helper()
	tokens, diagnostic := lexer.Scan([]byte(source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	tree, diagnostic := parser.Parse(tokens)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	return tree
}

// Every C type must fit the alignment of arenas and pools.
func TestCTypeAlignment(t *testing.T) {
	// Vectors bypass assertLayout. Lower the limit to exercise cType directly.
	vec := check.VectorType(2)
	g := generator{typeNames: make(map[check.Type]string), maxAlignment: vec.Align() / 2}
	defer func() {
		want := fmt.Sprintf("unsupported C alignment %d for chd_vec2", vec.Align())
		if got := recover(); got != want {
			t.Errorf("cType panic = %v, want %s", got, want)
		}
	}()
	g.cType(vec)
}

func TestAssertLayoutAlignment(t *testing.T) {
	g := generator{maxAlignment: check.MaxAlignment}
	g.types.Reset(io.Discard)
	g.assertLayout("element", check.MaxAlignment, check.MaxAlignment)
	const tooLarge = 2 * check.MaxAlignment
	defer func() {
		want := fmt.Sprintf("unsupported C alignment %d for element", tooLarge)
		if got := recover(); got != want {
			t.Errorf("assertLayout panic = %v, want %s", got, want)
		}
	}()
	g.assertLayout("element", tooLarge, tooLarge)
}
