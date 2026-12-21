package cgen

import (
	"regexp"
	"strings"
	"testing"
)

// Rule 14.5. Keep C constants out of division, remainder and shift
// expressions. A C compiler can suppress warnings in unreachable code.
func TestCConstantOperandStorage(t *testing.T) {
	const preamble = "let value: i64 = 9\nlet divisor: i64 = 3\nlet amount: u64 = 3\n\nfn main() {\n    var result: i64 = 9\n"
	const temp = `chdt_[0-9a-z]+`
	for _, tc := range []struct {
		name, literals, globals, operator string
	}{
		{"division", "9 / 3", "value / divisor", " / "},
		{"remainder", "9 % 3", "value % divisor", " % "},
		{"checked_div", "checked_div(9, 3)", "checked_div(value, divisor)", " / "},
		{"checked_rem", "checked_rem(9, 3)", "checked_rem(value, divisor)", " % "},
		{"left_shift", "9 << 3", "value << amount", " << (int)"},
		{"right_shift", "9 >> 3", "value >> amount", " >> (int)"},
		{"divide_assign", "result /= 3", "result /= divisor", " / "},
		{"remainder_assign", "result %= 3", "result %= divisor", " % "},
		{"left_shift_assign", "result <<= 3", "result <<= amount", " << (int)"},
		{"right_shift_assign", "result >>= 3", "result >>= amount", " >> (int)"},
		{"wrapping_shl", "wrapping_shl(9, 3)", "wrapping_shl(value, amount)", " << (int)"},
	} {
		want := regexp.MustCompile(`\b` + temp + regexp.QuoteMeta(tc.operator) + temp + `\b`)
		for _, operands := range []struct{ name, statement string }{
			{"literals", tc.literals},
			{"globals", tc.globals},
		} {
			t.Run(tc.name+"/"+operands.name, func(t *testing.T) {
				statement := operands.statement
				if !strings.Contains(statement, "=") {
					statement = "let value_of = " + statement
				}
				source := preamble + "    " + statement + "\n}\n"
				var out strings.Builder
				_, diagnostic, err := Translate(parse(t, source), "operands.chi", false, &out)
				if diagnostic != nil || err != nil {
					t.Fatalf("translate: %v, %v", diagnostic, err)
				}
				if !want.MatchString(out.String()) {
					t.Errorf("%s: expected two temporary operands for %q", operands.statement, tc.operator)
				}
			})
		}
	}
}
