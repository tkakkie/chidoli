package tests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/scanner"
)

type layoutListCase struct {
	name string
	file string   // relative path to write and pass; default "a.chi"
	args []string // arguments after "check"; default ["--layout", file]
	src  string
	want string
}

func runLayoutListCases(t *testing.T, runner testRunner, listed bool, cases []layoutListCase) {
	t.Helper()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			file := tc.file
			if file == "" {
				file = "a.chi"
			}
			fullPath := filepath.Join(dir, filepath.FromSlash(file))
			if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
				t.Fatalf("creating dir for %s: %v", file, err)
			}
			writeCLIFile(t, fullPath, tc.src)
			args := tc.args
			if args == nil {
				args = []string{"--layout", file}
			}
			cmdArgs := append([]string{"check"}, args...)
			res := runner.execCmd(dir, runner.bin, cmdArgs...)
			failListed(t, listed, runner.checkExecOK(res, 0, strings.Join(cmdArgs, " "), &tc.want))
			if res.stderr != "" {
				failListed(t, listed, errors.New(formatFailure("expected empty stderr", res, &tc.want)))
			}
			if res.stdout != tc.want {
				failListed(t, listed, errors.New(formatFailure("stdout mismatch", res, &tc.want)))
			}
		})
	}
}

// TestCompilerLayoutList checks rule 12.11 (and 12.2, 5.5, 5.11) on the exact
// standard output of `chidoli check --layout` for structs, unions, pool structs,
// ordering with copies and `--checks`, and CLI/compile errors.
func TestCompilerLayoutList(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	cases := []layoutListCase{
		{
			// Rule 12.11, 5.5: struct with one field.
			name: "rule_12_11/struct_one_field",
			src: "struct One {\n" +
				"    x: i32\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct One: size 4, alignment 4, padding 0\n" +
				"a.chi:2:5:   field x: offset 0, size 4\n",
		},
		{
			// Rule 12.11, 5.5: struct with padding between fields and at the end.
			// a: u8 (0..1), 3 pad, b: i32 (4..8), c: u8 (8..9), 1 pad,
			// d: i16 (10..12), e: u8 (12..13), 3 trailing pad -> size 16, align 4;
			// field sizes sum to 9, padding = 16 - 9 = 7.
			name: "rule_12_11/struct_padding_between_and_end",
			src: "struct Padded {\n" +
				"    a: u8\n" +
				"    b: i32\n" +
				"    c: u8\n" +
				"    d: i16\n" +
				"    e: u8\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Padded: size 16, alignment 4, padding 7\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 4, size 4\n" +
				"a.chi:4:5:   field c: offset 8, size 1\n" +
				"a.chi:5:5:   field d: offset 10, size 2\n" +
				"a.chi:6:5:   field e: offset 12, size 1\n",
		},
		{
			// Rule 12.11, 5.5: padding inside a field's struct is not counted again.
			// Inner: flag (0..1), 3 pad, val (4..8) -> size 8, align 4, padding 3.
			// Outer: head (0..1), 3 pad, inner (4..12), tail (12..13), 3 trailing pad
			// -> size 16, align 4; field sizes = 1 + 8 + 1 = 10, padding = 16 - 10 = 6.
			name: "rule_12_11/struct_nested_padding_not_recounted",
			src: "struct Inner {\n" +
				"    flag: bool\n" +
				"    val: i32\n" +
				"}\n" +
				"\n" +
				"struct Outer {\n" +
				"    head: u8\n" +
				"    inner: Inner\n" +
				"    tail: u8\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Inner: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field flag: offset 0, size 1\n" +
				"a.chi:3:5:   field val: offset 4, size 4\n" +
				"a.chi:6:8: struct Outer: size 16, alignment 4, padding 6\n" +
				"a.chi:7:5:   field head: offset 0, size 1\n" +
				"a.chi:8:5:   field inner: offset 4, size 8\n" +
				"a.chi:9:5:   field tail: offset 12, size 1\n",
		},
		{
			// Rule 12.11, 5.5: array fields (zero length and named constant length) and distinct type.
			// empty: [0]i64 (size 1, align 1) at 0..1; 1 pad;
			// items: [3]u16 (size 6, align 2) at 2..8;
			// dist: Meters (distinct f64, size 8, align 8) at 8..16;
			// tag: u8 (size 1, align 1) at 16..17; 7 trailing pad -> size 24, align 8;
			// field sizes = 1 + 6 + 8 + 1 = 16, padding = 24 - 16 = 8.
			name: "rule_12_11/struct_array_distinct_const_length",
			src: "let count: i64 = 3\n" +
				"\n" +
				"type Meters = distinct f64\n" +
				"\n" +
				"struct Row {\n" +
				"    empty: [0]i64\n" +
				"    items: [count]u16\n" +
				"    dist: Meters\n" +
				"    tag: u8\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:5:8: struct Row: size 24, alignment 8, padding 8\n" +
				"a.chi:6:5:   field empty: offset 0, size 1\n" +
				"a.chi:7:5:   field items: offset 2, size 6\n" +
				"a.chi:8:5:   field dist: offset 8, size 8\n" +
				"a.chi:9:5:   field tag: offset 16, size 1\n",
		},
		{
			// Rule 12.11, 5.5: fields of predeclared value types Option, Result and Handle.
			// lead: u8 (0..1), 3 pad;
			// opt: Option[u8] (tag 4 + u8 at 4 -> size 8, align 4) at 4..12, 4 pad;
			// res: Result[i32, f64] (tag 4 + 4 pad + f64 at 8 -> size 16, align 8) at 16..32;
			// h: Handle[i64] (size 12, align 4) at 32..44, 4 trailing pad -> size 48, align 8;
			// field sizes = 1 + 8 + 16 + 12 = 37, padding = 48 - 37 = 11.
			name: "rule_12_11/struct_option_result_handle",
			src: "struct Predeclared {\n" +
				"    lead: u8\n" +
				"    opt: Option[u8]\n" +
				"    res: Result[i32, f64]\n" +
				"    h: Handle[i64]\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Predeclared: size 48, alignment 8, padding 11\n" +
				"a.chi:2:5:   field lead: offset 0, size 1\n" +
				"a.chi:3:5:   field opt: offset 4, size 8\n" +
				"a.chi:4:5:   field res: offset 16, size 16\n" +
				"a.chi:5:5:   field h: offset 32, size 12\n",
		},
		{
			// Rule 12.11, 5.5: union with payloads of different size and alignment, plus empty case.
			// Tag 4 bytes; largest payload align = 8 (f64) -> payload offset = 8 for every payload;
			// largest payload size = 9 ([9]u8); align = max(4, 8) = 8;
			// size = round_up(8 + 9, 8) = 24; padding = 24 - 4 - 9 = 11.
			name: "rule_12_11/union_mixed_payloads_and_empty_case",
			src: "union Packet {\n" +
				"    Empty\n" +
				"    Byte(u8)\n" +
				"    Raw([9]u8)\n" +
				"    Wide(f64)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:7: union Packet: size 24, alignment 8, padding 11\n" +
				"a.chi:2:5:   case Empty: no payload\n" +
				"a.chi:3:5:   case Byte: offset 8, size 1\n" +
				"a.chi:4:5:   case Raw: offset 8, size 9\n" +
				"a.chi:5:5:   case Wide: offset 8, size 8\n",
		},
		{
			// Rule 12.11, 5.5: union where no case has a payload -> size 4, align 4, padding 0.
			name: "rule_12_11/union_no_payloads",
			src: "union Color {\n" +
				"    Red\n" +
				"    Green\n" +
				"    Blue\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:7: union Color: size 4, alignment 4, padding 0\n" +
				"a.chi:2:5:   case Red: no payload\n" +
				"a.chi:3:5:   case Green: no payload\n" +
				"a.chi:4:5:   case Blue: no payload\n",
		},
		{
			// Rule 12.11, 5.5: union with a struct payload whose internal padding is not recounted.
			// Box: tag (0..1), 1 pad, span (2..4) -> size 4, align 2, padding 1.
			// Item: tag 4, Box at offset 4 (size 4, align 2) -> size 8, align 4, padding 8 - 4 - 4 = 0.
			name: "rule_12_11/union_struct_payload",
			src: "struct Box {\n" +
				"    tag: u8\n" +
				"    span: i16\n" +
				"}\n" +
				"\n" +
				"union Item {\n" +
				"    NoneFound\n" +
				"    Boxed(Box)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Box: size 4, alignment 2, padding 1\n" +
				"a.chi:2:5:   field tag: offset 0, size 1\n" +
				"a.chi:3:5:   field span: offset 2, size 2\n" +
				"a.chi:6:7: union Item: size 8, alignment 4, padding 0\n" +
				"a.chi:7:5:   case NoneFound: no payload\n" +
				"a.chi:8:5:   case Boxed: offset 4, size 4\n",
		},
		{
			// Rule 12.11, 5.11: pool struct with each Pool[T] counted as size 40, alignment 8.
			// World: tick (0..1), 7 pad, bodies (8..48), active (48..49), 7 pad,
			// scores (56..96) -> size 96, align 8; field sizes = 1 + 40 + 1 + 40 = 82, padding = 14.
			name: "rule_12_11/pool_struct",
			src: "struct Body {\n" +
				"    id: i32\n" +
				"}\n" +
				"\n" +
				"struct World {\n" +
				"    tick: u8\n" +
				"    bodies: Pool[Body]\n" +
				"    active: bool\n" +
				"    scores: Pool[i64]\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Body: size 4, alignment 4, padding 0\n" +
				"a.chi:2:5:   field id: offset 0, size 4\n" +
				"a.chi:5:8: struct World: size 96, alignment 8, padding 14\n" +
				"a.chi:6:5:   field tick: offset 0, size 1\n" +
				"a.chi:7:5:   field bodies: offset 8, size 40\n" +
				"a.chi:8:5:   field active: offset 48, size 1\n" +
				"a.chi:9:5:   field scores: offset 56, size 40\n",
		},
		{
			// Rule 12.7, 12.11: without flags, only the copy lines are written (no layout or checks).
			name: "rule_12_11/order_without_flags",
			args: []string{"a.chi"},
			src:  orderTestSrc,
			want: "a.chi:2:19: copy of 8 bytes\n" +
				"a.chi:11:13: copy of 8 bytes\n" +
				"a.chi:35:13: copy of 3 bytes\n",
		},
		{
			// Rule 12.10, 12.11: with --checks alone, only copies and checks are written (no layout).
			name: "rule_12_11/order_with_checks_only",
			args: []string{"--checks", "a.chi"},
			src:  orderTestSrc,
			want: "a.chi:2:19: copy of 8 bytes\n" +
				"a.chi:11:13: copy of 8 bytes\n" +
				"a.chi:13:35: bounds check\n" +
				"a.chi:35:13: copy of 3 bytes\n" +
				"a.chi:36:14: overflow check\n",
		},
		{
			// Rule 12.11, 12.7: declarations after use, union before and after struct,
			// copies before, between and after groups, ordered by first line.
			// Third: tag 4 + u8 at 4 -> size 8, align 4, padding 3.
			// Second: a: i32 (0..4), t: Third (4..12) -> size 12, align 4, padding 0.
			// First: tag 4 + Second at 4 (size 12, align 4) -> size 16, align 4, padding 0.
			name: "rule_12_11/order_with_copies",
			src:  orderTestSrc,
			want: "a.chi:2:19: copy of 8 bytes\n" +
				"a.chi:4:7: union First: size 16, alignment 4, padding 0\n" +
				"a.chi:5:5:   case Wrap: offset 4, size 12\n" +
				"a.chi:6:5:   case NoneYet: no payload\n" +
				"a.chi:11:13: copy of 8 bytes\n" +
				"a.chi:23:8: struct Second: size 12, alignment 4, padding 0\n" +
				"a.chi:24:5:   field a: offset 0, size 4\n" +
				"a.chi:25:5:   field t: offset 4, size 8\n" +
				"a.chi:28:7: union Third: size 8, alignment 4, padding 3\n" +
				"a.chi:29:5:   case Empty: no payload\n" +
				"a.chi:30:5:   case Val: offset 4, size 1\n" +
				"a.chi:35:13: copy of 3 bytes\n",
		},
		{
			// Rule 12.11, 12.10: same program with --checks --layout.
			name: "rule_12_11/order_with_checks_then_layout",
			args: []string{"--checks", "--layout", "a.chi"},
			src:  orderTestSrc,
			want: orderWithChecksWant,
		},
		{
			// Rule 12.11, 12.10: same program with --layout --checks.
			name: "rule_12_11/order_with_layout_then_checks",
			args: []string{"--layout", "--checks", "a.chi"},
			src:  orderTestSrc,
			want: orderWithChecksWant,
		},
		{
			// Rule 12.2, 12.11: option given after the file name.
			// Pair: a (0..1), 3 pad, b (4..8) -> size 8, align 4, padding 3.
			name: "rule_12_2/option_after_file",
			args: []string{"a.chi", "--layout"},
			src: "struct Pair {\n" +
				"    a: u8\n" +
				"    b: i32\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct Pair: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 4, size 4\n",
		},
		{
			// Rule 12.11: file named by a path with a directory; lines start with the given path.
			// Pair: a (0..1), 3 pad, b (4..8) -> size 8, align 4, padding 3.
			name: "rule_12_11/path_with_directory",
			file: "sub/a.chi",
			src: "struct Pair {\n" +
				"    a: u8\n" +
				"    b: i32\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "sub/a.chi:1:8: struct Pair: size 8, alignment 4, padding 3\n" +
				"sub/a.chi:2:5:   field a: offset 0, size 1\n" +
				"sub/a.chi:3:5:   field b: offset 4, size 4\n",
		},
		{
			// Rule 12.11, 12.7: uncalled functions and unused types still count.
			name: "rule_12_11/unused_types_and_uncalled_fn",
			src: "struct NeverUsed {\n" +
				"    a: u8\n" +
				"    b: u16\n" +
				"}\n" +
				"\n" +
				"union AlsoUnused {\n" +
				"    Only\n" +
				"}\n" +
				"\n" +
				"fn uncalled() -> [2]i32 {\n" +
				"    let x: [2]i32 = [1, 2]\n" +
				"    return copy(x)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:1:8: struct NeverUsed: size 4, alignment 2, padding 1\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 2, size 2\n" +
				"a.chi:6:7: union AlsoUnused: size 4, alignment 4, padding 0\n" +
				"a.chi:7:5:   case Only: no payload\n" +
				"a.chi:12:12: copy of 8 bytes\n",
		},
		{
			// Rule 12.11: no struct, no union, no column array -> empty stdout,
			// even when Option and Result are used.
			name: "rule_12_11/no_declared_types_with_option_result",
			src: "fn main() {\n" +
				"    let o: Option[i64] = Some(1)\n" +
				"    let r: Result[i32, u8] = Ok(2)\n" +
				"    match o {\n" +
				"        Some(n) {\n" +
				"            print(n)\n" +
				"        }\n" +
				"        None {}\n" +
				"    }\n" +
				"    match r {\n" +
				"        Ok(k) {\n" +
				"            print(k)\n" +
				"        }\n" +
				"        Err(e) {\n" +
				"            print(e)\n" +
				"        }\n" +
				"    }\n" +
				"}\n",
			want: "",
		},
	}

	runLayoutListCases(t, runner, true, cases)

	// Rule 12.11, 12.7: a program with a compile error writes nothing to stdout and exits 1.
	t.Run("rule_12_11/compile_error_no_stdout", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := "struct Valid {\n" +
			"    x: i32\n" +
			"}\n" +
			"\n" +
			"fn main() {\n" +
			"    let n: i32 = true\n" +
			"}\n"
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)
		res := runner.execCmd(dir, runner.bin, "check", "--layout", "a.chi")
		if err := runner.checkExecOK(res, 1, "check --layout", nil); err != nil {
			t.Fatal(err)
		}
		if res.stdout != "" {
			t.Fatalf("stdout = %q, want empty", res.stdout)
		}
		if err := checkCompileErrorDiagnostic(res.stderr, "error[E4001] a.chi:6:18:", false); err != nil {
			t.Fatal(err)
		}
	})

	// Rule 12.2: --layout with build, run, fmt, and repeated options are usage errors (exit 2).
	const minimalValid = "fn main() {}\n"
	usageCases := []struct {
		name string
		args []string
	}{
		{"rule_12_2/build_layout", []string{"build", "--layout", "a.chi"}},
		{"rule_12_2/run_layout", []string{"run", "--layout", "a.chi"}},
		{"rule_12_2/fmt_layout", []string{"fmt", "--layout", "a.chi"}},
		{"rule_12_2/repeated_layout", []string{"check", "--layout", "--layout", "a.chi"}},
		{"rule_12_2/repeated_checks_with_layout", []string{"check", "--checks", "--layout", "--checks", "a.chi"}},
	}
	for _, tc := range usageCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), minimalValid)
			res := runner.execCmd(dir, runner.bin, tc.args...)
			if err := runner.checkExecOK(res, 2, strings.Join(tc.args, " "), nil); err != nil {
				t.Fatal(err)
			}
			if err := checkUsageStderr(res); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "" {
				t.Fatalf("stdout = %q, want empty", res.stdout)
			}
			if tc.args[0] == "build" {
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatalf("reading dir: %v", err)
				}
				if len(entries) != 1 || entries[0].Name() != "a.chi" {
					names := make([]string, len(entries))
					for i, e := range entries {
						names[i] = e.Name()
					}
					t.Fatalf("dir entries after build --layout = %v, want [a.chi]", names)
				}
			}
		})
	}
}

