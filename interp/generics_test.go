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
    let b = inner(None, 300)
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
	if got := string(bytes.Join(writes, nil)); got != "300\n" {
		t.Fatalf("got stdout=%q, want %q", got, "300\n")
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
		{
			name: "two_non_open_args_disagree_e4001",
			src: `fn pick[T](a: T, b: T) -> T {
    return copy(a)
}
fn main() {
    let x: i32 = 1
    let y: u8 = 2
    let z = pick(x, y)
}
`,
			wantCode: "E4001",
		},
		{
			name: "self_containing_via_generic_e4011",
			src: `struct Box[T] {
    val: T
}
struct Node {
    box: Box[Node]
}
fn main() {}
`,
			wantCode: "E4011",
		},
		{
			name: "growing_fn_chain_e9001",
			src: `struct Bx[T] {
    v: T
}
fn f[T](x: T, n: i64) {
    if n > 0 {
        f(Bx{v: copy(x)}, n - 1)
    }
}
fn main() {
    f(1, 0)
}
`,
			wantCode: "E9001",
		},
		{
			name: "growing_type_chain_e9001",
			src: `struct S[T] {
    next: Option[Handle[S[Option[T]]]]
}
fn main() {
    let s: S[i64] = zeroed()
}
`,
			wantCode: "E9001",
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

func TestGenericLazyTypeArgResolution(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "link_handle_self",
			src: `struct Link[T] {
    next: Handle[T]
}

struct Node {
    link: Link[Node]
}

fn main() {
    let n: Node = zeroed()
    print(n.link.next == n.link.next)
}
`,
			want: "true\n",
		},
		{
			name: "union_in_place_of_link",
			src: `union Link[T] {
    Empty
    Some(Handle[T])
}

struct Node {
    link: Link[Node]
}

fn main() {
    let h: Handle[Node] = zeroed()
    let n: Node = Node{link: Link.Some(h)}
    match n.link {
        Link.Empty {
            print(false)
        }
        Link.Some(x) {
            print(x == h)
        }
    }
}
`,
			want: "true\n",
		},
		{
			name: "union_in_place_of_node",
			src: `struct Link[T] {
    next: Handle[T]
}

union Node {
    Leaf
    Branch(Link[Node])
}

fn main() {
    let h: Handle[Node] = zeroed()
    let n: Node = Node.Branch(Link{next: h})
    match n {
        Node.Leaf {
            print(false)
        }
        Node.Branch(l) {
            print(l.next == h)
        }
    }
}
`,
			want: "true\n",
		},
		{
			name: "mutual_other_struct",
			src: `struct Link[T] {
    next: Handle[T]
}

struct Node {
    link: Link[Other]
}

struct Other {
    node: Node
}

fn main() {
    let o: Other = zeroed()
    print(o.node.link.next == o.node.link.next)
}
`,
			want: "true\n",
		},
		{
			name: "wrapped_option_array_and_nested_link",
			src: `struct Link[T] {
    next: Handle[T]
}

struct Node {
    opt: Link[Option[Node]]
    arr: Link[[2]Node]
    dbl: Link[Link[Node]]
}

fn main() {
    let n: Node = zeroed()
    print(n.opt.next == n.opt.next)
    print(n.arr.next == n.arr.next)
    print(n.dbl.next == n.dbl.next)
}
`,
			want: "true\ntrue\ntrue\n",
		},
		{
			name: "two_generics_pass_to_handle",
			src: `struct A[T] {
    b: B[T]
}

struct B[U] {
    next: Handle[U]
}

struct Node {
    a: A[Node]
}

struct P[T] {
    q: Handle[Q[T]]
}

struct Q[U] {
    p: P[U]
}

struct Root {
    q: Q[Root]
}

fn main() {
    let n: Node = zeroed()
    let r: Root = zeroed()
    print(n.a.b.next == n.a.b.next)
    print(r.q.p.q == r.q.p.q)
}
`,
			want: "true\ntrue\n",
		},
		{
			name: "one_type_stays_one_type",
			src: `struct Box[T] {
    val: T
}

struct Link[T] {
    next: Handle[T]
}

struct Node {
    link: Link[Node]
    box: Box[Handle[Node]]
}

fn same_type[T](a: T, b: T) -> bool {
    return true
}

fn main() {
    let n: Node = zeroed()
    let l: Link[Node] = Link{next: zeroed()}
    let b: Box[Handle[Node]] = Box{val: zeroed()}
    print(same_type(copy(n.link), copy(l)))
    print(same_type(copy(n.box), copy(b)))
}
`,
			want: "true\ntrue\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			writes, stop := runProgramCollectWrites(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if got := string(bytes.Join(writes, nil)); got != tc.want {
				t.Fatalf("got stdout=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestGenericUnusedTypeParamCycles(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "struct_body_tag",
			src: `struct Tag[T] {
    number: i64
}

struct Body {
    tag: Tag[Body]
    life: i64
}

fn main() {
    let b: Body = Body{tag: Tag{number: 7}, life: 42}
    print(b.tag.number)
    print(b.life)
}
`,
			want: "7\n42\n",
		},
		{
			name: "union_tree_tag",
			src: `struct Tag[T] {
    number: i64
}

union Tree {
    Leaf(Tag[Tree])
    Other
}

fn main() {
    let tr: Tree = Tree.Leaf(Tag{number: 9})
    match tr {
        Tree.Leaf(tg) {
            print(tg.number)
        }
        Tree.Other {
            print(0)
        }
    }
}
`,
			want: "9\n",
		},
		{
			name: "generic_node_tag",
			src: `struct Tag[T] {
    number: i64
}

struct Node[T] {
    tag: Tag[Node[T]]
    val: T
}

fn main() {
    let n: Node[u8] = Node{tag: Tag{number: 5}, val: 3}
    print(n.tag.number)
    print(n.val)
}
`,
			want: "5\n3\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			writes, stop := runProgramCollectWrites(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if got := string(bytes.Join(writes, nil)); got != tc.want {
				t.Fatalf("got stdout=%q, want %q", got, tc.want)
			}
		})
	}
}
