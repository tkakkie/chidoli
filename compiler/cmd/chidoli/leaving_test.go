package main

import (
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
)

// 14.15, D26. Every return sees a different prefix of the calls.
func TestDeferCSize(t *testing.T) {
	previous := 0
	for _, count := range []int{512, 1024} {
		var src, out strings.Builder
		src.WriteString("fn work(n: i64) {\n")
		for i := range count {
			fmt.Fprintf(&src, "    defer print(%d)\n    if n == %d {\n        return\n    }\n", i, i)
		}
		src.WriteString("}\n\nfn main() {\n    work(2)\n}\n")
		_, d, err := sourceToC(options{source: "size.chi"}, []byte(src.String()), func() (io.Writer, error) { return &out, nil })
		if d != nil || err != nil {
			t.Fatalf("translate: %v, %v", d, err)
		}
		if calls := strings.Count(out.String(), "chd_print_i64("); calls != count {
			t.Fatalf("got %d calls for %d defers", calls, count)
		}
		if out.Len() > 25*src.Len() || previous != 0 && out.Len() > 5*previous/2 {
			t.Fatalf("D26: %d C bytes for %d source bytes, previous size %d", out.Len(), src.Len(), previous)
		}
		previous = out.Len()
	}
}

// 7.6–7.12, 14.13. The scratch allocation would overwrite the argument
// if its arena closed too early. The full allocation catches late closes.
func TestNestedDeferExits(t *testing.T) {
	runProgram(t, `fn read(xs: ref []i64) {
    arena scratch(8) {
        let ys: []i64 = alloc_filled(mut scratch, 1, 99)
        print(xs[0])
    }
}

fn full() {
    arena all(1073741824) {}
}

fn work(mode: i64) -> Option[i64] {
    defer print(8)
    for outer in 0..2 {
        defer print(7)
        for i in 0..2 {
            defer full()
            defer print(6)
            arena a(8) {
                defer print(5)
                match Some(i) {
                    Some(v) {
                        defer print(4)
                        arena b(8) {
                            let xs: []i64 = alloc_filled(mut b, 1, v)
                            defer read(xs)
                            if mode == 1 {
                                break
                            }
                            if mode == 2 {
                                continue
                            }
                            if mode == 3 {
                                return Some(9)
                            }
                            if mode == 4 {
                                let x = checked_div(1, 0)?
                            }
                            defer print(3)
                        }
                        print(2)
                    }
                    None {}
                }
            }
        }
        print(1)
    }
    return Some(0)
}

fn main() {
    for i in 0..5 {
        match work(i) {
            Some(n) {
                print(n)
            }
            None {
                print(-1)
            }
        }
    }
}
`, strings.Repeat("3\n0\n2\n4\n5\n6\n3\n1\n2\n4\n5\n6\n1\n7\n", 2)+"8\n0\n"+
		strings.Repeat("0\n4\n5\n6\n1\n7\n", 2)+"8\n0\n"+
		strings.Repeat("0\n4\n5\n6\n1\n4\n5\n6\n1\n7\n", 2)+"8\n0\n"+
		"0\n4\n5\n6\n7\n8\n9\n0\n4\n5\n6\n7\n8\n-1\n", "", "--sanitize")
}

// 7.9, 7.12, 14.15. The outer call needs the capacity held by the inner arena.
func TestArenaClosesBeforeOuterDefer(t *testing.T) {
	for _, exit := range []struct{ name, statement string }{
		{"return", "return Some(0)"},
		{"break", "break"},
		{"continue", "continue"},
		{"propagate", "let x = checked_div(1, 0)?"},
	} {
		t.Run(exit.name, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(`fn full() {
    arena all(1073741824) {}
}

fn work() -> Option[i64] {
    for i in 0..1 {
        defer full()
        arena a(8) {
            %s
        }
    }
    return Some(0)
}

fn main() {
    let result = work()
    print(1)
}
`, exit.statement), "1\n", "", "--sanitize")
		})
	}
}

// 7.7, 7.12. Both exits after the inner loop run the outer body's call.
func TestDeferAfterInnerLoop(t *testing.T) {
	runProgram(t, `fn main() {
    for i in 0..3 {
        defer print(i)
        for j in 0..2 {
            print(10 + j)
        }
        if i == 0 {
            continue
        }
        if i == 1 {
            break
        }
    }
    print(99)
}
`, "10\n11\n0\n10\n11\n1\n99\n", "", "--sanitize")
}

