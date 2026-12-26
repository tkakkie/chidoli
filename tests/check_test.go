package tests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const checkSectionEntry = "check"

type copyCallPos struct {
	file string
	line int
	col  int
}

func isIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9') || b == '_'
}

// findCopyCalls returns the 1-based line and byte column of every token
// "copy" immediately followed by "(" (ignoring whitespace and newlines, and
// skipping comments, string literals, and byte literals).
func findCopyCalls(src []byte) []copyCallPos {
	var calls []copyCallPos
	line, col := 1, 1
	advance := func(b byte) {
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}

	for i := 0; i < len(src); {
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			col += end - i
			i = end
			continue
		}
		b := src[i]
		switch {
		case b == ' ' || b == '\t' || b == '\r' || b == '\n':
			advance(b)
			i++
		case isIdentStart(b):
			startLine, startCol := line, col
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				advance(src[i])
				i++
			}
			if string(src[start:i]) == "copy" {
				j := i
				for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
					j++
				}
				if j < len(src) && src[j] == '(' {
					calls = append(calls, copyCallPos{line: startLine, col: startCol})
				}
			}
		default:
			advance(b)
			i++
		}
	}
	return calls
}

// findProgramCopyCalls returns all copy calls across modules in 23.3 order,
// tagged with each module's file name.
func findProgramCopyCalls(modules []programModule) []copyCallPos {
	var all []copyCallPos
	for _, m := range modules {
		for _, c := range findCopyCalls(m.src) {
			c.file = m.file
			all = append(all, c)
		}
	}
	return all
}

// knownCopySizes records the exact byte size (5.5, 21.2, 24.8) of each copy
// call in a sample of conformance programs covering different explicit-copy
// types and generic uses. A size of 0 means the rules ask for no output line
// for that copy (a copy in a generic function with no use, 24.8); otherwise it
// is the exact size (the largest across all uses for a generic function).
// Section 15.2 has no header field for copy sizes, so these are kept here.
// Keys without a version prefix apply to every version in suiteVersions that has
// the file; version-prefixed keys override them for one version.
var knownCopySizes = map[string][]int{
	"03/bracket_types_param_valid.chi":                           {8, 16},
	"05/explicit_copy_types_valid.chi":                           {12, 12, 12, 12},
	"05/size_limit_unions_exact_valid.chi":                       {16777212, 16777216},
	"05/type_identity_valid.chi":                                 {12, 12},
	"06/call_valid.chi":                                          {8},
	"06/const_expr_valid.chi":                                    {8, 8},
	"06/expected_types_table_valid.chi":                          {2},
	"07/defer_return_copy_made_before_registered_call_valid.chi": {32},
	"07/match_explicit_copy_parenthesized_valid.chi":             {12},
	"07/match_explicit_copy_union_valid.chi":                     {12},
	"07/match_payload_array_valid.chi":                           {16},
	"07/match_payload_is_copy_array_valid.chi":                   {12, 12},
	"07/question_explicit_copy_valid.chi":                        {12},
	"09/copy_field_elem_nested_and_global_valid.chi":             {8, 8, 8, 8, 8, 1, 8, 8, 8},
	"09/copy_for_filled_and_append_valid.chi":                    {8, 8, 8},
	"09/copy_independence_runtime_valid.chi":                     {8, 8, 8, 8},
	"09/explicit_copy_array_and_struct_valid.chi":                {8, 8, 8, 8, 8, 8, 8, 8},
	"09/non_places_without_copy_valid.chi":                       {8},
	"10/pool_explicit_copy_remove_moves_valid.chi":               {32, 32},
	"10/select_types_valid.chi":                                  {8, 8},
	"11/stack_copy_as_len_receiver_cost_stop.chi":                {80},
	"11/stack_large_param_stop.chi":                              {8388608, 8388608},
	"11/stack_place_and_copy_exclusions.chi":                     {16776000},
	"21/column_arg_extra_field_types_valid.chi":                  {1},
	"21/column_arg_generic_body_two_uses_valid.chi":              {8},
	"21/column_arg_generic_nested_elem_valid.chi":                {2, 2},
	"21/column_arg_generic_valid.chi":                            {8, 2, 8, 8, 8, 2},
	"21/column_arg_nested_places_valid.chi":                      {20, 20},
	"21/column_arg_read_only_roots_valid.chi":                    {16, 16},
	"21/soa_all_field_kinds_valid.chi":                           {120},
	"21/soa_borrow_fields_and_rvalue_valid.chi":                  {36},
	"21/soa_elements_copy_self_swap_valid.chi":                   {6, 6, 6, 6, 6},
	"21/soa_elements_example_valid.chi":                          {12, 12},
	"21/soa_more_places_valid.chi":                               {12, 12, 12, 12},
	"21/soa_types_and_contexts_valid.chi":                        {20, 36, 20, 24, 20, 24, 20, 20},
	"23/generic_cross_module_run/main.chi":                       {8},
	"23/pair_const_copy_and_index_run/main.chi":                  {12},
	"23/stop_in_generic_body_r0201/main.chi":                     {8},
	"24/body_allowed_forms_run.chi":                              {16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 24, 16, 16},
	"24/call_open_arg_evaluated_first_r0102.chi":                 {8},
	"24/call_settle_nested_and_eval_order_run.chi":               {8, 4, 8, 4, 8, 8, 8},
	"24/call_settle_not_open_first_run.chi":                      {8, 1, 1, 1},
	"24/call_settle_open_no_none_before_none_run.chi":            {16, 8, 8, 8, 8, 8, 8},
	"24/call_settle_slice_forms_run.chi":                         {8},
	"24/generic_defer_try_early_return_run.chi":                  {16, 8},
	"24/generic_self_recursive_swap_run.chi":                     {8, 8, 8, 8, 8, 8},
	"24/generic_soa_inside_generic_run.chi":                      {8, 8, 1, 1},
	"24/global_const_some_array_generic_run.chi":                 {16},
	"24/generic_zero_length_array_containers_run.chi":            {1, 1, 1, 1, 1, 1, 1, 1, 1},
	"24/limit_depth_exact_valid.chi":                             {8},
	"24/limit_type_params_exact_run.chi":                         {4},
	"24/non_growing_recursion_run.chi":                           {8},
	"24/same_fn_multiple_types_run.chi":                          {8, 8, 8},
	"24/stop_assert_in_generic_fn_r0301.chi":                     {8},
	"24/stop_in_generic_fn_r0201.chi":                            {8},
	"24/unused_generic_valid.chi":                                {0},
	"25/map_generic_handle_key_run.chi":                          {1},
	"25/map_struct_and_array_values_run.chi":                     {8},
	"26/generic_result_resource_run.chi":                         {16, 1},
	"28/generic_f32x4_run.chi":                                   {16, 16, 16, 16, 16},
	"28/generic_f32x8_run.chi":                                   {32, 32, 32, 32, 32},
	"29/marked_generic_run.chi":                                  {8},
	"30/generic_index_oob_r0201.chi":                             {4},
	"30/generic_index_run.chi":                                   {4, 4, 4, 4, 4, 4, 4},
	"25/map_generic_noalloc_byte_run.chi":                        {8},
	"31/byte_generic_none_run.chi":                               {8, 1, 1},
	"31/constants_generics_and_ranges_run.chi":                   {8, 1, 1},
	"21/column_arg_list_pool_map_run.chi":                        {16},
	"28/generic_select_lanes_run.chi":                            {32, 32},
}

