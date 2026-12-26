package tests

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	limitColumns       = 262_144
	limitColumnsFields = 65_536 // 4 * 65,536 = 262,144
)

var (
	wideOnce    sync.Once
	wideFullSrc string
	wideLessSrc string
	wideCompSrc string
)

func initWideStructs() {
	wideOnce.Do(func() {
		var full, comp bytes.Buffer
		full.Grow(limitColumnsFields * 14)
		comp.Grow(limitColumnsFields * 14)

		full.WriteString("struct Wide {\n")
		comp.WriteString("struct WideComp {\n")
		for i := 0; i < limitColumnsFields; i++ {
			if i == limitColumnsFields-1 {
				less := full.String() + "}\n"
				wideLessSrc = strings.Replace(less, "struct Wide {", "struct Narrow {", 1)
			}
			line := fmt.Sprintf("    f%d: u8\n", i)
			full.WriteString(line)
			if i < limitColumnsFields-4 {
				comp.WriteString(line)
			}
		}
		full.WriteString("}\n")
		wideFullSrc = full.String()

		comp.WriteString("    p: Pair\n")
		comp.WriteString("    arr: [4]u8\n")
		comp.WriteString("    v: Vec4\n")
		comp.WriteString("    u: Either\n")
		comp.WriteString("}\n")
		wideCompSrc = comp.String()
	})
}

// buildColumnsSrc builds a program for the rule 12.6 column limit with the given
// header declarations and tail, returning the source bytes and the byte offset of
// the first occurrence of mark in tail (or -1 when mark is empty).
func buildColumnsSrc(decls, tail, mark string) ([]byte, int) {
	var buf bytes.Buffer
	buf.Grow(len(decls) + len(tail) + 32)
	buf.WriteString("// rule: 12.6\n")
	buf.WriteString(decls)
	anchor := -1
	if mark != "" {
		idx := strings.Index(tail, mark)
		if idx < 0 {
			panic(fmt.Sprintf("buildColumnsSrc: mark %q not found in tail", mark))
		}
		anchor = buf.Len() + idx
	}
	buf.WriteString(tail)
	return buf.Bytes(), anchor
}

func wideDecls() string {
	initWideStructs()
	return wideFullSrc + "\n"
}

func wideAndNarrowDecls() string {
	initWideStructs()
	return wideFullSrc + "\n" + wideLessSrc + "\n"
}

func wideCompDecls() string {
	initWideStructs()
	return "struct Pair {\n    a: u8\n    b: u8\n}\n\n" +
		"union Either {\n    Left(u8)\n    Right(u16)\n}\n\n" + wideCompSrc + "\n"
}

const oneStructDecl = "struct One {\n    x: u8\n}\n\n"

