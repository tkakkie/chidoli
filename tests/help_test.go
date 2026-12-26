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

// helpAlwaysDue lists the codes of which every trigger has a row in 13.5,
// 21.7, 22.7, 23.13, 24.10, 25.7, 26.8, 27.7, 28.7, 29.6 or 31.4.
var helpAlwaysDue = map[string]bool{
	"E1005": true, "E1006": true, "E1009": true,
	"E2002": true, "E2003": true, "E2007": true, "E2008": true, "E2009": true, "E2010": true,
	"E3003": true, "E3004": true, "E3008": true, "E3010": true, "E3011": true,
	"E4021": true, "E4026": true, "E4028": true,
	"E5009": true, "E5012": true, "E5014": true, "E5015": true, "E5016": true, "E5018": true,
	"E6001": true, "E6003": true, "E6004": true, "E6005": true, "E6006": true,
}

// helpPartialCodes lists the codes for which the help tables have one or more
// triggers, but not every error with that code requires a help line.
var helpPartialCodes = map[string]bool{
	"E1001": true, "E1003": true, "E1004": true, "E1008": true,
	"E2001": true, "E2006": true,
	"E3005": true,
	"E4001": true, "E4002": true, "E4003": true, "E4005": true, "E4009": true, "E4020": true, "E4022": true, "E4024": true,
	"E5008": true, "E5011": true,
}

// helpDueEntries lists diagnostics (by "path" for single-error programs, or
// "path:line:col" for multi-error programs) whose code is in helpPartialCodes
// and whose trigger is a row of 13.5, where an exact source-text rule is not
// used instead. Grouped by trigger. Paths without a version prefix apply to
// every version in suiteVersions; version-prefixed paths override them for one.
var helpDueEntries = map[string]bool{
	// E1001: non-ASCII character (other than BOM) in a closed byte literal (31.4)
	"31/char_and_non_ascii_e1001.chi":         true,
	"31/closed_non_ascii_e1001.chi":           true,
	"31/wrong_escape_and_non_ascii_e1001.chi": true,
	// E4005: a column that is no whole argument for a slice (21.7)
	"21/column_arg_generic_mut_t_e4005.chi":       true,
	"21/column_arg_generic_ref_t_e4005.chi":       true,
	"21/column_arg_param_array_e4005.chi":         true,
	"21/column_arg_param_by_val_e4005.chi":        true,
	"21/column_arg_param_list_e4005.chi":          true,
	"21/column_arg_param_mut_imm_root_e4005.chi":  true,
	"21/column_arg_param_soa_slice_e4005.chi":     true,
	"21/column_arg_param_value_mut_e4005.chi":     true,
	"21/column_arg_param_value_ref_e4005.chi":     true,
	"21/column_arg_slice_arena_value_e4005.chi":   true,
	"21/column_arg_slice_param_value_e4005.chi":   true,
	"21/column_arg_use_compound_assign_e4005.chi": true,
	"21/column_arg_use_copy_e4005.chi":            true,
	"21/column_arg_use_dot_len_e4005.chi":         true,
	"21/column_arg_use_dot_len_mut_e4005.chi":     true,
	"21/column_arg_use_dot_len_target_e4005.chi":  true,
	"21/column_arg_use_index_mut_arg_e4005.chi":   true,
	"21/column_arg_use_index_target_e4005.chi":    true,
	"21/column_arg_use_index_val_e4005.chi":       true,
	"21/column_arg_use_let_e4005.chi":             true,
	"21/column_arg_use_match_e4005.chi":           true,
	"21/column_arg_use_nested_field_e4005.chi":    true,
	"21/column_arg_use_paren_index_e4005.chi":     true,
	"21/column_arg_use_paren_len_e4005.chi":       true,
	"21/column_arg_use_print_e4005.chi":           true,
	"21/column_arg_use_return_e4005.chi":          true,
	"21/column_arg_use_target_e4005.chi":          true,
	// E4001: ps.len where the elements have a field len (21.7)
	"21/column_arg_field_len_ref_e4001.chi": true,
	// E2001: a token after the mark on its line (29.6)
	"29/place_same_line_extern_e2001.chi": true,
	"29/place_same_line_fn_e2001.chi":     true,
	"29/place_same_line_pub_fn_e2001.chi": true,
	// E2001: fn f(): T, in another module than an E3008 (13.5)
	"23/phase3_in_module_hides_missing_e2001/main.chi": true,

	// E2001: `import` followed by anything but a name, or a name followed by ., , or a name (23.13)
	"23/import_as_e2001/main.chi":     true,
	"23/import_comma_e2001/main.chi":  true,
	"23/import_dotted_e2001/main.chi": true,
	"23/import_string_e2001/main.chi": true,
	// E2001: import after another declaration (23.13)
	"23/import_after_decl_e2001/main.chi": true,
	// E2001: fn f(): T, in another module (13.5)
	"23/order_phase3_bfs_b_before_c_e2001/main.chi":  true,
	"23/order_phase3_bfs_b_before_c_e2001/c.chi:1:7": true,
	"23/order_phase3_first_module_e2001/main.chi":    true,
	"23/order_phase3_first_module_e2001/b.chi:1:7":   true,
	"23/order_phase3_first_module_e2001/c.chi:1:7":   true,

	"03/soa_type_ident_e2001.chi":                  true,
	"03/soa_type_list_e2001.chi":                   true,
	"03/soa_type_pool_e2001.chi":                   true,
	"22/vec4_call_e3005.chi":                       true,
	"22/vec2_mul_int_lit_e4001.chi":                true,
	"22/vec2_float_lit_div_expected_f32_e4002.chi": true,
	"22/vec2_scalar_div_vec2_e4002.chi":            true,
	"21/soa_element_primitive_e4020.chi":           true,
	"21/soa_element_view_e4020.chi":                true,
	"22/swizzle_field_assign_target_e5008.chi":     true,
	"22/vec_swizzle_soa_assign_e5008.chi":          true,
	"21/soa_slice_escape_param_no_mode_e4020.chi":  true,
	// E4005: ps.f as a value (21.7, 21.10)
	"21/soa_column_whole_access_e4005.chi": true,
	// E2001: operand right after ? (c ? a : b)
	"03/disallowed_ternary.chi":                                true,
	"03/question_identifier_same_line_else_if_e2001.chi":       true,
	"03/question_identifier_same_line_for_condition_e2001.chi": true,
	"03/question_identifier_same_line_for_range_e2001.chi":     true,
	"03/question_identifier_same_line_if_e2001.chi":            true,
	"03/question_identifier_same_line_match_e2001.chi":         true,
	"03/question_ternary_literals.chi":                         true,
	"03/question_ternary_names.chi":                            true,
	// E2001: type without distinct
	"03/distinct_without_distinct.chi": true,
	"17/syntax_error_alone.chi":        true,
	// E2001: extern without a string
	"03/extern_name_not_string.chi": true,
	"03/extern_without_name.chi":    true,
	// E2001: else where an arm is expected
	"03/match_arm_else.chi": true,
	// E2001: List, Option, Result, Pool or Handle without [ in a type
	"03/handle_type_missing_brackets.chi":        true,
	"03/list_type_angle_brackets.chi":            true,
	"03/list_type_missing_brackets.chi":          true,
	"03/option_type_missing_brackets.chi":        true,
	"03/pool_type_missing_brackets.chi":          true,
	"03/result_type_missing_brackets.chi":        true,
	"03/type_brackets_option_angle.chi":          true,
	"03/type_brackets_option_field_missing.chi":  true,
	"03/type_brackets_option_nested_missing.chi": true,
	"03/type_brackets_option_param_missing.chi":  true,
	"03/type_brackets_result_angle.chi":          true,
	"03/type_brackets_result_return_missing.chi": true,
	// E2001: arena name {
	"03/arena_missing_capacity.chi": true,
	// E2001: fn f(): T
	"03/fn_colon_return_type.chi": true,
	// E2001: for x in a with no ..
	"03/for_in_without_range.chi": true,
	// E2001: .. inside an index (a[1..3])
	"03/slice_range_index.chi": true,
	// E2001: what is E2001 by 3.22 (21.7)
	"02/keyword_soa_as_local.chi":      true,
	"03/soa_expr_array_lit_e2001.chi":  true,
	"03/soa_struct_decl_e2001.chi":     true,
	"03/soa_type_double_soa_e2001.chi": true,
	// E2001: ( directly after ] of an index (24.10)
	"03/index_call_rejected.chi":  true,
	"24/call_type_args_e2001.chi": true,

	// E3005: Vec2(...), Vec3(...), Vec4(...) (22.7)
	"22/vec2_call_e3005.chi": true,
	"22/vec3_call_e3005.chi": true,

	// E2006: , after a struct field declaration
	"03/struct_field_trailing_comma.chi": true,
	// E2006: if x { return } (statement on same line as {)
	"03/block_stmt_same_line_as_brace.chi": true,
	"03/match_arm_body_on_brace_line.chi":  true,
	// E2006: { on its own line
	"03/arena_block_brace_own_line.chi": true,
	"03/block_brace_own_line.chi":       true,
	"03/match_arm_brace_own_line.chi":   true,
	"03/match_brace_own_line.chi":       true,
	"03/union_brace_own_line.chi":       true,

	// E4001: str as argument of is_utf8 or second argument of copy_string
	"10/copy_string_str_arg.chi": true,
	"10/is_utf8_str_arg.chi":     true,
	// E4001: integer literal where f32, f64 or distinct float is expected
	"05/distinct_float_literal_int_e4001.chi":       true,
	"05/distinct_from_int_literal_e4001.chi":        true,
	"05/union_payload_int_for_float_e4001.chi":      true,
	"06/literal_expr_mixed_default_float.chi":       true,
	"06/literal_if_mixed_no_e4003.chi":              true,
	"06/literal_int_for_float_type.chi":             true,
	"22/vec2_expected_scalar_mul_int_e4001.chi":     true,
	"24/call_open_literal_after_not_open_e4001.chi": true,
	// E4001: column array/slice vs plain array/slice/list (21.7)
	"21/soa_mismatch_array_type_e4001.chi":           true,
	"21/soa_mismatch_slice_type_e4001.chi":           true,
	"21/soa_pass_list_to_soa_slice_e4001.chi":        true,
	"21/soa_pass_plain_array_to_soa_slice_e4001.chi": true,
	"21/soa_pass_soa_array_to_plain_slice_e4001.chi": true,
	"21/soa_pass_soa_slice_to_plain_slice_e4001.chi": true,

	// E4002: two vectors of the same type for *, or a vector on the right of / (22.7)
	"17/doubtful_vec_const_error_e4002.chi:4:42": true,
	"22/vec2_bool_div_vec2_e4002.chi":            true,
	"22/vec2_const_mul_vec2_e4002.chi":           true,
	"22/vec2_div_vec2_e4002.chi":                 true,
	"22/vec2_f32_div_expected_f32_e4002.chi":     true,
	"22/vec2_mul_assign_vec2_e4002.chi":          true,
	"22/vec2_mul_vec2_e4002.chi":                 true,
	"22/vec3_mul_vec3_e4002.chi":                 true,
	"22/vec4_div_vec4_e4002.chi":                 true,
	// E4002: operator for a value whose type is a type parameter (24.10)
	"24/body_op_add_e4002.chi":        true,
	"24/body_op_and_e4002.chi":        true,
	"24/body_op_bit_and_e4002.chi":    true,
	"24/body_op_bit_not_e4002.chi":    true,
	"24/body_op_eq_e4002.chi":         true,
	"24/body_op_lt_e4002.chi":         true,
	"24/body_op_neg_e4002.chi":        true,
	"24/body_op_not_e4002.chi":        true,
	"24/body_op_shift_left_e4002.chi": true,

	// E4005: field for a value whose type is a type parameter (24.10)
	"24/body_field_e4005.chi": true,

	// E4020: view or managed parameter without a mode
	"05/type_pos_param_pool_no_mode.chi":        true,
	"05/type_pos_param_pool_struct_no_mode.chi": true,
	"05/type_pos_param_slice_no_mode.chi":       true,
	"05/type_pos_extern_param_slice.chi":        true,
	"05/type_pos_extern_param_str.chi":          true,
	// E4020: struct without a mode in an external function (27.7)
	"05/type_pos_extern_param_struct.chi": true,
	// E4020: str as result of a function
	"05/type_pos_return_str.chi":        true,
	"05/type_pos_extern_result_str.chi": true,
	// E4020: view or managed type as result of a function
	"05/type_pos_return_list.chi":          true,
	"05/type_pos_return_pool.chi":          true,
	"05/type_pos_return_pool_struct.chi":   true,
	"05/type_pos_return_slice.chi":         true,
	"21/soa_slice_escape_return_e4020.chi": true,
	// E4020: disallowed element type after soa [N] or soa [] (21.7)
	"17/doubtful_soa_column_array_e4020.chi:5:18": true,
	"21/soa_element_array_e4020.chi":              true,
	"21/soa_element_pool_struct_e4020.chi":        true,
	"21/soa_element_union_e4020.chi":              true,
	"24/soa_array_type_param_e4020.chi":           true,
	"24/soa_slice_type_param_e4020.chi":           true,
	// E4020: zeroed() or alloc_zeroed with a type parameter (24.10)
	"24/body_alloc_zeroed_array_e4020.chi":      true,
	"24/body_alloc_zeroed_option_e4020.chi":     true,
	"24/body_alloc_zeroed_pair_e4020.chi":       true,
	"24/body_alloc_zeroed_type_param_e4020.chi": true,
	"24/body_zeroed_array_e4020.chi":            true,
	"24/body_zeroed_option_e4020.chi":           true,
	"24/body_zeroed_pair_e4020.chi":             true,
	// E4020: map key type that cannot be one (25.7)
	"25/map_key_type_param_e4020.chi": true,
	"25/key_array_e4020.chi":          true,
	"25/key_f32_e4020.chi":            true,
	"25/key_option_e4020.chi":         true,
	"25/key_str_e4020.chi":            true,
	"26/resource_map_key_e4020.chi":   true,
	// E4020: map parameter without a mode (13.5)
	"25/map_param_no_mode_e4020.chi": true,
	// E2001: Map without [ in a type (25.7)
	"25/map_type_missing_brackets_e2001.chi": true,
	// E4005: .len on a map (25.7)
	"25/map_len_e4005.chi": true,
	// E5011: the map of a loop changed in its body (25.7)
	"23/map_loop_holds_rows_across_module_e5011/main.chi": true,
	"25/map_loop_clear_e5011.chi":                         true,
	"25/map_loop_defer_clear_e5011.chi":                   true,
	"25/map_loop_fn_mut_e5011.chi":                        true,
	"25/map_loop_select_keys_len_e5011.chi":               true,
	// E4020: resource alone as result of an external function (27.7)
	"27/extern_result_resource_e4020.chi": true,
	// E4020: bool, union, Option, Result or handle, at any depth, in a mut parameter of an external function (27.7)
	"27/extern_mut_bool_e4020.chi":          true,
	"27/extern_mut_array_bool_e4020.chi":    true,
	"27/extern_mut_distinct_bool_e4020.chi": true,
	"27/extern_mut_slice_bool_e4020.chi":    true,
	"27/extern_mut_result_e4020.chi":        true,
	"27/extern_mut_handle_e4020.chi":        true,
	"27/extern_mut_option_e4020.chi":        true,
	"27/extern_mut_union_e4020.chi":         true,
	// E4020: list, map, pool or arena in an external function (27.7)
	"27/extern_mut_arena_e4020.chi":    true,
	"27/extern_mut_map_e4020.chi":      true,
	"27/extern_mut_pool_e4020.chi":     true,
	"27/extern_param_arena_e4020.chi":  true,
	"27/extern_param_map_e4020.chi":    true,
	"27/extern_ref_arena_e4020.chi":    true,
	"27/extern_ref_list_e4020.chi":     true,
	"27/extern_ref_map_e4020.chi":      true,
	"27/extern_ref_pool_e4020.chi":     true,
	"27/extern_result_arena_e4020.chi": true,
	"27/extern_result_list_e4020.chi":  true,
	"27/extern_result_map_e4020.chi":   true,
	"27/extern_result_pool_e4020.chi":  true,
	"27/extern_mut_list_e4020.chi":     true,
	"27/extern_param_list_e4020.chi":   true,
	"27/extern_param_pool_e4020.chi":   true,
	// E4020: mut parameter of an external function holding bool/union/Option/Result/handle (27.7)
	"27/extern_mut_struct_bool_e4020.chi": true,
	// E4020: struct without a mode in an external function (27.7; Vec2 is a predeclared struct, 22.2)
	"27/extern_param_vec2_e4020.chi": true,
	// E4001: print for a value whose type is a type parameter (24.10)
	"24/body_print_e4001.chi": true,
	// E4020: zeroed() for a value type with a type parameter (24.10)
	"24/body_zeroed_type_param_e4020.chi": true,
	// E4020: key type that cannot be one (25.7)
	"25/key_distinct_f32_e4020.chi": true,
	"25/key_struct_e4020.chi":       true,
	// E4020: view or managed type as the result of a function (13.5)
	"25/map_as_return_type_e4020.chi": true,
	// E5011: map of a loop changed in its body (25.7)
	"25/map_loop_put_e5011.chi":    true,
	"25/map_loop_remove_e5011.chi": true,
	// E4001: column array for a slice, also of a type parameter (21.7, 24.4)
	"24/call_soa_array_for_slice_e4001.chi": true,

	// E5008: target or mut argument whose chain contains a swizzle (22.7)
	"22/swizzle_assign_target_e5008.chi":   true,
	"22/swizzle_compound_assign_e5008.chi": true,
	"22/swizzle_mut_arg_e5008.chi":         true,

	// E4024: pattern without the name of its union
	"07/match_e4024_not_checked_for_second_arm_e4024.chi": true,
	"07/match_e4024_payload_name_unknown_e4024.chi":       true,
	"07/match_e4024_suppresses_missing_arm_e4024.chi":     true,
	"07/match_pattern_without_union_e4024.chi":            true,
	"07/match_unqualified_case_without_payload_e4024.chi": true,

	// E4001: +, -, *, /, their op= or a comparison with lanes and an f32 or a number literal (28.7)
	"28/add_assign_literal_e4001.chi":      true,
	"28/add_assign_scalar_e4001.chi":       true,
	"28/div_int_literal_e4001.chi":         true,
	"28/lt_literal_e4001.chi":              true,
	"28/lt_scalar_e4001.chi":               true,
	"28/lt_scalar_left_e4001.chi":          true,
	"28/mul_literal_left_e4001.chi":        true,
	"28/mul_literal_right_e4001.chi":       true,
	"28/mul_scalar_left_e4001.chi":         true,
	"28/mul_scalar_right_e4001.chi":        true,
	"28/scalar_mul_assign_lanes_e4001.chi": true,
	// E4001: integer literal where f32 is expected (13.5)
	"28/filled_int_for_lanes_e4001.chi": true,
	// E3005: f32x8(...), boolx4(...) (28.7)
	"28/conv_bool_to_mask_e3005.chi": true,
	"28/conv_f32_to_lanes_e3005.chi": true,
	// E4009: filled or zeroed beside lanes in a comparison (28.7)
	"28/eq_zeroed_e4009.chi": true,
	"28/lt_filled_e4009.chi": true,
	// E4003, E4001, E4002: a mask as a condition or an argument of assert, or an operand of and, or, not (28.7)
	"28/mask_if_cond_e4003.chi":        true,
	"28/mask_for_cond_e4003.chi":       true,
	"28/if_lanes_comparison_e4003.chi": true,
	"28/mask_assert_e4001.chi":         true,
	"28/mask_and_boolx4_e4002.chi":     true,
	"28/mask_and_e4002.chi":            true,
	"28/mask_or_boolx8_e4002.chi":      true,
	"28/mask_or_e4002.chi":             true,
	"28/mask_not_boolx4_e4002.chi":     true,
	"28/mask_not_e4002.chi":            true,
	// E5008: target or mut argument whose chain contains the index of a lane (28.7)
	"28/lane_add_assign_e5008.chi":        true,
	"28/lane_array_elem_assign_e5008.chi": true,
	"28/lane_assign_e5008.chi":            true,
	"28/lane_assign_let_e5008.chi":        true,
	"28/lane_field_add_assign_e5008.chi":  true,
	"28/lane_field_assign_e5008.chi":      true,
	"28/lane_mut_arg_e5008.chi":           true,
	"28/mask_lane_assign_e5008.chi":       true,
	// E4002: a vector on the right of / (22.7)
	"28/lanes_div_vec4_e4002.chi": true,
	// E4020: map key type that cannot be one (25.7)
	"28/map_key_lanes_e4020.chi": true,
	"28/map_key_mask_e4020.chi":  true,
	// E4020: element type that a column type does not allow (21.7)
	"28/soa_array_lanes_e4020.chi":       true,
	"28/soa_array_mask_e4020.chi":        true,
	"28/soa_slice_param_lanes_e4020.chi": true,
}