func lookupKnownCopySizesIn(table map[string][]int, relPath string) ([]int, string) {
	if sizes, ok := table[relPath]; ok {
		return sizes, relPath
	}
	rel := versionRelativePath(relPath)
	if sizes, ok := table[rel]; ok {
		return sizes, rel
	}
	return nil, ""
}

func lookupKnownCopySizes(relPath string) ([]int, string) {
	return lookupKnownCopySizesIn(knownCopySizes, relPath)
}

func checkVersionMatters(relPath string, raw []byte, hdr testHeader, knownSizes map[string][]int) (bool, error) {
	twin := currentVersionTwin(relPath)
	keep, err := helpClassificationDiffers(relPath, twin, raw, hdr)
	if err != nil || keep {
		return keep, err
	}
	if hdr.kind == expectCompileError {
		return false, nil
	}
	s1, _ := lookupKnownCopySizesIn(knownSizes, relPath)
	s2, _ := lookupKnownCopySizesIn(knownSizes, twin)
	return !slices.Equal(s1, s2), nil
}

// It changes suiteVersions and helpDueEntries, so it is not parallel.
func TestCheckVersionMatters(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()

	parse := func(t *testing.T, src string) ([]byte, testHeader) {
		t.Helper()
		raw := []byte(src)
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("parseTestHeader: %v", issues)
		}
		return raw, hdr
	}

	runRaw, runHdr := parse(t, "// rule: 9.3\n// expect: run\nfn main() {}\n")
	e4020SameRaw, e4020SameHdr := parse(t, "// rule: 4.1\n// expect: compile-error E4020 line 3 column 1\ntype T = i32\n")

	runRel := prev + "/09/fake_copy.chi"
	runTwin := currentVersionTwin(runRel)
	diffHelpRel := prev + "/04/fake_diff_help.chi"
	helpDueEntries[diffHelpRel] = true
	defer delete(helpDueEntries, diffHelpRel)

	cases := []struct {
		name       string
		relPath    string
		raw        []byte
		hdr        testHeader
		knownSizes map[string][]int
		want       bool
	}{
		{
			name:       "different_copy_sizes_kept",
			relPath:    runRel,
			raw:        runRaw,
			hdr:        runHdr,
			knownSizes: map[string][]int{runRel: {8}, runTwin: {16}},
			want:       true,
		},
		{
			name:       "same_copy_sizes_left_out",
			relPath:    runRel,
			raw:        runRaw,
			hdr:        runHdr,
			knownSizes: map[string][]int{"09/fake_copy.chi": {8}},
			want:       false,
		},
		{
			name:       "compile_error_different_help_kept",
			relPath:    diffHelpRel,
			raw:        e4020SameRaw,
			hdr:        e4020SameHdr,
			knownSizes: map[string][]int{},
			want:       true,
		},
		{
			name:       "compile_error_same_help_left_out",
			relPath:    prev + "/04/fake_e4020.chi",
			raw:        e4020SameRaw,
			hdr:        e4020SameHdr,
			knownSizes: map[string][]int{},
			want:       false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkVersionMatters(tc.relPath, tc.raw, tc.hdr, tc.knownSizes)
			if err != nil {
				t.Fatalf("checkVersionMatters: %v", err)
			}
			if got != tc.want {
				t.Fatalf("checkVersionMatters(%q) = %v, want %v", tc.relPath, got, tc.want)
			}
		})
	}
}

func checkCopyOutput(res execResult, path string, want []copyCallPos, wantSizes []int) error {
	if res.stderr != "" {
		return errors.New(formatFailure("expected empty stderr", res, nil))
	}
	if len(want) > 0 && wantSizes == nil {
		return fmt.Errorf("internal test error: %s has %d copy calls but no knownCopySizes entry", path, len(want))
	}
	if wantSizes != nil {
		if len(wantSizes) != len(want) {
			return fmt.Errorf("internal test error: %d expected copy sizes for %d copy calls", len(wantSizes), len(want))
		}
		filteredWant := make([]copyCallPos, 0, len(want))
		filteredSizes := make([]int, 0, len(wantSizes))
		for i, size := range wantSizes {
			if size < 0 {
				return fmt.Errorf("internal test error: negative expected copy size %d", size)
			}
			if size == 0 {
				continue
			}
			filteredWant = append(filteredWant, want[i])
			filteredSizes = append(filteredSizes, size)
		}
		want = filteredWant
		wantSizes = filteredSizes
	}
	if len(want) == 0 {
		if res.stdout != "" {
			return errors.New(formatFailure("expected empty stdout", res, nil))
		}
		return nil
	}
	if !strings.HasSuffix(res.stdout, "\n") {
		return errors.New(formatFailure("expected stdout to end with newline", res, nil))
	}
	lines := strings.Split(strings.TrimSuffix(res.stdout, "\n"), "\n")
	if len(lines) != len(want) {
		return errors.New(formatFailure(fmt.Sprintf("got %d copy lines, want %d", len(lines), len(want)), res, nil))
	}
	for i, line := range lines {
		file := want[i].file
		if file == "" {
			file = path
		}
		wantPrefix := fmt.Sprintf("%s:%d:%d: copy of ", file, want[i].line, want[i].col)
		if !strings.HasPrefix(line, wantPrefix) || !strings.HasSuffix(line, " bytes") {
			return errors.New(formatFailure(fmt.Sprintf("line %d = %q, want %q<n> bytes", i+1, line, wantPrefix), res, nil))
		}
		numStr := strings.TrimSuffix(strings.TrimPrefix(line, wantPrefix), " bytes")
		n, err := strconv.Atoi(numStr)
		if err != nil || n <= 0 {
			return errors.New(formatFailure(fmt.Sprintf("line %d invalid byte count %q", i+1, numStr), res, nil))
		}
		if wantSizes != nil && n != wantSizes[i] {
			return errors.New(formatFailure(fmt.Sprintf("line %d copy size = %d bytes, want %d bytes", i+1, n, wantSizes[i]), res, nil))
		}
	}
	return nil
}