// generateColumnsLimitCases returns the rule 12.6 column-limit cases.
func generateColumnsLimitCases() []limitCase {
	const (
		overMark = "soa [5]Wide"
		oneMark  = "soa [1]One"
		zeroMark = "soa [0]Wide"
		vec2Mark = "soa [1]Vec2"
		badType  = "NoSuchType"
	)

	// 1. Accepted: soa [1]Wide to soa [4]Wide, each named more than once (262,144 columns).
	src1, _ := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [1]Wide,\n"+
			"    f: ref soa [2]Wide,\n"+
			"    g: ref soa [3]Wide,\n"+
			"    h: ref soa [4]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"",
	)
	c1 := makeLimitCase("rule_12_6/v5_at_limit", "limit_v5_columns_ok.chi", src1, -1)

	// 2. Rejected: soa [5]Wide after them, named twice, first through a
	// constant (5.8) -> E9001 at that first soa.
	src2, a2 := buildColumnsSrc(
		wideDecls(),
		"let n5: i64 = 5\n\n"+
			"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [n5]Wide,\n"+
			"    f: ref soa [5]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"soa [n5]Wide",
	)
	c2 := makeLimitCase("rule_12_6/v5_over_limit_repeated", "limit_v5_columns_over.chi", src2, a2)

	// 3a. Rejected by one column: 262,144 + 1 (soa [1]One) -> E9001 at soa [1]One.
	src3Over, a3Over := buildColumnsSrc(
		wideDecls()+oneStructDecl,
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [1]One,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		oneMark,
	)
	c3Over := makeLimitCase("rule_12_6/v5_over_by_one", "limit_v5_columns_over_by_one.chi", src3Over, a3Over)

	// 3b. Accepted with one column less before soa [1]One: 3*65,536 + 65,535 + 1 = 262,144.
	src3Ok, _ := buildColumnsSrc(
		wideAndNarrowDecls()+oneStructDecl,
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [1]Narrow,\n"+
			"    e: ref soa [1]One,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"",
	)
	c3Ok := makeLimitCase("rule_12_6/v5_one_less_accepted", "limit_v5_columns_one_less_ok.chi", src3Ok, -1)

	// 4. Length 0 counts: soa [0]Wide after soa [1..4]Wide exceeds the limit.
	src4, a4 := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [0]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		zeroMark,
	)
	c4 := makeLimitCase("rule_12_6/v5_zero_len_counts", "limit_v5_columns_zero_len.chi", src4, a4)

	// 5. Same type written with a constant and with a number counts once (5.8, 5.6).
	src5, _ := buildColumnsSrc(
		wideDecls(),
		"let n1: i64 = 1\n"+
			"let n2: i64 = 2\n"+
			"let n3: i64 = 3\n"+
			"let n4: i64 = 4\n\n"+
			"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [n1]Wide,\n"+
			"    c: ref soa [2]Wide,\n"+
			"    d: ref soa [n2]Wide,\n"+
			"    e: ref soa [3]Wide,\n"+
			"    f: ref soa [n3]Wide,\n"+
			"    g: ref soa [4]Wide,\n"+
			"    h: ref soa [n4]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"",
	)
	c5 := makeLimitCase("rule_12_6/v5_const_len_same_type", "limit_v5_columns_const_len_ok.chi", src5, -1)

	// 6. Struct, array, vector and union fields each count as one column (21.2).
	src6, _ := buildColumnsSrc(
		wideCompDecls(),
		"fn take(\n"+
			"    a: ref soa [1]WideComp,\n"+
			"    b: ref soa [2]WideComp,\n"+
			"    c: ref soa [3]WideComp,\n"+
			"    d: ref soa [4]WideComp,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"",
	)
	c6 := makeLimitCase("rule_12_6/v5_composite_fields_one_column", "limit_v5_columns_composite_ok.chi", src6, -1)

	// 7. Column slices soa []T do not count (12.6).
	src7, _ := buildColumnsSrc(
		wideDecls()+oneStructDecl,
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    s1: ref soa []Wide,\n"+
			"    s2: ref soa []One,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"",
	)
	c7 := makeLimitCase("rule_12_6/v5_column_slices_ignored", "limit_v5_columns_slices_ok.chi", src7, -1)

	// 8. Vector element type (21.1, 22.2): Vec2 has 2 fields, so 262,143 + 2 = 262,145.
	src8, a8 := buildColumnsSrc(
		wideAndNarrowDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [1]Narrow,\n"+
			"    v: ref soa [1]Vec2,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		vec2Mark,
	)
	c8 := makeLimitCase("rule_12_6/v5_vec_element_over_limit", "limit_v5_columns_vec_over.chi", src8, a8)

	// 9a. File order: exceeding type named inside a body before a later declaration.
	src9Body, a9Body := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			") {\n"+
			"    let o: Option[soa [5]Wide] = None\n"+
			"}\n\n"+
			"struct Later {\n"+
			"    g: soa [6]Wide\n"+
			"}\n\n"+
			"fn main() {}\n",
		overMark,
	)
	c9Body := makeLimitCase("rule_12_6/v5_order_body_before_decl", "limit_v5_columns_order_body.chi", src9Body, a9Body)

	// 9b. File order: exceeding type is a field of a struct at the end of the file.
	src9End, a9End := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n\n"+
			"struct Tail {\n"+
			"    g: soa [5]Wide\n"+
			"}\n",
		overMark,
	)
	c9End := makeLimitCase("rule_12_6/v5_order_decl_at_end", "limit_v5_columns_order_end.chi", src9End, a9End)

	// 9c. File order: a struct field stands before the function that names the rest,
	// so the total is exceeded at the last of the function's types.
	src9First, a9First := buildColumnsSrc(
		wideDecls(),
		"struct Early {\n"+
			"    g: soa [5]Wide\n"+
			"}\n\n"+
			"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			") {}\n\n"+
			"fn main() {}\n",
		"soa [4]Wide",
	)
	c9First := makeLimitCase("rule_12_6/v5_order_decl_before_fn", "limit_v5_columns_order_first.chi", src9First, a9First)

	// 10a. Phase 4 error (unknown type in a declaration after the exceeding type) hides E9001.
	src10P4, a10P4 := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [5]Wide,\n"+
			") {}\n\n"+
			"struct Bad {\n"+
			"    f: NoSuchType\n"+
			"}\n\n"+
			"fn main() {}\n",
		badType,
	)
	c10P4 := makeLimitCaseWithCode("rule_12_6/v5_phase4_before_limit", "limit_v5_columns_phase4.chi", "E3001", src10P4, a10P4)

	// 10b. Phase 5 error (unknown type in a body after the exceeding type) hides E9001.
	src10P5, a10P5 := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [5]Wide,\n"+
			") {}\n\n"+
			"fn main() {\n"+
			"    var x: NoSuchType = zeroed()\n"+
			"}\n",
		badType,
	)
	c10P5 := makeLimitCaseWithCode("rule_12_6/v5_phase5_before_limit", "limit_v5_columns_phase5.chi", "E3001", src10P5, a10P5)

	// 10c. Phase 6 error (E5001 uninitialized read) hides E9001.
	src10P6, a10P6 := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [5]Wide,\n"+
			") {}\n\n"+
			"fn main() {\n"+
			"    var x: i32\n"+
			"    print(x)\n"+
			"}\n",
		"x)",
	)
	c10P6 := makeLimitCaseWithCode("rule_12_6/v5_phase6_e5001_before_limit", "limit_v5_columns_phase6.chi", "E5001", src10P6, a10P6)

	// 10d. Missing main (E3006, phase 4 at line 1, column 1) hides E9001.
	src10NoMain, _ := buildColumnsSrc(
		wideDecls(),
		"fn take(\n"+
			"    a: ref soa [1]Wide,\n"+
			"    b: ref soa [2]Wide,\n"+
			"    c: ref soa [3]Wide,\n"+
			"    d: ref soa [4]Wide,\n"+
			"    e: ref soa [5]Wide,\n"+
			") {}\n",
		"",
	)
	c10NoMain := makeLimitCaseWithCode("rule_12_6/v5_e3006_before_limit", "limit_v5_columns_e3006.chi", "E3006", src10NoMain, 0)

	return []limitCase{
		c1, c2, c3Over, c3Ok, c4, c5, c6, c7, c8, c9Body, c9End, c9First, c10P4, c10P5, c10P6, c10NoMain,
	}
}