// helpNotDueEntries lists diagnostics whose code is in helpPartialCodes and
// that are not covered by an exact source-text rule, where 13.5 does not
// require a help line. Paths without a version prefix apply to every version in
// suiteVersions; version-prefixed paths override them for one.
var helpNotDueEntries = map[string]bool{
	// E4005: no field of the element type, or no place: no row in 21.7
	"21/column_arg_non_place_e4005.chi":               true,
	"21/column_arg_non_place_unknown_field_e4005.chi": true,
	"21/column_arg_swizzle_e4005.chi":                 true,
	"21/column_arg_unknown_field_e4005.chi":           true,
	"21/column_arg_unknown_field_mut_e4005.chi":       true,
	// E4001: a column with another element type, or a later argument: no row in 21.7
	"21/column_arg_base_to_distinct_e4001.chi":         true,
	"21/column_arg_distinct_to_base_e4001.chi":         true,
	"21/column_arg_generic_later_arg_e4001.chi":        true,
	"21/column_arg_generic_mismatch_e4001.chi":         true,
	"21/column_arg_generic_nested_later_arg_e4001.chi": true,
	"21/column_arg_is_utf8_wrong_elem_e4001.chi":       true,
	"21/column_arg_load4_wrong_elem_e4001.chi":         true,
	"21/column_arg_slice_arena_elem_type_e4001.chi":    true,
	"21/column_arg_slice_param_elem_type_e4001.chi":    true,
	"21/column_arg_store8_wrong_elem_e4001.chi":        true,
	"21/column_arg_wrong_elem_type_mut_e4001.chi":      true,
	"21/column_arg_wrong_elem_type_ref_e4001.chi":      true,
	// E2001, E2006: the mark in another place, or before something else: no row in 29.6
	"29/place_after_closing_brace_e2006.chi": true,
	"29/place_after_pub_e2001.chi":           true,
	"29/place_before_global_let_e2001.chi":   true,
	"29/place_before_import_e2001.chi":       true,
	"29/place_before_pub_let_e2001.chi":      true,
	"29/place_before_pub_struct_e2001.chi":   true,
	"29/place_before_resource_e2001.chi":     true,
	"29/place_before_stmt_e2001.chi":         true,
	"29/place_before_struct_e2001.chi":       true,
	"29/place_before_type_e2001.chi":         true,
	"29/place_before_union_e2001.chi":        true,
	"29/place_duplicate_mark_e2001.chi":      true,
	"29/place_eof_e2001.chi":                 true,
	"29/place_in_expr_e2001.chi":             true,
	"29/place_operator_after_mark_e2001.chi": true,
	"29/place_twice_around_pub_e2001.chi":    true,
	// E4001: true for an i64 parameter of another module: no row
	"23/doubtful_same_name_two_modules_e4001_e3001/main.chi:9:21": true,

	// E2006: a name on the line after import; the row of 23.13 is for E2001
	"23/import_newline_name_e2006/main.chi": true,
	// E2001: pub before something that takes none: no row (23.13)
	"23/pub_double_e2001/main.chi": true,
	"23/pub_import_e2001/main.chi": true,
	"23/pub_in_fn_e2001/main.chi":  true,
	// E3005: a module name or a pair in the wrong role: no row (23.13)
	"23/assign_compound_wrong_role_module_e3005/main.chi": true,
	"23/assign_wrong_role_module_e3005/main.chi":          true,
	"23/module_name_as_value_e3005/main.chi":              true,
	"23/pair_const_as_call_e3005/main.chi":                true,
	"23/pair_fn_as_type_e3005/main.chi":                   true,
	"23/pair_fn_as_value_e3005/main.chi":                  true,
	"23/pair_type_as_array_len_e3005/main.chi":            true,
	// E4001: types of two modules, or a result of another type: no row
	"23/anchor_pair_wrong_result_type_e4001/main.chi":        true,
	"23/doubtful_bad_decl_other_module_e3001/main.chi:16:18": true,
	"23/same_distinct_name_mismatch_e4001/main.chi":          true,
	// E4024: the pattern names a case of the wrong union, or a union without a case: no row
	"23/local_pattern_wrong_module_union_e4024/main.chi":   true,
	"23/pair_pattern_no_case_on_option_e4024/main.chi":     true,
	"23/pair_pattern_no_case_other_union_e4024/main.chi":   true,
	"23/pair_pattern_no_case_union_e4024/main.chi":         true,
	"23/pair_pattern_no_case_union_payload_e4024/main.chi": true,
	"23/pair_pattern_on_option_e4024/main.chi":             true,
	"23/pair_pattern_wrong_union_e4024/main.chi":           true,
	// E5008: the length of an array of another module: no row
	"23/pair_assign_len_e5008/main.chi": true,

	// E4020: a map where none may stand, or a value type of a map that cannot be one: no row (25.7)
	"25/map_in_array_e4020.chi":        true,
	"25/map_in_struct_field_e4020.chi": true,
	"25/val_pool_struct_e4020.chi":     true,
	"25/val_slice_e4020.chi":           true,
	// E4005: a field that a map does not have, other than len: no row (25.7)
	"25/map_unknown_field_e4005.chi": true,

	"22/vec2_mul_vec3_e4002.chi":          true,
	"22/vec2_shl_e4002.chi":               true,
	"21/soa_slice_escape_field_e4020.chi": true,
	// E2001: syntax errors without a 13.5 trigger
	"02/keyword_defer_as_field_access.chi":       true,
	"02/keyword_defer_as_global.chi":             true,
	"02/keyword_distinct_as_param.chi":           true,
	"02/keyword_extern_as_field.chi":             true,
	"02/keyword_match_as_case.chi":               true,
	"02/keyword_match_as_local.chi":              true,
	"02/keyword_type_as_fn_name.chi":             true,
	"02/keyword_type_as_loop_var.chi":            true,
	"02/keyword_union_as_payload.chi":            true,
	"02/keyword_union_as_struct_name.chi":        true,
	"03/arena_in_expr.chi":                       true,
	"03/arena_top_level.chi":                     true,
	"03/block_open_same_line_unary_minus.chi":    true,
	"03/defer_assignment.chi":                    true,
	"03/defer_block.chi":                         true,
	"03/defer_question.chi":                      true,
	"03/distinct_inside_function.chi":            true,
	"03/distinct_without_equals.chi":             true,
	"03/eof_unclosed_paren.chi":                  true,
	"03/extern_inside_function.chi":              true,
	"03/extern_with_body.chi":                    true,
	"03/for_range_nl_before_dots.chi":            true,
	"03/if_cond_nl_before_and.chi":               true,
	"03/incomplete_expr_before_brace.chi":        true,
	"03/match_arm_empty_payload.chi":             true,
	"03/match_arm_literal_pattern.chi":           true,
	"03/match_arm_literal_payload.chi":           true,
	"03/match_arm_nested_pattern.chi":            true,
	"03/match_arm_two_payloads.chi":              true,
	"03/missing_block_non_stmt_start.chi":        true,
	"03/mut_arg_missing_expr.chi":                true,
	"03/precedence_comparison_rhs_not.chi":       true,
	"03/question_alone.chi":                      true,
	"03/question_index_after.chi":                true,
	"03/question_twice.chi":                      true,
	"03/type_brackets_option_empty.chi":          true,
	"03/type_brackets_option_trailing_comma.chi": true,
	"03/type_brackets_option_two_types.chi":      true,
	"03/type_brackets_result_empty.chi":          true,
	"03/type_brackets_result_missing_second.chi": true,
	"03/type_brackets_result_one_type.chi":       true,
	"03/type_brackets_result_three_types.chi":    true,
	"03/type_brackets_result_trailing_comma.chi": true,
	"03/union_case_empty_parens.chi":             true,
	"03/union_case_two_payload_types.chi":        true,
	"03/union_inside_function.chi":               true,
	"24/distinct_type_params_e2001.chi":          true,
	"24/extern_fn_type_params_e2001.chi":         true,
	"24/type_args_empty_e2001.chi":               true,
	"24/type_args_trailing_comma_e2001.chi":      true,
	"24/type_params_trailing_comma_e2001.chi":    true,

	// E2006: layout errors without a 13.5 trigger
	"03/block_close_same_line_as_stmt.chi":         true,
	"03/match_arm_close_brace_after_statement.chi": true,
	"03/match_arm_comma.chi":                       true,
	"03/match_close_brace_after_arm.chi":           true,
	"03/match_first_arm_after_brace.chi":           true,
	"03/match_text_after_close_brace.chi":          true,
	"03/match_two_arms_one_line.chi":               true,
	"03/struct_field_same_line_as_brace.chi":       true,
	"03/token_after_closing_brace.chi":             true,
	"03/two_stmts_same_line.chi":                   true,
	"03/union_case_trailing_comma.chi":             true,
	"03/union_close_brace_after_case.chi":          true,
	"03/union_first_case_after_brace.chi":          true,
	"03/union_text_after_close_brace.chi":          true,
	"03/union_two_cases_one_line.chi":              true,

	// E1001: byte order mark, ASCII or invalid UTF-8 in a byte literal (no row in 31.4)
	"31/closed_bom_e1001.chi":          true,
	"31/closed_control_e1001.chi":      true,
	"31/closed_invalid_utf8_e1001.chi": true,
	"31/closed_tab_e1001.chi":          true,
	// E4001: byte literal where another type is expected (31.2: no row in 31.4)
	"31/add_i64_left_e4001.chi":        true,
	"31/alloc_zeroed_count_e4001.chi":  true,
	"31/arg_i64_e4001.chi":             true,
	"31/arena_capacity_e4001.chi":      true,
	"31/array_elem_i64_e4001.chi":      true,
	"31/assign_i64_e4001.chi":          true,
	"31/distinct_init_e4001.chi":       true,
	"31/eq_str_e4001.chi":              true,
	"31/field_i64_e4001.chi":           true,
	"31/let_i64_e4001.chi":             true,
	"31/let_i64_literal_add_e4001.chi": true,
	"31/return_i64_e4001.chi":          true,
	// E4002: unary minus on byte literal (31.2: no row in 31.4)
	"31/negate_e4002.chi": true,
	// E4001: integer literal where a non-float type is expected
	"24/body_literal_for_type_param_e4001.chi":              true,
	"24/call_number_for_slice_e4001.chi":                    true,
	"05/handle_eq_int_e4001.chi":                            true,
	"05/ok_or_error_literal_e4001.chi":                      true,
	"05/ok_or_first_not_option_e4001.chi":                   true,
	"05/option_expected_got_int_e4001.chi":                  true,
	"06/literal_non_numeric_partner_left.chi":               true,
	"06/literal_non_numeric_partner_right.chi":              true,
	"06/required_expected_select_literals.chi":              true,
	"07/assign_compound_pair_bool_int.chi":                  true,
	"10/assert_non_bool_int.chi":                            true,
	"10/get_wrong_handle_e4001.chi":                         true,
	"10/insert_wrong_value_e4001.chi":                       true,
	"10/remove_wrong_handle_e4001.chi":                      true,
	"10/select_non_bool_cond.chi":                           true,
	"10/set_wrong_handle_e4001.chi":                         true,
	"10/set_wrong_value_e4001.chi":                          true,
	"17/doubtful_soa_column_array_e4020.chi:15:18":          true,
	"17/only_following_errors_constant_first.chi:3:14":      true,
	"21/soa_alloc_list_e4001.chi":                           true,
	"21/soa_alloc_pool_e4001.chi":                           true,
	"21/soa_array_lit_empty_e4001.chi":                      true,
	"21/soa_array_lit_nonempty_e4001.chi":                   true,
	"21/soa_array_lit_wrong_shape_unchecked_elem_e4001.chi": true,
	"21/soa_borrow_elem_wrong_type_e4001.chi":               true,
	"21/soa_mismatch_element_types_e4001.chi":               true,
	"21/soa_mismatch_lengths_e4001.chi":                     true,
	"21/soa_pass_array_lit_to_soa_slice_e4001.chi":          true,
	"22/sqrt_int_lit_e4001.chi":                             true,

	// E4002: vector operators not covered by 22.7
	"22/vec2_and_lhs_e4002.chi":       true,
	"22/vec2_and_rhs_e4002.chi":       true,
	"22/vec2_bitand_assign_e4002.chi": true,
	"22/vec2_bitand_e4002.chi":        true,
	"22/vec2_bitnot_e4002.chi":        true,
	"22/vec2_bitor_assign_e4002.chi":  true,
	"22/vec2_bitor_e4002.chi":         true,
	"22/vec2_bitxor_assign_e4002.chi": true,
	"22/vec2_bitxor_e4002.chi":        true,
	"22/vec2_eq_e4002.chi":            true,
	"22/vec2_ge_e4002.chi":            true,
	"22/vec2_gt_e4002.chi":            true,
	"22/vec2_le_e4002.chi":            true,
	"22/vec2_lt_e4002.chi":            true,
	"22/vec2_ne_e4002.chi":            true,
	"22/vec2_not_e4002.chi":           true,
	"22/vec2_or_lhs_e4002.chi":        true,
	"22/vec2_or_rhs_e4002.chi":        true,
	"22/vec2_rem_assign_e4002.chi":    true,
	"22/vec2_rem_e4002.chi":           true,
	"22/vec2_shl_assign_e4002.chi":    true,
	"22/vec2_shr_assign_e4002.chi":    true,
	"22/vec2_shr_e4002.chi":           true,

	// E4009: generic case without expected type (not lanes comparison, 28.7)
	"24/generic_case_other_module_no_expected_e4009/main.chi": true,

	// E4020: non-extern, non-view/managed-param-without-mode, non-view/managed-return
	"05/type_pos_field_list.chi":                      true,
	"05/type_pos_field_str.chi":                       true,
	"05/type_pos_option_arena.chi":                    true,
	"05/type_pos_option_list.chi":                     true,
	"05/type_pos_option_slice.chi":                    true,
	"05/type_pos_option_str.chi":                      true,
	"05/type_pos_param_arena_no_mode.chi":             true,
	"05/type_pos_param_mut_str.chi":                   true,
	"05/type_pos_param_ref_arena.chi":                 true,
	"05/type_pos_result_err_arena.chi":                true,
	"05/type_pos_result_err_slice.chi":                true,
	"05/type_pos_result_ok_list.chi":                  true,
	"05/type_pos_result_ok_str.chi":                   true,
	"05/type_pos_union_payload_arena.chi":             true,
	"05/type_pos_union_payload_list.chi":              true,
	"05/type_pos_union_payload_slice.chi":             true,
	"05/type_pos_union_payload_str.chi":               true,
	"21/soa_slice_escape_array_elem_e4020.chi":        true,
	"21/soa_slice_escape_payload_e4020.chi":           true,
	"21/soa_slice_escape_type_arg_e4020.chi":          true,
	"05/type_pos_extern_param_array.chi":              true,
	"05/type_pos_extern_param_distinct.chi":           true,
	"05/type_pos_extern_param_option.chi":             true,
	"05/type_pos_extern_param_union.chi":              true,
	"05/type_pos_extern_result_distinct.chi":          true,
	"05/type_pos_extern_result_option.chi":            true,
	"17/no_primitive_type_still_checked.chi:12:26":    true,
	"17/no_primitive_type_still_checked.chi:14:28":    true,
	"17/no_type_as_base_type_still_checked.chi:16:26": true,
	"17/no_type_as_base_type_still_checked.chi:18:28": true,
	"24/call_settle_list_e4020.chi":                   true,
	"24/call_settle_mut_slice_e4020.chi":              true,
	"24/call_settle_slice_e4020.chi":                  true,
	"24/type_arg_arena_e4020.chi":                     true,
	"24/type_arg_list_e4020.chi":                      true,
	"24/type_arg_map_e4020.chi":                       true,
	"24/type_arg_pool_e4020.chi":                      true,
	"24/type_arg_pool_struct_e4020.chi":               true,
	"24/type_arg_slice_e4020.chi":                     true,
	"24/type_arg_str_e4020.chi":                       true,
	"26/move_param_option_value_e4020.chi":            true,
	"26/resource_field_e4020.chi":                     true,
	"26/resource_generic_fn_param_e4020.chi":          true,
	"26/resource_handle_e4020.chi":                    true,
	"26/resource_list_e4020.chi":                      true,
	"26/resource_mut_option_e4020.chi":                true,
	"26/resource_mut_result_e4020.chi":                true,
	"26/resource_option_option_e4020.chi":             true,
	"26/resource_param_no_mode_e4020.chi":             true,
	"26/resource_pool_e4020.chi":                      true,
	"26/resource_ref_option_e4020.chi":                true,
	"26/resource_ref_result_e4020.chi":                true,
	"26/resource_slice_e4020.chi":                     true,
	"26/resource_type_arg_e4020.chi":                  true,
	"26/resource_union_case_e4020.chi":                true,
	"27/extern_move_i64_e4020.chi":                    true,
	"27/extern_move_result_resource_e4020.chi":        true,
	"27/extern_mut_generic_struct_e4020.chi":          true,
	"27/extern_mut_soa_slice_e4020.chi":               true,
	"27/extern_mut_str_e4020.chi":                     true,
	"27/extern_mut_zero_array_e4020.chi":              true,
	"27/extern_param_handle_e4020.chi":                true,
	"27/extern_param_soa_array_e4020.chi":             true,
	"27/extern_ref_generic_struct_e4020.chi":          true,
	"27/extern_ref_handle_e4020.chi":                  true,
	"27/extern_ref_option_e4020.chi":                  true,
	"27/extern_ref_option_resource_e4020.chi":         true,
	"27/extern_ref_soa_array_e4020.chi":               true,
	"27/extern_ref_soa_slice_e4020.chi":               true,
	"27/extern_ref_struct_non_c_e4020.chi":            true,
	"27/extern_ref_struct_soa_e4020.chi":              true,
	"27/extern_ref_union_e4020.chi":                   true,
	"27/extern_ref_zero_array_e4020.chi":              true,
	"27/extern_result_handle_e4020.chi":               true,
	"27/extern_result_result_resource_e4020.chi":      true,
	"27/extern_result_soa_array_e4020.chi":            true,
	"27/extern_result_struct_e4020.chi":               true,
	"27/extern_result_vec2_e4020.chi":                 true,
	"27/extern_move_option_resource_e4020.chi":        true,
	"27/extern_param_resource_e4020.chi":              true,
	"27/extern_param_result_e4020.chi":                true,
	"27/extern_ref_result_e4020.chi":                  true,
	"27/extern_ref_slice_union_e4020.chi":             true,
	"27/extern_ref_slice_zero_array_e4020.chi":        true,
	"27/extern_result_array_e4020.chi":                true,
	"27/extern_result_union_e4020.chi":                true,
	// E3005: a pair in the wrong role: no row (23.13)
	"23/pair_pattern_no_case_const_e3005/main.chi":  true,
	"23/pair_pattern_no_case_fn_e3005/main.chi":     true,
	"23/pair_pattern_no_case_struct_e3005/main.chi": true,
	"23/pair_pattern_struct_e3005/main.chi":         true,
	"23/pair_struct_as_case_e3005/main.chi":         true,
	"23/pair_union_as_struct_lit_e3005/main.chi":    true,
	// E4001: no row in 13.5, 21.7, 23.13 or 24.10
	"23/same_struct_name_mismatch_e4001/main.chi":                      true,
	"24/generic_struct_lit_other_module_wrong_expected_e4001/main.chi": true,
	"24/global_const_some_generic_wrong_type_e4001.chi":                true,
	"24/limit_call_tokens_phase5_e9001_e4001.chi:290:18":               true,
	// E2001: no row in 13.5, 24.10 or 25.7
	"24/struct_empty_type_params_e2001.chi": true,
	"24/struct_lit_type_args_e2001.chi":     true,
	"25/map_type_one_arg_e2001.chi":         true,
	// E4020: no row in 13.5, 25.7 or 26.8
	"25/val_map_e4020.chi":                        true,
	"26/move_param_non_resource_e4020.chi":        true,
	"26/resource_array_e4020.chi":                 true,
	"26/resource_generic_fn_move_param_e4020.chi": true,
	"26/resource_map_value_e4020.chi":             true,
	"26/resource_result_err_e4020.chi":            true,
	"26/resource_result_option_e4020.chi":         true,
	// E4022: resource type without an initializer (no row in 13.5, 25.7 or 26.8)
	"26/resource_uninit_let_option_e4022.chi": true,
	"26/resource_uninit_var_e4022.chi":        true,

	// E4020 (17.2): of a doubtful name it is known only that it is no primitive type, so no row matches
	"17/doubtful_resource_in_external_function.chi:15:28": true,
	"17/doubtful_resource_in_external_function.chi:17:30": true,

	// E4024: pattern errors other than missing union name
	"07/match_e4024_not_checked_for_payload_name_e4024.chi": true,
	"07/match_lowercase_name_pattern_e4024.chi":             true,
	"07/match_option_pattern_on_result_e4024.chi":           true,
	"07/match_option_pattern_on_union_e4024.chi":            true,
	"07/match_other_union_pattern_e4024.chi":                true,
	"07/match_qualified_option_pattern_e4024.chi":           true,
	"07/match_qualified_result_pattern_e4024.chi":           true,
	"07/match_result_pattern_on_option_e4024.chi":           true,
	"07/match_struct_name_pattern_e4024.chi":                true,
	"07/match_undeclared_union_pattern_e4024.chi":           true,
	"07/match_union_pattern_on_option_e4024.chi":            true,
	"07/match_wrong_pattern_in_loop_e4024.chi":              true,

	// Lanes and masks: no row of 13.5, 21.7, 22.7, 25.7, 27.7 or 28.7 has the trigger.
	"28/add_assign_diff_width_e4001.chi":          true,
	"28/add_diff_widths_e4001.chi":                true,
	"28/add_filled_e4009.chi":                     true,
	"28/add_other_expected_e4001.chi":             true,
	"28/all_of_float_e4001.chi":                   true,
	"28/any_of_bool_e4001.chi":                    true,
	"28/any_of_filled_e4009.chi":                  true,
	"28/any_of_lanes_e4001.chi":                   true,
	"28/array_literal_for_lanes_e4001.chi":        true,
	"28/assign_cmp_to_lanes_e4001.chi":            true,
	"28/count_of_bool_e4001.chi":                  true,
	"28/count_of_for_i32_e4001.chi":               true,
	"28/distinct_lanes_e4020.chi":                 true,
	"28/distinct_mask_e4020.chi":                  true,
	"28/extern_lanes_param_e4020.chi":             true,
	"28/extern_mask_result_e4020.chi":             true,
	"28/extern_ref_array_lanes_e4020.chi":         true,
	"28/extern_ref_lanes_e4020.chi":               true,
	"28/extern_ref_slice_lanes_e4020.chi":         true,
	"28/extern_struct_with_lanes_e4020.chi":       true,
	"28/filled_bool_for_lanes_e4001.chi":          true,
	"28/filled_float_for_mask_e4001.chi":          true,
	"28/if_count_of_e4003.chi":                    true,
	"28/lane_index_float_e4001.chi":               true,
	"28/lanes_add_vec4_e4001.chi":                 true,
	"28/lanes_and_e4002.chi":                      true,
	"28/lanes_bitand_assign_e4002.chi":            true,
	"28/lanes_bitand_e4002.chi":                   true,
	"28/lanes_bitnot_e4002.chi":                   true,
	"28/lanes_bitor_e4002.chi":                    true,
	"28/lanes_bitxor_e4002.chi":                   true,
	"28/lanes_comparison_for_bool_e4001.chi":      true,
	"28/lanes_for_array_e4001.chi":                true,
	"28/lanes_for_option_e4001.chi":               true,
	"28/lanes_mod_assign_e4002.chi":               true,
	"28/lanes_mod_e4002.chi":                      true,
	"28/lanes_mul_vec4_e4001.chi":                 true,
	"28/lanes_not_e4002.chi":                      true,
	"28/lanes_or_e4002.chi":                       true,
	"28/lanes_shl_assign_e4002.chi":               true,
	"28/lanes_shl_e4002.chi":                      true,
	"28/lanes_shr_e4002.chi":                      true,
	"28/load4_bool_index_e4001.chi":               true,
	"28/load4_distinct_f32_array_e4001.chi":       true,
	"28/load4_f32_index_e4001.chi":                true,
	"28/load4_f64_array_e4001.chi":                true,
	"28/load4_f64_column_e4001.chi":               true,
	"28/load4_float_index_e4001.chi":              true,
	"28/load4_for_x8_e4001.chi":                   true,
	"28/load4_from_lanes_e4001.chi":               true,
	"28/load4_i32_array_e4001.chi":                true,
	"28/load4_non_slice_e4001.chi":                true,
	"28/load4_vec4_array_e4001.chi":               true,
	"28/mask_add_assign_boolx8_e4002.chi":         true,
	"28/mask_add_assign_e4002.chi":                true,
	"28/mask_add_boolx4_e4002.chi":                true,
	"28/mask_add_e4002.chi":                       true,
	"28/mask_bitand_bool_e4001.chi":               true,
	"28/mask_bitand_diff_widths_e4001.chi":        true,
	"28/mask_bitxor_assign_boolx4_e4002.chi":      true,
	"28/mask_bitxor_assign_e4002.chi":             true,
	"28/mask_bitxor_boolx8_e4002.chi":             true,
	"28/mask_bitxor_e4002.chi":                    true,
	"28/mask_div_assign_boolx4_e4002.chi":         true,
	"28/mask_div_assign_boolx8_e4002.chi":         true,
	"28/mask_div_boolx4_e4002.chi":                true,
	"28/mask_div_boolx8_e4002.chi":                true,
	"28/mask_eq_boolx4_e4002.chi":                 true,
	"28/mask_eq_e4002.chi":                        true,
	"28/mask_for_lanes_e4001.chi":                 true,
	"28/mask_ge_boolx4_e4002.chi":                 true,
	"28/mask_ge_boolx8_e4002.chi":                 true,
	"28/mask_gt_boolx4_e4002.chi":                 true,
	"28/mask_gt_boolx8_e4002.chi":                 true,
	"28/mask_le_boolx4_e4002.chi":                 true,
	"28/mask_le_boolx8_e4002.chi":                 true,
	"28/mask_lt_boolx8_e4002.chi":                 true,
	"28/mask_lt_e4002.chi":                        true,
	"28/mask_mod_assign_boolx4_e4002.chi":         true,
	"28/mask_mod_assign_boolx8_e4002.chi":         true,
	"28/mask_mod_boolx4_e4002.chi":                true,
	"28/mask_mod_e4002.chi":                       true,
	"28/mask_mul_assign_boolx4_e4002.chi":         true,
	"28/mask_mul_assign_boolx8_e4002.chi":         true,
	"28/mask_mul_boolx4_e4002.chi":                true,
	"28/mask_mul_boolx8_e4002.chi":                true,
	"28/mask_ne_boolx4_e4002.chi":                 true,
	"28/mask_ne_boolx8_e4002.chi":                 true,
	"28/mask_neg_boolx4_e4002.chi":                true,
	"28/mask_neg_e4002.chi":                       true,
	"28/mask_shl_assign_boolx4_e4002.chi":         true,
	"28/mask_shl_assign_boolx8_e4002.chi":         true,
	"28/mask_shl_boolx8_e4002.chi":                true,
	"28/mask_shl_e4002.chi":                       true,
	"28/mask_shr_assign_boolx4_e4002.chi":         true,
	"28/mask_shr_assign_e4002.chi":                true,
	"28/mask_shr_boolx4_e4002.chi":                true,
	"28/mask_shr_boolx8_e4002.chi":                true,
	"28/mask_sub_assign_boolx4_e4002.chi":         true,
	"28/mask_sub_assign_boolx8_e4002.chi":         true,
	"28/mask_sub_boolx8_e4002.chi":                true,
	"28/mask_sub_e4002.chi":                       true,
	"28/number_for_lanes_e4001.chi":               true,
	"28/print_lanes_e4001.chi":                    true,
	"28/print_mask_e4001.chi":                     true,
	"28/select_bool_diff_widths_e4001.chi":        true,
	"28/select_cond_diff_masks_e4001.chi":         true,
	"28/select_filled_cond_e4001.chi":             true,
	"28/select_lanes_cond_e4001.chi":              true,
	"28/select_mask_and_lanes_e4001.chi":          true,
	"28/select_mask_diff_widths_e4001.chi":        true,
	"28/select_mask_filled_no_expected_e4009.chi": true,
	"28/select_mask_floats_e4001.chi":             true,
	"28/select_mask_ints_e4001.chi":               true,
	"28/select_mask_literal_first_e4001.chi":      true,
	"28/select_mask_x4_lanes_x8_e4001.chi":        true,
	"28/select_mask_x8_lanes_x4_e4001.chi":        true,
	"28/select_masks_other_width_e4001.chi":       true,
	"28/select_other_expected_e4001.chi":          true,
	"28/sqrt_lanes_for_f32_e4001.chi":             true,
	"28/sqrt_mask_e4001.chi":                      true,
	"28/sqrt_wrong_width_e4001.chi":               true,
	"28/store4_array_literal_e5008.chi":           true,
	"28/store4_bool_index_e4001.chi":              true,
	"28/store4_f64_array_e4001.chi":               true,
	"28/store4_into_lanes_e4001.chi":              true,
	"28/store4_scalar_value_e4001.chi":            true,
	"28/store8_wrong_width_e4001.chi":             true,
	"28/vec4_mul_lanes_e4001.chi":                 true,
	"28/width_mismatch_arg_e4001.chi":             true,
	"28/width_mismatch_array_elem_e4001.chi":      true,
	"28/width_mismatch_decl_e4001.chi":            true,
	"28/width_mismatch_field_e4001.chi":           true,
	"28/width_mismatch_return_e4001.chi":          true,
}