const orderTestSrc = "let base: [2]i32 = [1, 2]\n" +
	"let dup: [2]i32 = copy(base)\n" +
	"\n" +
	"union First {\n" +
	"    Wrap(Second)\n" +
	"    NoneYet\n" +
	"}\n" +
	"\n" +
	"fn main() {\n" +
	"    let x: [2]i32 = [1, 2]\n" +
	"    let y = copy(x)\n" +
	"    let k = clock_ns() % 2\n" +
	"    let f = First.Wrap(Second{a: y[k], t: Third.Empty})\n" +
	"    match f {\n" +
	"        First.Wrap(s) {\n" +
	"            print(s.a)\n" +
	"        }\n" +
	"        First.NoneYet {}\n" +
	"    }\n" +
	"    print(dup[0])\n" +
	"}\n" +
	"\n" +
	"struct Second {\n" +
	"    a: i32\n" +
	"    t: Third\n" +
	"}\n" +
	"\n" +
	"union Third {\n" +
	"    Empty\n" +
	"    Val(u8)\n" +
	"}\n" +
	"\n" +
	"fn after(n: i32) -> i32 {\n" +
	"    let z: [3]u8 = [1, 2, 3]\n" +
	"    let w = copy(z)\n" +
	"    return n + i32(w[0])\n" +
	"}\n"

