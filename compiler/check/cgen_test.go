package check

import (
	"bufio"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"text/scanner"
)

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
		"chd_init_0(&chdu_larger);",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing generated C %q", line)
		}
	}
	if strings.Contains(out.String(), "(&chdu_table)") {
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
		if !strings.Contains(out.String(), "(&chdu_"+name+");") {
			t.Errorf("%s did not use a startup initializer", name)
		}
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
			"typedef struct { chd_arr_0 e[2]; } chd_arr_1;",
			"typedef struct { int64_t e[3]; } chd_arr_2;",
			"typedef struct { int64_t e[4]; } chd_arr_3;",
			"typedef struct { int64_t e[2]; } chd_arr_4;",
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
		if got := strings.Count(out.String(), "\nchd_params_"+callee+" chdt_"); got != 2 {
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

	// List every generated user-code line in order, including guards and
	// stop calls, and the source line it maps to.
	groups := []struct{ line, count int }{
		{1, 3},  // bump signature, parameter copy and void cast
		{2, 5},  // operands, checked addition and return
		{3, 2},  // unreachable and closing brace
		{4, 1},  // main signature
		{5, 2},  // literal and binding
		{6, 4},  // argument, temporary, fill loop and binding
		{7, 5},  // operands, checked addition and binding
		{8, 5},  // index, two bounds guards, element load and binding
		{9, 6},  // operands, two division guards, division and binding
		{10, 5}, // operand, two conversion guards, cast and binding
		{11, 1}, // parameter struct declaration
		{12, 2}, // argument load and widening cast
		{11, 6}, // member store, budget guard, charge, call, release and binding
		{14, 5}, // operands, checked addition and assignment
		{15, 5}, // left comparison, short-circuit temporary and jump
		{16, 7}, // right comparison, including checked division
		{15, 3}, // short-circuit result, join label and the source if
		{17, 6}, // range bounds (including checked addition) and for header
		{18, 8}, // indexed load, checked addition and assignment
		{19, 1}, // loop closing brace
		{20, 6}, // first arm's jump and closing brace, then else-if condition and header
		{21, 2}, // load and print
		{22, 1}, // else header
		{23, 2}, // load and print
		{24, 2}, // closing brace and branch join label
		{25, 1}, // main closing brace
	}
	var want []int
	for _, group := range groups {
		for range group.count {
			want = append(want, group.line)
		}
	}

	scanner := bufio.NewScanner(strings.NewReader(emitted.String()))
	line, physical, checked := 1, 0, 0
	var file string
	for scanner.Scan() {
		code := scanner.Text()
		physical++
		if directive, ok := strings.CutPrefix(code, "#line "); ok {
			number, filename, hasFilename := strings.Cut(directive, " ")
			line, err = strconv.Atoi(number)
			if err != nil {
				t.Fatalf("C line %d: invalid directive %q", physical, code)
			}
			if hasFilename {
				file = filename
			}
			continue
		}
		if file == strconv.Quote(path) && strings.TrimSpace(code) != "" {
			if checked == len(want) {
				t.Fatalf("C line %d: unexpected user code %q", physical, code)
			}
			if line != want[checked] {
				t.Errorf("C line %d: %q maps to source line %d, want %d", physical, code, line, want[checked])
			}
			checked++
		}
		line++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if checked != len(want) {
		t.Errorf("checked %d lines of user code, want %d", checked, len(want))
	}
}

func TestCBracketDepth(t *testing.T) {
	nest := func(header func(int) string, levels int, body string) string {
		var source strings.Builder
		for i := range levels {
			fmt.Fprintln(&source, strings.Repeat("    ", i+1)+header(i))
		}
		fmt.Fprintln(&source, strings.Repeat("    ", levels+1)+body)
		for i := levels; i > 0; i-- {
			fmt.Fprintln(&source, strings.Repeat("    ", i)+"}")
		}
		return source.String()
	}
	function := "fn check(t: bool, a: i64) {\n"
	main := "}\n\nfn main() {\n    check(true, 1)\n}\n"
	checked := nest(func(int) string { return "if t {" }, 255, "let n = a + 1") + main
	shortCircuit := nest(func(int) string { return "if t {" }, 255, "let b = t or t and a + 1 == 2") + main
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
	}, 255, `let text = "({[)]}"`) + main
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
