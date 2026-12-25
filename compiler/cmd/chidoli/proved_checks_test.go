package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvedChecksExample(t *testing.T) {
	const source = `let width: i64 = 16
let height: i64 = 8

fn main() {
    var tiles: [width * height]i32 = zeroed()
    for y in 0..height {
        for x in 0..width {
            tiles[y * width + x] = i32(x) + 1
        }
    }
    let k = clock_ns() % 128
    print(tiles[k & 127])
    print(tiles[k])
}
`
	for _, body := range []string{source, strings.Replace(source, "clock_ns() % 128", "clock_ns()", 1)} {
		const want = "a.chi:13:16: bounds check\n"
		if got := listedChecks(t, body); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		var c bytes.Buffer
		_, diagnostic, err := sourceToC(options{source: "a.chi"}, []byte(body), func() (io.Writer, error) { return &c, nil })
		if diagnostic != nil || err != nil {
			t.Fatalf("translation returned %v, %v", diagnostic, err)
		}
		compareChecksWithC(t, want, c.Bytes())
	}
}

func TestProvedArithmeticBoundaries(t *testing.T) {
	checkAnchors(t, `fn arithmetic(n: i64, amount: u64, flag: bool) {
    let max: i8 = 127
    let near_min: i8 = -127
    let min: i8 = -128
    let byte: u8 = 1
    let largest: u64 = 18446744073709551615
    print(max + 0)
    print(max |+ 1) // overflow check
    print(near_min - 1)
    print(min |- 1) // overflow check
    print(near_min * -1)
    print(min |* -1) // overflow check
    print(largest |* largest) // overflow check
    print(-near_min)
    print(|-min) // overflow check
    print(near_min << 0)
    print(near_min |<< 1) // overflow check
    print(byte << 7)
    print(byte |<< 8) // overflow check, shift check
    print(n |<< 63) // overflow check
    print(n |<< amount) // overflow check, shift check
    print(n |<< largest) // overflow check, shift check
    print(n |>> largest) // shift check
    print(byte >> 7)
    print(byte |>> 8) // shift check
    print(wrapping_shl(byte, 7))
    print(|wrapping_shl(byte, 8)) // shift check

    let positive = select(flag, 1, 2)
    let zero = select(flag, 0, 2)
    let negative = select(flag, -3, -2)
    let through_minus_one = select(flag, -1, 9223372036854775807)
    print(n / positive)
    print(n |/ zero) // zero check
    print(n % negative)
    print(n |% zero) // zero check
    print(near_min / -1)
    print(min |/ -1) // overflow check
    print(near_min % -1)
    print(min |% -1) // overflow check
    print(n |/ through_minus_one) // overflow check, zero check
    print(n |% through_minus_one) // overflow check, zero check

    print(i8(select(flag, -128, 127)))
    print(|i8(select(flag, -129, 127))) // conversion check
    print(|i8(select(flag, -128, 128))) // conversion check
    print(u64(127))
    print(|u64(-1)) // conversion check
    print(|i32(0.0)) // conversion check

    var x: i64 = 0
    x += 0
    x |+= 1 // overflow check
    x -= 0
    x |-= 1 // overflow check
    x *= 1
    x |*= 2 // overflow check
    x /= negative
    x |/= through_minus_one // overflow check, zero check
    x %= negative
    x |%= through_minus_one // overflow check, zero check
    x <<= 0
    x |<<= 1 // overflow check
    x >>= 63
    x |>>= 64 // shift check
}

fn main() {}
`)
}

func TestProvedIndexBoundaries(t *testing.T) {
	checkAnchors(t, `struct Row {
    len: i64
}

fn change[T](values: mut []T) {}

fn change_one(value: mut i64) {}

fn indexing(xs: ref []i64, cols: ref soa []Row, text: ref str, list: mut List[i64], other: mut List[i64], n: i64) {
    let a: [4]i64 = zeroed()
    let rows: soa [4]Row = zeroed()
    let empty: [0]i64 = []
    print(a[n & 3])
    print(a|[n & 4]) // bounds check
    print(rows[n & 3].len)
    print(rows|[n & 4].len) // bounds check
    print(empty|[0]) // bounds check
    for i in 5..4 {
        print(a[i])
        let alias = i
        print(a|[alias]) // bounds check
    }
    for i in 6..5 {
        print(a|[i]) // bounds check
    }
    for i in (n & 1)..(xs).len {
        print((xs)[(i)])
        print(xs|[i + 0]) // bounds check
        print(text|[i]) // bounds check
    }
    for i in (-1)..xs.len {
        print(xs|[i]) // bounds check
    }
    for i in 0..cols.len {
        print(cols[i].len)
        print(cols|[i + 0].len) // bounds check
    }
    for i in 0..text.len {
        print(text[i])
        print(text|[i + 0]) // bounds check
    }
    for i in 0..list.len {
        print(list[i])
        clear(mut other)
        change_one(mut list[i])
    }
    for i in 0..list.len {
        print(list|[i]) // bounds check
        if false {
            for j in 0..1 {
                defer change(mut list)
            }
        }
    }
    for i in 0..list.len {
        print(list|[i]) // bounds check
        append(mut list, 0)
    }
}

fn main() {}
`)
}