func helpDiagKey(relPath string, want expectedError) string {
	return fmt.Sprintf("%s:%d:%d", diagFilePath(relPath, want.file), want.line, want.column)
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
	for i < len(s) && isIdentByte(s[i]) {
		i++
	}
	return s[:i]
}

// containsWord reports whether src contains word as a whole identifier word.
func containsWord(src []byte, word string) bool {
	w := []byte(word)
	for off := 0; off < len(src); {
		i := bytes.Index(src[off:], w)
		if i < 0 {
			return false
		}
		pos := off + i
		beforeOK := pos == 0 || !isIdentByte(src[pos-1])
		afterPos := pos + len(w)
		afterOK := afterPos == len(src) || !isIdentByte(src[afterPos])
		if beforeOK && afterOK {
			return true
		}
		off = pos + 1
	}
	return false
}

// skipSpace returns the first position in src from i on that is not in white
// space or a comment. A line can go on after fn (2.12), but not after the name;
// going on there too only leaves more to an entry.
func skipSpace(src []byte, i int) int {
	for i < len(src) {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n':
			i++
		case bytes.HasPrefix(src[i:], []byte("//")):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		default:
			return i
		}
	}
	return i
}

// hasGenericFn reports whether src contains a generic function declaration:
// fn, a name and "[", with white space or comments between them.
func hasGenericFn(src []byte) bool {
	for i := 0; i+2 <= len(src); i++ {
		if string(src[i:i+2]) != "fn" || i > 0 && isIdentByte(src[i-1]) {
			continue
		}
		name := skipSpace(src, i+2)
		end := name
		for end < len(src) && isIdentByte(src[end]) {
			end++
		}
		if name > i+2 && end > name {
			if j := skipSpace(src, end); j < len(src) && src[j] == '[' {
				return true
			}
		}
	}
	return false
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

// classifyExtraModuleHelp classifies an error from fmtExtraModuleErrors for
// 13.5 help checks. A bare-path entry in due or notDue applies only to the
// header's error, so extra module errors always require a placed key.
func classifyExtraModuleHelp(relPath string, diagSrc []byte, ent expectedError, due, notDue map[string]bool) helpStatus {
	return classifyHelpWithMaps(relPath, diagSrc, ent, true, due, notDue)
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
		for _, p := range []string{relPath, versionRelativePath(relPath)} {
			dk := helpDiagKey(p, want)
			if due[dk] {
				return helpDue
			}
			if notDue[dk] {
				return helpNotDue
			}
			if !multiErr {
				if due[p] {
					return helpDue
				}
				if notDue[p] {
					return helpNotDue
				}
			}
		}
	}
	if src == nil {
		return helpUnclassified
	}
	// With modules, the error or a declaration that decides can be in another
	// file, so the text of this one shows nothing: such programs need an entry.
	if containsWord(src, "import") {
		return helpUnclassified
	}
	lineText, rest, ok := lineTextAt(src, want.line, want.column)
	if !ok {
		return helpUnclassified
	}
	// The rows of 28.7, and those of 21.7 and 25.7 for a lanes type as an element
	// or a key: which one holds is not to be read from the place of the error alone.
	switch want.code {
	case "E3005", "E4001", "E4002", "E4003", "E4009", "E4020", "E5008":
		if usesLanes(src) {
			return helpUnclassified
		}
	}
	switch want.code {
	case "E1001":
		// 31.4 has a row only for a character that is not ASCII in a byte
		// literal: a program with a `'` before the place needs an entry.
		if !strings.Contains(strings.TrimSuffix(lineText, rest), "'") {
			return helpNotDue
		}
	case "E1003":
		for _, p := range []string{"&&", "||", "!", "++", "--", ":=", "..=", "?.", "??", "&", "'", "@"} {
			if strings.HasPrefix(rest, p) {
				return helpDue
			}
		}
		for _, p := range []string{"\\", "`", "$", "#"} {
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
	case "E3005":
		if !strings.HasPrefix(rest, "Vec2(") && !strings.HasPrefix(rest, "Vec3(") && !strings.HasPrefix(rest, "Vec4(") {
			return helpNotDue
		}
	case "E4001":
		if !startsWithIntLiteral(rest) && !bytes.Contains(src, []byte("is_utf8")) && !bytes.Contains(src, []byte("copy_string")) && !containsWord(src, "soa") && !(containsWord(src, "print") && hasGenericFn(src)) {
			return helpNotDue
		}
	case "E4002":
		if !bytes.Contains(src, []byte("Vec2")) && !bytes.Contains(src, []byte("Vec3")) && !bytes.Contains(src, []byte("Vec4")) && !hasGenericFn(src) {
			return helpNotDue
		}
	case "E4003", "E4009":
		return helpNotDue // only 28.7 has rows
	case "E4005":
		if !hasGenericFn(src) && !containsWord(src, "Map") && !containsWord(src, "soa") {
			return helpNotDue
		}
	case "E4020":
		trimmed := strings.TrimSpace(lineText)
		if (strings.HasPrefix(trimmed, "type ") || strings.HasPrefix(trimmed, "let ") || strings.HasPrefix(trimmed, "var ")) &&
			!containsWord(src, "soa") && !containsWord(src, "Map") &&
			!(hasGenericFn(src) && (containsWord(src, "zeroed") || containsWord(src, "alloc_zeroed"))) {
			return helpNotDue
		}
	case "E4022":
		if !containsWord(src, "resource") {
			return helpDue
		}
	case "E5008":
		if !bytes.Contains(src, []byte("Vec2")) && !bytes.Contains(src, []byte("Vec3")) && !bytes.Contains(src, []byte("Vec4")) {
			return helpNotDue
		}
	case "E5011":
		if !containsWord(src, "Map") {
			return helpNotDue
		}
	}
	return helpUnclassified
}

// usesLanes reports whether src names a type of lanes or masks (28.1) or a
// built-in that gives or takes one (28.4, 28.5).
func usesLanes(src []byte) bool {
	for _, w := range []string{"f32x4", "f32x8", "boolx4", "boolx8", "load4", "load8", "store4", "store8", "any_of", "all_of", "count_of"} {
		if containsWord(src, w) {
			return true
		}
	}
	return false
}

// parseSpec135Codes extracts the error codes listed in the 13.5 table of
// 13-diagnostics.md.
func parseSpec135Codes(md []byte) (map[string]bool, error) {
	return parseSpecHelpTableCodes(md, "**13.5**")
}

// parseSpecHelpTableCodes extracts the error codes listed in the help table
// introduced by heading (such as "**13.5**", "**21.7**" or "**22.7**").
func parseSpecHelpTableCodes(md []byte, heading string) (map[string]bool, error) {
	lines := strings.Split(string(md), "\n")
	inSection := false
	inTable := false
	codes := make(map[string]bool)
	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if !inSection {
			if strings.HasPrefix(line, heading) {
				inSection = true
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
			return nil, fmt.Errorf("malformed %s table row: %q", heading, line)
		}
		for _, part := range strings.Split(cols[1], ",") {
			code := strings.TrimSpace(part)
			if len(code) != 5 || code[0] != 'E' {
				return nil, fmt.Errorf("unexpected error code %q in %s table row %q", code, heading, line)
			}
			codes[code] = true
		}
	}
	if !inTable || len(codes) == 0 {
		return nil, fmt.Errorf("%s table not found or empty", heading)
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
// suiteVersions whose code has a trigger in 13.5 is classified as due or not
// due, that every entry in helpDueEntries and helpNotDueEntries matches a real
// diagnostic without overlap (requiring path:line:column for multi-error
// programs), and that helpAlwaysDue and helpPartialCodes match the 13.5 table.
func TestHelpClassificationComplete(t *testing.T) {
	t.Parallel()
	cur := currentVersion()
	tables := []struct {
		file    string
		heading string
	}{
		{"13-diagnostics.md", "**13.5**"},
		{"21-structures-of-arrays.md", "**21.7**"},
		{"22-math.md", "**22.7**"},
		{"23-modules.md", "**23.13**"},
		{"24-generic-functions-and-types.md", "**24.10**"},
		{"25-maps.md", "**25.7**"},
		{"26-resources-and-moves.md", "**26.8**"},
		{"27-c-functions.md", "**27.7**"},
		{"28-lanes.md", "**28.7**"},
		{"29-noalloc.md", "**29.6**"},
		{"31-byte-literals.md", "**31.4**"},
	}
	specCodes := make(map[string]bool)
	for _, tbl := range tables {
		specPath := filepath.Join("..", "spec", cur, tbl.file)
		specRaw, err := os.ReadFile(specPath)
		if err != nil {
			t.Fatalf("reading %s: %v", specPath, err)
		}
		codes, err := parseSpecHelpTableCodes(specRaw, tbl.heading)
		if err != nil {
			t.Fatalf("parsing %s (%s): %v", specPath, tbl.heading, err)
		}
		for c := range codes {
			specCodes[c] = true
		}
	}
	if err := checkHelpCodeSets(specCodes, helpAlwaysDue, helpPartialCodes); err != nil {
		t.Error(err)
	}

	paths, err := discoverTests(suiteVersions...)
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
			errs = []expectedError{{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column}}
		}
		multi := len(errs) > 1
		rel := versionRelativePath(relPath)
		if multi {
			if helpDueEntries[relPath] {
				t.Errorf("helpDueEntries uses bare path %q for multi-error program; use path:line:column", relPath)
			}
			if helpDueEntries[rel] {
				t.Errorf("helpDueEntries uses bare path %q for multi-error program; use path:line:column", rel)
			}
			if helpNotDueEntries[relPath] {
				t.Errorf("helpNotDueEntries uses bare path %q for multi-error program; use path:line:column", relPath)
			}
			if helpNotDueEntries[rel] {
				t.Errorf("helpNotDueEntries uses bare path %q for multi-error program; use path:line:column", rel)
			}
		}
		for _, want := range errs {
			if !helpAlwaysDue[want.code] && !helpPartialCodes[want.code] {
				continue
			}
			dk := helpDiagKey(relPath, want)
			relDK := helpDiagKey(rel, want)
			switch {
			case helpDueEntries[dk]:
				usedDue[dk] = true
			case !multi && helpDueEntries[relPath]:
				usedDue[relPath] = true
			case helpDueEntries[relDK]:
				usedDue[relDK] = true
			case !multi && helpDueEntries[rel]:
				usedDue[rel] = true
			}
			switch {
			case helpNotDueEntries[dk]:
				usedNotDue[dk] = true
			case !multi && helpNotDueEntries[relPath]:
				usedNotDue[relPath] = true
			case helpNotDueEntries[relDK]:
				usedNotDue[relDK] = true
			case !multi && helpNotDueEntries[rel]:
				usedNotDue[rel] = true
			}
			diagSrc := raw
			if want.file != "" {
				diagSrc, err = os.ReadFile(filepath.FromSlash(diagFilePath(relPath, want.file)))
				if err != nil {
					t.Fatalf("reading %s: %v", diagFilePath(relPath, want.file), err)
				}
			}
			if classifyHelp(relPath, diagSrc, want, multi) == helpUnclassified {
				unclassified = append(unclassified, fmt.Sprintf("%s (%s)", dk, want.code))
			}
		}
		if len(fmtExtraModuleErrors) > 0 && isMultiModuleTest(relPath) {
			files, err := testModuleFiles(relPath)
			if err != nil {
				t.Fatalf("listing module files of %s: %v", relPath, err)
			}
			for _, f := range files {
				ent, ok := fmtExtraModuleErrors[versionRelPath(f)]
				if !ok || (!helpAlwaysDue[ent.code] && !helpPartialCodes[ent.code]) {
					continue
				}
				if base := filepath.Base(filepath.FromSlash(f)); base != "main.chi" {
					ent.file = base
				}
				dk := helpDiagKey(relPath, ent)
				relDK := helpDiagKey(rel, ent)
				for _, k := range []string{dk, relDK} {
					if helpDueEntries[k] {
						usedDue[k] = true
					}
					if helpNotDueEntries[k] {
						usedNotDue[k] = true
					}
				}
				diagSrc, err := os.ReadFile(filepath.FromSlash(f))
				if err != nil {
					t.Fatalf("reading %s: %v", f, err)
				}
				if classifyExtraModuleHelp(relPath, diagSrc, ent, helpDueEntries, helpNotDueEntries) == helpUnclassified {
					unclassified = append(unclassified, fmt.Sprintf("%s (%s)", dk, ent.code))
				}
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
		{"soa_newline_e4001", "fn main() {\n    let a: soa\n        [2]P = b\n}\n", expectedError{code: "E4001", line: 3, column: 16}, helpUnclassified},
		{"soa_newline_e4020", "fn main() {\n    let a: Option[soa\n        []Tile] = None\n}\n", expectedError{code: "E4020", line: 2, column: 19}, helpUnclassified},
		{"generic_print_e4001", "fn show[T](a: T) {\n    print(a)\n}\n", expectedError{code: "E4001", line: 2, column: 11}, helpUnclassified},
		{"generic_fn_continued_e4005", "fn\n    // The name follows.\n    get_x[T](a: T) {\n    let v = a.x\n}\n", expectedError{code: "E4005", line: 4, column: 15}, helpUnclassified},
		{"not_generic_e4005", "fn get_x(a: P) {\n    let v = a.x[0]\n}\n", expectedError{code: "E4005", line: 2, column: 15}, helpNotDue},
		{"import_e4005", "import level\n\nfn main() {\n    let n = level.start().len\n}\n", expectedError{code: "E4005", line: 4, column: 27}, helpUnclassified},
		{"import_uninit_e4022", "import level\n\nfn f() {\n    var file: level.File\n}\n", expectedError{code: "E4022", line: 4, column: 9}, helpUnclassified},
		{"mask_condition_e4003", "fn main() {\n    let m: boolx4 = zeroed()\n    if m {}\n}\n", expectedError{code: "E4003", line: 3, column: 8}, helpUnclassified},
		{"loaded_condition_e4003", "fn f(xs: ref []f32) {\n    if load4(xs, 0) < load4(xs, 1) {}\n}\n", expectedError{code: "E4003", line: 2, column: 8}, helpUnclassified},
		{"filled_alone_e4009", "fn main() {\n    let v = filled(1.0)\n}\n", expectedError{code: "E4009", line: 2, column: 13}, helpNotDue},
		{"scalar_condition_e4003", "fn main() {\n    if 1 {}\n}\n", expectedError{code: "E4003", line: 2, column: 8}, helpNotDue},
		{"column_value_e4005", "fn f(ps: ref soa []P) {\n    print(ps.x)\n}\n", expectedError{code: "E4005", line: 2, column: 14}, helpUnclassified},
		{"lanes_scalar_e4001", "fn f(v: f32x4) {\n    let r = v * 2.0\n}\n", expectedError{code: "E4001", line: 2, column: 17}, helpUnclassified},
		{"lanes_call_e3005", "fn f(x: f32) {\n    let v = f32x8(x)\n}\n", expectedError{code: "E3005", line: 2, column: 13}, helpUnclassified},
		{"mask_and_e4002", "fn f(m: boolx4) {\n    let r = m and m\n}\n", expectedError{code: "E4002", line: 2, column: 15}, helpUnclassified},
		{"lanes_filled_e4009", "fn f(v: f32x4) {\n    let r = v < filled(1.0)\n}\n", expectedError{code: "E4009", line: 2, column: 17}, helpUnclassified},
		{"lane_target_e5008", "fn f(v: mut f32x4) {\n    v[0] = 1.0\n}\n", expectedError{code: "E5008", line: 2, column: 5}, helpUnclassified},
		{"soa_lanes_e4020", "fn f(a: ref soa []f32x4) {}\n", expectedError{code: "E4020", line: 1, column: 19}, helpUnclassified},
		{"generic_eq_e4002", "fn same[T](a: T, b: T) -> bool {\n    return a == b\n}\n", expectedError{code: "E4002", line: 2, column: 14}, helpUnclassified},
		{"generic_field_e4005", "fn get_x[T](a: T) {\n    let v = a.x\n}\n", expectedError{code: "E4005", line: 2, column: 15}, helpUnclassified},
		{"map_len_e4005", "fn f(m: ref Map[u8, i64]) {\n    let n = m.len\n}\n", expectedError{code: "E4005", line: 2, column: 15}, helpUnclassified},
		{"generic_zeroed_e4020", "fn f[T](v: ref T) {\n    var t: [4]T = zeroed()\n}\n", expectedError{code: "E4020", line: 2, column: 19}, helpUnclassified},
		{"generic_alloc_zeroed_e4020", "fn f[T](ar: mut Arena, v: ref T) {\n    var xs: []T = alloc_zeroed(mut ar, 4)\n}\n", expectedError{code: "E4020", line: 2, column: 19}, helpUnclassified},
		{"map_bad_key_var_e4020", "fn main() {\n    var m: Map[f32, i64] = alloc_map(mut a, 1)\n}\n", expectedError{code: "E4020", line: 2, column: 16}, helpUnclassified},
		{"resource_uninit_e4022", "resource File\nfn f() {\n    var file: File\n}\n", expectedError{code: "E4022", line: 3, column: 9}, helpUnclassified},
		{"move_overlap_e5009", "resource File\nfn f(file: move File) {\n    rename(file, move file)\n}\n", expectedError{code: "E5009", line: 3, column: 18}, helpDue},
		{"map_loop_e5011", "fn f(m: mut Map[u8, i64]) {\n    for i in 0..m.keys.len {\n        clear(mut m)\n    }\n}\n", expectedError{code: "E5011", line: 3, column: 15}, helpUnclassified},
		{"byte_literal_e1001", "fn main() {\n    let b = 'é'\n}\n", expectedError{code: "E1001", line: 2, column: 14}, helpUnclassified},
		{"non_ascii_code_e1001", "fn main() {\n    let b = 3 × 4\n}\n", expectedError{code: "E1001", line: 2, column: 15}, helpNotDue},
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
		const p = "v0.0.7/17/fake_multi.chi"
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

	t.Run("extra_module_ignores_bare_path", func(t *testing.T) {
		t.Parallel()
		const p = "v0.0.7/23/fake_mod/main.chi"
		src := []byte("import c\n\npub fn fb() {\n    let x = f[i32](1)\n}\n")
		ent := expectedError{file: "b.chi", code: "E2001", line: 4, column: 19}
		bareDue := map[string]bool{p: true}
		bareNotDue := map[string]bool{p: true}
		if got := classifyExtraModuleHelp(p, src, ent, bareDue, nil); got != helpUnclassified {
			t.Fatalf("extra module with bare path in due = %v, want helpUnclassified", got)
		}
		if got := classifyExtraModuleHelp(p, src, ent, nil, bareNotDue); got != helpUnclassified {
			t.Fatalf("extra module with bare path in notDue = %v, want helpUnclassified", got)
		}
		exactDue := map[string]bool{helpDiagKey(p, ent): true}
		if got := classifyExtraModuleHelp(p, src, ent, exactDue, bareNotDue); got != helpDue {
			t.Fatalf("extra module with placed key in due = %v, want helpDue", got)
		}
		exactNotDue := map[string]bool{helpDiagKey(p, ent): true}
		if got := classifyExtraModuleHelp(p, src, ent, bareDue, exactNotDue); got != helpNotDue {
			t.Fatalf("extra module with placed key in notDue = %v, want helpNotDue", got)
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

	t.Run("spec_help_table_multi_code_row", func(t *testing.T) {
		t.Parallel()
		md := []byte("**24.10** Codes and help texts.\n\n| Trigger | Code | Help |\n| --- | --- | --- |\n| An operator, `print` or a field | E4002, E4001, E4005 | Help text. |\n")
		codes, err := parseSpecHelpTableCodes(md, "**24.10**")
		if err != nil {
			t.Fatalf("parseSpecHelpTableCodes failed: %v", err)
		}
		for _, c := range []string{"E4002", "E4001", "E4005"} {
			if !codes[c] {
				t.Errorf("missing code %s from parsed table", c)
			}
		}
	})
}

// TestHelpDueMissingFails checks that omitting a required help line fails
// checkCompileErrorDiagnosticsForPath for one program of each trigger in 13.5,
// and that multi-error programs tie the requirement to the single diagnostic.
func TestHelpDueMissingFails(t *testing.T) {
	t.Parallel()
	cur := currentVersion()
	cases := []struct {
		trigger string
		path    string
		diagIdx int // 0-based index of the due diagnostic in hdr.errors
	}{
		// E2002
		{"method_syntax", "03/method_call_rejected.chi", 0},
		{"a_len_call", "03/array_len_call_rejected.chi", 0},
		// E1003
		{"and_and", "02/disallowed_and_and.chi", 0},
		{"inc_dec", "02/disallowed_inc.chi", 0},
		{"walrus", "02/disallowed_walrus.chi", 0},
		{"inclusive_range", "02/disallowed_inclusive_range.chi", 0},
		{"question_dot", "02/op_question_dot_e1003.chi", 0},
		{"question_question", "02/op_question_question_e1003.chi", 0},
		{"unary_amp", "02/disallowed_unary_amp.chi", 0},
		{"byte_not_closed", "31/not_closed_e1009.chi", 0},
		{"byte_empty", "31/empty_e1009.chi", 0},
		{"byte_multi", "31/two_chars_e1009.chi", 0},
		{"byte_wrong_escape", "31/wrong_escape_quote_e1009.chi", 0},
		{"byte_non_ascii", "31/closed_non_ascii_e1001.chi", 0},
		{"at_sign", "02/disallowed_at.chi", 0},
		// E2001
		{"ternary", "03/disallowed_ternary.chi", 0},
		{"type_without_distinct", "03/distinct_without_distinct.chi", 0},
		{"extern_without_string", "03/extern_without_name.chi", 0},
		{"match_arm_else", "03/match_arm_else.chi", 0},
		{"type_without_brackets", "03/type_brackets_option_param_missing.chi", 0},
		{"arena_without_capacity", "03/arena_missing_capacity.chi", 0},
		{"fn_colon_return", "03/fn_colon_return_type.chi", 0},
		{"for_in_without_range", "03/for_in_without_range.chi", 0},
		{"slice_range_index", "03/slice_range_index.chi", 0},
		// E4026, E4028, E4024
		{"missing_match_arm", "07/match_missing_arm_e4026.chi", 0},
		{"question_wrong_result", "07/question_in_main_e4028.chi", 0},
		{"pattern_without_union", "07/match_pattern_without_union_e4024.chi", 0},
		// E4001
		{"is_utf8_str", "10/is_utf8_str_arg.chi", 0},
		{"int_literal_for_float", "05/union_payload_int_for_float_e4001.chi", 0},
		// E1008, E1005, E1006, E1004
		{"invalid_escape", "02/string_invalid_escape.chi", 0},
		{"semicolon", "02/semicolon_rejected.chi", 0},
		{"block_comment", "02/block_comment.chi", 0},
		{"while_loop_do", "02/reserved_while.chi", 0},
		{"const_static", "02/reserved_const.chi", 0},
		// E2010
		{"let_mut", "03/mode_let_mut.chi", 0},
		{"ref_arg", "03/mode_ref_arg.chi", 0},
		{"mode_before_param", "03/mode_before_parameter_name.chi", 0},
		{"mode_elsewhere", "03/mode_ref_return_type.chi", 0},
		// E2006
		{"struct_field_comma", "03/struct_field_trailing_comma.chi", 0},
		{"stmt_on_brace_line", "03/block_stmt_same_line_as_brace.chi", 0},
		{"brace_own_line", "03/match_arm_brace_own_line.chi", 0},
		// E2003, E2007, E2008, E2009
		{"else_own_line", "02/newline_else_own_line.chi", 0},
		{"line_starts_with_op", "02/newline_leading_plus.chi", 0},
		{"line_starts_with_question", "02/op_question_at_line_start_e2007.chi", 0},
		{"nl_in_list", "03/case_value_multiline_no_final_comma.chi", 0},
		{"expr_stmt", "03/expr_stmt_implicit_return.chi", 0},
		{"if_expr", "03/if_expr_in_let.chi", 0},
		// E3003, E3004
		{"bad_snake_case", "04/naming_fn_camel_case.chi", 0},
		{"bad_pascal_case", "04/naming_struct_snake_case.chi", 0},
		// E6001, E6003
		{"implicit_copy", "05/explicit_copy_argument_e6001.chi", 0},
		{"copy_view", "09/view_e6003_copy_slice.chi", 0},
		{"copy_arena", "09/arena_e6003_as_value.chi", 0},
		{"copy_pool", "09/pool_copy_e6003.chi", 0},
		// E4020
		{"extern_struct_no_mode", "05/type_pos_extern_param_struct.chi", 0},
		{"view_param_no_mode", "05/type_pos_param_slice_no_mode.chi", 0},
		{"return_str", "05/type_pos_return_str.chi", 0},
		{"return_view_or_managed", "05/type_pos_return_pool.chi", 0},
		// E4021, E5009, E4022
		{"missing_mut_arg", "06/mode_e4021_missing_user_fn.chi", 0},
		{"extra_mut_arg", "06/mode_e4021_extra_value_param.chi", 0},
		{"overlapping_mut", "08/borrow_e5009_binary_rhs.chi", 0},
		{"view_or_managed_no_init", "07/decl_e4022_slice_no_init.chi", 0},
		{"str_no_init", "07/decl_e4022_str_no_init.chi", 0},
		// 21.7
		{"soa_syntax_e2001", "03/soa_type_ident_e2001.chi", 0},
		{"soa_bad_elem_e4020", "21/soa_element_primitive_e4020.chi", 0},
		{"soa_borrow_elem_e5012", "21/soa_borrow_mut_elem_e5012.chi", 0},
		{"soa_layout_mismatch_e4001", "21/soa_mismatch_array_type_e4001.chi", 0},
		{"soa_column_value_e4005", "21/soa_column_whole_access_e4005.chi", 0},
		// 22.7
		{"vec_mul_vec_e4002", "22/vec2_mul_vec2_e4002.chi", 0},
		{"vec_div_vec_e4002", "22/vec2_div_vec2_e4002.chi", 0},
		{"scalar_div_vec_e4002", "22/vec2_scalar_div_vec2_e4002.chi", 0},
		{"vec_call_e3005", "22/vec2_call_e3005.chi", 0},
		{"swizzle_target_e5008", "22/swizzle_assign_target_e5008.chi", 0},
		// 24.10
		{"call_type_args_e2001", "24/call_type_args_e2001.chi", 0},
		{"type_param_op_e4002", "24/body_op_eq_e4002.chi", 0},
		{"type_param_field_e4005", "24/body_field_e4005.chi", 0},
		{"type_param_zeroed_e4020", "24/body_zeroed_array_e4020.chi", 0},
		{"type_param_alloc_zeroed_e4020", "24/body_alloc_zeroed_type_param_e4020.chi", 0},
		// 25.7
		{"map_key_type_param_e4020", "25/map_key_type_param_e4020.chi", 0},
		{"map_type_missing_brackets_e2001", "25/map_type_missing_brackets_e2001.chi", 0},
		{"map_copy_let_e6003", "25/map_copy_let_e6003.chi", 0},
		{"map_uninit_e4022", "25/map_uninit_e4022.chi", 0},
		{"map_len_e4005", "25/map_len_e4005.chi", 0},
		{"map_loop_clear_e5011", "25/map_loop_clear_e5011.chi", 0},
		// 26.8
		{"move_missing_arg_e4021", "26/move_param_with_mut_arg_e4021.chi", 0},
		{"move_extra_arg_e4021", "26/move_arg_for_ref_param_e4021.chi", 0},
		{"move_wrong_place_e2010", "26/move_in_parens_e2010.chi", 0},
		{"resource_unended_e5014", "26/defer_way_out_return_before_e5014.chi", 0},
		{"resource_state_mismatch_e5015", "26/state_mismatch_match_two_arms_e5015.chi", 0},
		{"try_after_move_e5016", "26/try_after_move_sibling_e5016.chi", 0},
		{"try_after_extern_resource_e5016", "26/try_after_extern_resource_e5016.chi", 0},
		{"resource_use_try_e6004", "26/resource_use_try_e6004.chi", 0},
		{"resource_use_init_e6004", "26/resource_use_init_e6004.chi", 0},
		{"move_ref_param_e6005", "26/move_ref_param_e6005.chi", 0},
		{"resource_temp_ref_e6006", "26/resource_temp_ref_e6006.chi", 0},
		{"move_overlap_e5009", "26/move_overlap_before_e5009.chi", 0},
		// 13.5, E5009 at a mut
		{"mut_overlaps_move_e5009", "26/move_overlap_mut_and_move_e5009.chi", 0},
		// 27.7
		{"extern_result_resource_e4020", "27/extern_result_resource_e4020.chi", 0},
		{"extern_mut_bool_e4020", "27/extern_mut_bool_e4020.chi", 0},
		{"extern_mut_slice_bool_e4020", "27/extern_mut_slice_bool_e4020.chi", 0},
		{"extern_ref_list_e4020", "27/extern_ref_list_e4020.chi", 0},
		// Multi-error program: due diagnostic tied to single entry
		{"multi_error_soa_non_struct", "17/doubtful_soa_column_array_e4020.chi", 0},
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
			fullPath := cur + "/" + tc.path
			raw, err := os.ReadFile(filepath.FromSlash(fullPath))
			if err != nil {
				t.Fatalf("reading %s: %v", fullPath, err)
			}
			hdr, issues := parseTestHeader(raw)
			if len(issues) > 0 {
				t.Fatalf("%s:%d: %s", fullPath, issues[0].line, issues[0].msg)
			}
			base := filepath.Base(fullPath)
			withHelp := buildStderr(base, hdr, -1)
			if err := checkCompileErrorDiagnosticsForPath(withHelp, base, fullPath, hdr); err != nil {
				t.Fatalf("with help line failed: %v", err)
			}
			withoutHelp := buildStderr(base, hdr, tc.diagIdx)
			err = checkCompileErrorDiagnosticsForPath(withoutHelp, base, fullPath, hdr)
			if err == nil {
				t.Fatalf("omitting required help line for %s (diag %d) unexpectedly passed", fullPath, tc.diagIdx)
			}
			if !strings.Contains(err.Error(), "missing required help line") {
				t.Fatalf("unexpected error when omitting help line for %s: %v", fullPath, err)
			}
		})
	}

	// Verify multi-error program allows omitting help on its non-due E4020 (index 1: type Boxed = distinct Box).
	t.Run("multi_error_non_due_allows_no_help", func(t *testing.T) {
		t.Parallel()
		p := cur + "/17/no_primitive_type_still_checked.chi"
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

type helpContentCase struct {
	rule     string             // spec rule (13.5, 21.7, 22.7, 23.13, 24.10, 25.7, 26.8, 27.7, 28.7, 29.6, 31.4)
	trigger  string             // short name of the table row
	code     string             // expected compile error code (13.4, 13.5)
	path     string             // path under tests/<currentVersion>/; mutually exclusive with src
	src      string             // inline program when no corpus file exists for the row
	contains []string           // definite tokens required in the help: text
	absent   []string           // tokens that must not appear in the help: text
	ordered  []string           // definite tokens required in order in the help: text
	check    func(string) error // optional extra check on the help: text
}

// checkExclusiveRange verifies that help contains a ".." token that is not
// followed by "=" (and not part of "...").
func checkExclusiveRange(help string) error {
	for i := 0; i+1 < len(help); i++ {
		if help[i] == '.' && help[i+1] == '.' {
			beforeDot := i > 0 && help[i-1] == '.'
			afterEqOrDot := i+2 < len(help) && (help[i+2] == '=' || help[i+2] == '.')
			if !beforeDot && !afterEqOrDot {
				return nil
			}
		}
	}
	return fmt.Errorf("help text %q does not contain \"..\" not followed by \"=\" (13.5)", help)
}

// helpContentCases checks the definite tokens (program names, functions, types,
// files, operators or keywords) required by the help tables of rules 13.5,
// 21.7, 22.7, 23.13, 24.10, 25.7, 26.8, 27.7, 28.7, 29.6 and 31.4 without fixing the wording.
// Rows for which no such definite token follows from the specification are
// omitted.
var helpContentCases = []helpContentCase{
	// Rule 13.5
	{"13.5", "a_len_call", "E2002", "03/array_len_call_rejected.chi", "", []string{".len"}, nil, nil, nil},
	{"13.5", "and_and", "E1003", "02/disallowed_and_and.chi", "", []string{"and"}, nil, nil, nil},
	{"13.5", "or_or", "E1003", "02/disallowed_or_or.chi", "", []string{"or"}, nil, nil, nil},
	{"13.5", "bang", "E1003", "02/disallowed_bang.chi", "", []string{"not"}, nil, nil, nil},
	{"13.5", "inc", "E1003", "02/disallowed_inc.chi", "", []string{"+="}, nil, nil, nil},
	{"13.5", "dec", "E1003", "02/disallowed_dec_longest_match.chi", "", []string{"-="}, nil, nil, nil},
	{"13.5", "walrus", "E1003", "02/disallowed_walrus.chi", "", []string{"let", "var"}, nil, nil, nil},
	{"13.5", "inclusive_range", "E1003", "02/disallowed_inclusive_range.chi", "", []string{"for"}, nil, nil, checkExclusiveRange},
	{"13.5", "question_dot", "E1003", "02/op_question_dot_e1003.chi", "", []string{"let", ".."}, nil, nil, nil},
	{"13.5", "question_question", "E1003", "02/op_question_question_e1003.chi", "", []string{"match", "None"}, nil, nil, nil},
	{"13.5", "ternary", "E2001", "03/disallowed_ternary.chi", "", []string{"select", "if"}, nil, nil, nil},
	{"13.5", "missing_match_arms_order", "E4026", "07/match_missing_two_arms_one_error_e4026.chi", "", nil, nil, []string{"Red", "Green"}, nil},
	{"13.5", "missing_match_arms_option", "E4026", "", "fn show(o: Option[i64]) {\n    match o {}\n}\n\nfn main() {}\n", nil, nil, []string{"None", "Some"}, nil},
	{"13.5", "missing_match_arms_result", "E4026", "", "fn show(r: Result[i64, bool]) {\n    match r {}\n}\n\nfn main() {}\n", nil, nil, []string{"Ok", "Err"}, nil},
	{"13.5", "question_wrong_result", "E4028", "07/question_in_main_e4028.chi", "", []string{"ok_or", "match"}, nil, nil, nil},
	{"13.5", "type_without_distinct", "E2001", "03/distinct_without_distinct.chi", "", []string{"distinct"}, nil, nil, nil},
	{"13.5", "extern_without_string", "E2001", "03/extern_without_name.chi", "", []string{`extern "`}, nil, nil, nil},
	{"13.5", "match_arm_else", "E2001", "03/match_arm_else.chi", "", []string{"match"}, nil, nil, nil},
	{"13.5", "unary_amp", "E1003", "02/disallowed_unary_amp.chi", "", []string{"mut"}, nil, nil, nil},
	{"13.5", "is_utf8_str", "E4001", "10/is_utf8_str_arg.chi", "", []string{"u8"}, nil, nil, nil},
	{"31.4", "byte_not_closed", "E1009", "31/not_closed_e1009.chi", "", []string{`'\''`}, nil, nil, nil},
	{"31.4", "byte_empty", "E1009", "31/empty_e1009.chi", "", []string{`""`}, nil, nil, nil},
	{"31.4", "byte_multi", "E1009", "31/two_chars_e1009.chi", "", []string{`"..."`}, nil, nil, nil},
	{"31.4", "byte_wrong_escape", "E1009", "31/wrong_escape_quote_e1009.chi", "", []string{`\n`, `\t`, `\\`, `\'`, `'"'`}, nil, nil, nil},
	{"31.4", "byte_non_ascii", "E1001", "31/closed_non_ascii_e1001.chi", "", []string{`"é"`}, nil, nil, nil},
	{"13.5", "invalid_escape", "E1008", "02/string_invalid_escape.chi", "", []string{`\n`, `\t`, `\\`, `\"`, `\u{`}, nil, nil, nil},
	{"13.5", "semicolon", "E1005", "02/semicolon_rejected.chi", "", []string{";", "for"}, nil, nil, nil},
	{"13.5", "block_comment", "E1006", "02/block_comment.chi", "", []string{"//"}, nil, nil, nil},
	{"13.5", "while_loop_do", "E1004", "02/reserved_while.chi", "", []string{"for"}, nil, nil, nil},
	{"13.5", "let_mut", "E2010", "03/mode_let_mut.chi", "", []string{"var"}, nil, nil, nil},
	{"13.5", "ref_arg", "E2010", "03/mode_ref_arg.chi", "", []string{"ref"}, nil, nil, nil},
	{"13.5", "mode_before_param", "E2010", "03/mode_before_parameter_name.chi", "", []string{": ref"}, []string{": mut"}, nil, nil},
	{"13.5", "mode_mut_before_param", "E2010", "03/mode_mut_before_parameter_name.chi", "", []string{": mut"}, []string{": ref"}, nil, nil},
	{"13.5", "mode_elsewhere", "E2010", "03/mode_ref_return_type.chi", "", []string{"ref", "mut"}, nil, nil, nil},
	{"13.5", "type_without_brackets", "E2001", "03/type_brackets_option_param_missing.chi", "", []string{"[", "]"}, nil, nil, nil},
	{"13.5", "arena_without_capacity", "E2001", "03/arena_missing_capacity.chi", "", []string{"arena", "("}, nil, nil, nil},
	{"13.5", "const_static", "E1004", "02/reserved_const.chi", "", []string{"let"}, nil, nil, nil},
	{"13.5", "fn_colon_return", "E2001", "03/fn_colon_return_type.chi", "", []string{"->"}, nil, nil, nil},
	{"13.5", "struct_field_comma", "E2006", "03/struct_field_trailing_comma.chi", "", []string{","}, nil, nil, nil},
	{"13.5", "for_in_without_range", "E2001", "03/for_in_without_range.chi", "", []string{"for", ".."}, nil, nil, nil},
	{"13.5", "else_own_line", "E2003", "02/newline_else_own_line.chi", "", []string{"} else {"}, nil, nil, nil},
	{"13.5", "brace_own_line", "E2006", "03/match_arm_brace_own_line.chi", "", []string{"{"}, nil, nil, nil},
	{"13.5", "line_starts_with_question", "E2007", "02/op_question_at_line_start_e2007.chi", "", []string{"?"}, nil, nil, nil},
	{"13.5", "nl_in_list", "E2007", "03/case_value_multiline_no_final_comma.chi", "", []string{","}, nil, nil, nil},
	{"13.5", "expr_stmt", "E2008", "03/expr_stmt_implicit_return.chi", "", []string{"return"}, nil, nil, nil},
	{"13.5", "if_expr", "E2009", "03/if_expr_in_let.chi", "", []string{"if", "select"}, nil, nil, nil},
	{"13.5", "match_expr", "E2009", "", "fn f(x: Option[i32]) -> i32 {\n    let y = match x {\n        None {\n            return 0\n        }\n        Some(v) {\n            return v\n        }\n    }\n    return y\n}\n\nfn main() {}\n", []string{"match", "let"}, nil, nil, nil},
	{"13.5", "bad_snake_case", "E3003", "04/naming_param_camel_case.chi", "", []string{"delta_time"}, nil, nil, nil},
	{"13.5", "bad_snake_case_acronym", "E3003", "", "fn HTTPServer2() {}\n\nfn main() {}\n", []string{"http_server2"}, nil, nil, nil},
	{"13.5", "bad_pascal_case", "E3004", "04/naming_union_snake_case.chi", "", []string{"Shape"}, nil, nil, nil},
	{"13.5", "bad_pascal_case_underscores", "E3004", "", "struct Kind_of__X {\n    x: i32\n}\n\nfn main() {}\n", []string{"KindOfX"}, nil, nil, nil},
	{"13.5", "implicit_copy", "E6001", "05/explicit_copy_argument_e6001.chi", "", []string{"copy("}, nil, nil, nil},
	{"13.5", "copy_arena", "E6003", "09/arena_e6003_as_value.chi", "", []string{"mut"}, nil, nil, nil},
	{"13.5", "copy_pool", "E6003", "09/pool_copy_e6003.chi", "", []string{"ref", "mut", "get", ".rows"}, nil, nil, nil},
	{"13.5", "view_param_no_mode", "E4020", "05/type_pos_param_slice_no_mode.chi", "", []string{"ref", "mut"}, nil, nil, nil},
	// Strict on purpose: a help that offers `mut` for a `str` would be wrong.
	{"13.5", "str_param_no_mode", "E4020", "", "fn show(s: str) {}\n\nfn main() {}\n", []string{"ref"}, []string{"mut"}, nil, nil},
	{"13.5", "return_str", "E4020", "05/type_pos_return_str.chi", "", []string{"u8", "mut"}, nil, nil, nil},
	{"13.5", "return_view_or_managed", "E4020", "05/type_pos_return_pool.chi", "", []string{"mut"}, nil, nil, nil},
	{"13.5", "missing_mut_arg", "E4021", "06/mode_e4021_missing_user_fn.chi", "", []string{"mut"}, nil, nil, nil},
	{"13.5", "extra_mut_arg", "E4021", "06/mode_e4021_extra_value_param.chi", "", []string{"mut"}, nil, nil, nil},
	{"13.5", "overlapping_mut", "E5009", "08/borrow_e5009_binary_rhs.chi", "", []string{"mut", "let"}, nil, nil, nil},
	{"13.5", "slice_no_init", "E4022", "07/decl_e4022_slice_no_init.chi", "", []string{"alloc_zeroed"}, nil, nil, nil},
	{"13.5", "list_no_init", "E4022", "07/decl_e4022_list_no_init.chi", "", []string{"alloc_list"}, nil, nil, nil},
	{"13.5", "pool_no_init", "E4022", "07/decl_e4022_pool_no_init.chi", "", []string{"alloc_pool"}, nil, nil, nil},
	{"13.5", "str_no_init", "E4022", "07/decl_e4022_str_no_init.chi", "", []string{"let", `"`}, nil, nil, nil},
	{"13.5", "int_literal_for_float", "E4001", "05/union_payload_int_for_float_e4001.chi", "", []string{"2.0"}, nil, nil, nil},

	// Rule 21.7
	{"21.7", "soa_syntax_e2001", "E2001", "03/soa_type_ident_e2001.chi", "", []string{"soa ["}, nil, nil, nil},
	{"21.7", "soa_borrow_elem_e5012", "E5012", "21/soa_borrow_mut_elem_e5012.chi", "", []string{"let", "var", "copy"}, nil, nil, nil},

	// Rule 22.7
	{"22.7", "vec_mul_vec_e4002", "E4002", "22/vec2_mul_vec2_e4002.chi", "", []string{"dot"}, nil, nil, nil},
	{"22.7", "vec_call_e3005", "E3005", "22/vec2_call_e3005.chi", "", []string{"Vec2", "{"}, nil, nil, nil},

	// Rule 23.13
	{"23.13", "call_without_import_e2002", "E2002", "23/call_without_import_e2002/main.chi", "", []string{"score.chi", "import score"}, nil, nil, nil},
	{"23.13", "import_syntax_e2001", "E2001", "23/import_as_e2001/main.chi", "", []string{"import", ".chi"}, nil, nil, nil},
	{"23.13", "missing_module_e3008", "E3008", "23/missing_module_e3008/main.chi", "", []string{"lost.chi"}, nil, nil, nil},
	{"23.13", "private_decl_e3010", "E3010", "23/private_fn_e3010/main.chi", "", []string{"pub"}, nil, nil, nil},
	{"23.13", "private_type_e3011", "E3011", "23/pub_fn_private_result_e3011/main.chi", "", []string{"pub"}, nil, nil, nil},

	// Rule 24.10
	{"24.10", "type_param_zeroed_e4020", "E4020", "24/body_zeroed_array_e4020.chi", "", []string{"filled", "alloc_filled", "None", "Option"}, nil, nil, nil},

	// Rule 25.7
	{"25.7", "map_type_missing_brackets_e2001", "E2001", "25/map_type_missing_brackets_e2001.chi", "", []string{"Map["}, nil, nil, nil},
	{"25.7", "map_key_type_param_e4020", "E4020", "25/map_key_type_param_e4020.chi", "", []string{"bool"}, nil, nil, nil},
	{"25.7", "map_copy_let_e6003", "E6003", "25/map_copy_let_e6003.chi", "", []string{"ref", "mut"}, nil, nil, nil},
	{"25.7", "map_uninit_e4022", "E4022", "25/map_uninit_e4022.chi", "", []string{"alloc_map"}, nil, nil, nil},
	{"25.7", "map_len_e4005", "E4005", "25/map_len_e4005.chi", "", []string{".keys.len"}, nil, nil, nil},

	// Rule 26.8
	{"26.8", "move_missing_arg_e4021", "E4021", "26/move_param_with_mut_arg_e4021.chi", "", []string{"move"}, nil, nil, nil},
	{"26.8", "move_extra_arg_e4021", "E4021", "26/move_arg_for_ref_param_e4021.chi", "", []string{"mut"}, nil, nil, nil},
	{"26.8", "move_wrong_place_e2010", "E2010", "26/move_in_parens_e2010.chi", "", []string{"move", "let", "var", "return", "match"}, nil, nil, nil},
	{"26.8", "resource_unended_e5014", "E5014", "26/defer_way_out_return_before_e5014.chi", "", []string{"defer"}, nil, nil, nil},
	{"26.8", "try_after_move_e5016", "E5016", "26/try_after_move_sibling_e5016.chi", "", []string{"match", "?"}, nil, nil, nil},
	{"26.8", "try_after_extern_resource_e5016", "E5016", "26/try_after_extern_resource_e5016.chi", "", []string{"defer"}, nil, nil, nil},
	{"26.8", "resource_use_try_e6004", "E6004", "26/resource_use_try_e6004.chi", "", []string{"match", "move", "?"}, nil, nil, nil},
	{"26.8", "resource_use_init_e6004", "E6004", "26/resource_use_init_e6004.chi", "", []string{"move"}, nil, nil, nil},
	{"26.8", "move_ref_param_e6005", "E6005", "26/move_ref_param_e6005.chi", "", []string{"ref", "mut", "move"}, nil, nil, nil},

	// Rule 27.7
	{"27.7", "extern_result_resource_e4020", "E4020", "27/extern_result_resource_e4020.chi", "", []string{"Option[", "None"}, nil, nil, nil},
	{"27.7", "extern_ref_list_e4020", "E4020", "27/extern_ref_list_e4020.chi", "", []string{"ref", "mut", "[]"}, nil, nil, nil},
	{"27.7", "extern_struct_no_mode_e4020", "E4020", "05/type_pos_extern_param_struct.chi", "", []string{"ref"}, nil, nil, nil},

	// Rule 28.7
	{"28.7", "lanes_scalar_op_e4001", "E4001", "28/mul_scalar_right_e4001.chi", "", []string{"filled"}, nil, nil, nil},
	{"28.7", "conv_f32_to_lanes_e3005", "E3005", "28/conv_f32_to_lanes_e3005.chi", "", []string{"filled"}, nil, nil, nil},
	{"28.7", "conv_bool_to_mask_e3005", "E3005", "28/conv_bool_to_mask_e3005.chi", "", []string{"filled"}, nil, nil, nil},
	{"28.7", "lt_filled_e4009", "E4009", "28/lt_filled_e4009.chi", "", []string{"filled"}, nil, nil, nil},
	{"28.7", "mask_if_cond_e4003", "E4003", "28/mask_if_cond_e4003.chi", "", []string{"any_of", "all_of", "&", "|", "~"}, nil, nil, nil},
	{"28.7", "lane_assign_e5008", "E5008", "28/lane_assign_e5008.chi", "", []string{"select"}, nil, nil, nil},

	// Rule 29.6
	{"29.6", "source_arena_e5018", "E5018", "29/source_arena_e5018.chi", "", []string{"@noalloc", "List", "[]"}, nil, nil, nil},
	{"29.6", "source_unmarked_extern_e5018", "E5018", "29/source_unmarked_extern_e5018.chi", "", []string{"@noalloc"}, nil, nil, nil},
	{"29.6", "transitive_one_call_e5018", "E5018", "29/transitive_one_call_e5018.chi", "", nil, nil, []string{"fill_row", "arena"}, nil},
	{"29.6", "token_at_alone_e1003", "E1003", "29/token_at_alone_e1003.chi", "", []string{"@", "noalloc"}, nil, nil, nil},
	{"29.6", "place_same_line_fn_e2001", "E2001", "29/place_same_line_fn_e2001.chi", "", []string{"@noalloc"}, nil, nil, nil},

	// Rule 31.4
	{"31.4", "two_chars_e1009", "E1009", "31/two_chars_e1009.chi", "", []string{`"`}, nil, nil, nil},
	{"31.4", "empty_e1009", "E1009", "31/empty_e1009.chi", "", []string{`""`}, nil, nil, nil},
	{"31.4", "not_closed_e1009", "E1009", "31/not_closed_e1009.chi", "", []string{`'\''`}, nil, nil, nil},
	{"31.4", "wrong_escape_unicode_e1009", "E1009", "31/wrong_escape_unicode_e1009.chi", "", []string{`\n`, `\t`, `\\`, `\'`}, nil, nil, nil},
	{"31.4", "closed_non_ascii_e1001", "E1001", "31/closed_non_ascii_e1001.chi", "", []string{"UTF-8"}, nil, nil, nil},
}

// extractDiagnosticHelp returns the error code and help: text (without the
// "help: " prefix) of the 0-based diagIdx-th compile error in stderr
// (rule 13.1, 13.5).
func extractDiagnosticHelp(stderr string, diagIdx int) (string, string, error) {
	lines, err := splitStderrLines(stderr)
	if err != nil {
		return "", "", err
	}
	cur := -1
	for i := 0; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "error[") {
			cur++
			if cur == diagIdx {
				end := strings.IndexByte(lines[i], ']')
				if end <= len("error[") {
					return "", "", fmt.Errorf("malformed error line %q", lines[i])
				}
				code := lines[i][len("error["):end]
				if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "help: ") {
					return code, strings.TrimPrefix(lines[i+1], "help: "), nil
				}
				return "", "", fmt.Errorf("diagnostic %d has no help line in %q", diagIdx+1, stderr)
			}
		}
	}
	return "", "", fmt.Errorf("diagnostic %d not found in %q", diagIdx+1, stderr)
}

// helpTokenIndex returns where tok starts in help, or -1. An identifier token
// only counts as a whole word: "or" is not in "for" and "and" is not in "and2".
func helpTokenIndex(help, tok string) int {
	part := func(i int) bool {
		return i >= 0 && i < len(help) && isIdentPart(help[i])
	}
	word := len(tok) > 0
	for i := 0; i < len(tok); i++ {
		if !isIdentPart(tok[i]) {
			word = false
			break
		}
	}
	for from := 0; ; {
		i := strings.Index(help[from:], tok)
		if i < 0 {
			return -1
		}
		i += from
		if !word || !part(i-1) && !part(i+len(tok)) {
			return i
		}
		from = i + 1
	}
}

// checkHelpContent checks that help contains every token in contains, none of
// the tokens in absent, and every token in ordered in that order (rule 13.5).
func checkHelpContent(help string, contains, absent, ordered []string) error {
	for _, tok := range contains {
		if helpTokenIndex(help, tok) < 0 {
			return fmt.Errorf("help text %q does not contain %q (13.5)", help, tok)
		}
	}
	for _, tok := range absent {
		if helpTokenIndex(help, tok) >= 0 {
			return fmt.Errorf("help text %q must not contain %q (13.5)", help, tok)
		}
	}
	pos := 0
	for _, tok := range ordered {
		i := helpTokenIndex(help[pos:], tok)
		if i < 0 {
			return fmt.Errorf("help text %q does not contain %q in order %v (13.5)", help, tok, ordered)
		}
		pos += i + len(tok)
	}
	return nil
}

// TestCheckHelpContent checks the helper that verifies required definite tokens
// and token order in help: lines (rule 13.5).
func TestCheckHelpContent(t *testing.T) {
	t.Parallel()
	code, help, err := extractDiagnosticHelp("error[E4026] a.chi:1:1: missing arms\nhelp: write arms for Red, Green\n", 0)
	if err != nil {
		t.Fatalf("extractDiagnosticHelp: %v", err)
	}
	if code != "E4026" {
		t.Fatalf("got code %q, want E4026", code)
	}
	if err := checkHelpContent(help, []string{"Red"}, []string{"Blue"}, []string{"Red", "Green"}); err != nil {
		t.Fatalf("valid help failed: %v", err)
	}
	checkErrSubstr(t, checkHelpContent(help, []string{"Blue"}, nil, nil), `does not contain "Blue"`)
	checkErrSubstr(t, checkHelpContent(help, []string{"arm"}, nil, nil), `does not contain "arm"`)
	checkErrSubstr(t, checkHelpContent(help, nil, []string{"Red"}, nil), `must not contain "Red"`)
	checkErrSubstr(t, checkHelpContent("loop with for", []string{"or"}, nil, nil), `does not contain "or"`)
	checkErrSubstr(t, checkHelpContent("use and2 instead", []string{"and"}, nil, nil), `does not contain "and"`)
	checkErrSubstr(t, checkHelpContent(help, nil, nil, []string{"Green", "Red"}), `does not contain "Red" in order`)
	if err := checkExclusiveRange("write a..(b + 1)"); err != nil {
		t.Fatalf("checkExclusiveRange failed on valid help: %v", err)
	}
	checkErrSubstr(t, checkExclusiveRange("no ..= operator"), `does not contain ".."`)
	checkErrSubstr(t, checkExclusiveRange("write ... instead"), `does not contain ".."`)
	_, _, missingErr := extractDiagnosticHelp("error[E4026] a.chi:1:1: missing arms\n", 0)
	checkErrSubstr(t, missingErr, "has no help line")
}

// inOlderSuite says whether a suite before the current one has the program.
func inOlderSuite(path string) bool {
	for _, v := range suiteVersions[:len(suiteVersions)-1] {
		if _, err := os.Stat(filepath.FromSlash(v + "/" + path)); err == nil {
			return true
		}
	}
	return false
}

// TestCompilerHelpContent checks that the compiler's help: line for each row in
// helpContentCases (rules 13.5, 21.7, 22.7, 23.13, 24.10, 25.7, 26.8, 27.7, 28.7, 29.6, 31.4)
// has the expected error code and names the definite tokens required by the
// specification.
func TestCompilerHelpContent(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})
	cur := currentVersion()
	all, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := loadConformanceListMode("../compiler/conformance.txt", all, true)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range helpContentCases {
		tc := tc
		t.Run(tc.rule+"/"+tc.trigger, func(t *testing.T) {
			t.Parallel()
			if tc.code == "" {
				t.Fatalf("missing expected code for %s/%s", tc.rule, tc.trigger)
			}
			dir := t.TempDir()
			var baseName string
			if tc.path != "" {
				relPath := cur + "/" + tc.path
				// The compiler may still implement an older version: a program
				// that only the current one has waits until the compiler lists it.
				if !listed[relPath] && !inOlderSuite(tc.path) {
					t.Skipf("the compiler does not list %s, which no older suite has", relPath)
				}
				raw, err := os.ReadFile(filepath.FromSlash(relPath))
				if err != nil {
					t.Fatalf("reading %s: %v", relPath, err)
				}
				baseName, err = stageTestProgram(dir, relPath, raw)
				if err != nil {
					t.Fatalf("staging %s: %v", relPath, err)
				}
			} else {
				baseName = "a.chi"
				writeCLIFile(t, filepath.Join(dir, baseName), tc.src)
			}

			res := runner.execCmd(dir, runner.bin, "build", baseName, "--virtual-clock")
			if err := runner.checkExecOK(res, 1, "build", nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "" {
				t.Fatalf("expected empty stdout, got %q", res.stdout)
			}
			gotCode, help, err := extractDiagnosticHelp(res.stderr, 0)
			if err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
			if gotCode != tc.code {
				t.Fatal(formatFailure(fmt.Sprintf("got error code %s, want %s", gotCode, tc.code), res, nil))
			}
			if err := checkHelpContent(help, tc.contains, tc.absent, tc.ordered); err != nil {
				t.Fatal(formatFailure(err.Error(), res, nil))
			}
			if tc.check != nil {
				if err := tc.check(help); err != nil {
					t.Fatal(formatFailure(err.Error(), res, nil))
				}
			}
		})
	}
}