func TestKnownCopySizes(t *testing.T) {
	t.Parallel()
	checkOne := func(relPath string, sizes []int) {
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			return
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Errorf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
			return
		}
		if hdr.kind == expectCompileError {
			t.Errorf("%s: knownCopySizes entry expects a compile error", relPath)
			return
		}
		modules, err := loadProgramModules(relPath, raw)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			return
		}
		calls := findProgramCopyCalls(modules)
		if len(calls) != len(sizes) {
			t.Errorf("%s: knownCopySizes has %d entries, found %d copy calls", relPath, len(sizes), len(calls))
		}
	}
	for key, sizes := range knownCopySizes {
		if versionOf(key) != "" {
			checkOne(key, sizes)
			continue
		}
		matched := 0
		for _, v := range suiteVersions {
			relPath := v + "/" + key
			if _, ok := knownCopySizes[relPath]; ok {
				continue
			}
			if _, err := os.Stat(relPath); err != nil {
				continue
			}
			matched++
			checkOne(relPath, sizes)
		}
		if matched == 0 {
			t.Errorf("%s: matches no test in suiteVersions", key)
		}
	}
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	for _, relPath := range allTests {
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			continue
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 || hdr.kind == expectCompileError {
			continue
		}
		modules, err := loadProgramModules(relPath, raw)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			continue
		}
		calls := findProgramCopyCalls(modules)
		if len(calls) > 0 {
			if sizes, _ := lookupKnownCopySizes(relPath); sizes == nil {
				t.Errorf("%s: has %d copy calls but no knownCopySizes entry", relPath, len(calls))
			}
		}
	}
	pos := []copyCallPos{{line: 3, col: 13}}
	if err := checkCopyOutput(execResult{stdout: "a.chi:3:13: copy of 16 bytes\n"}, "a.chi", pos, []int{16}); err != nil {
		t.Errorf("exact size rejected: %v", err)
	}
	checkErrSubstr(t, checkCopyOutput(execResult{stdout: "a.chi:3:13: copy of 8 bytes\n"}, "a.chi", pos, []int{16}), "copy size = 8 bytes, want 16 bytes")
	checkErrSubstr(t, checkCopyOutput(execResult{stdout: "a.chi:3:13: copy of 16 bytes\n"}, "a.chi", pos, nil), "no knownCopySizes entry")
}

func TestCheckCopyOutput(t *testing.T) {
	t.Parallel()
	mixedPos := []copyCallPos{{line: 3, col: 13}, {line: 5, col: 9}, {line: 7, col: 13}}
	mixedSizes := []int{16, 0, 8}
	zeroPos := []copyCallPos{{line: 3, col: 13}, {line: 5, col: 9}}
	zeroSizes := []int{0, 0}

	for _, tc := range []struct {
		name      string
		res       execResult
		want      []copyCallPos
		wantSizes []int
		wantErr   string
	}{
		{
			name:      "mixed_ok",
			res:       execResult{stdout: "a.chi:3:13: copy of 16 bytes\na.chi:7:13: copy of 8 bytes\n"},
			want:      mixedPos,
			wantSizes: mixedSizes,
		},
		{
			name:      "missing_line",
			res:       execResult{stdout: "a.chi:3:13: copy of 16 bytes\n"},
			want:      mixedPos,
			wantSizes: mixedSizes,
			wantErr:   "got 1 copy lines, want 2",
		},
		{
			name:      "extra_line_for_zero_size",
			res:       execResult{stdout: "a.chi:3:13: copy of 16 bytes\na.chi:5:9: copy of 4 bytes\na.chi:7:13: copy of 8 bytes\n"},
			want:      mixedPos,
			wantSizes: mixedSizes,
			wantErr:   "got 3 copy lines, want 2",
		},
		{
			name:      "line_at_another_place",
			res:       execResult{stdout: "a.chi:3:13: copy of 16 bytes\na.chi:5:9: copy of 8 bytes\n"},
			want:      mixedPos,
			wantSizes: mixedSizes,
			wantErr:   `want "a.chi:7:13: copy of "<n> bytes`,
		},
		{
			name:      "all_zero_empty_output",
			res:       execResult{},
			want:      zeroPos,
			wantSizes: zeroSizes,
		},
		{
			name:      "all_zero_with_output",
			res:       execResult{stdout: "a.chi:3:13: copy of 8 bytes\n"},
			want:      zeroPos,
			wantSizes: zeroSizes,
			wantErr:   "expected empty stdout",
		},
		{
			name:      "wrong_size_count",
			res:       execResult{},
			want:      mixedPos,
			wantSizes: []int{16, 8},
			wantErr:   "internal test error: 2 expected copy sizes for 3 copy calls",
		},
		{
			name:      "negative_size",
			res:       execResult{},
			want:      zeroPos,
			wantSizes: []int{0, -1},
			wantErr:   "internal test error: negative expected copy size -1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkCopyOutput(tc.res, "a.chi", tc.want, tc.wantSizes), tc.wantErr)
		})
	}
}

func TestParseConformanceListCheckEntry(t *testing.T) {
	t.Parallel()
	all := []string{"v0.0.2/02/a.chi"}

	got, err := parseConformanceListMode("check\n", all, true)
	if err != nil || !got[checkSectionEntry] {
		t.Fatalf("compiler list with %q: got (%v, %v), want %q listed", checkSectionEntry, got, err, checkSectionEntry)
	}
	if _, err := parseConformanceList("check\n", all); err == nil {
		t.Fatalf("expected non-compiler list with %q to fail", checkSectionEntry)
	}
}

func TestFindCopyCalls(t *testing.T) {
	t.Parallel()
	src := []byte(`// copy(ignored)
struct S {
    copy: bool
}
fn main() {
    let s = "copy(ignored) \"copy(ignored)\""
    let a = copy(x)
    let b = copy (y)
    let c = my_copy(z)
}
`)
	got := findCopyCalls(src)
	want := []copyCallPos{{line: 7, col: 13}, {line: 8, col: 13}}
	if len(got) != len(want) {
		t.Fatalf("findCopyCalls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("findCopyCalls[%d] = %v, want %v", i, got[i], want[i])
		}
	}

	t.Run("after_double_quote_byte_lit", func(t *testing.T) {
		t.Parallel()
		bsrc := []byte("fn main() {\n    let a: [2]u8 = [1, 2]\n    print('\"' + copy(a)[0])\n}\n")
		got := findCopyCalls(bsrc)
		want := []copyCallPos{{line: 3, col: 17}}
		if len(got) != len(want) || got[0] != want[0] {
			t.Fatalf("findCopyCalls = %v, want %v", got, want)
		}
	})
}

