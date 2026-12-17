package main

import (
	"fmt"
	"io"
	"math/big"
	"math/rand"
	"strings"
	"testing"
)

// 14.2. User names can collide with C header names and keywords.
func TestTaggedCNameCollisions(t *testing.T) {
	runProgram(t, `type EOF = distinct i64

union FILE {
    Value(EOF)
}

union NULL {
    Value(i64)
}

fn main() {
    let file = FILE.Value(EOF(7))
    let number = NULL.Value(9)
    match file {
        FILE.Value(int) {
            print(i64(int))
        }
    }
    match number {
        NULL.Value(value) {
            print(value)
        }
    }
}
`, "7\n9\n", "")
}

// 5.16, 6.9. Both zeroed() and Second have no children in the checker.
func TestPayloadlessGlobalTags(t *testing.T) {
	runProgram(t, `union U {
    First(i64)
    Second
}

struct Pair {
    left: U
    right: U
}

let second = U.Second
let first: U = zeroed()
let pair = Pair{left: second, right: first}
let items = [first, U.Second]
let many: [3]U = filled(U.Second)
let nested: Option[Result[U, U]] = Some(Err(U.Second))

fn show(u: U) {
    match u {
        U.Second {
            print(2)
        }
        U.First(x) {
            print(x)
        }
    }
}

fn main() {
    show(second)
    show(pair.left)
    show(pair.right)
    show(items[0])
    show(items[1])
    show(many[2])
    match nested {
        None {}
        Some(r) {
            match r {
                Ok(x) {}
                Err(x) {
                    show(x)
                }
            }
        }
    }
}
`, "2\n2\n0\n0\n2\n2\n2\n", "", "--sanitize")
}

// 5.5, 7.10, 14.3. Forward references, a large inactive member and
// differently aligned payloads. Replacing the original must leave x intact.
func TestNestedUnionCopy(t *testing.T) {
	runProgram(t, `union Outer {
    Data(Inner)
    Empty
}

union Inner {
    Big([131072]i64)
    Flag(bool)
}

fn read(value: mut Outer) -> bool {
    match copy(value) {
        Outer.Empty {
            return false
        }
        Outer.Data(x) {
            value = Outer.Empty
            match copy(x) {
                Inner.Big(a) {
                    return a[131071] == 9
                }
                Inner.Flag(b) {
                    return b
                }
            }
        }
    }
}

fn main() {
    var x = Outer.Data(Inner.Flag(true))
    print(read(mut x))
    print(read(mut x))
    x = Outer.Data(Inner.Big(filled(9)))
    print(read(mut x))
}
`, "true\nfalse\ntrue\n", "", "--sanitize")
}

// 14.3, 14.5, D26. A wide match and a chain with two references to
// each previous type must not expand the types at every use.
func TestTaggedCSize(t *testing.T) {
	var src strings.Builder
	src.WriteString("union Wide {\n")
	const count = 1024
	for i := range count {
		fmt.Fprintf(&src, "    Item%d(i32)\n", i)
	}
	src.WriteString("}\n\n")
	prev := "Wide"
	for i := range 100 {
		fmt.Fprintf(&src, "union Layer%d {\n    Left(%s)\n    Right(%s)\n}\n\n", i, prev, prev)
		prev = fmt.Sprintf("Layer%d", i)
	}
	src.WriteString("fn show(x: Wide) {\n    match x {\n")
	for i := count - 1; i >= 0; i-- {
		fmt.Fprintf(&src, "        Wide.Item%d(n) {\n            print(n + %d)\n        }\n", i, i)
	}
	src.WriteString("    }\n}\n\nfn main() {\n    show(Wide.Item0(3))\n    show(Wide.Item1023(4))\n}\n")
	var out strings.Builder
	_, d, err := sourceToC(options{source: "size.chi"}, []byte(src.String()), func() (io.Writer, error) { return &out, nil })
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	if out.Len() > 25*src.Len() {
		t.Fatalf("D26: %d C bytes for %d source bytes", out.Len(), src.Len())
	}
	runProgram(t, src.String(), "3\n1027\n", "")
}

