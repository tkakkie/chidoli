package interp_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

func TestGenericPerUseFrameCostR0401(t *testing.T) {
	t.Parallel()

	// 24.9, 11.3: each instantiation of a generic function has its own frame cost.
	// With T = [65536]u8, each frame costs > 64 KiB, so 1024 calls exceed the 64 MiB
	// stack budget and stop with R0401 at the recursive call inside `down`,
	// whereas T = u8 finishes easily.
	src := `fn down[T](v: ref T, n: i64) -> i64 {
    let local: T = copy(v)
    if n > 0 {
        return down(local, n - 1)
    }
    return 1
}

fn main() {
    let small: u8 = 0
    print(down(small, 1100))
    let big: [65536]u8 = zeroed()
    print(down(big, 1100))
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop == nil || stop.Code != "R0401" || stop.Pos.Line != 4 || stop.Pos.Col != 16 {
		t.Fatalf("got stop=%+v, want R0401 at 4:16", stop)
	}
	if got := string(bytes.Join(writes, nil)); got != "1\n" {
		t.Fatalf("got stdout=%q, want %q", got, "1\n")
	}
}

func TestGenericSameTypeParamNameInNestedCall(t *testing.T) {
	t.Parallel()

	// 24.4: inner[T] settles its own T independently of outer[T]'s T.
	src := `fn inner[T](a: Option[T], b: T) -> T {
    match copy(a) {
        Some(v) {
            return copy(v)
        }
        None {
            return copy(b)
        }
    }
}

fn outer[T](x: T) -> i64 {
    let a = inner(None, copy(x))
    let b = inner(None, 42)
    let c = inner(Some(copy(a)), copy(x))
    return b
}

fn main() {
    let u: u8 = 7
    print(outer(u))
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got := string(bytes.Join(writes, nil)); got != "42\n" {
		t.Fatalf("got stdout=%q, want %q", got, "42\n")
	}
}

func TestGenericSoaSliceParam(t *testing.T) {
	t.Parallel()

	// 24.4, 21.5: generic function taking ref/mut soa []Cell[T].
	src := `struct Cell[T] {
    tag: u8
    val: T
}

fn bump[T](xs: mut soa []Cell[T], i: i64, v: T) {
    xs[i].val = copy(v)
}

fn count[T](xs: ref soa []Cell[T]) -> i64 {
    return xs.len
}

fn main() {
    var arr: soa [3]Cell[i32] = zeroed()
    bump(mut arr, 1, 77)
    print(count(arr))
    print(arr[1].val)

    arena a(256) {
        var sl: soa []Cell[i64] = alloc_zeroed(mut a, 2)
        bump(mut sl, 0, 99)
        print(count(sl))
        print(sl[0].val)
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "3\n77\n2\n99\n"; got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestGenericRecursiveHandleAndPoolStruct(t *testing.T) {
	t.Parallel()

	// 24.2, 5.4, 5.9: recursive generic struct via Handle, and generic pool struct.
	src := `struct Node[T] {
    val: T
    next: Option[Handle[Node[T]]]
}

struct World[T] {
    nodes: Pool[Node[T]]
    count: i64
}

fn main() {
    arena a(512) {
        var w: World[i32] = World{nodes: alloc_pool(mut a, 4), count: 0}
        let h1 = insert(mut w.nodes, Node{val: 10, next: None})
        let h2 = insert(mut w.nodes, Node{val: 20, next: Some(h1)})
        w.count = 2
        match get(w.nodes, h2) {
            Some(n) {
                print(n.val)
                match n.next {
                    Some(prev) {
                        match get(w.nodes, prev) {
                            Some(p) {
                                print(p.val)
                            }
                            None {}
                        }
                    }
                    None {}
                }
            }
            None {}
        }
        print(w.count)
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "20\n10\n2\n"; got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestGenericGlobals(t *testing.T) {
	t.Parallel()

	// 24.5, 6.9: generic struct literal and union case value as global constants.
	src := `struct Pair[A, B] {
    first: A
    second: B
}

union Maybe[T] {
    Nothing
    Just(T)
}

let gp = Pair{first: 3, second: true}
let gm: Maybe[u8] = Maybe.Just(9)

fn main() {
    print(gp.first)
    print(gp.second)
    match gm {
        Maybe.Nothing {}
        Maybe.Just(v) {
            print(v)
        }
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "3\ntrue\n9\n"; got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestGenericInvalidUsesStopLoudly(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		src      string
		wantCode string
	}{
		{
			name: "non_value_type_arg_e4020",
			src: `struct Box[T] {
    val: T
}
fn main() {
    let b: Box[str] = Box{val: "hi"}
}
`,
			wantCode: "E4020",
		},
		{
			name: "non_value_settles_type_param_e4020",
			src: `fn keep[T](v: T) -> T {
    return copy(v)
}
fn main() {
    let s = keep("hi")
}
`,
			wantCode: "E4020",
		},
		{
			name: "wrong_type_arg_count_e4032",
			src: `struct Pair[A, B] {
    a: A
    b: B
}
fn main() {
    let p: Pair[i32] = Pair{a: 1, b: 2}
}
`,
			wantCode: "E4032",
		},
		{
			name: "unsettled_case_value_e4009",
			src: `union Tree[T] {
    Leaf
    Node(T)
}
fn main() {
    let t = Tree.Leaf
}
`,
			wantCode: "E4009",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := interp.Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex: %v", err)
			}
			prog, err := interp.Parse(toks)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = interp.Check(prog)
			if err == nil || !strings.Contains(err.Error(), tc.wantCode) {
				t.Fatalf("got err=%v, want %s", err, tc.wantCode)
			}
		})
	}
}