func TestCheckConformanceCorpus(t *testing.T) {
	runner, listed := setupListedTest(t, checkSectionEntry)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("../compiler/conformance.txt: %v", err)
	}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"

	var (
		mu        sync.Mutex
		scheduled int
		ran       int
		usedKeys  = make(map[string]bool, len(knownCopySizes))
	)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if t.Failed() || ran != scheduled {
			return
		}
		var unused []string
		for k := range knownCopySizes {
			if !usedKeys[k] {
				unused = append(unused, k)
			}
		}
		sort.Strings(unused)
		for _, k := range unused {
			t.Errorf("knownCopySizes entry %q was never looked up in corpus test", k)
		}
	})

	skipped := 0
	for _, relPath := range allTests {
		relPath := relPath
		if !required[relPath] && !runAll {
			if _, key := lookupKnownCopySizes(relPath); key != "" {
				mu.Lock()
				usedKeys[key] = true
				mu.Unlock()
			}
			continue
		}
		testListed := listed && required[relPath]
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Fatalf("reading %s: %v", relPath, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
		}
		covered, err := coveredByCurrentVersion(".", relPath, func(twin string) bool {
			return twinRuns(required, relPath, twin, runAll)
		})
		if err != nil {
			t.Fatalf("checking twin of %s: %v", relPath, err)
		}
		if covered {
			keep, err := checkVersionMatters(relPath, raw, hdr, knownCopySizes)
			if err != nil {
				t.Fatalf("checking version dependence of %s: %v", relPath, err)
			}
			if !keep {
				if _, key := lookupKnownCopySizes(relPath); key != "" {
					mu.Lock()
					usedKeys[key] = true
					mu.Unlock()
				}
				skipped++
				continue
			}
		}

		scheduled++
		t.Run(relPath, func(t *testing.T) {
			t.Parallel()
			mu.Lock()
			ran++
			mu.Unlock()
			dir := t.TempDir()
			wantSizes, key := lookupKnownCopySizes(relPath)
			if hdr.kind != expectCompileError && key != "" {
				mu.Lock()
				usedKeys[key] = true
				mu.Unlock()
			}
			failListed(t, testListed, runCheckConformanceTest(runner, dir, relPath, raw, hdr, wantSizes))
		})
	}
	t.Logf("left out %d programs identical to a run twin in %s", skipped, currentVersion())
}

func runCheckConformanceTest(runner testRunner, workDir, relPath string, raw []byte, hdr testHeader, wantSizes []int) error {
	baseName, err := stageTestProgram(workDir, relPath, raw)
	if err != nil {
		return err
	}
	res := runner.execCmd(workDir, runner.bin, "check", baseName)
	if hdr.kind == expectCompileError {
		if err := runner.checkExecOK(res, 1, "check", nil); err != nil {
			return err
		}
		if res.stdout != "" {
			return errors.New(formatFailure("expected empty stdout", res, nil))
		}
		if err := checkCompileErrorDiagnosticsForPath(res.stderr, baseName, relPath, hdr); err != nil {
			return errors.New(formatFailure(err.Error(), res, nil))
		}
		return nil
	}
	if err := runner.checkExecOK(res, 0, "check", nil); err != nil {
		return err
	}
	modules, err := loadProgramModules(relPath, raw)
	if err != nil {
		return err
	}
	wantCopies := findProgramCopyCalls(modules)
	return checkCopyOutput(res, baseName, wantCopies, wantSizes)
}