// independentColumnsAudit parses struct field counts, top-level integer constants,
// and `soa [...]T` occurrences independently of the generator's own numbers.
// It returns total unique columns, the byte offset where unique columns first
// exceed limitColumns (or -1 if within the limit), and the number of `soa []T`
// column slice occurrences seen.
func independentColumnsAudit(src []byte) (total, exceedOffset, sliceCount int, err error) {
	fields := map[string]int{
		"Vec2": 2,
		"Vec3": 3,
		"Vec4": 4,
	}
	consts := map[string]int{}
	lines := bytes.Split(src, []byte("\n"))
	curStruct := ""
	for _, raw := range lines {
		line := strings.TrimSpace(string(raw))
		if curStruct != "" {
			if line == "}" {
				curStruct = ""
				continue
			}
			if line == "" || strings.HasPrefix(line, "//") {
				continue
			}
			if strings.Contains(line, ":") {
				fields[curStruct]++
			}
			continue
		}
		if strings.HasPrefix(line, "struct ") && strings.HasSuffix(line, "{") {
			name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "struct "), "{"))
			curStruct = name
			fields[name] = 0
			continue
		}
		if strings.HasPrefix(string(raw), "let ") && strings.Contains(line, "=") {
			parts := strings.SplitN(strings.TrimPrefix(line, "let "), "=", 2)
			name := strings.TrimSpace(strings.SplitN(parts[0], ":", 2)[0])
			val, convErr := strconv.Atoi(strings.TrimSpace(parts[1]))
			if convErr != nil {
				return 0, -1, 0, fmt.Errorf("bad const %q: %w", line, convErr)
			}
			consts[name] = val
		}
	}

	type colKey struct {
		n    int
		elem string
	}
	seen := map[colKey]bool{}
	exceedOffset = -1
	for off := 0; off < len(src); {
		idx := bytes.Index(src[off:], []byte("soa ["))
		if idx < 0 {
			break
		}
		pos := off + idx
		after := src[pos+len("soa ["):]
		closeIdx := bytes.IndexByte(after, ']')
		if closeIdx < 0 {
			return 0, -1, 0, fmt.Errorf("unclosed '[' in soa at offset %d", pos)
		}
		lenStr := string(after[:closeIdx])
		elemStart := after[closeIdx+1:]
		elemEnd := 0
		for elemEnd < len(elemStart) && ((elemStart[elemEnd] >= 'a' && elemStart[elemEnd] <= 'z') ||
			(elemStart[elemEnd] >= 'A' && elemStart[elemEnd] <= 'Z') ||
			(elemStart[elemEnd] >= '0' && elemStart[elemEnd] <= '9') ||
			elemStart[elemEnd] == '_') {
			elemEnd++
		}
		elem := string(elemStart[:elemEnd])
		if lenStr == "" {
			sliceCount++
		} else {
			n, convErr := strconv.Atoi(lenStr)
			if convErr != nil {
				var ok bool
				n, ok = consts[lenStr]
				if !ok {
					return 0, -1, 0, fmt.Errorf("unknown soa length %q at offset %d", lenStr, pos)
				}
			}
			fc, ok := fields[elem]
			if !ok {
				return 0, -1, 0, fmt.Errorf("unknown struct %q at offset %d", elem, pos)
			}
			key := colKey{n: n, elem: elem}
			if !seen[key] {
				seen[key] = true
				total += fc
				if exceedOffset < 0 && total > limitColumns {
					exceedOffset = pos
				}
			}
		}
		off = pos + len("soa [") + closeIdx + 1 + elemEnd
	}
	return total, exceedOffset, sliceCount, nil
}