// 10.8, 14.4. Exercise the same compiled operations on boundary pairs,
// full-width random integers and small operands that often fit.
func TestCheckedAndSaturatingBigInt(t *testing.T) {
	rng := rand.New(rand.NewSource(108))
	for _, name := range []string{"i8", "u8", "i16", "u16", "i32", "u32", "i64", "u64"} {
		t.Run(name, func(t *testing.T) {
			var width uint
			fmt.Sscan(name[1:], &width)
			one := big.NewInt(1)
			span := new(big.Int).Lsh(one, width)
			lo := new(big.Int)
			if name[0] == 'i' {
				lo.Neg(new(big.Int).Rsh(span, 1))
			}
			hi := new(big.Int).Add(lo, span)
			hi.Sub(hi, one)
			var src, want strings.Builder
			fmt.Fprintf(&src, `fn show(o: Option[%s]) {
    match o {
        Some(x) {
            print(x)
        }
        None {
            print("none")
        }
    }
}

fn probe(a: %s, b: %s) {
    show(checked_add(a, b))
    show(checked_sub(a, b))
    show(checked_mul(a, b))
    show(checked_div(a, b))
    show(checked_rem(a, b))
    print(saturating_add(a, b))
    print(saturating_sub(a, b))
    print(saturating_mul(a, b))
}

fn main() {
`, name, name, name)
			pair := func(a, b *big.Int) {
				fmt.Fprintf(&src, "    probe(%s, %s)\n", a, b)
				values := []*big.Int{new(big.Int).Add(a, b), new(big.Int).Sub(a, b), new(big.Int).Mul(a, b)}
				fits := func(v *big.Int) bool { return v.Cmp(lo) >= 0 && v.Cmp(hi) <= 0 }
				for _, v := range values {
					if fits(v) {
						fmt.Fprintln(&want, v)
					} else {
						fmt.Fprintln(&want, "none")
					}
				}
				q, r := new(big.Int), new(big.Int)
				if b.Sign() != 0 {
					q.QuoRem(a, b, r)
				}
				if b.Sign() == 0 || !fits(q) {
					want.WriteString("none\nnone\n")
				} else {
					fmt.Fprintln(&want, q)
					fmt.Fprintln(&want, r)
				}
				for _, v := range values {
					switch {
					case v.Cmp(lo) < 0:
						fmt.Fprintln(&want, lo)
					case v.Cmp(hi) > 0:
						fmt.Fprintln(&want, hi)
					default:
						fmt.Fprintln(&want, v)
					}
				}
			}
			edges := []*big.Int{lo, hi, big.NewInt(0), one, big.NewInt(2)}
			if lo.Sign() < 0 {
				edges = append(edges, big.NewInt(-1), big.NewInt(-2))
			}
			for _, a := range edges {
				for _, b := range edges {
					pair(a, b)
				}
			}
			draw := func() *big.Int {
				v := new(big.Int).Rand(rng, span)
				v.Add(v, lo)
				return v.Rsh(v, uint(rng.Intn(int(width))))
			}
			for range 128 {
				pair(draw(), draw())
			}
			src.WriteString("}\n")
			runProgram(t, src.String(), want.String(), "", "--sanitize")
		})
	}
}

// 7.10, 14.13. A leaked arena makes the next full-budget arena stop.
func TestMatchArenaExits(t *testing.T) {
	runProgram(t, `fn leave() -> i64 {
    for i in 0..3 {
        arena scratch(1073741824) {
            match Some(i) {
                None {}
                Some(n) {
                    if n == 0 {
                        continue
                    }
                    break
                }
            }
        }
    }
    arena last(1073741824) {
        match Some(3) {
            Some(x) {
                return x
            }
            None {
                return 0
            }
        }
    }
}

fn main() {
    print(leave())
    arena next(1073741824) {}
}
`, "3\n", "")
}

// 5.15, 6.5, 6.6. Conversions leave the base type's stops intact.
func TestDistinctStops(t *testing.T) {
	for _, test := range []struct{ expr, code string }{
		{"-x", "R0101"}, {"x - 1", "R0101"}, {"x / -1", "R0101"},
		{"x % 0", "R0102"}, {"x << 1", "R0101"}, {"wrapping_shl(x, 8)", "R0103"},
	} {
		t.Run(test.expr, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(`type Count = distinct i8

fn main() {
    let x = Count(-128)
    print(i8(%s))
}
`, test.expr), "", test.code, "--sanitize")
		})
	}
}
