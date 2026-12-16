package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

const borrowDecls = `struct Pair {
    x: i64
    len: i64
}

fn take(n: mut i64) -> i64 {
    return n
}

fn pair(a: mut i64, b: ref i64) {}

fn inspect(a: ref []u8) {}

fn change(p: mut Pair, n: i64) {}

fn read_pair(p: ref Pair) -> i64 {
    return p.x
}

`

func TestBorrowFrameCosts(t *testing.T) {
	// Rule 11.3, excluding the fixed 256 bytes. A borrowed place adds
	// only the 16-byte argument and its indices, even for a huge array.
	for _, tt := range []struct {
		params, body string
		extra        int64
		pending      bool
	}{
		{"a: ref [16777216]u8, b: mut u8, c: mut List[u8], d: mut Arena", "", 64, true},                       // 4 * 16
		{"", "arena a(1 + 2) {}", 48, true},                                                                   // 24 + 3 * 8
		{"", "let s = \"hi\"\nprint(s)\nprint(\"hi\")", 80, false},                                            // 16 + 16 + 16 + (16 + 16)
		{"a: mut Arena", "var s: []u8 = alloc_zeroed(mut a, 2)", 72, true},                                    // 16 + 16 + 16 + 16 + 8
		{"a: mut Arena", "inspect(alloc_filled(mut a, 1, 2))", 73, true},                                      // 16 + 16 + (16 + 16 + 8 + 1)
		{"a: mut Arena", "var l: List[u8] = alloc_list(mut a, 3)\nappend(mut l, 1)\nclear(mut l)", 121, true}, // 16 + 2*24 + 16 + 8 + 17 + 16
		{"a: mut Arena, b: ref [9]u8", "print(copy_string(mut a, b))", 96, true},                              // 32 + 16 + (16 + 32)
		{"", "print(is_utf8([1, 2]))", 21, false},                                                             // 1 + 16 + 2 + 2*1
		{"b: ref [3][7]u8", "inspect((b[0]))", 40, false},                                                     // 16 + 16 + 8
		{"v: mut []Pair", "pair(mut v[0].x, v[1].len)", 64, false},                                            // 16 + 2*(16 + 8)
		{"n: mut i64", "pair(mut n, 1 + 2)", 72, false},                                                       // 16 + 2*16 + 3*8
		{"n: mut i64", "print(take(mut n))", 40, false},                                                       // 16 + 8 + 16
	} {
		t.Run(tt.params+tt.body, func(t *testing.T) {
			body := strings.ReplaceAll(tt.body, "\n", "\n    ")
			if body != "" {
				body = "\n    " + body + "\n"
			}
			src := borrowDecls + "fn cost(" + tt.params + ") {" + body + "}\nfn main() {}"
			tree := parse(t, src)
			c, d := analyze(tree)
			if tt.pending {
				requireGate(t, d)
			} else if d != nil {
				t.Fatal(d)
			}
			fn := c.names["cost"].(*ast.Function)
			if got := c.bodyInfo.frameCosts[fn]; got != 256+tt.extra {
				t.Fatalf("frame cost %d, want %d", got, 256+tt.extra)
			}
		})
	}
}

func requireGate(t *testing.T, d *lexer.Diagnostic) {
	t.Helper()
	if d == nil || d.Code != "E2001" || !strings.HasSuffix(d.Message, "not implemented yet") {
		t.Fatalf("want pending C gate, got %#v", d)
	}
}

func TestExclusiveBorrows(t *testing.T) {
	const start = borrowDecls + `fn test(n: mut i64, p: mut Pair, v: mut []Pair, a: mut Arena) -> i64 {
    `
	for _, body := range []string{
		"return n + take(@mut n)",
		"if false {} else if take(@mut n) == n {}",
		"for take(@mut n) < n {}",
		"for i in take(@mut n)..n {}",
		"let q = Pair{x: n, len: take(@mut n)}",
		"pair(@mut p.x, (p).x)",
		"pair(@mut p.len, p.len)",
		"pair(@mut p.x, read_pair((p)))",
		"change(@mut p, p.x)",
		"pair(@mut v[v[1].x].x, 0)",
		"pair(@mut v[0].x, v.len)",
		"v[n].x = take(@mut n)",
		"v[take(@mut n)].x += n",
		"v[0].x += take(@mut v[1].x)",
		"pair(mut p.x, take(@mut n) + n)",
		"pair(@mut n, take(mut n))",
		"var u: i64\n    pair(@mut u, u)",
		"let s = copy_string(@mut a, alloc_zeroed(mut a, 2))",
	} {
		t.Run(body, func(t *testing.T) {
			src, at := marked(t, start+body+"\n}\nfn main() {}")
			d := Check(parse(t, src))
			if d == nil || d.Code != "E5009" || d.Position != at ||
				d.Help != "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`." {
				t.Fatalf("want E5009 at %v with help, got %#v", at, d)
			}
		})
	}
	for _, body := range []string{
		"pair(mut p.x, (p).len)",
		"pair(mut v[0].x, v[1].len)",
		"pair(mut v[v[1].len].x, p.x)",
		"pair(mut n, (p).x)",
		"if take(mut n) > 0 {\n    print(n)\n} else if n > 1 {}",
		"for i in 0..take(mut n) {\n    n = i\n}",
		"arena frame(take(mut n)) {\n    n += 1\n}",
		"v[0].len = take(mut v[1].x)",
	} {
		t.Run(body, func(t *testing.T) {
			src := start + strings.ReplaceAll(body, "\n", "\n    ") + "\n    return n\n}\nfn main() {}"
			requireGate(t, Check(parse(t, src)))
		})
	}
}