func TestCheckExactOutput(t *testing.T) {
	runner, listed := setupListedTest(t, checkSectionEntry)

	acceptCases := []struct {
		name       string
		src        string
		wantStdout string
	}{
		{
			name: "rule_12_7_accepted",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let b = copy(a)\n" +
				"    print(b[0])\n" +
				"}\n",
			wantStdout: "a.chi:3:13: copy of 16 bytes\n",
		},
		{
			name: "rule_12_7_after_double_quote_byte_lit",
			src: "fn main() {\n" +
				"    let a: [2]u8 = [1, 2]\n" +
				"    print('\"' + copy(a)[0])\n" +
				"}\n",
			wantStdout: "a.chi:3:17: copy of 2 bytes\n",
		},
		{
			name: "three_copies_one_line_nested",
			src: "struct Pair {\n" +
				"    a: [2]i32\n" +
				"    b: [3]u8\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let idx: [2]i64 = [0, 1]\n" +
				"    let grid: [2][2]i32 = [[1, 2], [3, 4]]\n" +
				"    let other: [3]u8 = [1, 2, 3]\n" +
				"    let p = Pair{a: copy(grid[copy(idx)[0]]), b: copy(other)}\n" +
				"    print(p.a[0])\n" +
				"}\n",
			wantStdout: "a.chi:10:21: copy of 8 bytes\n" +
				"a.chi:10:31: copy of 16 bytes\n" +
				"a.chi:10:50: copy of 3 bytes\n",
		},
		{
			name: "global_constants_and_chain",
			src: "let base: [2]i32 = [1, 2]\n" +
				"let first: [2]i32 = copy(base)\n" +
				"let second: [2]i32 = copy(first)\n\n" +
				"fn main() {\n" +
				"    print(second[0])\n" +
				"}\n",
			wantStdout: "a.chi:2:21: copy of 8 bytes\n" +
				"a.chi:3:22: copy of 8 bytes\n",
		},
		{
			name: "unused_fn_and_if_false",
			src: "fn unused() -> [2]i32 {\n" +
				"    let a: [2]i32 = [1, 2]\n" +
				"    return copy(a)\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let b: [3]u8 = [1, 2, 3]\n" +
				"    if false {\n" +
				"        let c = copy(b)\n" +
				"        print(c[0])\n" +
				"    }\n" +
				"}\n",
			wantStdout: "a.chi:3:12: copy of 8 bytes\n" +
				"a.chi:9:17: copy of 3 bytes\n",
		},
		{
			name: "various_sizes",
			src: "struct Padded {\n" +
				"    bytes: [3]u8\n" +
				"    value: i32\n" +
				"    tail: u8\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let z: [0]i32 = []\n" +
				"    let zc = copy(z)\n" +
				"    let b: [3]u8 = [1, 2, 3]\n" +
				"    let bc = copy(b)\n" +
				"    let p = Padded{bytes: [1, 2, 3], value: 4, tail: 5}\n" +
				"    let pc = copy(p)\n" +
				"    let arr: [3]Padded = filled(copy(p))\n" +
				"    let ac = copy(arr)\n" +
				"    let m: [2][2]f64 = [[1.0, 2.0], [3.0, 4.0]]\n" +
				"    let mc = copy(m)\n" +
				"    print(zc.len + bc.len + ac.len + mc.len)\n" +
				"    print(pc.value)\n" +
				"}\n",
			wantStdout: "a.chi:9:14: copy of 1 bytes\n" +
				"a.chi:11:14: copy of 3 bytes\n" +
				"a.chi:13:14: copy of 12 bytes\n" +
				"a.chi:14:33: copy of 12 bytes\n" +
				"a.chi:15:14: copy of 36 bytes\n" +
				"a.chi:17:14: copy of 32 bytes\n",
		},
		{
			name: "parenthesized_place",
			src: "fn main() {\n" +
				"    let a: [2]i32 = [1, 2]\n" +
				"    let b = copy((a))\n" +
				"    print(b[0])\n" +
				"}\n",
			wantStdout: "a.chi:3:13: copy of 8 bytes\n",
		},
		{
			name: "alloc_filled_and_append",
			src: "fn main() {\n" +
				"    arena frame(64) {\n" +
				"        let item: [2]i32 = [1, 2]\n" +
				"        let s: [][2]i32 = alloc_filled(mut frame, 2, copy(item))\n" +
				"        var lst: List[[2]i32] = alloc_list(mut frame, 2)\n" +
				"        append(mut lst, copy(item))\n" +
				"        print(s[0][0] + lst[0][0])\n" +
				"    }\n" +
				"}\n",
			wantStdout: "a.chi:4:54: copy of 8 bytes\n" +
				"a.chi:6:25: copy of 8 bytes\n",
		},
		{
			name: "no_copy",
			src: "fn main() {\n" +
				"    print(1)\n" +
				"}\n",
			wantStdout: "",
		},
		{
			name: "source_order_vs_call_order",
			src: "fn main() {\n" +
				"    let a = helper()\n" +
				"    let b: [2]i32 = [1, 2]\n" +
				"    let c = copy(b)\n" +
				"    print(a[0] + c[0])\n" +
				"}\n\n" +
				"fn helper() -> [3]i32 {\n" +
				"    let x: [3]i32 = [1, 2, 3]\n" +
				"    return copy(x)\n" +
				"}\n",
			wantStdout: "a.chi:4:13: copy of 8 bytes\n" +
				"a.chi:10:12: copy of 12 bytes\n",
		},
		{
			name: "field_named_copy",
			src: "struct Item {\n" +
				"    copy: bool\n" +
				"    data: [2]i32\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let it = Item{copy: true, data: [1, 2]}\n" +
				"    if it.copy {\n" +
				"        let d = copy(it.data)\n" +
				"        print(d[0])\n" +
				"    }\n" +
				"}\n",
			wantStdout: "a.chi:9:17: copy of 8 bytes\n",
		},
		{
			// 5.5: tag (4 bytes, offsets 0..3); payloads [5]u8 (size 5, align 1) and
			// [2]i16 (size 4, align 2); largest payload align = 2, payload offset = 4,
			// largest payload size = 5; union align = max(4, 2) = 4,
			// size = round_up(4 + 5, 4) = 12 (3 bytes trailing padding).
			// 5.11 does not apply (value type).
			name: "union_array_payload",
			src: "union Packet {\n" +
				"    Empty\n" +
				"    Bytes([5]u8)\n" +
				"    Shorts([2]i16)\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let p = Packet.Bytes([1, 2, 3, 4, 5])\n" +
				"    let q = copy(p)\n" +
				"}\n",
			wantStdout: "a.chi:9:13: copy of 12 bytes\n",
		},
		{
			// 5.5: tag (4 bytes, offsets 0..3); payloads [9]u8 (size 9, align 1) and
			// f64 (size 8, align 8); largest payload align = 8, payload offset = 8
			// (4 bytes padding after tag), largest payload size = 9;
			// union align = max(4, 8) = 8, size = round_up(8 + 9, 8) = 24.
			// 5.11 does not apply (value type).
			name: "union_align8_payload",
			src: "union Wide {\n" +
				"    Bytes([9]u8)\n" +
				"    Num(f64)\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let w = Wide.Num(1.5)\n" +
				"    let c = copy(w)\n" +
				"}\n",
			wantStdout: "a.chi:8:13: copy of 24 bytes\n",
		},
		{
			// 5.5: Entry has a: u8 (offset 0, size 1, align 1), 1 byte padding,
			// data: [3]u16 (offset 2..7, size 6, align 2); Entry align = 2, size = 8.
			// Option[Entry]: tag (4), payload align = 2, payload offset = 4,
			// payload size = 8; align = max(4, 2) = 4, size = round_up(4 + 8, 4) = 12.
			// Result[Entry, f64]: tag (4), largest payload align = max(2, 8) = 8,
			// payload offset = 8 (4 bytes padding), largest payload size = max(8, 8) = 8;
			// align = max(4, 8) = 8, size = round_up(8 + 8, 8) = 16.
			// 5.11 does not apply (value types).
			name: "option_and_result_of_struct",
			src: "struct Entry {\n" +
				"    a: u8\n" +
				"    data: [3]u16\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let o: Option[Entry] = Some(Entry{a: 1, data: [2, 3, 4]})\n" +
				"    let oc = copy(o)\n" +
				"    let r: Result[Entry, f64] = Err(2.5)\n" +
				"    let rc = copy(r)\n" +
				"}\n",
			wantStdout: "a.chi:8:14: copy of 12 bytes\n" +
				"a.chi:10:14: copy of 16 bytes\n",
		},
		{
			// 5.5: Handle[T] has size 12 and align 4 regardless of T (here Big is 20 bytes).
			// [3]Handle[Big]: 3 * 12 = 36 bytes, align 4.
			// 5.11 does not apply (value type).
			name: "array_of_handles",
			src: "struct Big {\n" +
				"    data: [20]u8\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let hs: [3]Handle[Big] = zeroed()\n" +
				"    let hc = copy(hs)\n" +
				"    print(hc.len)\n" +
				"}\n",
			wantStdout: "a.chi:7:14: copy of 36 bytes\n",
		},
		{
			// 5.5: WithHandle has head: [1]u8 (offset 0, size 1, align 1), 3 bytes padding,
			// item: Handle[i32] (offset 4..15, size 12, align 4),
			// tail: i64 (offset 16..23, size 8, align 8);
			// align = 8, size = round_up(24, 8) = 24.
			// [3]WithHandle: 3 * 24 = 72 bytes, align 8.
			// 5.11 does not apply (value types).
			name: "struct_with_handle_and_array",
			src: "struct WithHandle {\n" +
				"    head: [1]u8\n" +
				"    item: Handle[i32]\n" +
				"    tail: i64\n" +
				"}\n\n" +
				"fn main() {\n" +
				"    let w: WithHandle = zeroed()\n" +
				"    let wc = copy(w)\n" +
				"    let arr: [3]WithHandle = zeroed()\n" +
				"    let ac = copy(arr)\n" +
				"    print(wc.tail + ac[0].tail)\n" +
				"}\n",
			wantStdout: "a.chi:9:14: copy of 24 bytes\n" +
				"a.chi:11:14: copy of 72 bytes\n",
		},
		{
			// 5.5: distinct type has the size and align of its base type:
			// Ticks (distinct u16): size 2, align 2 -> [5]Ticks: 5 * 2 = 10 bytes.
			// Mass (distinct f64): size 8, align 8 -> [3]Mass: 3 * 8 = 24 bytes.
			// 5.11 does not apply (value types).
			name: "distinct_type_arrays",
			src: "type Ticks = distinct u16\n\n" +
				"type Mass = distinct f64\n\n" +
				"fn main() {\n" +
				"    let ts: [5]Ticks = filled(1)\n" +
				"    let tc = copy(ts)\n" +
				"    let ms: [3]Mass = filled(2.0)\n" +
				"    let mc = copy(ms)\n" +
				"    print(tc.len + mc.len)\n" +
				"}\n",
			wantStdout: "a.chi:7:14: copy of 10 bytes\n" +
				"a.chi:9:14: copy of 24 bytes\n",
		},
	}

	for _, tc := range acceptCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), tc.src)
			res := runner.execCmd(dir, runner.bin, "check", "a.chi")
			failListed(t, listed, runner.checkExecOK(res, 0, "check", &tc.wantStdout))
			if res.stderr != "" {
				failListed(t, listed, errors.New(formatFailure("expected empty stderr", res, &tc.wantStdout)))
			}
			if res.stdout != tc.wantStdout {
				failListed(t, listed, errors.New(formatFailure("stdout mismatch", res, &tc.wantStdout)))
			}
		})
	}

	t.Run("rule_12_7_rejected_e6002", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := "fn main() {\n" +
			"    let a: [4]i32 = [1, 2, 3, 4]\n" +
			"    let b = copy(a[0])\n" +
			"    print(b[0])\n" +
			"}\n"
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)
		failListed(t, listed, checkCopyOfElementResult(runner, runner.execCmd(dir, runner.bin, "check", "a.chi")))
	})
}