const orderWithChecksWant = "a.chi:2:19: copy of 8 bytes\n" +
	"a.chi:4:7: union First: size 16, alignment 4, padding 0\n" +
	"a.chi:5:5:   case Wrap: offset 4, size 12\n" +
	"a.chi:6:5:   case NoneYet: no payload\n" +
	"a.chi:11:13: copy of 8 bytes\n" +
	"a.chi:13:35: bounds check\n" +
	"a.chi:23:8: struct Second: size 12, alignment 4, padding 0\n" +
	"a.chi:24:5:   field a: offset 0, size 4\n" +
	"a.chi:25:5:   field t: offset 4, size 8\n" +
	"a.chi:28:7: union Third: size 8, alignment 4, padding 3\n" +
	"a.chi:29:5:   case Empty: no payload\n" +
	"a.chi:30:5:   case Val: offset 4, size 1\n" +
	"a.chi:35:13: copy of 3 bytes\n" +
	"a.chi:36:14: overflow check\n"

// setupLayoutSectionTest builds the compiler for layout tests that depend on
// specific sections ("21" for column arrays, "22" for vectors). It skips until
// compiler/conformance.txt lists a program of a <section>/ section for each,
// unless CHIDOLI_ALL=1 is set.
func setupLayoutSectionTest(t *testing.T, sections ...string) (testRunner, bool) {
	t.Helper()
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}

	listed := true
	for _, section := range sections {
		if anySectionTestListed(allTests, required, suiteVersions, section) {
			continue
		}
		listed = false
		if os.Getenv("CHIDOLI_ALL") != "1" {
			t.Skipf("no test of a %s/ section listed in %s; set CHIDOLI_ALL=1 to run", section, listFile)
		}
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	return testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}, listed
}

