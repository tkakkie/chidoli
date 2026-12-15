package check

import (
	"bufio"
	"strconv"
	"strings"
	"testing"
)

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

	// List every generated user-code line in order, including each guard's
	// opening, stop call and closing brace, even when they share a source line.
	groups := []struct{ line, count int }{
		{1, 1},   // bump signature
		{2, 7},   // operands, checked addition and return
		{3, 2},   // unreachable and closing brace
		{4, 1},   // main signature
		{5, 2},   // literal and binding
		{6, 4},   // argument, temporary, fill loop and binding
		{7, 7},   // operands, checked addition and binding
		{8, 9},   // index, two bounds guards, element load and binding
		{9, 10},  // operands, two division guards, division and binding
		{10, 9},  // operand, two conversion guards, cast and binding
		{12, 2},  // argument load and widening cast
		{11, 9},  // parameter setup, budget guard, charge, call, release and binding
		{14, 7},  // operands, checked addition and assignment
		{15, 5},  // left comparison, short-circuit temporary and its opening if
		{16, 11}, // right comparison, including checked division
		{15, 3},  // short-circuit result, its closing brace and the source if
		{17, 8},  // range bounds (including checked addition) and for header
		{18, 14}, // indexed load, checked addition and assignment
		{19, 1},  // loop closing brace
		{20, 6},  // first arm's jump and closing brace, then else-if condition and header
		{21, 2},  // load and print
		{22, 1},  // else header
		{23, 2},  // load and print
		{24, 2},  // closing brace and branch join label
		{25, 1},  // main closing brace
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
