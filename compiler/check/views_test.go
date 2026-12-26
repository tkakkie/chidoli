package check

import "testing"

func TestViewDiagnosticHelp(t *testing.T) {
	const allocationHelp = "Write the allocation in the declaration: `var x: []T = alloc_zeroed(mut a, n)`; use `alloc_list` for a list, `alloc_pool` for a pool, its literal for a pool struct."
	const viewCopy = "It cannot be copied. Pass it to a function, with two indices for a part of it."
	const arenaCopy = "An arena cannot be copied. Pass it to a function with `mut`: `f(mut a)`."
	const poolCopy = "Pass it with `ref` or `mut`. Copy an element with `get(pool, h)`, or, when its `Option` is too large or too deep (5.6), read `pool.rows[i]`, with `copy` for an explicit-copy type."
	for _, tt := range []struct{ name, source, code, help string }{
		{"unmarked slice parameter", "fn f(x: @[]i32) {}\nfn main() {}", "E4020", "Write `ref` or `mut` before the type, for example `p: ref []T`."},
		{"unmarked string parameter", "fn f(x: @str) {}\nfn main() {}", "E4020", "Write `ref` before the type: `p: ref str`."},
		{"view result", "fn f() -> @List[i32] {}\nfn main() {}", "E4020", "Let the caller make it, and pass it as `mut`."},
		{"string result", "fn f() -> @str {}\nfn main() {}", "E4020", "A string cannot be returned. Let the caller pass a list of `u8` as `mut` to fill."},
		{"slice without initializer", inMain("var @x: []i32"), "E4022", allocationHelp},
		{"list without initializer", inMain("var @x: List[i32]"), "E4022", allocationHelp},
		{"pool without initializer", inMain("var @bodies: Pool[i64]"), "E4022", allocationHelp},
		{"pool struct without initializer", `struct World {
    bodies: Pool[i64]
}

fn main() {
    var @world: World
}`, "E4022", allocationHelp},
		{"string without initializer", inMain("let @x: str"), "E4022", "Write the string in the declaration: `let x = \"...\"`."},
		{"implicit view copy", inMain("let x = \"a\"\nlet y = @x"), "E6003", viewCopy},
		{"explicit view copy", inMain("let x = \"a\"\nlet y = copy((@x))"), "E6003", viewCopy},
		{"explicit arena copy", inMain("arena a(64) {\n    let x = copy(@a)\n}"), "E6003", arenaCopy},
		{"implicit pool copy", `fn main() {
    arena storage(64) {
        var bodies: Pool[i64] = alloc_pool(mut storage, 2)
        let p2 = @bodies
    }
}`, "E6003", poolCopy},
		{"implicit pool struct copy", `struct World {
    bodies: Pool[i64]
}

fn main() {
    arena storage(64) {
        var world = World{bodies: alloc_pool(mut storage, 2)}
        let other = @world
    }
}`, "E6003", poolCopy},
		{"implicit arena copy", `fn main() {
    arena storage(64) {
        let other = @storage
    }
}`, "E6003", arenaCopy},
		{"10.2 select with arenas", `fn main() {
    arena a(64) {
        arena b(64) {
            let other = select(true, @a, b)
        }
    }
}`, "E6003", arenaCopy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source, at := marked(t, tt.source)
			got := Check(parse(t, source))
			if got == nil || got.Code != tt.code || got.Position != at || got.Help != tt.help {
				t.Fatalf("got %+v, want %s at %v with help %q", got, tt.code, at, tt.help)
			}
		})
	}
}

func TestViewBodyTypes(t *testing.T) {
	for _, tt := range []struct{ name, source, code string }{
		{"unknown arena local", inMain("var x: @Arena = zeroed()\nx = \"a\""), "E4020"},
		{"unknown nested view", inMain("var x: []@[]i32 = filled(zeroed())\nprint(x.len)"), "E4020"},
		{"uninitialized view keeps its type", inMain("var @x: str\nlet n: i64 = x.len\nlet b: u8 = x[0]\nprint(x)"), "E4022"},
		{"unknown illegal parameter", "fn f(x: mut @str) {\n    x[0] = true\n}\nfn main() {}", "E4020"},
		{"ref scalar", "fn f(x: ref i32) {\n    @x = true\n}\nfn main() {}", "E5003"},
		{"ref list element", "fn f(x: ref List[i32]) {\n    @x[0] += 1\n}\nfn main() {}", "E5003"},
		{"mut scalar", "fn f(x: mut i32) {\n    x += 1\n}\nfn main() {}", ""},
		{"mut slice element", "fn f(x: mut []i32) {\n    x[0] = 1\n}\nfn main() {}", ""},
		{"mut slice as a whole", "fn f(x: mut []i32) {\n    @x = zeroed()\n}\nfn main() {}", "E5003"},
		{"mut arena as a whole", "fn f(x: mut Arena) {\n    @x = zeroed()\n}\nfn main() {}", "E5003"},
		{"view array element", "fn f(x: ref []i32) {\n    let y = @[x, zeroed(), true]\n}\nfn main() {}", "E4020"},
		{"filled with a view expectation", inMain("var x: []i32 = @filled(zeroed())"), "E4001"},
		{"select with a view expectation", inMain("let x: str = @select(0, zeroed(), filled(0))"), "E4001"},
		{"string access", inMain("let x: u8 = \"a\"[0]\nlet n: i64 = \"a\".len"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkCallDiagnostics(t, tt.source, tt.code)
		})
	}
}
