package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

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