func TestArenaAndBorrowFlow(t *testing.T) {
	for _, tt := range []struct{ code, body string }{
		{"E5001", "var n: i64\narena a(@n) {\n    n = 1\n}"},
		{"E5001", "var n: i64\nfor {\n    arena a(1) {\n        if true {\n            break\n        }\n        n = 1\n    }\n    break\n}\nprint(@n)"},
		{"E5001", "var n: i64\nfor {\n    arena a(1) {\n        if true {\n            n = 1\n            continue\n        }\n    }\n    print(@n)\n}"},
		{"E5001", "var b: [2]u8\nprint(is_utf8((@b)))"},
		{"E5001", "var b: [2]u8\narena a(8) {\n    print(copy_string(mut a, @b))\n}"},
		{"E5001", "var n: i64\nprint(@n + take(mut n))"},
		{"E5006", "var n = 1\nreturn\n@pair(mut n, n)"},
		{"E5006", "arena a(8) {\n    return\n}\n@print(1)"},
		{"E5007", "arena a(8) {\n    @break\n}"},
		{"E5004", "var v: [2]i64\n@v[0] = take(mut v[0])"},
	} {
		t.Run(tt.body, func(t *testing.T) {
			requireFlowError(t, borrowDecls+inMain(tt.body), tt.code)
		})
	}
	for _, body := range []string{
		"let n: i64\narena a(1) {\n    n = 1\n}\nprint(n)",
		"var n: i64\nfor {\n    arena a(1) {\n        if true {\n            continue\n        }\n        n = 1\n        break\n    }\n}\nprint(n)",
		"arena a(8) {\n    var v: []u8 = alloc_zeroed(mut a, 1)\n    v[0] += 1\n}",
	} {
		requireGate(t, Check(parse(t, inMain(body))))
	}
	// 256 + 3*16 MiB + (16 MiB - 256 - 31) + 24 + 8 exceeds by one.
	requireFlowError(t, `fn @big() {
    var a: [16777216]u8
    var b: [16777216]u8
    var c: [16777216]u8
    var d: [16776929]u8
    arena frame(0) {}
    break
}
fn main() {}`, "E4019")
}

func TestBorrowWork(t *testing.T) {
	const count = 60000
	for _, tc := range []struct{ fields, allMut bool }{
		{false, true}, {true, true}, {true, false},
	} {
		var f flowCheck
		base := &ast.Name{Token: lexer.Token{Text: "p"}}
		for i := range count {
			name := lexer.Token{Text: fmt.Sprintf("x%d", i)}
			var place ast.Expr = &ast.Name{Token: name}
			if tc.fields {
				place = &ast.Field{Base: base, Name: name}
			}
			f.places = append(f.places, place)
			if tc.allMut || i == 0 {
				f.muts = append(f.muts, ast.Argument{Mut: lexer.Position{Line: 1}, Value: place})
			}
		}
		// One insertion per place and one query per mut. A long path
		// among many short ones must not be rescanned for every sibling.
		want := count + len(f.muts)
		if tc.fields {
			want *= 2
		}
		if !tc.allMut {
			long := f.places[0]
			for range count {
				long = &ast.Field{Base: long, Name: lexer.Token{Text: "next"}}
			}
			f.places[0], f.muts[0].Value = long, long
			want += 2 * count
		}
		f.checkBorrows()
		if f.first != nil || f.borrowSteps != want {
			t.Fatalf("%+v: got %v and %d steps, want no error and %d", tc, f.first, f.borrowSteps, want)
		}
	}
}