// checkCopyOfElementResult checks what check gives for the copy of an element in
// TestCheckExactOutput: exit code 1, no standard output and exactly the E6002
// diagnostic, with its message (13.1) and at most a help line.
func checkCopyOfElementResult(r testRunner, res execResult) error {
	if err := r.checkExecOK(res, 1, "check", nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if err := checkCompileErrorDiagnostic(res.stderr, "error[E6002] a.chi:3:13:", false); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// TestCheckCopyOfElementResult sees the faults of checkCopyOfElementResult.
func TestCheckCopyOfElementResult(t *testing.T) {
	t.Parallel()
	var r testRunner
	for _, tc := range []struct {
		name    string
		res     execResult
		wantErr string
	}{
		{"ok", execResult{exitCode: 1, stderr: "error[E6002] a.chi:3:13: no array\n"}, ""},
		{"ok_help", execResult{exitCode: 1, stderr: "error[E6002] a.chi:3:13: no array\nhelp: remove copy\n"}, ""},
		{"no_message", execResult{exitCode: 1, stderr: "error[E6002] a.chi:3:13:\n"}, "no space and message"},
		{"blank_message", execResult{exitCode: 1, stderr: "error[E6002] a.chi:3:13: \n"}, "no space and message"},
		{"exit", execResult{exitCode: 0}, "exited with 0, want 1"},
		{"stdout", execResult{exitCode: 1, stdout: "x\n", stderr: "error[E6002] a.chi:3:13: no array\n"}, "expected empty stdout"},
		{"anchor", execResult{exitCode: 1, stderr: "error[E6002] a.chi:3:12: no array\n"}, "does not start with"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkCopyOfElementResult(r, tc.res), tc.wantErr)
		})
	}
}

func TestCheckCLI(t *testing.T) {
	runner, listed := setupListedTest(t, checkSectionEntry)

	const sampleSrc = "fn main() {\n" +
		"    let a: [4]i32 = [1, 2, 3, 4]\n" +
		"    let b = copy(a)\n" +
		"    print(b[0])\n" +
		"}\n"

	usageCases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
	}{
		{"sanitize_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		}, []string{"check", "--sanitize", "a.chi"}},
		{"virtual_clock_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		}, []string{"check", "--virtual-clock", "a.chi"}},
		{"output_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		}, []string{"check", "-o", "x", "a.chi"}},
		{"check_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		}, []string{"check", "--check", "a.chi"}},
		{"no_file", nil, []string{"check"}},
		{"two_files", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
			writeCLIFile(t, filepath.Join(dir, "b.chi"), sampleSrc)
		}, []string{"check", "a.chi", "b.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.txt"), sampleSrc)
		}, []string{"check", "a.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, ".chi"), sampleSrc)
		}, []string{"check", ".chi"}},
		{"missing_file", nil, []string{"check", "missing.chi"}},
	}
	for _, tc := range usageCases {
		tc := tc
		t.Run("usage_error/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			failListed(t, listed, runner.checkExecOK(res, 2, strings.Join(tc.args, " "), nil))
			failListed(t, listed, checkUsageStderr(res))
			if res.stdout != "" {
				failListed(t, listed, errors.New(formatFailure("expected empty stdout", res, nil)))
			}
		})
	}

	t.Run("no_file_created_next_to_source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		res := runner.execCmd(dir, runner.bin, "check", "a.chi")
		failListed(t, listed, runner.checkExecOK(res, 0, "check", nil))
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("readonly_dir", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		roDir := filepath.Join(dir, "ro")
		if err := os.Mkdir(roDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		p := filepath.Join(roDir, "a.chi")
		writeCLIFile(t, p, sampleSrc)
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatalf("Chmod file: %v", err)
		}
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("Chmod dir: %v", err)
		}
		subPath := filepath.Join("ro", "a.chi")
		want := subPath + ":3:13: copy of 16 bytes\n"
		res := runner.execCmd(dir, runner.bin, "check", subPath)
		failListed(t, listed, runner.checkExecOK(res, 0, "check", &want))
		if res.stderr != "" {
			failListed(t, listed, errors.New(formatFailure("expected empty stderr", res, &want)))
		}
		if res.stdout != want {
			failListed(t, listed, errors.New(formatFailure("stdout mismatch", res, &want)))
		}
		failListed(t, listed, checkDirFiles(roDir, "a.chi"))
	})

	t.Run("nonexistent_cc", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		want := "a.chi:3:13: copy of 16 bytes\n"
		res := runner.execCmdEnv(dir, []string{"CC=no_such_chidoli_cc"}, runner.bin, "check", "a.chi")
		failListed(t, listed, runner.checkExecOK(res, 0, "check", &want))
		if res.stderr != "" {
			failListed(t, listed, errors.New(formatFailure("expected empty stderr", res, &want)))
		}
		if res.stdout != want {
			failListed(t, listed, errors.New(formatFailure("stdout mismatch", res, &want)))
		}
	})

	t.Run("existing_default_exe_untouched", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), sampleSrc)
		const sentinel = "existing-exe\n"
		writeCLIFile(t, filepath.Join(dir, "a"), sentinel)
		want := "a.chi:3:13: copy of 16 bytes\n"
		res := runner.execCmd(dir, runner.bin, "check", "a.chi")
		failListed(t, listed, runner.checkExecOK(res, 0, "check", &want))
		got, err := os.ReadFile(filepath.Join(dir, "a"))
		if err != nil || string(got) != sentinel {
			t.Fatalf("existing default executable a changed (err=%v, got=%q)", err, got)
		}
		failListed(t, listed, checkDirFiles(dir, "a", "a.chi"))
	})

	t.Run("subdirectory_path_written_as_given", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		subDir := filepath.Join(dir, "sub")
		if err := os.Mkdir(subDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		writeCLIFile(t, filepath.Join(subDir, "a.chi"), sampleSrc)
		subPath := filepath.Join("sub", "a.chi")
		want := subPath + ":3:13: copy of 16 bytes\n"
		res := runner.execCmd(dir, runner.bin, "check", subPath)
		failListed(t, listed, runner.checkExecOK(res, 0, "check", &want))
		if res.stderr != "" {
			failListed(t, listed, errors.New(formatFailure("expected empty stderr", res, &want)))
		}
		if res.stdout != want {
			failListed(t, listed, errors.New(formatFailure("stdout mismatch", res, &want)))
		}
	})
}