// TestCompilerLayoutListColumns checks rule 12.11 (and 21.1, 21.2) on the
// exact standard output of `chidoli check --layout` for column array types.
// Some cases use Vec2, so it needs vectors (section 22) as well.
func TestCompilerLayoutListColumns(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "21", "22")

	cases := []layoutListCase{
		{
			// Rule 12.11: the example of 12.11.
			// Tile: kind (0..1), 3 pad, height (4..8) -> size 8, align 4, padding 3.
			// Shape: tag 4, 4 pad, Circle (8..16) -> size 16, align 8, padding 4.
			// soa [3]Tile: kind [3]u8 (0..3), 1 pad, height [3]f32 (4..16) -> size 16, align 4, padding 1.
			name: "rule_12_11/spec_example",
			src: "struct Tile {\n" +
				"    kind: u8\n" +
				"    height: f32\n" +
				"}\n" +
				"\n" +
				"union Shape {\n" +
				"    Circle(f64)\n" +
				"    Nothing\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let tiles: soa [3]Tile = zeroed()\n" +
				"    print(tiles.len)\n" +
				"}\n",
			want: "a.chi:1:8: struct Tile: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field kind: offset 0, size 1\n" +
				"a.chi:3:5:   field height: offset 4, size 4\n" +
				"a.chi:6:7: union Shape: size 16, alignment 8, padding 4\n" +
				"a.chi:7:5:   case Circle: offset 8, size 8\n" +
				"a.chi:8:5:   case Nothing: no payload\n" +
				"a.chi:12:16: soa [3]Tile: size 16, alignment 4, padding 1\n" +
				"a.chi:12:16:   column kind: offset 0, size 3\n" +
				"a.chi:12:16:   column height: offset 4, size 12\n",
		},
		{
			// Rule 12.11, 21.2: length 0 and named constant length (written decimal),
			// with padding between columns and at the end.
			// Row: tag (0..1), 3 pad, val (4..8), tail (8..9), 3 pad -> size 12, align 4, padding 6.
			// soa [0]Row: three [0]F columns (size 1, align 1 each) -> size 3, align 1, padding 0.
			// soa [3]Row: tag [3]u8 (0..3), 1 pad, val [3]i32 (4..16), tail [3]u8 (16..19),
			// 1 trailing pad -> size 20, align 4; columns sum to 18, padding = 2.
			name: "rule_12_11/soa_length_zero_and_const_padding",
			src: "let count: i64 = 3\n" +
				"\n" +
				"struct Row {\n" +
				"    tag: u8\n" +
				"    val: i32\n" +
				"    tail: u8\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let empty: soa [0]Row = zeroed()\n" +
				"    let rows: soa [count]Row = zeroed()\n" +
				"    print(empty.len + rows.len)\n" +
				"}\n",
			want: "a.chi:3:8: struct Row: size 12, alignment 4, padding 6\n" +
				"a.chi:4:5:   field tag: offset 0, size 1\n" +
				"a.chi:5:5:   field val: offset 4, size 4\n" +
				"a.chi:6:5:   field tail: offset 8, size 1\n" +
				"a.chi:10:16: soa [0]Row: size 3, alignment 1, padding 0\n" +
				"a.chi:10:16:   column tag: offset 0, size 1\n" +
				"a.chi:10:16:   column val: offset 1, size 1\n" +
				"a.chi:10:16:   column tail: offset 2, size 1\n" +
				"a.chi:11:15: soa [3]Row: size 20, alignment 4, padding 2\n" +
				"a.chi:11:15:   column tag: offset 0, size 3\n" +
				"a.chi:11:15:   column val: offset 4, size 12\n" +
				"a.chi:11:15:   column tail: offset 16, size 3\n",
		},
		{
			// Rule 12.11, 21.2: columns that are a struct with padding, an array, a vector and a union.
			// Padded: a (0..1), 1 pad, b (2..4) -> size 4, align 2, padding 1.
			// Kind: tag 4, 4 pad, Num (8..16) -> size 16, align 8, padding 4.
			// Entry: lead (0..1), 1 pad, sub (2..6), arr (6..9), 3 pad, pos (12..20), 4 pad,
			// kind (24..40) -> size 40, align 8; field sizes = 1+4+3+8+16 = 32, padding = 8.
			// soa [3]Entry: lead [3]u8 (0..3), 1 pad, sub [3]Padded (4..16, align 2),
			// arr [3][3]u8 (16..25, align 1), 3 pad, pos [3]Vec2 (28..52, align 4), 4 pad,
			// kind [3]Kind (56..104, align 8) -> size 104, align 8;
			// column sizes = 3+12+9+24+48 = 96, padding = 104 - 96 = 8.
			name: "rule_12_11/soa_composite_columns",
			src: "struct Padded {\n" +
				"    a: u8\n" +
				"    b: i16\n" +
				"}\n" +
				"\n" +
				"union Kind {\n" +
				"    Empty\n" +
				"    Num(f64)\n" +
				"}\n" +
				"\n" +
				"struct Entry {\n" +
				"    lead: u8\n" +
				"    sub: Padded\n" +
				"    arr: [3]u8\n" +
				"    pos: Vec2\n" +
				"    kind: Kind\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let es: soa [3]Entry = zeroed()\n" +
				"    print(es.len)\n" +
				"}\n",
			want: "a.chi:1:8: struct Padded: size 4, alignment 2, padding 1\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 2, size 2\n" +
				"a.chi:6:7: union Kind: size 16, alignment 8, padding 4\n" +
				"a.chi:7:5:   case Empty: no payload\n" +
				"a.chi:8:5:   case Num: offset 8, size 8\n" +
				"a.chi:11:8: struct Entry: size 40, alignment 8, padding 8\n" +
				"a.chi:12:5:   field lead: offset 0, size 1\n" +
				"a.chi:13:5:   field sub: offset 2, size 4\n" +
				"a.chi:14:5:   field arr: offset 6, size 3\n" +
				"a.chi:15:5:   field pos: offset 12, size 8\n" +
				"a.chi:16:5:   field kind: offset 24, size 16\n" +
				"a.chi:20:13: soa [3]Entry: size 104, alignment 8, padding 8\n" +
				"a.chi:20:13:   column lead: offset 0, size 3\n" +
				"a.chi:20:13:   column sub: offset 4, size 12\n" +
				"a.chi:20:13:   column arr: offset 16, size 9\n" +
				"a.chi:20:13:   column pos: offset 28, size 24\n" +
				"a.chi:20:13:   column kind: offset 56, size 48\n",
		},
		{
			// Rule 12.11, 5.8, 21.1: same column array type written twice (with alias length four == 4)
			// is listed once at the first `soa`, including in an uncalled function's parameter or result;
			// two lengths of one struct are two distinct types.
			// Pair: x (0..1), 3 pad, y (4..8) -> size 8, align 4, padding 3.
			// soa [4]Pair: x [4]u8 (0..4), y [4]i32 (4..20) -> size 20, align 4, padding 0.
			// soa [2]Pair: x [2]u8 (0..2), 2 pad, y [2]i32 (4..12) -> size 12, align 4, padding 2.
			name: "rule_12_11/soa_dedup_param_result_alias_two_lengths",
			src: "let four: i64 = 4\n" +
				"\n" +
				"struct Pair {\n" +
				"    x: u8\n" +
				"    y: i32\n" +
				"}\n" +
				"\n" +
				"fn unused(a: ref soa [four]Pair) -> soa [4]Pair {\n" +
				"    return copy(a)\n" +
				"}\n" +
				"\n" +
				"fn make_two() -> soa [2]Pair {\n" +
				"    let out: soa [2]Pair = zeroed()\n" +
				"    return copy(out)\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let p: soa [4]Pair = zeroed()\n" +
				"    let q: soa [2]Pair = make_two()\n" +
				"    print(p.len + q.len)\n" +
				"}\n",
			want: "a.chi:3:8: struct Pair: size 8, alignment 4, padding 3\n" +
				"a.chi:4:5:   field x: offset 0, size 1\n" +
				"a.chi:5:5:   field y: offset 4, size 4\n" +
				"a.chi:8:18: soa [4]Pair: size 20, alignment 4, padding 0\n" +
				"a.chi:8:18:   column x: offset 0, size 4\n" +
				"a.chi:8:18:   column y: offset 4, size 16\n" +
				"a.chi:9:12: copy of 20 bytes\n" +
				"a.chi:12:18: soa [2]Pair: size 12, alignment 4, padding 2\n" +
				"a.chi:12:18:   column x: offset 0, size 2\n" +
				"a.chi:12:18:   column y: offset 4, size 8\n" +
				"a.chi:14:12: copy of 12 bytes\n",
		},
		{
			// Rule 12.11: first `soa` in a struct field; struct group (6:8) precedes soa group (7:12),
			// and the second mention in main is not listed again.
			// Cell: a (0..1), 1 pad, b (2..4) -> size 4, align 2, padding 1.
			// soa [4]Cell: a [4]u8 (0..4), b [4]i16 (4..12) -> size 12, align 2, padding 0.
			// Grid: cells (0..12) -> size 12, align 2, padding 0.
			name: "rule_12_11/soa_first_in_struct_field",
			src: "struct Cell {\n" +
				"    a: u8\n" +
				"    b: i16\n" +
				"}\n" +
				"\n" +
				"struct Grid {\n" +
				"    cells: soa [4]Cell\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let c: soa [4]Cell = zeroed()\n" +
				"    print(c.len)\n" +
				"}\n",
			want: "a.chi:1:8: struct Cell: size 4, alignment 2, padding 1\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 2, size 2\n" +
				"a.chi:6:8: struct Grid: size 12, alignment 2, padding 0\n" +
				"a.chi:7:5:   field cells: offset 0, size 12\n" +
				"a.chi:7:12: soa [4]Cell: size 12, alignment 2, padding 0\n" +
				"a.chi:7:12:   column a: offset 0, size 4\n" +
				"a.chi:7:12:   column b: offset 4, size 8\n",
		},
		{
			// Rule 12.11: first `soa` of a type is in main's body, before a later struct
			// field and a later function signature that name the same type.
			// Spot: a (0..1), 3 pad, b (4..8) -> size 8, align 4, padding 3.
			// soa [3]Spot: a [3]u8 (0..3), 1 pad, b [3]i32 (4..16) -> size 16, align 4, padding 1.
			// Holder: items (0..16) -> size 16, align 4, padding 0.
			name: "rule_12_11/soa_first_in_main_body",
			src: "struct Spot {\n" +
				"    a: u8\n" +
				"    b: i32\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let xs: soa [3]Spot = zeroed()\n" +
				"    print(xs.len)\n" +
				"}\n" +
				"\n" +
				"struct Holder {\n" +
				"    items: soa [3]Spot\n" +
				"}\n" +
				"\n" +
				"fn later(a: ref soa [3]Spot) -> soa [3]Spot {\n" +
				"    return zeroed()\n" +
				"}\n",
			want: "a.chi:1:8: struct Spot: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 4, size 4\n" +
				"a.chi:7:13: soa [3]Spot: size 16, alignment 4, padding 1\n" +
				"a.chi:7:13:   column a: offset 0, size 3\n" +
				"a.chi:7:13:   column b: offset 4, size 12\n" +
				"a.chi:11:8: struct Holder: size 16, alignment 4, padding 0\n" +
				"a.chi:12:5:   field items: offset 0, size 16\n",
		},
		{
			// Rule 12.11, 5.10, 21.1, 21.2: column array types of distinct lengths named in
			// a global constant, a union payload, slice and List parameters, Pool and Handle
			// parameters, Option, and both sides of Result.
			// Tag: k (0..1), 1 pad, v (2..4) -> size 4, align 2, padding 1.
			// soa [N]Tag: k [N]u8 at 0 (size N), v [N]i16 at round_up(N, 2) (size 2N),
			// align 2, size = round_up(N, 2) + 2N, padding = round_up(N, 2) - N:
			//   N=1: size 4, pad 1;  N=2: size 6, pad 0;  N=3: size 10, pad 1;
			//   N=4: size 12, pad 0; N=5: size 16, pad 1; N=6: size 18, pad 0;
			//   N=7: size 22, pad 1; N=8: size 24, pad 0; N=9: size 28, pad 1.
			// Bag: tag 4, Pack (soa [2]Tag, size 6, align 2) at 4, 2 trailing pad
			// -> size 12, align 4, padding = 12 - 4 - 6 = 2.
			name: "rule_12_11/soa_in_further_positions",
			src: "struct Tag {\n" +
				"    k: u8\n" +
				"    v: i16\n" +
				"}\n" +
				"\n" +
				"let g: soa [1]Tag = zeroed()\n" +
				"\n" +
				"union Bag {\n" +
				"    Empty\n" +
				"    Pack(soa [2]Tag)\n" +
				"}\n" +
				"\n" +
				"fn take_views(xs: ref []soa [3]Tag, ys: ref List[soa [4]Tag]) {}\n" +
				"\n" +
				"fn take_pool(p: ref Pool[soa [5]Tag], h: Handle[soa [6]Tag]) {}\n" +
				"\n" +
				"fn main() {\n" +
				"    let o: Option[soa [7]Tag] = None\n" +
				"    let r: Result[soa [8]Tag, soa [9]Tag] = Ok(zeroed())\n" +
				"    print(g.len)\n" +
				"}\n",
			want: "a.chi:1:8: struct Tag: size 4, alignment 2, padding 1\n" +
				"a.chi:2:5:   field k: offset 0, size 1\n" +
				"a.chi:3:5:   field v: offset 2, size 2\n" +
				"a.chi:6:8: soa [1]Tag: size 4, alignment 2, padding 1\n" +
				"a.chi:6:8:   column k: offset 0, size 1\n" +
				"a.chi:6:8:   column v: offset 2, size 2\n" +
				"a.chi:8:7: union Bag: size 12, alignment 4, padding 2\n" +
				"a.chi:9:5:   case Empty: no payload\n" +
				"a.chi:10:5:   case Pack: offset 4, size 6\n" +
				"a.chi:10:10: soa [2]Tag: size 6, alignment 2, padding 0\n" +
				"a.chi:10:10:   column k: offset 0, size 2\n" +
				"a.chi:10:10:   column v: offset 2, size 4\n" +
				"a.chi:13:25: soa [3]Tag: size 10, alignment 2, padding 1\n" +
				"a.chi:13:25:   column k: offset 0, size 3\n" +
				"a.chi:13:25:   column v: offset 4, size 6\n" +
				"a.chi:13:50: soa [4]Tag: size 12, alignment 2, padding 0\n" +
				"a.chi:13:50:   column k: offset 0, size 4\n" +
				"a.chi:13:50:   column v: offset 4, size 8\n" +
				"a.chi:15:26: soa [5]Tag: size 16, alignment 2, padding 1\n" +
				"a.chi:15:26:   column k: offset 0, size 5\n" +
				"a.chi:15:26:   column v: offset 6, size 10\n" +
				"a.chi:15:49: soa [6]Tag: size 18, alignment 2, padding 0\n" +
				"a.chi:15:49:   column k: offset 0, size 6\n" +
				"a.chi:15:49:   column v: offset 6, size 12\n" +
				"a.chi:18:19: soa [7]Tag: size 22, alignment 2, padding 1\n" +
				"a.chi:18:19:   column k: offset 0, size 7\n" +
				"a.chi:18:19:   column v: offset 8, size 14\n" +
				"a.chi:19:19: soa [8]Tag: size 24, alignment 2, padding 0\n" +
				"a.chi:19:19:   column k: offset 0, size 8\n" +
				"a.chi:19:19:   column v: offset 8, size 16\n" +
				"a.chi:19:31: soa [9]Tag: size 28, alignment 2, padding 1\n" +
				"a.chi:19:31:   column k: offset 0, size 9\n" +
				"a.chi:19:31:   column v: offset 10, size 18\n",
		},
		{
			// Rule 12.11, 22.2: soa [4]Vec2 in a program that declares no struct.
			// Vec2 has x: f32, y: f32 -> column x [4]f32 (0..16), column y [4]f32 (16..32),
			// size 32, align 4, padding 0.
			name: "rule_12_11/soa_predeclared_vec2_no_struct",
			src: "fn main() {\n" +
				"    let pts: soa [4]Vec2 = zeroed()\n" +
				"    print(pts.len)\n" +
				"}\n",
			want: "a.chi:2:14: soa [4]Vec2: size 32, alignment 4, padding 0\n" +
				"a.chi:2:14:   column x: offset 0, size 16\n" +
				"a.chi:2:14:   column y: offset 16, size 16\n",
		},
		{
			// Rule 12.11, 21.2: a column array inside an array type, and one that is a column of another.
			// Dot: v (0..2) -> size 2, align 2. soa [2]Dot: v [2]u16 (0..4) -> size 4, align 2.
			// Strip: dots (0..4), id (4..5), 1 trailing pad -> size 6, align 2, padding 1.
			// soa [3]Strip: dots [3]soa [2]Dot (0..12), id [3]u8 (12..15), 1 trailing pad
			// -> size 16, align 2, padding 1.
			name: "rule_12_11/soa_nested",
			src: "struct Dot {\n" +
				"    v: u16\n" +
				"}\n" +
				"\n" +
				"struct Strip {\n" +
				"    dots: soa [2]Dot\n" +
				"    id: u8\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let strips: [2]soa [3]Strip = zeroed()\n" +
				"    print(strips.len)\n" +
				"}\n",
			want: "a.chi:1:8: struct Dot: size 2, alignment 2, padding 0\n" +
				"a.chi:2:5:   field v: offset 0, size 2\n" +
				"a.chi:5:8: struct Strip: size 6, alignment 2, padding 1\n" +
				"a.chi:6:5:   field dots: offset 0, size 4\n" +
				"a.chi:7:5:   field id: offset 4, size 1\n" +
				"a.chi:6:11: soa [2]Dot: size 4, alignment 2, padding 0\n" +
				"a.chi:6:11:   column v: offset 0, size 4\n" +
				"a.chi:11:20: soa [3]Strip: size 16, alignment 2, padding 1\n" +
				"a.chi:11:20:   column dots: offset 0, size 12\n" +
				"a.chi:11:20:   column id: offset 12, size 3\n",
		},
		{
			// Rule 12.11: a column slice type `soa []T` alone gives no group.
			name: "rule_12_11/soa_slice_alone_no_group",
			src: "fn touch(pts: ref soa []Vec2) -> i64 {\n" +
				"    return pts.len\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    arena a(64) {\n" +
				"        let pts: soa []Vec2 = alloc_zeroed(mut a, 2)\n" +
				"        print(touch(pts))\n" +
				"    }\n" +
				"}\n",
			want: "",
		},
		{
			// Rule 12.11, 12.7, 12.10: column array between other groups, copies and checks.
			// First: a (0..1), 3 pad, b (4..8) -> size 8, align 4, padding 3.
			// soa [2]First: a [2]u8 (0..2), 2 pad, b [2]i32 (4..12) -> size 12, align 4, padding 2.
			// Last: v (0..8) -> size 8, align 8, padding 0.
			name: "rule_12_11/soa_order_with_groups_copies_checks",
			args: []string{"--layout", "--checks", "a.chi"},
			src: "struct First {\n" +
				"    a: u8\n" +
				"    b: i32\n" +
				"}\n" +
				"\n" +
				"fn middle(k: i64) -> i64 {\n" +
				"    let xs: soa [2]First = zeroed()\n" +
				"    let ys = copy(xs)\n" +
				"    return i64(ys[k].a)\n" +
				"}\n" +
				"\n" +
				"struct Last {\n" +
				"    v: i64\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let x = middle(0)\n" +
				"    print(x)\n" +
				"}\n",
			want: "a.chi:1:8: struct First: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field a: offset 0, size 1\n" +
				"a.chi:3:5:   field b: offset 4, size 4\n" +
				"a.chi:7:13: soa [2]First: size 12, alignment 4, padding 2\n" +
				"a.chi:7:13:   column a: offset 0, size 2\n" +
				"a.chi:7:13:   column b: offset 4, size 8\n" +
				"a.chi:8:14: copy of 12 bytes\n" +
				"a.chi:9:18: bounds check\n" +
				"a.chi:12:8: struct Last: size 8, alignment 8, padding 0\n" +
				"a.chi:13:5:   field v: offset 0, size 8\n",
		},
		{
			// Rule 24.6, 24.8, 12.11: two generic functions using soa [5]Pair[T, u8],
			// called one after the other; the column array is listed once at the first origin.
			name: "rule_24_6/two_generic_fns_same_soa_first_origin",
			src: "struct Pair[A, B] {\n" +
				"    first: A\n" +
				"    second: B\n" +
				"}\n" +
				"\n" +
				"fn f1[T](v: ref T) -> i64 {\n" +
				"    let xs: soa [5]Pair[T, u8] = filled(Pair{first: copy(v), second: 0})\n" +
				"    return xs.len\n" +
				"}\n" +
				"\n" +
				"fn f2[T](v: ref T) -> i64 {\n" +
				"    let xs: soa [5]Pair[T, u8] = filled(Pair{first: copy(v), second: 0})\n" +
				"    return xs.len\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let n: i32 = 1\n" +
				"    print(f1(n))\n" +
				"    print(f2(n))\n" +
				"}\n",
			want: "a.chi:1:8: struct Pair[i32, u8]: size 8, alignment 4, padding 3\n" +
				"a.chi:2:5:   field first: offset 0, size 4\n" +
				"a.chi:3:5:   field second: offset 4, size 1\n" +
				"a.chi:7:53: copy of 4 bytes\n" +
				"a.chi:12:53: copy of 4 bytes\n" +
				"a.chi:18:11: soa [5]Pair[i32, u8]: size 28, alignment 4, padding 3\n" +
				"a.chi:18:11:   column first: offset 0, size 20\n" +
				"a.chi:18:11:   column second: offset 20, size 5\n",
		},
		{
			// Rule 24.6, 24.8, 12.11: a generic function declared after its call with a
			// concrete soa [4]Dot (no type parameter) is listed at its own soa, not the call.
			name: "rule_24_6/generic_fn_after_call_concrete_soa_at_own_soa",
			src: "struct Dot {\n" +
				"    x: i32\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    let n: i32 = 1\n" +
				"    print(later(n))\n" +
				"}\n" +
				"\n" +
				"fn later[T](v: ref T) -> i64 {\n" +
				"    let xs: soa [4]Dot = zeroed()\n" +
				"    return xs.len\n" +
				"}\n",
			want: "a.chi:1:8: struct Dot: size 4, alignment 4, padding 0\n" +
				"a.chi:2:5:   field x: offset 0, size 4\n" +
				"a.chi:11:13: soa [4]Dot: size 16, alignment 4, padding 0\n" +
				"a.chi:11:13:   column x: offset 0, size 16\n",
		},
	}

	runLayoutListCases(t, runner, listed, cases)
}