func TestLimitGeneratorsV5(t *testing.T) {
	t.Parallel()

	cases := generateColumnsLimitCases()
	if len(cases) != 16 {
		t.Fatalf("got %d cases, want 16", len(cases))
	}

	wantTotals := map[string]int{
		"rule_12_6/v5_at_limit":                    limitColumns,
		"rule_12_6/v5_over_limit_repeated":         limitColumns + limitColumnsFields,
		"rule_12_6/v5_over_by_one":                 limitColumns + 1,
		"rule_12_6/v5_one_less_accepted":           limitColumns,
		"rule_12_6/v5_zero_len_counts":             limitColumns + limitColumnsFields,
		"rule_12_6/v5_const_len_same_type":         limitColumns,
		"rule_12_6/v5_composite_fields_one_column": limitColumns,
		"rule_12_6/v5_column_slices_ignored":       limitColumns,
		"rule_12_6/v5_vec_element_over_limit":      limitColumns + 1,
		"rule_12_6/v5_order_body_before_decl":      limitColumns + 2*limitColumnsFields,
		"rule_12_6/v5_order_decl_at_end":           limitColumns + limitColumnsFields,
		"rule_12_6/v5_order_decl_before_fn":        limitColumns + limitColumnsFields,
		"rule_12_6/v5_phase4_before_limit":         limitColumns + limitColumnsFields,
		"rule_12_6/v5_phase5_before_limit":         limitColumns + limitColumnsFields,
		"rule_12_6/v5_phase6_e5001_before_limit":   limitColumns + limitColumnsFields,
		"rule_12_6/v5_e3006_before_limit":          limitColumns + limitColumnsFields,
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if len(tc.src) > limitFileSize {
				t.Fatalf("file size %d exceeds 4 MiB limit", len(tc.src))
			}
			total, exceedOff, slices, err := independentColumnsAudit(tc.src)
			if err != nil {
				t.Fatalf("audit failed: %v", err)
			}
			want, ok := wantTotals[tc.name]
			if !ok {
				t.Fatalf("missing wantTotal entry for %s", tc.name)
			}
			if total != want {
				t.Fatalf("total columns = %d, want %d", total, want)
			}
			if tc.name == "rule_12_6/v5_column_slices_ignored" && slices != 2 {
				t.Fatalf("slice count = %d, want 2", slices)
			}
			if !tc.expectErr {
				if exceedOff >= 0 {
					t.Fatalf("expected accepted case, but columns exceed limit at offset %d", exceedOff)
				}
				return
			}
			if exceedOff < 0 {
				t.Fatalf("expected columns to exceed limit, got total=%d", total)
			}
			if tc.code == "E9001" {
				el, ec := lineColAt(tc.src, exceedOff)
				if tc.line != el || tc.col != ec {
					t.Fatalf("anchor = %d:%d, independent audit exceed = %d:%d", tc.line, tc.col, el, ec)
				}
				lines := bytes.Split(tc.src, []byte("\n"))
				if !bytes.HasPrefix(lines[tc.line-1][tc.col-1:], []byte("soa [")) {
					t.Fatalf("anchor %d:%d does not start with %q", tc.line, tc.col, "soa [")
				}
			}
		})
	}
}

