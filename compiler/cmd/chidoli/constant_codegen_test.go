package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 14.5. A shallow nonzero field isolates the type-depth limit from
// the initializer's designator length.
func TestConstantDataDepth(t *testing.T) {
	for _, depth := range []int{256, 257} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			source := fmt.Sprintf(`struct Deep {
    number: u8
    nested: %su8
}

let data = Deep{number: 7, nested: zeroed()}
let zeros = Deep{number: 0, nested: zeroed()}

fn main() {
    print(data.number)
    print(data.nested.len)
    print(zeros.number)
}
`, strings.Repeat("[1]", depth-1))
			cFile := filepath.Join(t.TempDir(), "depth.c")
			runProgram(t, source, "7\n1\n0\n", "", "--emit-c", cFile)
			c, err := os.ReadFile(cFile)
			if err != nil {
				t.Fatal(err)
			}
			code := string(c)
			if got := strings.Contains(code, "static const chdu_Deep chdu_data = {"); got != (depth == 256) {
				t.Errorf("depth %d has static initializer = %t", depth, got)
			}
			if got := strings.Contains(code, "(&chdu_data);"); got != (depth == 257) {
				t.Errorf("depth %d has startup initializer = %t", depth, got)
			}
			if !strings.Contains(code, "\nstatic chdu_Deep chdu_zeros;\n") || strings.Contains(code, "(&chdu_zeros);") {
				t.Errorf("depth %d did not use implicit zero storage", depth)
			}
		})
	}
}

// 5.5, 6.9, 14.3, 14.14. The named values fit in static initializers.
// Repeating each value 17 times exercises the same values at startup.
func TestConstantDataValues(t *testing.T) {
	const source = `type Narrow = distinct i8

struct Limits {
    tiny: Narrow
    small: i16
    medium: i32
    large: i64
    byte: u8
    word: u16
    dword: u32
    qword: u64
    flag: bool
    off: bool
}

union Choice {
    First(i16)
    Value(f32)
    Empty
}

union Flag {
    Off
    On
}

struct Cases {
    choice: Choice
    empty: Choice
    flag: Flag
    some: Option[i16]
    none: Option[i16]
    ok: Result[i64, bool]
    err: Result[i64, i16]
    zero: Choice
}

struct Grid {
    empty: [0]i64
    rows: [2][2]i64
}

let singles: [5]f32 = [-0.0, 1.40129846e-45, 1.0 / 0.0, -1.0 / 0.0, 0.0 / 0.0]
let doubles: [5]f64 = [-0.0, 4.9406564584124654e-324, 1.0 / 0.0, -1.0 / 0.0, 0.0 / 0.0]
let limits = Limits{
    tiny: Narrow(-128),
    small: -32768,
    medium: -2147483648,
    large: -9223372036854775808,
    byte: 255,
    word: 65535,
    dword: 4294967295,
    qword: 18446744073709551615,
    flag: true,
    off: false,
}
let cases = Cases{
    choice: Choice.Value(-0.0),
    empty: Choice.Empty,
    flag: Flag.On,
    some: Some(-32768),
    none: None,
    ok: Ok(-9223372036854775808),
    err: Err(-123),
    zero: zeroed(),
}
let grid = Grid{empty: filled(7), rows: [zeroed(), [8, 9]]}
let many_singles: [17][5]f32 = filled(copy(singles))
let many_doubles: [17][5]f64 = filled(copy(doubles))
let many_limits: [17]Limits = filled(limits)
let many_cases: [17]Cases = filled(cases)
let many_grids: [17]Grid = filled(copy(grid))

fn show_floats(a: ref []f32, b: ref []f64) {
    for i in 0..a.len {
        print(a[i])
        print(b[i])
    }
}

fn show_limits(x: ref Limits) {
    print(i8(x.tiny))
    print(x.small)
    print(x.medium)
    print(x.large)
    print(x.byte)
    print(x.word)
    print(x.dword)
    print(x.qword)
    print(x.flag)
    print(x.off)
}

fn show_choice(x: Choice) {
    match x {
        Choice.First(n) {
            print(n)
        }
        Choice.Value(n) {
            print(n)
        }
        Choice.Empty {
            print("empty")
        }
    }
}

fn show_cases(x: ref Cases) {
    show_choice(x.choice)
    show_choice(x.empty)
    show_choice(x.zero)
    match x.flag {
        Flag.Off {}
        Flag.On {
            print("on")
        }
    }
    match x.some {
        None {}
        Some(n) {
            print(n)
        }
    }
    match x.none {
        None {
            print("none")
        }
        Some(n) {
            print(n)
        }
    }
    match x.ok {
        Ok(n) {
            print(n)
        }
        Err(b) {
            print(b)
        }
    }
    match x.err {
        Ok(n) {
            print(n)
        }
        Err(n) {
            print(n)
        }
    }
}

fn one() -> i64 {
    return 1
}

fn show_rows(empty: ref []i64, row: ref [2]i64, last: ref i64) {
    print(empty.len)
    print(row.len)
    print(row[0])
    print(last)
}

fn main() {
    show_floats(singles, doubles)
    show_limits(limits)
    show_cases(cases)
    show_rows(grid.empty, grid.rows[0], grid.rows[one()][one()])
    print(grid.rows[one()].len)
    show_floats(many_singles[16], many_doubles[16])
    show_limits(many_limits[16])
    show_cases(many_cases[16])
    show_rows(many_grids[16].empty, many_grids[16].rows[0], many_grids[16].rows[one()][one()])
    print(many_grids[16].rows[one()].len)
}
`
	const once = "-0\n-0\n1.40129846e-45\n4.9406564584124654e-324\ninf\ninf\n-inf\n-inf\nnan\nnan\n" +
		"-128\n-32768\n-2147483648\n-9223372036854775808\n255\n65535\n4294967295\n18446744073709551615\ntrue\nfalse\n" +
		"-0\nempty\n0\non\n-32768\nnone\n-9223372036854775808\n-123\n0\n2\n0\n9\n2\n"
	cFile := filepath.Join(t.TempDir(), "constants.c")
	runProgram(t, source, strings.Repeat(once, 2), "", "--sanitize", "--emit-c", cFile)
	c, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	generated := string(c)
	for _, name := range []string{"singles", "doubles", "limits", "cases", "grid"} {
		if !strings.Contains(generated, " chdu_"+name+" = {") {
			t.Errorf("%s has no static initializer", name)
		}
	}
	for _, name := range []string{"many_singles", "many_doubles", "many_limits", "many_cases", "many_grids"} {
		if !strings.Contains(generated, "(&chdu_"+name+".e);") {
			t.Errorf("%s has no startup initializer", name)
		}
	}
}
