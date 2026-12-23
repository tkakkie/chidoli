package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGenericFunctionCStackCosts(t *testing.T) {
	for _, test := range []struct {
		typ  string
		size int64
	}{{"u8", 1}, {"u32", 4}} {
		t.Run(test.typ, func(t *testing.T) {
			source := fmt.Sprintf(`fn identity[T](v: T) -> T {
    return copy(v)
}

fn main() {
    let value: %s = 1
    print(identity(value))
}
`, test.typ)
			var c bytes.Buffer
			costs, d, err := sourceToC(options{source: "generic.chi"}, []byte(source), func() (io.Writer, error) {
				return &c, nil
			})
			if d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			symbol := regexp.MustCompile(` (chdg_[0-9]+_chdu_identity)\([^\n]+\) \{`).FindStringSubmatch(c.String())
			if len(symbol) != 2 || len(costs) != 2 {
				t.Fatalf("want main and one specialized symbol, got %v and costs %v", symbol, costs)
			}
			// 11.3 and 24.9. The parameter, result and copy expression
			// each count once in both the C and the stack-report check.
			want := 256 + 3*test.size
			if cost := costs[symbol[1]]; cost != want {
				t.Errorf("%s stack-report cost = %d, want %d", symbol[1], cost, want)
			}
			decl := fmt.Sprintf("enum { chd_gen_cost_%s = %d };", symbol[1], want)
			if !strings.Contains(c.String(), decl) {
				t.Errorf("missing %q in generated C", decl)
			}
		})
	}
}

func TestGenericFunctionCDeferResultPoolAndMatch(t *testing.T) {
	const source = `union Event[T] {
    Empty
    Loaded(T)
}

fn write[T](out: mut T, value: ref T) {
    out = copy(value)
}

fn unpack[T](event: ref Event[T], fallback: ref T, out: mut T) {
    match copy(event) {
        Event.Empty {}
        Event.Loaded(value) {
            var later = copy(fallback)
            defer write(mut out, later)
            later = copy(value)
        }
    }
}

fn forward[T](input: ref Result[T, u8]) -> Result[T, u8] {
    let value = copy(input)?
    return Ok(copy(value))
}

fn exchange[T](p: mut Pool[T], h: Handle[T], value: ref T, previous: mut T) -> Event[T] {
    let old = set(mut p, h, copy(value))
    match copy(old) {
        Some(v) {
            previous = copy(v)
        }
        None {}
    }
    let removed = remove(mut p, h)
    match copy(removed) {
        Some(v) {
            return Event.Loaded(copy(v))
        }
        None {
            return Event.Empty
        }
    }
}

fn main() {
    let first: [2]u8 = [3, 5]
    let second: [2]u8 = [7, 11]
    let ok: Result[[2]u8, u8] = Ok(copy(first))
    let bad: Result[[2]u8, u8] = Err(19)
    match forward(ok) {
        Ok(v) {
            print(v[1])
        }
        Err(e) {
            print(e)
        }
    }
    match forward(bad) {
        Ok(v) {
            print(v[1])
        }
        Err(e) {
            print(e)
        }
    }
    arena a(4096) {
        var p: Pool[[2]u8] = alloc_pool(mut a, 1)
        let h = insert(mut p, copy(first))
        var previous: [2]u8 = zeroed()
        let event = exchange(mut p, h, second, mut previous)
        print(previous[0])
        print(p.rows.len)
        var observed: [2]u8 = zeroed()
        unpack(event, first, mut observed)
        print(observed[0])
        print(observed[1])
        let empty = exchange(mut p, h, first, mut previous)
        unpack(empty, first, mut observed)
        print(observed[0])
    }
}
`
	runProgram(t, source, "5\n19\n3\n0\n7\n11\n7\n", "", "--sanitize")
}

