package tests

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Tests of rule 15.5 ("Resources (26)"), using testdata/resources.c
// with --link. Every expected stdout is worked out from the specification.

const resHeader = `resource Token

extern "res_open" fn open_res(id: i64) -> Option[Token]

extern "res_read" fn read_res(h: ref Token) -> i64

extern "res_add" fn add_res(h: mut Token, delta: i64)

extern "res_close" fn close_res(h: move Token)

extern "res_pair" fn pair_res(a: ref Token, b: ref Token) -> i64

extern "res_open_count" fn open_count() -> i64

extern "res_close_log" fn close_log() -> i64

`

type resourceCase struct {
	name   string
	rule   string
	files  map[string]string
	stdout string
}

func resourceCases() []resourceCase {
	return []resourceCase{
		// 26.2, 26.5: move as argument for a move parameter, with a payload of Some as owner.
		{
			name: "move_arg",
			rule: "26.2, 26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    match open_res(1) {
        Some(h) {
            print(read_res(h))
            close_res(move h)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\n0\n1\n",
		},
		// 26.2: move after = of let.
		{
			name: "move_let",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    match open_res(2) {
        Some(a) {
            let b = move a
            print(read_res(b))
            close_res(move b)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "2\n0\n2\n",
		},
		// 26.2: move after = of var.
		{
			name: "move_var",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    match open_res(3) {
        Some(a) {
            var b = move a
            add_res(mut b, 10)
            print(read_res(b))
            close_res(move b)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "13\n0\n3\n",
		},
		// 26.2: move after return.
		{
			name: "move_return",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn forward(h: move Token) -> Token {
    return move h
}

fn work() -> Option[i64] {
    let a = open_res(4)?
    let b = forward(move a)
    defer close_res(move b)
    return Some(read_res(b))
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "4\n0\n4\n",
		},
		// 26.2: move after match.
		{
			name: "move_match",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    let maybe: Option[Token] = open_res(5)
    match move maybe {
        Some(h) {
            print(read_res(h))
            close_res(move h)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "5\n0\n5\n",
		},
		// 26.2: move in Some.
		{
			name: "move_some",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn wrap_some(h: move Token) -> Option[Token] {
    return Some(move h)
}

fn main() {
    match open_res(6) {
        Some(a) {
            match wrap_some(move a) {
                Some(b) {
                    print(read_res(b))
                    close_res(move b)
                }
                None {
                    print(-1)
                }
            }
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "6\n0\n6\n",
		},
		// 26.2: move in Ok.
		{
			name: "move_ok",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn wrap_ok(h: move Token) -> Result[Token, i64] {
    return Ok(move h)
}

fn main() {
    match open_res(7) {
        Some(a) {
            match wrap_ok(move a) {
                Ok(b) {
                    print(read_res(b))
                    close_res(move b)
                }
                Err(e) {
                    print(e)
                }
            }
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "7\n0\n7\n",
		},
		// 26.2: move in ok_or.
		{
			name: "move_ok_or",
			rule: "26.2",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    let found = open_res(8)
    match ok_or(move found, 1) {
        Ok(h) {
            print(read_res(h))
            close_res(move h)
        }
        Err(e) {
            print(e)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "8\n0\n8\n",
		},
		// 26.2, 26.3, 26.5: ref and mut lending without move, with a var owner.
		{
			name: "lend_ref_mut",
			rule: "26.2, 26.3, 26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    var h = open_res(2)?
    defer close_res(move h)
    add_res(mut h, 5)
    return Some(read_res(h))
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "7\n0\n2\n",
		},
		// 26.2, 26.5: move parameter owner.
		{
			name: "owner_move_param",
			rule: "26.2, 26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn take(h: move Token) -> i64 {
    let v = read_res(h)
    close_res(move h)
    return v
}

fn work() -> Option[i64] {
    let h = open_res(3)?
    return Some(take(move h))
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "3\n0\n3\n",
		},
		// 26.2, 26.3, 26.5: payload of Ok as owner.
		{
			name: "owner_payload_ok",
			rule: "26.2, 26.3, 26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn main() {
    match ok_or(open_res(5), 99) {
        Ok(h) {
            let v = read_res(h)
            close_res(move h)
            print(v)
        }
        Err(e) {
            print(e)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "5\n0\n5\n",
		},
		// 7.12, 26.5, 26.6: block end without and with defer.
		{
			name: "exit_block_end",
			rule: "7.12, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    if true {
        let a = open_res(1)?
        close_res(move a)
    }
    print(open_count())
    if true {
        let b = open_res(2)?
        defer close_res(move b)
        print(read_res(b))
    }
    print(open_count())
    return Some(0)
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "0\n2\n0\n0\n0\n12\n",
		},
		// 26.2, 26.5, 26.6: return without and with defer, with a let owner.
		{
			name: "exit_return",
			rule: "26.2, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn without_defer(id: i64) -> Option[i64] {
    let h = open_res(id)?
    let v = read_res(h)
    close_res(move h)
    return Some(v)
}

fn with_defer(id: i64) -> Option[i64] {
    let h = open_res(id)?
    defer close_res(move h)
    return Some(read_res(h))
}

fn main() {
    match without_defer(1) {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    match with_defer(2) {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\n2\n0\n12\n",
		},
		// 7.12, 26.5, 26.6: break without and with defer.
		{
			name: "exit_break",
			rule: "7.12, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    for i in 0..3 {
        let a = open_res(1)?
        close_res(move a)
        break
    }
    print(open_count())
    for j in 0..3 {
        let b = open_res(2)?
        defer close_res(move b)
        print(read_res(b))
        break
    }
    print(open_count())
    return Some(0)
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "0\n2\n0\n0\n0\n12\n",
		},
		// 7.12, 26.5, 26.6: continue without and with defer.
		{
			name: "exit_continue",
			rule: "7.12, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    for i in 0..2 {
        if i == 0 {
            let a = open_res(1)?
            close_res(move a)
            continue
        }
        let b = open_res(2)?
        defer close_res(move b)
        print(read_res(b))
        continue
    }
    print(open_count())
    return Some(0)
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "2\n0\n0\n0\n12\n",
		},
		// 26.5, 26.6: ? with and without defer.
		{
			name: "exit_try",
			rule: "26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn with_defer(id: i64) -> Option[i64] {
    let a = open_res(1)?
    defer close_res(move a)
    let b = open_res(id)?
    close_res(move b)
    return Some(read_res(a))
}

fn without_defer() -> Option[i64] {
    let a = open_res(3)?
    close_res(move a)
    let b = open_res(-1)?
    close_res(move b)
    return Some(0)
}

fn show(r: Option[i64]) {
    match r {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    show(with_defer(-1))
    show(with_defer(2))
    show(without_defer())
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "-1\n1\n-1\n0\n1213\n",
		},
		// 26.5, 26.6: return out of several nested blocks, checking close order.
		{
			name: "exit_multi_return",
			rule: "26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn nested() -> Option[i64] {
    let a = open_res(1)?
    defer close_res(move a)
    if true {
        let b = open_res(2)?
        defer close_res(move b)
        if true {
            let c = open_res(3)?
            defer close_res(move c)
            return Some(read_res(a) + read_res(b) + read_res(c))
        }
    }
    return None
}

fn main() {
    match nested() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "6\n0\n321\n",
		},
		// 7.12, 26.5, 26.6: break out of several nested blocks, checking close order.
		{
			name: "exit_multi_break",
			rule: "7.12, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn nested_break() -> Option[i64] {
    for i in 0..2 {
        let a = open_res(1)?
        defer close_res(move a)
        if true {
            let b = open_res(2)?
            defer close_res(move b)
            if i == 0 {
                let c = open_res(3)?
                defer close_res(move c)
                print(read_res(a) + read_res(b) + read_res(c))
                break
            }
        }
    }
    print(open_count())
    return Some(0)
}

fn main() {
    match nested_break() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "6\n0\n0\n0\n321\n",
		},
		// 7.12, 26.5, 26.6: continue out of several nested blocks, checking close order.
		{
			name: "exit_multi_continue",
			rule: "7.12, 26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn nested_continue() -> Option[i64] {
    for i in 0..2 {
        if i == 1 {
            break
        }
        let a = open_res(1)?
        defer close_res(move a)
        if true {
            let b = open_res(2)?
            defer close_res(move b)
            if i == 0 {
                let c = open_res(3)?
                defer close_res(move c)
                print(read_res(a) + read_res(b) + read_res(c))
                continue
            }
        }
    }
    print(open_count())
    return Some(0)
}

fn main() {
    match nested_continue() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "6\n0\n0\n0\n321\n",
		},
		// 26.5, 26.6: ? out of several nested blocks, checking close order.
		{
			name: "exit_multi_try",
			rule: "26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn nested_try() -> Option[i64] {
    let a = open_res(1)?
    defer close_res(move a)
    if true {
        let b = open_res(2)?
        defer close_res(move b)
        if true {
            let c = open_res(3)?
            defer close_res(move c)
            let d = open_res(-1)?
            close_res(move d)
            return Some(read_res(a) + read_res(b) + read_res(c))
        }
    }
    return None
}

fn main() {
    match nested_try() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "-1\n0\n321\n",
		},
		// 26.5, 26.6: return, break and ? out of nested blocks closed by hand.
		{
			name: "exit_multi_by_hand",
			rule: "26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn by_hand_return() -> Option[i64] {
    let a = open_res(1)?
    if true {
        match open_res(2) {
            Some(b) {
                let v = read_res(a) + read_res(b)
                close_res(move b)
                close_res(move a)
                return Some(v)
            }
            None {
                close_res(move a)
                return None
            }
        }
    }
    close_res(move a)
    return None
}

fn by_hand_break() -> Option[i64] {
    for i in 0..2 {
        let a = open_res(3)?
        if true {
            match open_res(4) {
                Some(b) {
                    print(read_res(a) + read_res(b))
                    close_res(move b)
                    close_res(move a)
                    break
                }
                None {
                    close_res(move a)
                    return None
                }
            }
        }
        close_res(move a)
    }
    return Some(open_count())
}

fn by_hand_try() -> Option[i64] {
    let a = open_res(5)?
    if true {
        match open_res(6) {
            Some(b) {
                print(read_res(a) + read_res(b))
                close_res(move b)
                close_res(move a)
                let c = open_res(-1)?
                close_res(move c)
                return Some(0)
            }
            None {
                close_res(move a)
                return None
            }
        }
    }
    close_res(move a)
    return Some(0)
}

fn show(r: Option[i64]) {
    match r {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    show(by_hand_return())
    show(by_hand_break())
    show(by_hand_try())
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "3\n7\n0\n11\n-1\n0\n214365\n",
		},
		// 26.5: states that meet after if/else.
		{
			name: "join_if_else",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn work(flag: bool) -> Option[i64] {
    let h = open_res(1)?
    if flag {
        print(read_res(h))
        close_res(move h)
    } else {
        print(read_res(h) + 10)
        close_res(move h)
    }
    return Some(0)
}

fn main() {
    let r1 = work(true)
    let r2 = work(false)
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\n11\n0\n11\n",
		},
		// 26.5: states that meet after else if.
		{
			name: "join_else_if",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn work(n: i64) -> Option[i64] {
    let h = open_res(2)?
    if n == 0 {
        close_res(move h)
        return Some(10)
    } else if n == 1 {
        print(read_res(h))
        close_res(move h)
    } else {
        print(read_res(h) + 100)
        close_res(move h)
    }
    return Some(20)
}

fn show(r: Option[i64]) {
    match r {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    show(work(1))
    show(work(0))
    show(work(2))
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "2\n20\n10\n102\n20\n0\n222\n",
		},
		// 26.5: states that meet after match.
		{
			name: "join_match",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `union Kind {
    A
    B
}

fn work(k: Kind) -> Option[i64] {
    let h = open_res(3)?
    match k {
        Kind.A {
            print(read_res(h))
            close_res(move h)
        }
        Kind.B {
            print(read_res(h) + 10)
            close_res(move h)
        }
    }
    return Some(0)
}

fn main() {
    let r1 = work(Kind.A)
    let r2 = work(Kind.B)
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "3\n13\n0\n33\n",
		},
		// 26.5: states that meet in a range for loop.
		{
			name: "join_for_range",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    let h = open_res(4)?
    for i in 0..3 {
        if i == 1 {
            continue
        }
        print(read_res(h) + i)
    }
    close_res(move h)
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "4\n6\n0\n4\n",
		},
		// 26.5: states that meet in a condition for loop.
		{
			name: "join_for_cond",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn closed(h: move Token) -> bool {
    close_res(move h)
    return true
}

fn work(h: move Token) -> i64 {
    for closed(move h) {
        break
    }
    return 7
}

fn main() {
    match open_res(5) {
        Some(h) {
            print(work(move h))
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "7\n0\n5\n",
		},
		// 26.5, 26.6: states that meet in an endless for loop.
		{
			name: "join_for_endless",
			rule: "26.5, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work(h: move Token) -> i64 {
    var i = 0
    for {
        if i < 2 {
            i += 1
            continue
        }
        defer close_res(move h)
        print(read_res(h))
        break
    }
    return i
}

fn main() {
    match open_res(6) {
        Some(h) {
            print(work(move h))
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "6\n2\n0\n6\n",
		},
		// 7.12, 26.6: defer in an inner block for an owner of an outer block.
		{
			name: "defer_inner_for_outer",
			rule: "7.12, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work(flag: bool) -> Option[i64] {
    let outer = open_res(1)?
    if flag {
        defer close_res(move outer)
        print(read_res(outer))
    } else {
        print(read_res(outer) + 10)
        close_res(move outer)
    }
    print(open_count())
    return Some(9)
}

fn show(r: Option[i64]) {
    match r {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    show(work(true))
    show(work(false))
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\n0\n9\n11\n0\n9\n0\n11\n",
		},
		// 7.12, 26.6: defer runs at the end of each loop iteration.
		{
			name: "defer_each_iteration",
			rule: "7.12, 26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    for i in 0..3 {
        print(open_count())
        let h = open_res(i + 1)?
        defer close_res(move h)
    }
    print(open_count())
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "0\n0\n0\n0\n0\n123\n",
		},
		// 26.6: defer with move inside an inner call.
		{
			name: "defer_move_in_inner_call",
			rule: "26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn closed(h: move Token) -> bool {
    close_res(move h)
    return true
}

fn note(b: bool) {
    print(b)
}

fn work() -> Option[i64] {
    let h = open_res(1)?
    defer note(closed(move h))
    print(read_res(h))
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\ntrue\n0\n1\n",
		},
		// 26.6: defer that lends an owner after a defer that moves it.
		{
			name: "defer_lend_after_move",
			rule: "26.6",
			files: map[string]string{
				"main.chi": resHeader + `fn show_res(h: ref Token) {
    print(read_res(h))
}

fn work() -> Option[i64] {
    var h = open_res(2)?
    defer close_res(move h)
    defer show_res(h)
    add_res(mut h, 10)
    return Some(1)
}

fn main() {
    match work() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "12\n1\n0\n2\n",
		},
		// 26.4: several resources in one statement.
		{
			name: "several_in_one_stmt",
			rule: "26.4",
			files: map[string]string{
				"main.chi": resHeader + `fn work() -> Option[i64] {
    let a = open_res(1)?
    defer close_res(move a)
    let b = open_res(2)?
    defer close_res(move b)
    print(pair_res(a, b))
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "102\n0\n21\n",
		},
		// 26.4: an owner moved in a call that lends another variable.
		{
			name: "move_and_lend_other",
			rule: "26.4",
			files: map[string]string{
				"main.chi": resHeader + `fn consume_and_read(a: move Token, b: ref Token) -> i64 {
    let v = read_res(a) * 100 + read_res(b)
    close_res(move a)
    return v
}

fn work() -> Option[i64] {
    let a = open_res(1)?
    match open_res(2) {
        Some(b) {
            defer close_res(move b)
            print(consume_and_read(move a, b))
        }
        None {
            close_res(move a)
            return None
        }
    }
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "102\n0\n12\n",
		},
		// 26.2, 26.4: two moves in one call.
		{
			name: "move_two_in_one_call",
			rule: "26.2, 26.4",
			files: map[string]string{
				"main.chi": resHeader + `fn take_two(a: move Token, b: move Token) -> i64 {
    let v = read_res(a) * 100 + read_res(b)
    close_res(move a)
    close_res(move b)
    return v
}

fn work() -> Option[i64] {
    let a = open_res(1)?
    match open_res(2) {
        Some(b) {
            print(take_two(move a, move b))
        }
        None {
            close_res(move a)
            return None
        }
    }
    return Some(0)
}

fn main() {
    let r = work()
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "102\n0\n12\n",
		},
		// 26.3, 26.4: accepted forms of ? with resources.
		{
			name: "try_forms",
			rule: "26.3, 26.4",
			files: map[string]string{
				"main.chi": resHeader + `fn form_ok_or() -> Result[i64, i64] {
    let a = ok_or(open_res(1), 9)?
    defer close_res(move a)
    return Ok(read_res(a))
}

fn form_parens() -> Option[i64] {
    let a = (open_res(1))?
    defer close_res(move a)
    return Some(read_res(a))
}

fn form_some_move(h: move Token) -> Option[i64] {
    let a = Some(move h)?
    defer close_res(move a)
    return Some(read_res(a))
}

fn form_close_ok_or() -> Result[i64, i64] {
    close_res(ok_or(open_res(1), 1)?)
    return Ok(1)
}

fn show_opt(r: Option[i64]) {
    match r {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn show_res(r: Result[i64, i64]) {
    match r {
        Ok(v) {
            print(v)
        }
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    show_res(form_ok_or())
    show_opt(form_parens())
    match open_res(1) {
        Some(h) {
            show_opt(form_some_move(move h))
        }
        None {
            print(-1)
        }
    }
    show_res(form_close_ok_or())
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "1\n1\n1\n1\n0\n1111\n",
		},
		// 26.5: if condition moves a resource without else.
		{
			name: "if_cond_moves",
			rule: "26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn closed(h: move Token) -> bool {
    close_res(move h)
    return true
}

fn work(h: move Token) -> i64 {
    if closed(move h) {}
    return 5
}

fn main() {
    match open_res(5) {
        Some(h) {
            print(work(move h))
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "5\n0\n5\n",
		},
		// 26.1, 26.2, 26.5: move parameter of type Option[Token].
		{
			name: "move_option_param",
			rule: "26.1, 26.2, 26.5",
			files: map[string]string{
				"main.chi": resHeader + `fn use_option(found: move Option[Token]) -> i64 {
    match move found {
        Some(h) {
            let v = read_res(h)
            close_res(move h)
            return v
        }
        None {
            return -1
        }
    }
}

fn main() {
    print(use_option(open_res(9)))
    print(use_option(open_res(-1)))
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "9\n-1\n0\n9\n",
		},
		// 26.1, 26.2, 26.3: Option and Result of a resource through functions.
		{
			name: "option_result_through_fns",
			rule: "26.1, 26.2, 26.3",
			files: map[string]string{
				"main.chi": resHeader + `fn maybe_open(id: i64) -> Option[Token] {
    return open_res(id)
}

fn try_open(id: i64) -> Result[Token, i64] {
    return ok_or(maybe_open(id), 404)
}

fn use_result(r: move Result[Token, i64]) -> i64 {
    match move r {
        Ok(h) {
            let v = read_res(h)
            close_res(move h)
            return v
        }
        Err(e) {
            return e
        }
    }
}

fn main() {
    print(use_result(try_open(-1)))
    print(use_result(try_open(3)))
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "404\n3\n0\n3\n",
		},
		// 26.1, 27.1: Option and Result of a resource through an imported module.
		{
			name: "imported_module",
			rule: "26.1, 27.1",
			files: map[string]string{
				"res.chi": `pub resource Token

extern "res_mod_open" fn open_raw(id: i64) -> Option[Token]

extern "res_mod_read" fn read_raw(h: ref Token) -> i64

extern "res_mod_add" fn add_raw(h: mut Token, delta: i64)

extern "res_mod_close" fn close_raw(h: move Token)

pub fn open_maybe(id: i64) -> Option[Token] {
    return open_raw(id)
}

pub fn open_result(id: i64) -> Result[Token, i64] {
    return ok_or(open_raw(id), 99)
}

pub fn read(h: ref Token) -> i64 {
    return read_raw(h)
}

pub fn add(h: mut Token, delta: i64) {
    add_raw(mut h, delta)
}

pub fn close(h: move Token) {
    close_raw(move h)
}
`,
				"main.chi": `import res

extern "res_open_count" fn open_count() -> i64

extern "res_close_log" fn close_log() -> i64

fn take_mod(h: move res.Token) -> i64 {
    let v = res.read(h)
    res.close(move h)
    return v
}

fn main() {
    match res.open_maybe(4) {
        Some(h) {
            var own = move h
            res.add(mut own, 10)
            print(res.read(own))
            res.close(move own)
        }
        None {
            print(-1)
        }
    }
    match res.open_result(-1) {
        Ok(h) {
            print(res.read(h))
            res.close(move h)
        }
        Err(e) {
            print(e)
        }
    }
    match res.open_result(5) {
        Ok(h) {
            print(take_mod(move h))
        }
        Err(e) {
            print(e)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "14\n99\n5\n0\n45\n",
		},
		// 23.10, 23.9, 27.1: two modules declare the same C name with the same resource type.
		{
			name: "extern_same_c_name_resource",
			rule: "23.10, 23.9, 27.1",
			files: map[string]string{
				"res.chi": `pub resource Token

extern "res_mod_open" fn open_raw(id: i64) -> Option[Token]

extern "res_mod_add" fn add_raw(h: mut Token, delta: i64)

extern "res_mod_read" fn read_raw(h: ref Token) -> i64

extern "res_mod_close" fn close_raw(h: move Token)

pub fn open(id: i64) -> Option[Token] {
    return open_raw(id)
}

pub fn add(h: mut Token, delta: i64) {
    add_raw(mut h, delta)
}

pub fn read(h: ref Token) -> i64 {
    return read_raw(h)
}

pub fn close(h: move Token) {
    close_raw(move h)
}
`,
				"other.chi": `import res

extern "res_mod_add" fn bump(h: mut res.Token, delta: i64)

pub fn add_via_other(h: mut res.Token, delta: i64) {
    bump(mut h, delta)
}
`,
				"main.chi": `import other
import res

extern "res_open_count" fn open_count() -> i64

extern "res_close_log" fn close_log() -> i64

fn main() {
    match res.open(2) {
        Some(h) {
            var own = move h
            res.add(mut own, 10)
            other.add_via_other(mut own, 5)
            print(res.read(own))
            res.close(move own)
        }
        None {
            print(-1)
        }
    }
    print(open_count())
    print(close_log())
}
`,
			},
			stdout: "17\n0\n2\n",
		},
	}
}

func TestResources(t *testing.T) {
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	if !anySectionTestListed(allTests, required, suiteVersions, "26") && !runAll {
		t.Skipf("no test of a 26/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	recVer := compilerRecordVersion(allTests, required)
	link := testdataLinkPath(t, "resources.c")
	r := testRunner{
		kind:          implCompiler,
		bin:           buildImpl(t, cmdDir, "chidoli"),
		interp:        buildInterp(t),
		interpRecords: buildInterpRecords(t),
		timeout:       processTimeout,
	}

	for _, tc := range resourceCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, src := range tc.files {
				writeCLIFile(t, filepath.Join(dir, name), src)
			}
			hdr := testHeader{kind: expectRun, stdout: tc.stdout}

			// 1. Each file passes chidoli fmt --check and stays unchanged (15.7, 16.4).
			names := make([]string, 0, len(tc.files))
			for name := range tc.files {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", name)
				if err := r.checkExecOK(fmtRes, 0, "fmt --check "+name, nil); err != nil {
					t.Fatalf("fmt --check %s (%s): %v", name, tc.rule, err)
				}
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(got) != tc.files[name] {
					t.Fatalf("fmt --check modified %s (%s) (err=%v)", name, tc.rule, err)
				}
			}

			// 2. chidoli check accepts it and lists expected copies (12.7, 15.7).
			checkRes := r.execCmd(dir, r.bin, "check", "main.chi")
			if err := r.checkExecOK(checkRes, 0, "check", nil); err != nil {
				t.Fatalf("check (%s): %v", tc.rule, err)
			}
			var wantCopies []copyCallPos
			for _, name := range names {
				for _, c := range findCopyCalls([]byte(tc.files[name])) {
					c.file = name
					wantCopies = append(wantCopies, c)
				}
			}
			if err := checkCopyOutput(checkRes, "main.chi", wantCopies, nil); err != nil {
				t.Fatalf("check copy list (%s): %v", tc.rule, err)
			}

			// 3. chidoli run --link without --sanitize.
			runRes := r.execCmd(dir, r.bin, "run", "main.chi", "--link", link)
			if err := r.checkRuntime(runRes, "main.chi", hdr); err != nil {
				t.Fatalf("run --link (%s): %v", tc.rule, err)
			}

			// 4. chidoli run --link with --sanitize.
			sanRes := r.execCmd(dir, r.bin, "run", "--sanitize", "main.chi", "--link", link)
			if err := r.checkRuntime(sanRes, "main.chi", hdr); err != nil {
				t.Fatalf("run --sanitize --link (%s): %v", tc.rule, err)
			}

			// 5. chidoli run --record with --link.
			recRes := r.recordRun(dir, "main.chi", "--link", link)
			if err := r.checkRuntime(recRes, "main.chi", hdr); err != nil {
				t.Fatalf("record (%s): %v", tc.rule, err)
			}

			// 6. Both compiler and interpreter replay the record with the same output.
			for _, rp := range r.replayersFor(recVer) {
				repRes := r.replay(rp, dir, "main.chi", recordName)
				if err := r.checkRuntime(repRes, "main.chi", hdr); err != nil {
					t.Fatalf("%s --replay (%s): %v", rp.name, tc.rule, err)
				}
			}
		})
	}
}