// TestCompilerLayoutListVectors checks rule 12.11 (and 22.2) on `chidoli check --layout`
// for predeclared vector types.
func TestCompilerLayoutListVectors(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "22")

	cases := []layoutListCase{
		{
			// Rule 12.11, 22.2: no struct, no union, no column array -> empty stdout,
			// even when a predeclared vector type (Vec2) is used.
			name: "rule_12_11/no_declared_types_with_vec2",
			src: "fn main() {\n" +
				"    let v = Vec2{x: 1.0, y: 2.0}\n" +
				"    print(v.x)\n" +
				"}\n",
			want: "",
		},
	}

	runLayoutListCases(t, runner, listed, cases)
}

// TestCompilerGenericAndModuleLists checks rules 12.7, 12.10, 12.11, 21.2, 23.3,
// 23.14, 24.6, 24.8, and 24.9 for --checks and --layout with imported modules
// and generic functions/structs across zero, one, and two differently sized uses,
// including origin order vs call-graph discovery order and emitted C stops.
func TestCompilerGenericAndModuleLists(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "24")

	const utilSrc = "pub struct Cell[T] {\n" +
		"    tag: u8\n" +
		"    val: T\n" +
		"}\n" +
		"\n" +
		"pub fn pick[T](xs: ref []Cell[T], i: i64) -> T {\n" +
		"    return copy(xs[i].val)\n" +
		"}\n"

	cases := []struct {
		name           string
		files          map[string]string
		wantChecks     string
		wantLayout     string
		wantCombined   string
		wantPickDefsC  int  // expected chdg_*_chdu_util__pick definitions in emitted C (24.9, 23.15)
		checkPickDefsC bool // whether to assert wantPickDefsC
	}{
		{
			// 24.8, 24.9: unused generic body still reports its bounds check in --checks,
			// produces no copy line and no --layout group, and emits no C specialization.
			name: "zero_uses",
			files: map[string]string{
				"util.chi": utilSrc,
				"main.chi": "import util\n" +
					"\n" +
					"fn main() {\n" +
					"    print(0)\n" +
					"}\n",
			},
			wantChecks:     "util.chi:7:19: bounds check\n",
			wantLayout:     "",
			wantCombined:   "util.chi:7:19: bounds check\n",
			wantPickDefsC:  0,
			checkPickDefsC: true,
		},
		{
			// 23.14, 24.8: one use of Cell[u16] and pick[u16], plus module-qualified
			// soa [2]util.Cell[u16] in main.chi.
			name: "one_use_with_imported_soa",
			files: map[string]string{
				"util.chi": utilSrc,
				"main.chi": "import util\n" +
					"\n" +
					"fn main() {\n" +
					"    let grid: soa [2]util.Cell[u16] = filled(util.Cell{tag: 1, val: 7})\n" +
					"    let xs: [2]util.Cell[u16] = [util.Cell{tag: 1, val: 7}, util.Cell{tag: 2, val: 8}]\n" +
					"    print(grid.len)\n" +
					"    print(util.pick(xs, 0))\n" +
					"}\n",
			},
			wantChecks: "util.chi:7:12: copy of 2 bytes\n" +
				"util.chi:7:19: bounds check\n",
			wantLayout: "main.chi:4:15: soa [2]util.Cell[u16]: size 6, alignment 2, padding 0\n" +
				"main.chi:4:15:   column tag: offset 0, size 2\n" +
				"main.chi:4:15:   column val: offset 2, size 4\n" +
				"util.chi:1:12: struct Cell[u16]: size 4, alignment 2, padding 1\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 2, size 2\n" +
				"util.chi:7:12: copy of 2 bytes\n",
			wantCombined: "main.chi:4:15: soa [2]util.Cell[u16]: size 6, alignment 2, padding 0\n" +
				"main.chi:4:15:   column tag: offset 0, size 2\n" +
				"main.chi:4:15:   column val: offset 2, size 4\n" +
				"util.chi:1:12: struct Cell[u16]: size 4, alignment 2, padding 1\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 2, size 2\n" +
				"util.chi:7:12: copy of 2 bytes\n" +
				"util.chi:7:19: bounds check\n",
			wantPickDefsC:  1,
			checkPickDefsC: true,
		},
		{
			// 24.6, 24.8, 24.9: two differently sized uses (u16 and i64).
			// later_called() precedes main() in source order, so Cell[u16]'s origin
			// precedes Cell[i64]'s, unlike the order of the calls from main() and of the names.
			// copy reports max(8, 2) = 8 once; --checks reports bounds check once;
			// emitted C has two chdg_*_chdu_util__pick specializations.
			name: "two_uses_origin_order",
			files: map[string]string{
				"util.chi": utilSrc,
				"main.chi": "import util\n" +
					"\n" +
					"fn later_called() -> u16 {\n" +
					"    let early: [2]util.Cell[u16] = [util.Cell{tag: 1, val: 10}, util.Cell{tag: 2, val: 20}]\n" +
					"    return util.pick(early, 1)\n" +
					"}\n" +
					"\n" +
					"fn main() {\n" +
					"    let late: [2]util.Cell[i64] = [util.Cell{tag: 1, val: 7}, util.Cell{tag: 2, val: 8}]\n" +
					"    print(util.pick(late, 0))\n" +
					"    print(later_called())\n" +
					"}\n",
			},
			wantChecks: "util.chi:7:12: copy of 8 bytes\n" +
				"util.chi:7:19: bounds check\n",
			wantLayout: "util.chi:1:12: struct Cell[u16]: size 4, alignment 2, padding 1\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 2, size 2\n" +
				"util.chi:1:12: struct Cell[i64]: size 16, alignment 8, padding 7\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 8, size 8\n" +
				"util.chi:7:12: copy of 8 bytes\n",
			wantCombined: "util.chi:1:12: struct Cell[u16]: size 4, alignment 2, padding 1\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 2, size 2\n" +
				"util.chi:1:12: struct Cell[i64]: size 16, alignment 8, padding 7\n" +
				"util.chi:2:5:   field tag: offset 0, size 1\n" +
				"util.chi:3:5:   field val: offset 8, size 8\n" +
				"util.chi:7:12: copy of 8 bytes\n" +
				"util.chi:7:19: bounds check\n",
			wantPickDefsC:  2,
			checkPickDefsC: true,
		},
		{
			// 23.3, 23.14, 12.10, 12.11: non-generic imported struct, imported column
			// array, and imported function check/copy in module order.
			name: "imported_nongeneric_declarations",
			files: map[string]string{
				"shapes.chi": "pub struct Point {\n" +
					"    tag: u8\n" +
					"    x: i32\n" +
					"}\n" +
					"\n" +
					"pub fn first_x(ps: ref [2]Point, i: i64) -> i32 {\n" +
					"    let dup = copy(ps)\n" +
					"    return dup[i].x\n" +
					"}\n",
				"main.chi": "import shapes\n" +
					"\n" +
					"fn main() {\n" +
					"    let cols: soa [2]shapes.Point = zeroed()\n" +
					"    let arr: [2]shapes.Point = zeroed()\n" +
					"    print(cols.len)\n" +
					"    print(shapes.first_x(arr, 0))\n" +
					"}\n",
			},
			wantChecks: "shapes.chi:7:15: copy of 16 bytes\n" +
				"shapes.chi:8:15: bounds check\n",
			wantLayout: "main.chi:4:15: soa [2]shapes.Point: size 12, alignment 4, padding 2\n" +
				"main.chi:4:15:   column tag: offset 0, size 2\n" +
				"main.chi:4:15:   column x: offset 4, size 8\n" +
				"shapes.chi:1:12: struct Point: size 8, alignment 4, padding 3\n" +
				"shapes.chi:2:5:   field tag: offset 0, size 1\n" +
				"shapes.chi:3:5:   field x: offset 4, size 4\n" +
				"shapes.chi:7:15: copy of 16 bytes\n",
			wantCombined: "main.chi:4:15: soa [2]shapes.Point: size 12, alignment 4, padding 2\n" +
				"main.chi:4:15:   column tag: offset 0, size 2\n" +
				"main.chi:4:15:   column x: offset 4, size 8\n" +
				"shapes.chi:1:12: struct Point: size 8, alignment 4, padding 3\n" +
				"shapes.chi:2:5:   field tag: offset 0, size 1\n" +
				"shapes.chi:3:5:   field x: offset 4, size 4\n" +
				"shapes.chi:7:15: copy of 16 bytes\n" +
				"shapes.chi:8:15: bounds check\n",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, src := range tc.files {
				writeCLIFile(t, filepath.Join(dir, name), src)
			}

			for _, mode := range []struct {
				name string
				args []string
				want string
			}{
				{"checks", []string{"check", "--checks", "main.chi"}, tc.wantChecks},
				{"layout", []string{"check", "--layout", "main.chi"}, tc.wantLayout},
				{"combined", []string{"check", "--checks", "--layout", "main.chi"}, tc.wantCombined},
			} {
				res := runner.execCmd(dir, runner.bin, mode.args...)
				failListed(t, listed, runner.checkExecOK(res, 0, strings.Join(mode.args, " "), &mode.want))
				if res.stderr != "" {
					failListed(t, listed, errors.New(formatFailure(mode.name+": expected empty stderr", res, &mode.want)))
				}
				if res.stdout != mode.want {
					failListed(t, listed, errors.New(formatFailure(mode.name+": stdout mismatch", res, &mode.want)))
				}
			}

			if tc.checkPickDefsC {
				// Verify emitted C has the expected number of specialized pick
				// definitions (rules 12.10, 15.7, 24.8, 24.9, 23.15) and that
				// each has the listed check at util.chi:7:19 and no other.
				cPath := filepath.Join(dir, "out.c")
				exePath := filepath.Join(dir, "out_bin")
				buildRes := runner.execCmd(dir, runner.bin, "build", "main.chi", "--emit-c", cPath, "-o", exePath)
				failListed(t, listed, runner.checkExecOK(buildRes, 0, "build --emit-c", nil))
				cBytes, err := os.ReadFile(cPath)
				if err != nil {
					t.Fatalf("reading emitted C: %v", err)
				}
				cSrc := string(cBytes)
				bodies := cFuncDefBodies(cSrc, "_chdu_util__pick")
				if len(bodies) != tc.wantPickDefsC {
					t.Fatalf("emitted C has %d definitions of _chdu_util__pick, want %d", len(bodies), tc.wantPickDefsC)
				}
				want := []string{fmt.Sprintf("R0201:%d:19", 7+cFileLineBase(cSrc, "util.chi"))}
				for i, body := range bodies {
					if got := cListedStops(body); !slices.Equal(got, want) {
						t.Errorf("definition %d of _chdu_util__pick has the stops %v, want %v (util.chi:7:19):\n%s", i, got, want, body)
					}
				}
			}
		})
	}

	// Verify both generic uses actually enforce the bounds check reported by
	// --checks at util.chi:7:19 when called out of bounds (24.8, 24.9, 11.2).
	for _, stopCase := range []struct {
		name    string
		mainSrc string
	}{
		{
			name: "stop_agreement_u16_use",
			mainSrc: "import util\n" +
				"\n" +
				"fn main() {\n" +
				"    let small: [2]util.Cell[u16] = [util.Cell{tag: 1, val: 7}, util.Cell{tag: 2, val: 8}]\n" +
				"    let big: [2]util.Cell[i64] = [util.Cell{tag: 1, val: 10}, util.Cell{tag: 2, val: 20}]\n" +
				"    print(util.pick(big, 0))\n" +
				"    print(util.pick(small, 2))\n" +
				"}\n",
		},
		{
			name: "stop_agreement_i64_use",
			mainSrc: "import util\n" +
				"\n" +
				"fn main() {\n" +
				"    let small: [2]util.Cell[u16] = [util.Cell{tag: 1, val: 7}, util.Cell{tag: 2, val: 8}]\n" +
				"    let big: [2]util.Cell[i64] = [util.Cell{tag: 1, val: 10}, util.Cell{tag: 2, val: 20}]\n" +
				"    print(util.pick(small, 0))\n" +
				"    print(util.pick(big, 2))\n" +
				"}\n",
		},
	} {
		stopCase := stopCase
		t.Run(stopCase.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "util.chi"), utilSrc)
			writeCLIFile(t, filepath.Join(dir, "main.chi"), stopCase.mainSrc)
			res := runner.execCmd(dir, runner.bin, "run", "main.chi")
			wantOut := "10\n"
			if stopCase.name == "stop_agreement_i64_use" {
				wantOut = "7\n"
			}
			hdr := testHeader{
				kind:   expectStop,
				stdout: wantOut,
				code:   "R0201",
				file:   "util.chi",
				line:   7,
				column: 19,
			}
			failListed(t, listed, runner.checkRuntime(res, "main.chi", hdr))
		})
	}
}

