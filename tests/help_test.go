package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type helpStatus int

const (
	helpUnclassified helpStatus = iota
	helpNotDue
	helpDue
)

// helpAlwaysDue lists the codes of which every trigger has a row in 13.5.
var helpAlwaysDue = map[string]bool{
	"E1005": true, "E1006": true, "E2002": true, "E2003": true, "E2007": true, "E2008": true, "E2009": true,
	"E2010": true, "E3003": true, "E3004": true, "E4021": true, "E4022": true, "E4026": true, "E4028": true,
	"E5009": true, "E6001": true, "E6003": true,
}

// helpPartialCodes lists the codes for which 13.5 has one or more triggers,
// but not every error with that code requires a help line.
var helpPartialCodes = map[string]bool{
	"E1003": true, "E1004": true, "E1008": true,
	"E2001": true, "E2006": true,
	"E4001": true, "E4020": true, "E4024": true,
}

// helpDueEntries lists diagnostics (by "path" for single-error programs, or
// "path:line:col" for multi-error programs) whose code is in helpPartialCodes
// and whose trigger is a row of 13.5, where an exact source-text rule is not
// used instead. Grouped by trigger.
var helpDueEntries = map[string]bool{
	// E2001: operand right after ? (c ? a : b)
	"v0.0.4/03/disallowed_ternary.chi":                                true,
	"v0.0.4/03/question_identifier_same_line_else_if_e2001.chi":       true,
	"v0.0.4/03/question_identifier_same_line_for_condition_e2001.chi": true,
	"v0.0.4/03/question_identifier_same_line_for_range_e2001.chi":     true,
	"v0.0.4/03/question_identifier_same_line_if_e2001.chi":            true,
	"v0.0.4/03/question_identifier_same_line_match_e2001.chi":         true,
	"v0.0.4/03/question_ternary_literals.chi":                         true,
	"v0.0.4/03/question_ternary_names.chi":                            true,
	// E2001: type without distinct
	"v0.0.4/03/distinct_without_distinct.chi": true,
	"v0.0.4/17/syntax_error_alone.chi":        true,
	// E2001: extern without a string
	"v0.0.4/03/extern_name_not_string.chi": true,
	"v0.0.4/03/extern_without_name.chi":    true,
	// E2001: else where an arm is expected
	"v0.0.4/03/match_arm_else.chi": true,
	// E2001: List, Option, Result, Pool or Handle without [ in a type
	"v0.0.4/03/handle_type_missing_brackets.chi":        true,
	"v0.0.4/03/list_type_angle_brackets.chi":            true,
	"v0.0.4/03/list_type_missing_brackets.chi":          true,
	"v0.0.4/03/option_type_missing_brackets.chi":        true,
	"v0.0.4/03/pool_type_missing_brackets.chi":          true,
	"v0.0.4/03/result_type_missing_brackets.chi":        true,
	"v0.0.4/03/type_brackets_option_angle.chi":          true,
	"v0.0.4/03/type_brackets_option_field_missing.chi":  true,
	"v0.0.4/03/type_brackets_option_nested_missing.chi": true,
	"v0.0.4/03/type_brackets_option_param_missing.chi":  true,
	"v0.0.4/03/type_brackets_result_angle.chi":          true,
	"v0.0.4/03/type_brackets_result_return_missing.chi": true,
	// E2001: arena name {
	"v0.0.4/03/arena_missing_capacity.chi": true,
	// E2001: fn f(): T
	"v0.0.4/03/fn_colon_return_type.chi": true,
	// E2001: for x in a with no ..
	"v0.0.4/03/for_in_without_range.chi": true,
	// E2001: .. inside an index (a[1..3])
	"v0.0.4/03/slice_range_index.chi": true,

	// E2006: , after a struct field declaration
	"v0.0.4/03/struct_field_trailing_comma.chi": true,
	// E2006: if x { return } (statement on same line as {)
	"v0.0.4/03/block_stmt_same_line_as_brace.chi": true,
	"v0.0.4/03/match_arm_body_on_brace_line.chi":  true,
	// E2006: { on its own line
	"v0.0.4/03/arena_block_brace_own_line.chi": true,
	"v0.0.4/03/block_brace_own_line.chi":       true,
	"v0.0.4/03/match_arm_brace_own_line.chi":   true,
	"v0.0.4/03/match_brace_own_line.chi":       true,
	"v0.0.4/03/union_brace_own_line.chi":       true,

	// E4001: str as argument of is_utf8 or second argument of copy_string
	"v0.0.4/10/copy_string_str_arg.chi": true,
	"v0.0.4/10/is_utf8_str_arg.chi":     true,
	// E4001: integer literal where f32, f64 or distinct float is expected
	"v0.0.4/05/distinct_float_literal_int_e4001.chi":  true,
	"v0.0.4/05/distinct_from_int_literal_e4001.chi":   true,
	"v0.0.4/05/union_payload_int_for_float_e4001.chi": true,
	"v0.0.4/06/literal_expr_mixed_default_float.chi":  true,
	"v0.0.4/06/literal_if_mixed_no_e4003.chi":         true,
	"v0.0.4/06/literal_int_for_float_type.chi":        true,

	// E4020: view or managed parameter without a mode (extern is handled by rule)
	"v0.0.4/05/type_pos_param_pool_no_mode.chi":        true,
	"v0.0.4/05/type_pos_param_pool_struct_no_mode.chi": true,
	"v0.0.4/05/type_pos_param_slice_no_mode.chi":       true,
	// E4020: str as result of a function
	"v0.0.4/05/type_pos_return_str.chi": true,
	// E4020: view or managed type as result of a function
	"v0.0.4/05/type_pos_return_list.chi":        true,
	"v0.0.4/05/type_pos_return_pool.chi":        true,
	"v0.0.4/05/type_pos_return_pool_struct.chi": true,
	"v0.0.4/05/type_pos_return_slice.chi":       true,

	// E4024: pattern without the name of its union
	"v0.0.4/07/match_e4024_not_checked_for_second_arm_e4024.chi": true,
	"v0.0.4/07/match_e4024_payload_name_unknown_e4024.chi":       true,
	"v0.0.4/07/match_e4024_suppresses_missing_arm_e4024.chi":     true,
	"v0.0.4/07/match_pattern_without_union_e4024.chi":            true,
	"v0.0.4/07/match_unqualified_case_without_payload_e4024.chi": true,
}