func TestGenericFunctionC(t *testing.T) {
	const source = `struct Cell[T] {
    value: T
}

fn store[T](rows: mut soa []Cell[T], v: T) {
    rows[0].value = copy(v)
}

fn first[T](rows: ref soa []Cell[T], n: i64) -> T {
    if n == 0 {
        return copy(rows[n].value)
    }
    return first(rows, n - 1)
}

fn choose[T](v: T, other: Option[T]) -> T {
    match copy(other) {
        Some(x) {
            return copy(x)
        }
        None {
            return copy(v)
        }
    }
}

fn unused[T](x: ref T) {
    let cell: Cell[u16] = Cell{value: 9}
}

fn chdg_1_chdu_store() {}

fn clocked() -> u32 {
    print(1)
    return 15
}

fn main() {
    var a: soa [1]Cell[u32] = zeroed()
    var b: soa [1]Cell[u8] = zeroed()
    store(mut a, choose(clocked(), Some(2)))
    store(mut b, 7)
    print(first(a, 1))
    print(first(b, 1))
    print(choose(3, None))
    chdg_1_chdu_store()
}
`
	file := filepath.Join(t.TempDir(), "generated.c")
	runProgram(t, source, "1\n2\n7\n3\n", "", "--sanitize", "--emit-c", file)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	c := string(raw)
	names := regexp.MustCompile(` (chdg_([0-9]+)_chdu_(store|first|choose))\([^\n]+\) \{`).FindAllStringSubmatch(c, -1)
	if len(names) != 6 || strings.Contains(c, "_chdu_unused") {
		t.Fatalf("expected six specialized functions and no unused template, got %v", names)
	}
	cost := regexp.MustCompile(`chd_gen_cost_(chdg_[0-9]+_chdu_choose) = ([0-9]+)`).FindAllStringSubmatch(c, -1)
	if len(cost) != 2 || cost[0][2] == cost[1][2] {
		t.Fatalf("expected two different costs for choose, got %v", cost)
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if seen[name[2]] {
			t.Fatalf("reused function use number %s", name[2])
		}
		seen[name[2]] = true
	}
	types := regexp.MustCompile(`} chdg_([0-9]+)_chdu_Cell;`).FindAllStringSubmatch(c, -1)
	if len(types) != 2 {
		t.Fatalf("expected two Cell uses, got %v", types)
	}
	for _, typ := range types {
		if seen[typ[1]] {
			t.Fatalf("function and type have the same use number %s", typ[1])
		}
	}
}

func TestGenericFunctionStopLocation(t *testing.T) {
	exe, path := buildProgram(t, `fn read_at[T](xs: ref []T, index: i64) -> T {
    return copy(xs[index])
}

fn main() {
    print(read_at([7], 1))
}
`, "--sanitize")
	raw, err := exec.Command(exe).CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	want := "stop[R0201] " + path + ":2:19: index out of bounds\n"
	if !ok || exit.ExitCode() != 101 || string(raw) != want {
		t.Fatalf("got %v, %q, want exit 101 and %q", err, raw, want)
	}
}

func TestGenericTypeC(t *testing.T) {
	const source = `struct Cell[T] {
    key: u8
    value: T
}

struct Table[T] {
    cells: soa [2]Cell[T]
}

struct Pair[T] {
    first: Option[T]
    second: T
}

union Event[T] {
    Empty
    Full(T)
}

struct Unused[T] {
    value: T
}

struct Phantom[T] {
    value: u8
}

struct Hidden[T] {
    value: T
}

let global: Cell[u16] = Cell{key: 3, value: 11}

fn never_called(h: Handle[Phantom[Hidden[u32]]]) {}

fn main() {
    let seed: u16 = 7
    let pair = Pair{first: None, second: seed}
    let value = Event.Full(pair)
    match value {
        Event.Empty {}
        Event.Full(p) {
            print(p.second)
        }
    }
    let none: Event[Pair[u16]] = Event.Empty
    match none {
        Event.Empty {
            print(global.value)
        }
        Event.Full(p) {
            print(p.second)
        }
    }
    var table: Table[i32] = zeroed()
    let n: i32 = 9
    table.cells[0] = Cell{key: 1, value: n}
    print(table.cells[0].value)
}
`
	file := filepath.Join(t.TempDir(), "out.c")
	runProgram(t, source, "7\n11\n9\n", "", "--sanitize", "--emit-c", file)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	c := string(raw)
	names := regexp.MustCompile("} (chdg_([0-9]+)_chdu_[A-Za-z0-9]+);").FindAllStringSubmatch(c, -1)
	if len(names) != 7 || strings.Contains(c, "chdu_Unused") {
		t.Fatalf("expected seven used typedefs and no unused template, got %v", names)
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if seen[name[2]] {
			t.Fatalf("reused C use number %s", name[2])
		}
		seen[name[2]] = true
	}
}

func TestDeferredGenericLayoutC(t *testing.T) {
	const source = `struct Box[T] {
    v: T
}

struct Array {
    h: Handle[[2]Box[Array]]
}

struct Tagged {
    h: Handle[Result[Box[Option[Tagged]], Tagged]]
}

struct Columns {
    h: Handle[soa [2]Box[Columns]]
}

struct Ph[T] {
    n: u8
}

struct Phantom {
    h: Ph[[2]Box[Phantom]]
}

struct Forward {
    h: Handle[[2]Box[Later[u8]]]
}

struct Later[T] {
    v: T
}

struct Owner[T] {
    h: Handle[[2]Box[Owner[u8]]]
    v: T
}

union Tree[T] {
    Kids(Handle[[2]Tree[T]])
    One(Handle[Box[Tree[T]]])
}

struct Node {
    h: Handle[Option[Tree[Node]]]
}

fn inspect(owner: ref Owner[u8]) {}

fn main() {}`
	runProgram(t, source+"\n", "", "")
}