// TestCheckMatchesBuildDiagnostics checks rules 12.7 and 13.1: when a program
// has one or several compile errors, `chidoli check` and `chidoli build` write
// the exact same standard error byte for byte and exit with code 1.
func TestCheckMatchesBuildDiagnostics(t *testing.T) {
	runner, listed := setupListedTest(t, checkSectionEntry)

	cases := []struct {
		name   string
		entry  string
		errors int
		help   bool
		files  map[string]string
	}{
		{
			name:   "single_error_no_help",
			entry:  "a.chi",
			errors: 1,
			files: map[string]string{
				"a.chi": "fn main() {\n    print(missing)\n}\n",
			},
		},
		{
			name:   "single_error_with_help",
			entry:  "a.chi",
			errors: 1,
			help:   true,
			files: map[string]string{
				"a.chi": "/* block */\nfn main() {}\n",
			},
		},
		{
			name:   "several_errors_one_file",
			entry:  "a.chi",
			errors: 3,
			files: map[string]string{
				"a.chi": "fn first() {\n" +
					"    print(missing_a)\n" +
					"}\n\n" +
					"fn second() {\n" +
					"    let x: i32 = true\n" +
					"    print(x)\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    first()\n" +
					"    second()\n" +
					"    let a: [2]i32 = [1, 2]\n" +
					"    let b = copy(a[0])\n" +
					"    print(b)\n" +
					"}\n",
			},
		},
		{
			name:   "several_errors_multi_module",
			entry:  "main.chi",
			errors: 2, // one for each declaration (17.1)
			files: map[string]string{
				"main.chi": "import helper\n\n" +
					"fn main() {\n" +
					"    print(helper.secret())\n" +
					"    print(missing_main)\n" +
					"}\n",
				"helper.chi": "fn secret() -> i64 {\n" +
					"    return missing_helper\n" +
					"}\n",
			},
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
			buildRes := runner.execCmd(dir, runner.bin, "build", tc.entry)
			failListed(t, listed, runner.checkExecOK(buildRes, 1, "build", nil))
			if buildRes.stdout != "" {
				failListed(t, listed, errors.New(formatFailure("build: expected empty stdout", buildRes, nil)))
			}
			if buildRes.stderr == "" {
				failListed(t, listed, errors.New(formatFailure("build: expected non-empty stderr", buildRes, nil)))
			}
			if n := strings.Count("\n"+buildRes.stderr, "\nerror["); n != tc.errors {
				failListed(t, listed, fmt.Errorf("build: %d errors, want %d:\n%s", n, tc.errors, buildRes.stderr))
			}
			if tc.help && !strings.Contains(buildRes.stderr, "\nhelp: ") {
				failListed(t, listed, fmt.Errorf("build: no help line:\n%s", buildRes.stderr))
			}

			checkRes := runner.execCmd(dir, runner.bin, "check", tc.entry)
			failListed(t, listed, runner.checkExecOK(checkRes, 1, "check", nil))
			if checkRes.stdout != "" {
				failListed(t, listed, errors.New(formatFailure("check: expected empty stdout", checkRes, nil)))
			}
			if checkRes.stderr != buildRes.stderr {
				failListed(t, listed, fmt.Errorf("check stderr differs from build stderr:\n%s", diffOutput(buildRes.stderr, checkRes.stderr)))
			}
		})
	}
}

// checkHelpPathNamesInOrder verifies that each name in wantNames appears in
// help in order as a standalone name (not as part of a longer identifier or
// dotted module.name pair), as required by rule 29.6 for E5018.
func checkHelpPathNamesInOrder(help string, wantNames []string) error {
	pos := 0
	for _, name := range wantNames {
		found := -1
		for search := pos; search <= len(help)-len(name); {
			rel := strings.Index(help[search:], name)
			if rel < 0 {
				break
			}
			at := search + rel
			end := at + len(name)
			leftOK := at == 0 || (!isIdentPart(help[at-1]) && !(help[at-1] == '.' && at >= 2 && isIdentPart(help[at-2])))
			rightOK := end == len(help) || (!isIdentPart(help[end]) && !(help[end] == '.' && end+1 < len(help) && isIdentStart(help[end+1])))
			if leftOK && rightOK {
				found = end
				break
			}
			search = at + 1
		}
		if found < 0 {
			return fmt.Errorf("help line %q missing path name %q in order (want %v)", help, name, wantNames)
		}
		pos = found
	}
	return nil
}