func TestProvedChecksGenericUses(t *testing.T) {
	checkAnchors(t, `fn at[T](xs: ref [2]T, i: i64) -> T {
    let first = |copy(xs[i & 1]) // copy of 8 bytes
    return |copy(xs|[i & 2]) // copy of 8 bytes / bounds check
}

fn main() {
    let a: [2]i64 = zeroed()
    let b: [2]u8 = zeroed()
    print(at(a, 0))
    print(at(b, 0))
}
`)
}

// Rules 30.2 and 14.10. Use named operands to exercise the unchecked
// operators in the generated C without folding the expressions.
func TestProvedArithmeticSanitized(t *testing.T) {
	var source, want strings.Builder
	source.WriteString(`fn main() {
    let small: i8 = -127
    let one: i8 = 1
    let minus_one: i8 = -1
    let half: i8 = -64
    let two: i8 = 2
    let wide = -9223372036854775807
    let unit = 1
    let negative = -1
    let wide_half = -4611686018427387904
    let twice = 2
    let top: u64 = 18446744073709551615
    let almost: u64 = 18446744073709551614
    let step: u64 = 1
    let third: u64 = 6148914691236517205
    let three: u64 = 3
    let zero: u64 = 0
    let seven: u64 = 7
    let byte: u8 = 1
`)
	for _, tc := range []struct{ expr, result string }{
		{"small + minus_one", "-128"},
		{"small - one", "-128"},
		{"half * two", "-128"},
		{"-small", "127"},
		{"small / minus_one", "127"},
		{"wide + negative", "-9223372036854775808"},
		{"wide - unit", "-9223372036854775808"},
		{"wide_half * twice", "-9223372036854775808"},
		{"-wide", "9223372036854775807"},
		{"wide / negative", "9223372036854775807"},
		{"almost + step", "18446744073709551615"},
		{"top - top", "0"},
		{"third * three", "18446744073709551615"},
		{"negative << three", "-8"},
		{"small << zero", "-127"},
		{"byte << seven", "128"},
		{"wide >> three", "-1152921504606846976"},
	} {
		source.WriteString("    print(" + tc.expr + ")\n")
		want.WriteString(tc.result + "\n")
	}
	source.WriteString("}\n")
	checkAnchors(t, source.String())
	runProgram(t, source.String(), want.String(), "", "--sanitize")
}

func TestProvedModuleConstants(t *testing.T) {
	path := writeModules(t, map[string]string{"score": "pub let size: i64 = 4\npub let len: i64 = 3\n"})
	t.Chdir(filepath.Dir(path))
	checkAnchors(t, `import score

fn read(n: i64) {
    let a: [4]i32 = zeroed()
    print(a[score.size - 1])
    print(n / score.size)
    print(a[score.len])
}

fn main() {}
`)
}

func TestProvedChecksAcrossFunctions(t *testing.T) {
	checkAnchors(t, "fn long() {\n"+strings.Repeat("    print(1 + 2)\n", 64)+`}

fn short(n: i64, m: i64) {
    let a: [4]i32 = zeroed()
    print(a|[n]) // bounds check
    print(n |+ 1) // overflow check
    print(n |/ m) // overflow check, zero check
}

fn main() {}
`)
}

func TestProvedListScopes(t *testing.T) {
	const nested = `        for j in 0..xs.len {
            print(xs|[i]) // bounds check
`
	for _, tc := range []struct{ name, before, body string }{
		{"append before loop", "    append(mut xs, 1)\n    var s: i64 = 0\n", "        s |+= xs[i] // overflow check"},
		{"inner append", "", nested + `            print(xs|[j]) // bounds check
            append(mut xs, 1)
        }`},
		{"outer append", "", nested + `            print(xs[j])
        }
        append(mut xs, 1)`},
		{"slice argument", "", `        print(xs|[i]) // bounds check
        change(mut xs)`},
		{"enclosing defer", "    defer clear(mut xs)\n", "        print(xs[i])"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkAnchors(t, `fn change(values: mut []i64) {}

fn visit(xs: mut List[i64]) {
`+tc.before+`    for i in 0..xs.len {
`+tc.body+`
    }
}

fn main() {}
`)
		})
	}

	const block = `    if true {
        var xs: List[i64] = alloc_list(mut memory, 2)
        for i in 0..xs.len {
`
	checkAnchors(t, `fn visit(memory: mut Arena) {
`+block+`            print(xs|[i]) // bounds check
            clear(mut xs)
        }
    }
`+block+`            print(xs[i])
        }
    }
}

fn main() {}
`)
}