// TestCompilerColumnsLimitV5 checks the rule 12.6 limit on columns of all column
// array types together (262,144), including command behavior for
// check, check --layout, build, run, fmt --check and fmt.
func TestCompilerColumnsLimitV5(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated 12.6 column limit tests in -short mode")
	}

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
	limitsListed := anySectionTestListed(allTests, required, suiteVersions, "12") &&
		anySectionTestListed(allTests, required, suiteVersions, "21") &&
		required[checkSectionEntry]
	vecListed := limitsListed && anySectionTestListed(allTests, required, suiteVersions, "22")
	fmtListed := limitsListed && anyFmtSectionListed(required)
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !limitsListed && !runAll {
		t.Skipf("no test of a 12/ and 21/ section with %q listed in %s; set CHIDOLI_ALL=1 to run",
			checkSectionEntry, listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	runner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}

	cases := generateColumnsLimitCases()
	var atLimit, overLimit limitCase
	for _, tc := range cases {
		tc := tc
		needsVec := tc.name == "rule_12_6/v5_composite_fields_one_column" || tc.name == "rule_12_6/v5_vec_element_over_limit"
		listed := limitsListed
		if needsVec {
			listed = vecListed
		}
		if tc.name == "rule_12_6/v5_at_limit" {
			atLimit = tc
		}
		if tc.name == "rule_12_6/v5_over_limit_repeated" {
			overLimit = tc
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !listed && !runAll {
				t.Skipf("no test of a 22/ section listed in %s", listFile)
			}
			failListed(t, listed, runner.runLimitCheckCase(t.TempDir(), tc))
		})
	}

	// Case 1: build the at-limit program once.
	t.Run("rule_12_6/v5_at_limit_build", func(t *testing.T) {
		t.Parallel()
		failListed(t, limitsListed, runner.runLimitCase(t.TempDir(), atLimit))
	})

	// Case 11: check --layout, build, run, fmt --check and fmt on the over-limit file.
	t.Run("rule_12_6/v5_cmd_check_layout", func(t *testing.T) {
		t.Parallel()
		failListed(t, limitsListed, runner.runLimitCommandCase(t.TempDir(), overLimit, []string{"check", "--layout"}))
	})
	t.Run("rule_12_6/v5_cmd_build", func(t *testing.T) {
		t.Parallel()
		failListed(t, limitsListed, runner.runLimitCase(t.TempDir(), overLimit))
	})
	t.Run("rule_12_6/v5_cmd_run", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(workDir, overLimit.fileName), overLimit.src, 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(workDir, runner.bin, "run", overLimit.fileName)
		var err error
		if e := runner.checkExecOK(res, 1, "run", nil); e != nil {
			err = e
		} else if res.stdout != "" {
			err = errors.New(formatFailure("expected empty stdout", res, nil))
		} else {
			err = checkLimitDiagnostics(res, overLimit)
		}
		failListed(t, limitsListed, err)
	})
	skipFmt := func(t *testing.T) {
		if !fmtListed && !runAll {
			t.Skipf("no 16/ section listed in %s", listFile)
		}
	}
	t.Run("rule_12_6/v5_cmd_fmt_check", func(t *testing.T) {
		t.Parallel()
		skipFmt(t)
		workDir := t.TempDir()
		p := filepath.Join(workDir, overLimit.fileName)
		if err := os.WriteFile(p, overLimit.src, 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(workDir, runner.bin, "fmt", "--check", overLimit.fileName)
		err := checkCleanSuccess(runner, res, "fmt --check")
		if err == nil {
			after, readErr := os.ReadFile(p)
			if readErr != nil {
				err = readErr
			} else if !bytes.Equal(after, overLimit.src) {
				err = errors.New("fmt --check modified file (16.4)")
			}
		}
		failListed(t, fmtListed, err)
	})
	t.Run("rule_12_6/v5_cmd_fmt", func(t *testing.T) {
		t.Parallel()
		skipFmt(t)
		workDir := t.TempDir()
		p := filepath.Join(workDir, overLimit.fileName)
		if err := os.WriteFile(p, overLimit.src, 0o644); err != nil {
			t.Fatal(err)
		}
		res := runner.execCmd(workDir, runner.bin, "fmt", overLimit.fileName)
		err := checkCleanSuccess(runner, res, "fmt")
		if err == nil {
			after, readErr := os.ReadFile(p)
			if readErr != nil {
				err = readErr
			} else if !bytes.Equal(after, overLimit.src) {
				err = errors.New("fmt changed a canonical file that only exceeds phase 7 column limit")
			}
		}
		failListed(t, fmtListed, err)
	})
}