// 6.17, 7.11. Each operand logs its evaluation. Failure skips the
// remaining arguments, enclosing call, bounds check or arm selection.
func TestPropagationOrder(t *testing.T) {
	runProgram(t, `fn step(i: i64, fail: i64) -> Option[i64] {
    print(i)
    if i == fail {
        return None
    }
    return Some(i)
}

fn add(x: i64, y: i64, z: i64) -> i64 {
    print(9)
    return x + y + z
}

fn wrap(fail: i64) -> Option[Option[i64]] {
    let n = step(6, fail)?
    return Some(Some(n))
}

fn work(fail: i64) -> Option[bool] {
    var xs = [0, 0, 0, 0, 0, 0]
    defer print(xs[5])
    if step(1, fail)? == 1 {
        let x = add(step(2, fail)?, step(3, fail)?, step(4, fail)?)
        xs[step(5, fail)?] = x
        match wrap(fail)? {
            Some(v) {
                print(v)
            }
            None {}
        }
    }
    return Some(true)
}

fn main() {
    for i in 1..8 {
        match work(i) {
            Some(b) {
                print(b)
            }
            None {
                print(-1)
            }
        }
    }
}
`, "1\n0\n-1\n1\n2\n0\n-1\n1\n2\n3\n0\n-1\n1\n2\n3\n4\n0\n-1\n"+
		"1\n2\n3\n4\n9\n5\n0\n-1\n1\n2\n3\n4\n9\n5\n6\n9\n-1\n1\n2\n3\n4\n9\n5\n6\n6\n9\ntrue\n", "", "--sanitize")
}

// 7.11, 7.12, 9.3. Neither the successful copy nor the propagated array
// may refer back to the argument when a deferred call replaces it.
func TestDeferCopyPayload(t *testing.T) {
	runProgram(t, `fn replace(r: mut Result[[2]i64, [2]i64]) {
    r = Err([9, 9])
}

fn read(r: mut Result[[2]i64, [2]i64]) -> Result[[1]i64, [2]i64] {
    defer replace(mut r)
    let xs = copy(r)?
    return Ok([xs[1]])
}

fn main() {
    var r: Result[[2]i64, [2]i64] = Ok([1, 2])
    for i in 0..2 {
        match read(mut r) {
            Ok(xs) {
                print(xs[0])
            }
            Err(e) {
                print(e[1])
            }
        }
        match copy(r) {
            Ok(xs) {}
            Err(e) {
                print(e[0])
            }
        }
        r = Err([3, 4])
    }
}
`, "2\n9\n4\n9\n", "", "--sanitize")
}

// 7.11–7.12. Generate functions with different registration sites and
// run each at every exit. The model records actions as it visits a block,
// then applies them backwards to the live variable on the way out.
func TestRandomDefer(t *testing.T) {
	rng := rand.New(rand.NewSource(712))
	var src, main, want strings.Builder
	src.WriteString(`fn bump(n: mut i64, delta: i64) {
    n += delta
}

`)
	main.WriteString("fn main() {\n")
	for id := range 24 {
		fmt.Fprintf(&src, "fn work%d(exit: i64) -> Option[i64] {\n    var n = 1\n", id)
		var actions []int
		n := 1
		for site := range 6 {
			for range 1 + rng.Intn(4) {
				delta := rng.Intn(5)
				switch delta {
				case 0:
					src.WriteString("    defer print(n)\n")
				case 1:
					src.WriteString("    n += 1\n")
					n++
					continue
				default:
					fmt.Fprintf(&src, "    defer bump(mut n, %d)\n", delta)
				}
				actions = append(actions, delta)
			}
			fmt.Fprintf(&src, "    if exit == %d {\n", site)
			result := n
			if rng.Intn(2) == 0 {
				src.WriteString("        return Some(n)\n")
			} else {
				src.WriteString("        let x = checked_div(1, 0)?\n")
				result = -1
			}
			src.WriteString("    }\n")
			live := n
			for i := len(actions) - 1; i >= 0; i-- {
				if actions[i] == 0 {
					fmt.Fprintln(&want, live)
				} else {
					live += actions[i]
				}
			}
			fmt.Fprintln(&want, result)
		}
		src.WriteString("    return None\n}\n\n")
		fmt.Fprintf(&main, `    for i in 0..6 {
        match work%d(i) {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }
    }
`, id)
	}
	runProgram(t, src.String()+main.String()+"}\n", want.String(), "", "--sanitize")
}