// helpNotDueEntries lists diagnostics whose code is in helpPartialCodes and
// that are not covered by an exact source-text rule, where 13.5 does not
// require a help line.
var helpNotDueEntries = map[string]bool{
	// E2001: syntax errors without a 13.5 trigger
	"v0.0.4/02/keyword_defer_as_field_access.chi":       true,
	"v0.0.4/02/keyword_defer_as_global.chi":             true,
	"v0.0.4/02/keyword_distinct_as_param.chi":           true,
	"v0.0.4/02/keyword_extern_as_field.chi":             true,
	"v0.0.4/02/keyword_match_as_case.chi":               true,
	"v0.0.4/02/keyword_match_as_local.chi":              true,
	"v0.0.4/02/keyword_type_as_fn_name.chi":             true,
	"v0.0.4/02/keyword_type_as_loop_var.chi":            true,
	"v0.0.4/02/keyword_union_as_payload.chi":            true,
	"v0.0.4/02/keyword_union_as_struct_name.chi":        true,
	"v0.0.4/03/arena_in_expr.chi":                       true,
	"v0.0.4/03/arena_top_level.chi":                     true,
	"v0.0.4/03/block_open_same_line_unary_minus.chi":    true,
	"v0.0.4/03/defer_assignment.chi":                    true,
	"v0.0.4/03/defer_block.chi":                         true,
	"v0.0.4/03/defer_question.chi":                      true,
	"v0.0.4/03/distinct_inside_function.chi":            true,
	"v0.0.4/03/distinct_without_equals.chi":             true,
	"v0.0.4/03/eof_unclosed_paren.chi":                  true,
	"v0.0.4/03/extern_inside_function.chi":              true,
	"v0.0.4/03/extern_with_body.chi":                    true,
	"v0.0.4/03/for_range_nl_before_dots.chi":            true,
	"v0.0.4/03/if_cond_nl_before_and.chi":               true,
	"v0.0.4/03/incomplete_expr_before_brace.chi":        true,
	"v0.0.4/03/index_call_rejected.chi":                 true,
	"v0.0.4/03/match_arm_empty_payload.chi":             true,
	"v0.0.4/03/match_arm_literal_pattern.chi":           true,
	"v0.0.4/03/match_arm_literal_payload.chi":           true,
	"v0.0.4/03/match_arm_nested_pattern.chi":            true,
	"v0.0.4/03/match_arm_two_payloads.chi":              true,
	"v0.0.4/03/missing_block_non_stmt_start.chi":        true,
	"v0.0.4/03/mut_arg_missing_expr.chi":                true,
	"v0.0.4/03/precedence_comparison_rhs_not.chi":       true,
	"v0.0.4/03/question_alone.chi":                      true,
	"v0.0.4/03/question_index_after.chi":                true,
	"v0.0.4/03/question_twice.chi":                      true,
	"v0.0.4/03/type_brackets_option_empty.chi":          true,
	"v0.0.4/03/type_brackets_option_trailing_comma.chi": true,
	"v0.0.4/03/type_brackets_option_two_types.chi":      true,
	"v0.0.4/03/type_brackets_result_empty.chi":          true,
	"v0.0.4/03/type_brackets_result_missing_second.chi": true,
	"v0.0.4/03/type_brackets_result_one_type.chi":       true,
	"v0.0.4/03/type_brackets_result_three_types.chi":    true,
	"v0.0.4/03/type_brackets_result_trailing_comma.chi": true,
	"v0.0.4/03/type_non_list_brackets.chi":              true,
	"v0.0.4/03/union_case_empty_parens.chi":             true,
	"v0.0.4/03/union_case_two_payload_types.chi":        true,
	"v0.0.4/03/union_inside_function.chi":               true,

	// E2006: layout errors without a 13.5 trigger
	"v0.0.4/03/block_close_same_line_as_stmt.chi":         true,
	"v0.0.4/03/match_arm_close_brace_after_statement.chi": true,
	"v0.0.4/03/match_arm_comma.chi":                       true,
	"v0.0.4/03/match_close_brace_after_arm.chi":           true,
	"v0.0.4/03/match_first_arm_after_brace.chi":           true,
	"v0.0.4/03/match_text_after_close_brace.chi":          true,
	"v0.0.4/03/match_two_arms_one_line.chi":               true,
	"v0.0.4/03/struct_field_same_line_as_brace.chi":       true,
	"v0.0.4/03/token_after_closing_brace.chi":             true,
	"v0.0.4/03/two_stmts_same_line.chi":                   true,
	"v0.0.4/03/union_case_trailing_comma.chi":             true,
	"v0.0.4/03/union_close_brace_after_case.chi":          true,
	"v0.0.4/03/union_first_case_after_brace.chi":          true,
	"v0.0.4/03/union_text_after_close_brace.chi":          true,
	"v0.0.4/03/union_two_cases_one_line.chi":              true,

	// E4001: integer literal where a non-float type is expected
	"v0.0.4/05/handle_eq_int_e4001.chi":                       true,
	"v0.0.4/05/ok_or_error_literal_e4001.chi":                 true,
	"v0.0.4/05/ok_or_first_not_option_e4001.chi":              true,
	"v0.0.4/05/option_expected_got_int_e4001.chi":             true,
	"v0.0.4/06/literal_non_numeric_partner_left.chi":          true,
	"v0.0.4/06/literal_non_numeric_partner_right.chi":         true,
	"v0.0.4/06/required_expected_select_literals.chi":         true,
	"v0.0.4/07/assign_compound_pair_bool_int.chi":             true,
	"v0.0.4/10/assert_non_bool_int.chi":                       true,
	"v0.0.4/10/get_wrong_handle_e4001.chi":                    true,
	"v0.0.4/10/insert_wrong_value_e4001.chi":                  true,
	"v0.0.4/10/remove_wrong_handle_e4001.chi":                 true,
	"v0.0.4/10/select_non_bool_cond.chi":                      true,
	"v0.0.4/10/set_wrong_handle_e4001.chi":                    true,
	"v0.0.4/10/set_wrong_value_e4001.chi":                     true,
	"v0.0.4/17/only_following_errors_constant_first.chi:3:14": true,

	// E4020: non-extern, non-view/managed-param-without-mode, non-view/managed-return
	"v0.0.4/05/type_pos_field_list.chi":          true,
	"v0.0.4/05/type_pos_field_str.chi":           true,
	"v0.0.4/05/type_pos_option_arena.chi":        true,
	"v0.0.4/05/type_pos_option_list.chi":         true,
	"v0.0.4/05/type_pos_option_slice.chi":        true,
	"v0.0.4/05/type_pos_option_str.chi":          true,
	"v0.0.4/05/type_pos_param_arena_no_mode.chi": true,
	"v0.0.4/05/type_pos_param_mut_str.chi":       true,
	"v0.0.4/05/type_pos_param_ref_arena.chi":     true,
	"v0.0.4/05/type_pos_result_err_arena.chi":    true,
	"v0.0.4/05/type_pos_result_err_slice.chi":    true,
	"v0.0.4/05/type_pos_result_ok_list.chi":      true,
	"v0.0.4/05/type_pos_result_ok_str.chi":       true,
	"v0.0.4/05/type_pos_union_payload_arena.chi": true,
	"v0.0.4/05/type_pos_union_payload_list.chi":  true,
	"v0.0.4/05/type_pos_union_payload_slice.chi": true,
	"v0.0.4/05/type_pos_union_payload_str.chi":   true,

	// E4024: pattern errors other than missing union name
	"v0.0.4/07/match_e4024_not_checked_for_payload_name_e4024.chi": true,
	"v0.0.4/07/match_lowercase_name_pattern_e4024.chi":             true,
	"v0.0.4/07/match_option_pattern_on_result_e4024.chi":           true,
	"v0.0.4/07/match_option_pattern_on_union_e4024.chi":            true,
	"v0.0.4/07/match_other_union_pattern_e4024.chi":                true,
	"v0.0.4/07/match_qualified_option_pattern_e4024.chi":           true,
	"v0.0.4/07/match_qualified_result_pattern_e4024.chi":           true,
	"v0.0.4/07/match_result_pattern_on_option_e4024.chi":           true,
	"v0.0.4/07/match_struct_name_pattern_e4024.chi":                true,
	"v0.0.4/07/match_undeclared_union_pattern_e4024.chi":           true,
	"v0.0.4/07/match_union_pattern_on_option_e4024.chi":            true,
	"v0.0.4/07/match_wrong_pattern_in_loop_e4024.chi":              true,
}

