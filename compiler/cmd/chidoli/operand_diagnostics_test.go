package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"
)

// Rule 14.9. Direct operands must build silently with the normal C flags.
func TestScalarOperandDiagnostics(t *testing.T) {
	buildSilently := func(t *testing.T, source string) {
		t.Helper()
		dir := t.TempDir()
		path := testFile(t, filepath.Join(dir, "source.chi"), source, 0600)
		args := []string{"build", path, "-o", filepath.Join(dir, "program"), "--no-cache"}
		var diagnostics bytes.Buffer
		code := recoverInternal(&diagnostics, func() int { return run(args, &diagnostics) })
		if code != 0 || diagnostics.Len() != 0 {
			t.Fatalf("build exited %d with diagnostics:\n%s", code, &diagnostics)
		}
	}
	t.Run("comparisons", func(t *testing.T) {
		const source = `type Count = distinct i64
type Flag = distinct bool

let global: i64 = 3

fn compare(param: i64) {
    print(param == param)
    print(param != param)
    print(param < param)
    print(param <= param)
}

fn main() {
    let local: i64 = 3
    let flag: bool = true
    let count = Count(local)
    let distinct_flag = Flag(flag)
    compare(local)
    print(local == local)
    print(local != local)
    print(local < local)
    print(local <= local)
    print(global == global)
    print(global != global)
    print(global < global)
    print(global <= global)
    print(count == count)
    print(count != count)
    print(count < count)
    print(count <= count)
    print(flag == flag)
    print(flag != flag)
    print(distinct_flag == distinct_flag)
    print(distinct_flag != distinct_flag)
    for i in 0..local {
        print(i == i)
        print(i != i)
        print(i < i)
        print(i <= i)
    }
    match Some(local) {
        Some(payload) {
            print(payload == payload)
            print(payload != payload)
            print(payload < payload)
            print(payload <= payload)
        }
        None {}
    }
    print(1 == 1)
    print(1 != 2)
    print(-1 < 1)
    print(2 <= 2)
    print(true == true)
    print(true != false)
    print(1.0 == 1.0)
    print(0.5 < 1.0)
}
`
		buildSilently(t, source)
	})
	for _, operation := range []struct {
		name, expression string
	}{
		{"division", "value / %s"},
		{"remainder", "value %% %s"},
		{"checked_div", "checked_div(value, %s)"},
		{"checked_rem", "checked_rem(value, %s)"},
	} {
		for _, divisor := range []string{"0", "zero"} {
			t.Run(operation.name+"/"+divisor, func(t *testing.T) {
				source := "let zero: i64 = 0\n\nfn main() {\n    let value: i64 = 1\n    let result = " +
					fmt.Sprintf(operation.expression, divisor) + "\n}\n"
				buildSilently(t, source)
			})
		}
	}
	for _, operation := range []struct {
		name, expression string
	}{
		{"left_shift", "value << %s"},
		{"right_shift", "value >> %s"},
		{"wrapping_shl", "wrapping_shl(value, %s)"},
	} {
		for _, amount := range []string{"64", "65", "width", "above_width"} {
			t.Run(operation.name+"/"+amount, func(t *testing.T) {
				source := "let width: u64 = 64\nlet above_width: u64 = 65\n\nfn main() {\n    let value: u64 = 1\n    print(" +
					fmt.Sprintf(operation.expression, amount) + ")\n}\n"
				buildSilently(t, source)
			})
		}
	}
	t.Run("conversions", func(t *testing.T) {
		buildSilently(t, `let big_float: f64 = 1.0e100
let big_integer: i64 = 256

fn main() {
    print(f32(big_float))
    print(f32(1.0e100))
    print(i64(big_float))
    print(i64(1.0e100))
    print(u8(big_integer))
    print(u8(256))
}
`)
	})
}