// cFuncDefBodies returns the bodies of the C function definitions whose names
// end with suffix. Declarations and calls have no body after the parentheses.
func cFuncDefBodies(src, suffix string) []string {
	var s scanner.Scanner
	s.Init(strings.NewReader(src))
	s.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
	s.Error = func(*scanner.Scanner, string) {} // C has escapes that Go does not have.
	toEnd := func(open, end rune) bool {
		depth := 1
		for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
			switch tok {
			case open:
				depth++
			case end:
				depth--
				if depth == 0 {
					return true
				}
			}
		}
		return false
	}
	var bodies []string
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		if tok != scanner.Ident || !strings.HasSuffix(s.TokenText(), suffix) ||
			s.Scan() != '(' || !toEnd('(', ')') || s.Scan() != '{' {
			continue
		}
		start := s.Position.Offset
		if toEnd('{', '}') {
			bodies = append(bodies, src[start:s.Position.Offset+1])
		}
	}
	return bodies
}

// cFileLineBase returns what the C adds to the lines of fileName in its stops,
// from the table of files, or 0 if the table does not name it.
func cFileLineBase(src, fileName string) int {
	m := regexp.MustCompile(`\{\s*(\d+)\s*,\s*"[^"]*` + regexp.QuoteMeta(fileName) + `"\s*\}`).FindStringSubmatch(src)
	if m == nil {
		return 0
	}
	base, _ := strconv.Atoi(m[1]) // Digits; a number too large finds no stop.
	return base
}

// cListedStops returns the kinds of stop that --checks lists (12.10), with the
// lines and columns they have in the C. The forms are those of the present C,
// not of a rule: if they change, adapt this.
func cListedStops(body string) []string {
	var stops []string
	for _, form := range []string{
		`()\bCHD_INDEX\s*\([^;{}]*?,\s*(\d+)\s*,\s*(\d+)\s*\)`,
		`"(R010[1-4]|R0201)"\s*,\s*(\d+)\s*,\s*(\d+)`,
	} {
		for _, m := range regexp.MustCompile(form).FindAllStringSubmatch(body, -1) {
			code := m[1]
			if code == "" {
				code = "R0201"
			}
			stops = append(stops, fmt.Sprintf("%s:%s:%s", code, m[2], m[3]))
		}
	}
	slices.Sort(stops)
	return slices.Compact(stops)
}