func helpDiagKey(relPath string, want expectedError) string {
	return fmt.Sprintf("%s:%d:%d", relPath, want.line, want.column)
}

func checkHelpDuePathsExist(paths map[string]bool) error {
	var missing []string
	for k := range paths {
		p := k
		if idx := strings.IndexByte(p, ':'); idx >= 0 {
			p = p[:idx]
		}
		if _, err := os.Stat(filepath.FromSlash(p)); err != nil {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("helpDueEntries lists missing program(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

// lineTextAt returns the 1-based line from src (without trailing \r\n) and the
// slice of that line starting at 1-based byte column col.
func lineTextAt(src []byte, line, col int) (string, string, bool) {
	if line < 1 || col < 1 {
		return "", "", false
	}
	cur := 1
	start := 0
	for cur < line {
		nl := bytes.IndexByte(src[start:], '\n')
		if nl < 0 {
			return "", "", false
		}
		start += nl + 1
		cur++
	}
	end := bytes.IndexByte(src[start:], '\n')
	var rawLine []byte
	if end < 0 {
		rawLine = src[start:]
	} else {
		rawLine = src[start : start+end]
	}
	rawLine = bytes.TrimSuffix(rawLine, []byte{'\r'})
	if col-1 > len(rawLine) {
		return string(rawLine), "", false
	}
	return string(rawLine), string(rawLine[col-1:]), true
}

func leadingIdent(s string) string {
	i := 0
	for i < len(s) && ((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
		i++
	}
	return s[:i]
}

// startsWithIntLiteral reports whether s begins with a Chidoli integer literal
// (optionally with a folded leading '-' and spaces), and not a float literal.
// A '-' followed only by spaces, a comment, or end of line also returns true
// because the operand on the next line may be an integer literal.
func startsWithIntLiteral(s string) bool {
	if strings.HasPrefix(s, "-") {
		s = strings.TrimLeft(s[1:], " \t")
		if s == "" || strings.HasPrefix(s, "//") {
			return true
		}
	}
	if len(s) == 0 || s[0] < '0' || s[0] > '9' {
		return false
	}
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X' || s[1] == 'b' || s[1] == 'B' || s[1] == 'o' || s[1] == 'O') {
		return true
	}
	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
		i++
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		return false
	}
	if i < len(s) && s[i] == '.' && !(i+1 < len(s) && s[i+1] == '.') {
		return false
	}
	return true
}

// classifyHelp determines whether a single expected compile-error diagnostic
// requires a help line (13.5). For codes in helpPartialCodes, every diagnostic
// must be classified either by an explicit entry in helpDueEntries /
// helpNotDueEntries or by an exact rule on the source text. For programs with
// more than one error, explicit entries must use the path:line:column form.
func classifyHelp(relPath string, src []byte, want expectedError, multiErr bool) helpStatus {
	return classifyHelpWithMaps(relPath, src, want, multiErr, helpDueEntries, helpNotDueEntries)
}

func classifyHelpWithMaps(relPath string, src []byte, want expectedError, multiErr bool, due, notDue map[string]bool) helpStatus {
	if helpAlwaysDue[want.code] {
		return helpDue
	}
	if !helpPartialCodes[want.code] {
		return helpNotDue
	}
	if relPath != "" {
		relPath = filepath.ToSlash(relPath)
		dk := helpDiagKey(relPath, want)
		if due[dk] {
			return helpDue
		}
		if notDue[dk] {
			return helpNotDue
		}
		if !multiErr {
			if due[relPath] {
				return helpDue
			}
			if notDue[relPath] {
				return helpNotDue
			}
		}
	}
	if src == nil {
		return helpUnclassified
	}
	lineText, rest, ok := lineTextAt(src, want.line, want.column)
	if !ok {
		return helpUnclassified
	}
	switch want.code {
	case "E1003":
		for _, p := range []string{"&&", "||", "!", "++", "--", ":=", "..=", "?.", "??", "&", "'"} {
			if strings.HasPrefix(rest, p) {
				return helpDue
			}
		}
		for _, p := range []string{"@", "\\", "`", "$", "#"} {
			if strings.HasPrefix(rest, p) {
				return helpNotDue
			}
		}
	case "E1004":
		switch leadingIdent(rest) {
		case "while", "loop", "do", "const", "static":
			return helpDue
		case "":
			return helpUnclassified
		default:
			return helpNotDue
		}
	case "E1008":
		if strings.HasPrefix(rest, "\\") {
			return helpDue
		}
		if strings.HasPrefix(rest, "\"") {
			return helpNotDue
		}
	case "E4001":
		if !startsWithIntLiteral(rest) && !bytes.Contains(src, []byte("is_utf8")) && !bytes.Contains(src, []byte("copy_string")) {
			return helpNotDue
		}
	case "E4020":
		trimmed := strings.TrimSpace(lineText)
		if strings.HasPrefix(trimmed, "extern ") {
			return helpDue
		}
		if strings.HasPrefix(trimmed, "type ") || strings.HasPrefix(trimmed, "let ") || strings.HasPrefix(trimmed, "var ") {
			return helpNotDue
		}
	}
	return helpUnclassified
}

// parseSpec135Codes extracts the error codes listed in the 13.5 table of
// 13-diagnostics.md.
func parseSpec135Codes(md []byte) (map[string]bool, error) {
	lines := strings.Split(string(md), "\n")
	in135 := false
	inTable := false
	codes := make(map[string]bool)
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if !in135 {
			if strings.HasPrefix(line, "**13.5**") {
				in135 = true
			}
			continue
		}
		if !inTable {
			if strings.HasPrefix(line, "| Trigger | Code | Help |") {
				inTable = true
			}
			continue
		}
		if !strings.HasPrefix(line, "|") {
			break
		}
		if strings.HasPrefix(line, "| ---") {
			continue
		}
		cols := splitMarkdownRow(line)
		if len(cols) < 2 {
			return nil, fmt.Errorf("malformed 13.5 table row: %q", line)
		}
		code := strings.TrimSpace(cols[1])
		if len(code) != 5 || code[0] != 'E' {
			return nil, fmt.Errorf("unexpected error code %q in 13.5 table row %q", code, line)
		}
		codes[code] = true
	}
	if !inTable || len(codes) == 0 {
		return nil, fmt.Errorf("13.5 table not found or empty")
	}
	return codes, nil
}

// splitMarkdownRow splits a markdown table row "| a | b | c |" into its cells,
// keeping escaped pipes ("\|") inside a cell.
func splitMarkdownRow(line string) []string {
	s := strings.TrimPrefix(line, "|")
	s = strings.TrimSuffix(s, "|")
	var cols []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '|' {
			cols = append(cols, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cols = append(cols, cur.String())
	return cols
}

func checkHelpCodeSets(specCodes, alwaysDue, partial map[string]bool) error {
	var errs []string
	for c := range alwaysDue {
		if partial[c] {
			errs = append(errs, fmt.Sprintf("%s is in both helpAlwaysDue and helpPartialCodes", c))
		}
		if !specCodes[c] {
			errs = append(errs, fmt.Sprintf("%s in helpAlwaysDue is not in 13.5", c))
		}
	}
	for c := range partial {
		if !specCodes[c] {
			errs = append(errs, fmt.Sprintf("%s in helpPartialCodes is not in 13.5", c))
		}
	}
	for c := range specCodes {
		if !alwaysDue[c] && !partial[c] {
			errs = append(errs, fmt.Sprintf("%s in 13.5 is in neither helpAlwaysDue nor helpPartialCodes", c))
		}
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return fmt.Errorf("helpAlwaysDue and helpPartialCodes must follow the table of 13.5: %s", strings.Join(errs, "; "))
	}
	return nil
}

// TestHelpClassificationComplete checks that every compile-error diagnostic in
// testVersions whose code has a trigger in 13.5 is classified as due or not
// due, that every entry in helpDueEntries and helpNotDueEntries matches a real
// diagnostic without overlap (requiring path:line:column for multi-error
// programs), and that helpAlwaysDue and helpPartialCodes match the 13.5 table.
func TestHelpClassificationComplete(t *testing.T) {
	t.Parallel()
	specPath := filepath.Join("..", "spec", currentVersion().dir, "13-diagnostics.md")
	specRaw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("reading %s: %v", specPath, err)
	}
	specCodes, err := parseSpec135Codes(specRaw)
	if err != nil {
		t.Fatalf("parsing %s: %v", specPath, err)
	}
	if err := checkHelpCodeSets(specCodes, helpAlwaysDue, helpPartialCodes); err != nil {
		t.Error(err)
	}

	paths, err := discoverTests(testVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	for k := range helpDueEntries {
		if helpNotDueEntries[k] {
			t.Errorf("entry %q is in both helpDueEntries and helpNotDueEntries", k)
		}
	}
	usedDue := make(map[string]bool)
	usedNotDue := make(map[string]bool)
	var unclassified []string

	for _, relPath := range paths {
		raw, err := os.ReadFile(filepath.FromSlash(relPath))
		if err != nil {
			t.Fatalf("reading %s: %v", relPath, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
		}
		if hdr.kind != expectCompileError {
			continue
		}
		errs := hdr.errors
		if len(errs) == 0 && hdr.code != "" {
			errs = []expectedError{{code: hdr.code, line: hdr.line, column: hdr.column}}
		}
		multi := len(errs) > 1
		if multi {
			if helpDueEntries[relPath] {
				t.Errorf("helpDueEntries uses bare path %q for multi-error program; use path:line:column", relPath)
			}
			if helpNotDueEntries[relPath] {
				t.Errorf("helpNotDueEntries uses bare path %q for multi-error program; use path:line:column", relPath)
			}
		}
		for _, want := range errs {
			if !helpAlwaysDue[want.code] && !helpPartialCodes[want.code] {
				continue
			}
			dk := helpDiagKey(relPath, want)
			if helpDueEntries[dk] {
				usedDue[dk] = true
			} else if !multi && helpDueEntries[relPath] {
				usedDue[relPath] = true
			}
			if helpNotDueEntries[dk] {
				usedNotDue[dk] = true
			} else if !multi && helpNotDueEntries[relPath] {
				usedNotDue[relPath] = true
			}
			if classifyHelp(relPath, raw, want, multi) == helpUnclassified {
				unclassified = append(unclassified, fmt.Sprintf("%s (%s)", dk, want.code))
			}
		}
	}

	if len(unclassified) > 0 {
		sort.Strings(unclassified)
		t.Errorf("unclassified diagnostics for 13.5 codes:\n  %s", strings.Join(unclassified, "\n  "))
	}
	for k := range helpDueEntries {
		if !usedDue[k] {
			t.Errorf("helpDueEntries contains unused or missing entry: %s", k)
		}
	}
	for k := range helpNotDueEntries {
		if !usedNotDue[k] {
			t.Errorf("helpNotDueEntries contains unused or missing entry: %s", k)
		}
	}
}

func TestClassifyHelpEdgeCases(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		src  string
		want expectedError
		got  helpStatus
	}{
		{"folded_minus_space", "fn main() {\n    let x: f32 = - 1\n}\n", expectedError{code: "E4001", line: 2, column: 18}, helpUnclassified},
		{"folded_minus_newline", "fn main() {\n    let x: f32 = -\n        1\n}\n", expectedError{code: "E4001", line: 2, column: 18}, helpUnclassified},
		{"int_before_range", "fn main() {\n    for i in 1..n {}\n}\n", expectedError{code: "E4001", line: 2, column: 14}, helpUnclassified},
		{"float_literal", "fn main() {\n    let x: i32 = 1.0\n}\n", expectedError{code: "E4001", line: 2, column: 18}, helpNotDue},
		{"neg_float_with_space", "fn main() {\n    let x: i32 = - 1.0\n}\n", expectedError{code: "E4001", line: 2, column: 18}, helpNotDue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := classifyHelp("", []byte(tc.src), tc.want, false); got != tc.got {
				t.Fatalf("classifyHelp = %v, want %v", got, tc.got)
			}
		})
	}

	t.Run("multi_error_ignores_bare_path", func(t *testing.T) {
		t.Parallel()
		const p = "v0.0.4/17/fake_multi.chi"
		src := []byte("fn main() {\n    let x: f32 = 1\n    let y: f32 = 2\n}\n")
		e1 := expectedError{code: "E4001", line: 2, column: 18}
		e2 := expectedError{code: "E4001", line: 3, column: 18}
		bareDue := map[string]bool{p: true}
		if got := classifyHelpWithMaps(p, src, e1, true, bareDue, nil); got != helpUnclassified {
			t.Fatalf("multi-error with bare path in due = %v, want helpUnclassified", got)
		}
		if got := classifyHelpWithMaps(p, src, e1, false, bareDue, nil); got != helpDue {
			t.Fatalf("single-error with bare path in due = %v, want helpDue", got)
		}
		exactDue := map[string]bool{helpDiagKey(p, e1): true}
		if got := classifyHelpWithMaps(p, src, e1, true, exactDue, nil); got != helpDue {
			t.Fatalf("multi-error with exact key on e1 = %v, want helpDue", got)
		}
		if got := classifyHelpWithMaps(p, src, e2, true, exactDue, nil); got != helpUnclassified {
			t.Fatalf("multi-error with exact key on e2 = %v, want helpUnclassified", got)
		}
	})

	t.Run("spec_13_5_code_sets", func(t *testing.T) {
		t.Parallel()
		spec := map[string]bool{"E1003": true, "E1005": true}
		if err := checkHelpCodeSets(spec, map[string]bool{"E1005": true}, map[string]bool{"E1003": true}); err != nil {
			t.Fatalf("matching sets failed: %v", err)
		}
		checkErrSubstr(t, checkHelpCodeSets(spec, map[string]bool{"E1005": true}, map[string]bool{}), "E1003 in 13.5 is in neither")
		checkErrSubstr(t, checkHelpCodeSets(spec, map[string]bool{"E1005": true, "E9999": true}, map[string]bool{"E1003": true}), "E9999 in helpAlwaysDue is not in 13.5")
		checkErrSubstr(t, checkHelpCodeSets(spec, map[string]bool{"E1005": true, "E1003": true}, map[string]bool{"E1003": true}), "E1003 is in both")
	})
}

// TestHelpDueMissingFails checks that omitting a required help line fails
// checkCompileErrorDiagnosticsForPath for one program of each trigger in 13.5,
// and that multi-error programs tie the requirement to the single diagnostic.
func TestHelpDueMissingFails(t *testing.T) {
	t.Parallel()
	cases := []struct {
		trigger string
		path    string
		diagIdx int // 0-based index of the due diagnostic in hdr.errors
	}{
		// E2002
		{"method_syntax", "v0.0.4/03/method_call_rejected.chi", 0},
		{"a_len_call", "v0.0.4/03/array_len_call_rejected.chi", 0},
		// E1003
		{"and_and", "v0.0.4/02/disallowed_and_and.chi", 0},
		{"inc_dec", "v0.0.4/02/disallowed_inc.chi", 0},
		{"walrus", "v0.0.4/02/disallowed_walrus.chi", 0},
		{"inclusive_range", "v0.0.4/02/disallowed_inclusive_range.chi", 0},
		{"question_dot", "v0.0.4/02/op_question_dot_e1003.chi", 0},
		{"question_question", "v0.0.4/02/op_question_question_e1003.chi", 0},
		{"unary_amp", "v0.0.4/02/disallowed_unary_amp.chi", 0},
		{"single_quote", "v0.0.4/02/disallowed_single_quote.chi", 0},
		// E2001
		{"ternary", "v0.0.4/03/disallowed_ternary.chi", 0},
		{"type_without_distinct", "v0.0.4/03/distinct_without_distinct.chi", 0},
		{"extern_without_string", "v0.0.4/03/extern_without_name.chi", 0},
		{"match_arm_else", "v0.0.4/03/match_arm_else.chi", 0},
		{"type_without_brackets", "v0.0.4/03/type_brackets_option_param_missing.chi", 0},
		{"arena_without_capacity", "v0.0.4/03/arena_missing_capacity.chi", 0},
		{"fn_colon_return", "v0.0.4/03/fn_colon_return_type.chi", 0},
		{"for_in_without_range", "v0.0.4/03/for_in_without_range.chi", 0},
		{"slice_range_index", "v0.0.4/03/slice_range_index.chi", 0},
		// E4026, E4028, E4024
		{"missing_match_arm", "v0.0.4/07/match_missing_arm_e4026.chi", 0},
		{"question_wrong_result", "v0.0.4/07/question_in_main_e4028.chi", 0},
		{"pattern_without_union", "v0.0.4/07/match_pattern_without_union_e4024.chi", 0},
		// E4001
		{"is_utf8_str", "v0.0.4/10/is_utf8_str_arg.chi", 0},
		{"int_literal_for_float", "v0.0.4/05/union_payload_int_for_float_e4001.chi", 0},
		// E1008, E1005, E1006, E1004
		{"invalid_escape", "v0.0.4/02/string_invalid_escape.chi", 0},
		{"semicolon", "v0.0.4/02/semicolon_rejected.chi", 0},
		{"block_comment", "v0.0.4/02/block_comment.chi", 0},
		{"while_loop_do", "v0.0.4/02/reserved_while.chi", 0},
		{"const_static", "v0.0.4/02/reserved_const.chi", 0},
		// E2010
		{"let_mut", "v0.0.4/03/mode_let_mut.chi", 0},
		{"ref_arg", "v0.0.4/03/mode_ref_arg.chi", 0},
		{"mode_before_param", "v0.0.4/03/mode_before_parameter_name.chi", 0},
		{"extern_param_mode", "v0.0.4/03/extern_param_mut.chi", 0},
		{"mode_elsewhere", "v0.0.4/03/mode_ref_return_type.chi", 0},
		// E2006
		{"struct_field_comma", "v0.0.4/03/struct_field_trailing_comma.chi", 0},
		{"stmt_on_brace_line", "v0.0.4/03/block_stmt_same_line_as_brace.chi", 0},
		{"brace_own_line", "v0.0.4/03/match_arm_brace_own_line.chi", 0},
		// E2003, E2007, E2008, E2009
		{"else_own_line", "v0.0.4/02/newline_else_own_line.chi", 0},
		{"line_starts_with_op", "v0.0.4/02/newline_leading_plus.chi", 0},
		{"line_starts_with_question", "v0.0.4/02/op_question_at_line_start_e2007.chi", 0},
		{"nl_in_list", "v0.0.4/03/case_value_multiline_no_final_comma.chi", 0},
		{"expr_stmt", "v0.0.4/03/expr_stmt_implicit_return.chi", 0},
		{"if_expr", "v0.0.4/03/if_expr_in_let.chi", 0},
		// E3003, E3004
		{"bad_snake_case", "v0.0.4/04/naming_fn_camel_case.chi", 0},
		{"bad_pascal_case", "v0.0.4/04/naming_struct_snake_case.chi", 0},
		// E6001, E6003
		{"implicit_copy", "v0.0.4/05/explicit_copy_argument_e6001.chi", 0},
		{"copy_view", "v0.0.4/09/view_e6003_copy_slice.chi", 0},
		{"copy_arena", "v0.0.4/09/arena_e6003_as_value.chi", 0},
		{"copy_pool", "v0.0.4/09/pool_copy_e6003.chi", 0},
		// E4020
		{"extern_non_primitive", "v0.0.4/05/type_pos_extern_param_array.chi", 0},
		{"view_param_no_mode", "v0.0.4/05/type_pos_param_slice_no_mode.chi", 0},
		{"return_str", "v0.0.4/05/type_pos_return_str.chi", 0},
		{"return_view_or_managed", "v0.0.4/05/type_pos_return_pool.chi", 0},
		// E4021, E5009, E4022
		{"missing_mut_arg", "v0.0.4/06/mode_e4021_missing_user_fn.chi", 0},
		{"extra_mut_arg", "v0.0.4/06/mode_e4021_extra_value_param.chi", 0},
		{"overlapping_mut", "v0.0.4/08/borrow_e5009_binary_rhs.chi", 0},
		{"view_or_managed_no_init", "v0.0.4/07/decl_e4022_slice_no_init.chi", 0},
		{"str_no_init", "v0.0.4/07/decl_e4022_str_no_init.chi", 0},
		// Multi-error program: due diagnostic tied to single entry
		{"multi_error_extern_non_primitive", "v0.0.4/17/no_primitive_type_still_checked.chi", 2},
	}

	buildStderr := func(baseName string, hdr testHeader, skipHelpIdx int) string {
		var b strings.Builder
		for i, e := range hdr.errors {
			fmt.Fprintf(&b, "error[%s] %s:%d:%d: msg\n", e.code, baseName, e.line, e.column)
			if i != skipHelpIdx {
				b.WriteString("help: fix it\n")
			}
		}
		if hdr.moreErrors > 0 {
			fmt.Fprintf(&b, "more errors: %d\n", hdr.moreErrors)
		}
		return b.String()
	}

	for _, tc := range cases {
		t.Run(tc.trigger, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.FromSlash(tc.path))
			if err != nil {
				t.Fatalf("reading %s: %v", tc.path, err)
			}
			hdr, issues := parseTestHeader(raw)
			if len(issues) > 0 {
				t.Fatalf("%s:%d: %s", tc.path, issues[0].line, issues[0].msg)
			}
			base := filepath.Base(tc.path)
			withHelp := buildStderr(base, hdr, -1)
			if err := checkCompileErrorDiagnosticsForPath(withHelp, base, tc.path, hdr); err != nil {
				t.Fatalf("with help line failed: %v", err)
			}
			withoutHelp := buildStderr(base, hdr, tc.diagIdx)
			err = checkCompileErrorDiagnosticsForPath(withoutHelp, base, tc.path, hdr)
			if err == nil {
				t.Fatalf("omitting required help line for %s (diag %d) unexpectedly passed", tc.path, tc.diagIdx)
			}
			if !strings.Contains(err.Error(), "missing required help line") {
				t.Fatalf("unexpected error when omitting help line for %s: %v", tc.path, err)
			}
		})
	}

	// Verify multi-error program allows omitting help on its non-due E4020 (index 1: type Boxed = distinct Box).
	t.Run("multi_error_non_due_allows_no_help", func(t *testing.T) {
		t.Parallel()
		const p = "v0.0.4/17/no_primitive_type_still_checked.chi"
		raw, err := os.ReadFile(filepath.FromSlash(p))
		if err != nil {
			t.Fatal(err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", p, issues[0].line, issues[0].msg)
		}
		base := filepath.Base(p)
		stderr := buildStderr(base, hdr, 1) // omit help on line 10 (distinct Box)
		if err := checkCompileErrorDiagnosticsForPath(stderr, base, p, hdr); err != nil {
			t.Fatalf("omitting help on non-due diagnostic failed: %v", err)
		}
	})
}