func TestCheckHelpPathNamesInOrder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		help    string
		want    []string
		wantErr string
	}{
		{
			name: "spec_example",
			help: "`spawn` calls `grow`, which calls `alloc_list`.",
			want: []string{"spawn", "grow", "alloc_list"},
		},
		{
			name: "sentence_period_without_backticks",
			help: "spawn calls grow, which calls alloc_list.",
			want: []string{"spawn", "grow", "alloc_list"},
		},
		{
			name: "module_qualified",
			help: "`work.spawn` calls `work.grow`, which calls `alloc_list`.",
			want: []string{"work.spawn", "work.grow", "alloc_list"},
		},
		{
			name:    "out_of_order",
			help:    "`grow` calls `spawn`, which calls `alloc_list`.",
			want:    []string{"spawn", "grow", "alloc_list"},
			wantErr: `missing path name "grow"`,
		},
		{
			name:    "unqualified_does_not_match_qualified",
			help:    "`work.spawn` calls `work.grow`, which calls `alloc_list`.",
			want:    []string{"spawn", "grow", "alloc_list"},
			wantErr: `missing path name "spawn"`,
		},
		{
			name:    "prefix_does_not_match_longer_name",
			help:    "`spawner` calls `grow`, which calls `alloc_list`.",
			want:    []string{"spawn", "grow", "alloc_list"},
			wantErr: `missing path name "spawn"`,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkErrSubstr(t, checkHelpPathNamesInOrder(tc.help, tc.want), tc.wantErr)
		})
	}
}

// TestNoallocE5018HelpPath checks rules 12.7, 13.1, and 29.6: for E5018 on a
// call of a function that reaches a memory source, the help line names the
// path in order (ending with the built-in, external function, or `arena`, and
// qualifying functions of other modules with `<module>.<name>`), and `check`
// and `build` write the same standard error byte for byte.
func TestNoallocE5018HelpPath(t *testing.T) {
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	listed := anySectionTestListed(allTests, required, suiteVersions, "29") && required[checkSectionEntry]
	if !listed && os.Getenv("CHIDOLI_ALL") != "1" {
		t.Skipf("section 29 and %q not both listed in %s; set CHIDOLI_ALL=1 to run", checkSectionEntry, listFile)
	}
	runner := testRunner{kind: implCompiler, bin: buildImpl(t, cmdDir, "chidoli"), timeout: processTimeout}

	cases := []struct {
		name       string
		entry      string
		files      map[string]string
		wantPrefix string
		wantNames  []string
	}{
		{
			name:  "same_module_builtin",
			entry: "a.chi",
			files: map[string]string{
				"a.chi": "@noalloc\n" +
					"fn update(a: mut Arena) {\n" +
					"    spawn(mut a)\n" +
					"}\n\n" +
					"fn spawn(a: mut Arena) {\n" +
					"    grow(mut a)\n" +
					"}\n\n" +
					"fn grow(a: mut Arena) {\n" +
					"    let xs: List[i64] = alloc_list(mut a, 4)\n" +
					"    print(xs.len)\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    arena storage(256) {\n" +
					"        update(mut storage)\n" +
					"    }\n" +
					"}\n",
			},
			wantPrefix: "error[E5018] a.chi:3:5:",
			wantNames:  []string{"spawn", "grow", "alloc_list"},
		},
		{
			name:  "same_module_arena",
			entry: "a.chi",
			files: map[string]string{
				"a.chi": "@noalloc\n" +
					"fn entry() {\n" +
					"    step_one()\n" +
					"}\n\n" +
					"fn step_one() {\n" +
					"    step_two()\n" +
					"}\n\n" +
					"fn step_two() {\n" +
					"    arena scratch(64) {}\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    entry()\n" +
					"}\n",
			},
			wantPrefix: "error[E5018] a.chi:3:5:",
			wantNames:  []string{"step_one", "step_two", "arena"},
		},
		{
			name:  "same_module_extern",
			entry: "a.chi",
			files: map[string]string{
				"a.chi": "extern \"abs\" fn raw_abs(x: i32) -> i32\n\n" +
					"@noalloc\n" +
					"fn entry() -> i32 {\n" +
					"    return wrap(-1)\n" +
					"}\n\n" +
					"fn wrap(x: i32) -> i32 {\n" +
					"    return raw_abs(x)\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    print(entry())\n" +
					"}\n",
			},
			wantPrefix: "error[E5018] a.chi:5:12:",
			wantNames:  []string{"wrap", "raw_abs"},
		},
		{
			name:  "other_module_builtin",
			entry: "main.chi",
			files: map[string]string{
				"main.chi": "import work\n\n" +
					"@noalloc\n" +
					"fn update(a: mut Arena) {\n" +
					"    work.spawn(mut a)\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    arena storage(256) {\n" +
					"        update(mut storage)\n" +
					"    }\n" +
					"}\n",
				"work.chi": "pub fn spawn(a: mut Arena) {\n" +
					"    grow(mut a)\n" +
					"}\n\n" +
					"fn grow(a: mut Arena) {\n" +
					"    let xs: List[i64] = alloc_list(mut a, 4)\n" +
					"    print(xs.len)\n" +
					"}\n",
			},
			wantPrefix: "error[E5018] main.chi:5:10:",
			wantNames:  []string{"work.spawn", "work.grow", "alloc_list"},
		},
		{
			name:  "mixed_modules_arena",
			entry: "main.chi",
			files: map[string]string{
				"main.chi": "import work\n\n" +
					"@noalloc\n" +
					"fn entry() {\n" +
					"    local_step()\n" +
					"}\n\n" +
					"fn local_step() {\n" +
					"    work.deep()\n" +
					"}\n\n" +
					"fn main() {\n" +
					"    entry()\n" +
					"}\n",
				"work.chi": "pub fn deep() {\n" +
					"    arena scratch(64) {}\n" +
					"}\n",
			},
			wantPrefix: "error[E5018] main.chi:5:5:",
			wantNames:  []string{"local_step", "work.deep", "arena"},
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
			buildRes := runner.execCmd(dir, runner.bin, "build", tc.entry)
			failListed(t, listed, runner.checkExecOK(buildRes, 1, "build", nil))
			if buildRes.stdout != "" {
				failListed(t, listed, errors.New(formatFailure("build: expected empty stdout", buildRes, nil)))
			}

			checkRes := runner.execCmd(dir, runner.bin, "check", tc.entry)
			failListed(t, listed, runner.checkExecOK(checkRes, 1, "check", nil))
			if checkRes.stdout != "" {
				failListed(t, listed, errors.New(formatFailure("check: expected empty stdout", checkRes, nil)))
			}
			if checkRes.stderr != buildRes.stderr {
				failListed(t, listed, fmt.Errorf("check stderr differs from build stderr:\n%s", diffOutput(buildRes.stderr, checkRes.stderr)))
			}
			if err := checkCompileErrorDiagnostic(checkRes.stderr, tc.wantPrefix, true); err != nil {
				failListed(t, listed, errors.New(formatFailure(err.Error(), checkRes, nil)))
			}
			lines, err := splitStderrLines(checkRes.stderr)
			if err != nil {
				failListed(t, listed, err)
			}
			helpText := strings.TrimPrefix(lines[1], "help: ")
			if err := checkHelpPathNamesInOrder(helpText, tc.wantNames); err != nil {
				failListed(t, listed, errors.New(formatFailure(err.Error(), checkRes, nil)))
			}
		})
	}
}
