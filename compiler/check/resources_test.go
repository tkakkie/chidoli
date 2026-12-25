package check

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

const resourceDecls = `resource File

extern "open_file" fn open_file() -> Option[File]

extern "close_file" fn close_file(file: move File)

fn see(file: ref File) {}

fn change(file: mut File) {}

fn probe() -> Option[i64] {
    return Some(1)
}

fn consume(file: move File) -> bool {
    close_file(move file)
    return true
}

fn reopen(file: move File) -> Option[File] {
    close_file(move file)
    return open_file()
}

fn pair(a: move File, b: move File) {
    close_file(move a)
    close_file(move b)
}

fn main() {}

`

// 26.1–26.4, 26.8. Assert both the token and the help, including
// errors that must suppress the type or copy error on the same argument.
func TestResourceDiagnostics(t *testing.T) {
	const misplaced = "`move x` stands only as an argument, after the `=` of a `let` or `var`, after `return` and after `match`."
	const take = "The function takes this over. Write `move x`."
	const lend = "The function does not take this over. Write `x`, or `mut x` for a `mut` parameter."
	const give = "Write `move x` to give it away."
	const moved = "Write `match` on the result of the call, or put the `?` in a statement of its own."
	const opened = "Give the first resource a name in a statement of its own, with a `defer`."
	const mismatch = "End it on every path, or on none."
	const leak = "End it on this path too, or write `defer` with the call that ends it after the declaration."
	fn := func(body string) string {
		return "fn work(a: move File, b: move File, c: bool) -> Option[File] {\n    " + body + "\n    return None\n}"
	}
	for _, tc := range []struct{ source, code, help string }{
		{"fn f(x: @File) {}", "E4020", ""},
		{"fn f(x: move @i64) {}", "E4020", ""},
		{"fn f(x: ref @Option[File]) {}", "E4020", ""},
		{"fn f(x: move Result[File, @File]) {}", "E4020", ""},
		{"fn f(x: move Option[@Option[File]]) {}", "E4020", ""},
		{"fn f[T](x: T, y: mut @File) {}", "E4020", ""},
		{"extern \"give\" fn give() -> @File", "E4020", "Opening can fail: write `Option[R]`. A null pointer of C is `None`."},
		{"extern \"give\" fn give() -> @Result[File, i64]", "E4020", ""},
		{"extern \"give\" fn give(xs: ref []@File)", "E4020", ""},
		{"let n = @move a", "E2010", misplaced},
		{fn("let x = (@move a)"), "E2010", misplaced},
		{fn("let x = move @a + b"), "E5008", ""},
		{fn("close_file(move @(a))"), "E5008", ""},
		{fn("let x = move @None"), "E5008", ""},
		{fn("close_file(@c)"), "E4021", take},
		{fn("close_file(@mut a)"), "E4021", take},
		{fn("see(@move c)"), "E4021", lend},
		{fn("change(@move a)"), "E4021", lend},
		{fn("close_file(move @c)"), "E4034", ""},
		{fn("let other = (@a)"), "E6004", give},
		{fn("let other = copy(@a)"), "E6004", give},
		{fn("let first = Some(@a)"), "E6004", give},
		{"fn f(x: ref File) {\n    close_file(move @x)\n}", "E6005", "A parameter with `ref` or `mut` is lent. Take it with `move`."},
		{fn("see(@open_file()?)"), "E6006", "Give it a name first, so that it can be ended."},
		{fn("let x = open_file()\n    let y = @x?"), "E6004", "Write `match move x {`, or put the `?` directly after the call."},
		{fn("let x = @Some(open_file())"), "E4020", ""},
		{fn("var @x: File"), "E4022", ""},
		{fn("@a = open_file()?"), "E5003", ""},
		{fn("let d = c or consume(@move a)"), "E5017", ""},
		{fn("let d = c and (c or consume(@move a))"), "E5017", ""},
		{"fn f(file: move File, a: bool, b: bool) -> bool {\n    return a and ((a and b) == consume(@move file))\n}", "E5017", ""},
		{"fn f(other: move File) -> Result[File, bool] {\n    let file = ok_or(open_file(), consume(move other))@?\n    return Ok(move file)\n}", "E5016", moved},
		{fn("close_file(move a)\n    close_file(move a)\n    let x = reopen(move b)@?"), "E5016", moved},
		{fn("pair(open_file()?, open_file()@?)"), "E5016", opened},
		// 26.4, 26.8. A move after the failing ? does not select move help.
		{`fn finish(a: move File, b: move File, c: move File) {
    pair(move a, move b)
    close_file(move c)
}

fn work(file: move File) -> Option[i64] {
    finish(open_file()?, open_file()@?, move file)
    return Some(1)
}`, "E5016", opened},
		{fn("pair(move a, Some(move b)@?)"), "E5016", moved},
		{fn("pair(@move a, move a)"), "E5009", "Nothing else in the statement may use what is given away. Do that in a statement before it."},
		{fn("defer see(a)\n    close_file(move @a)"), "E5013", ""},
		{fn("defer close_file(move a)\n    let x = open_file()@?"), "E5014", leak},
		{fn("if c {\n        let n = probe()@?\n        close_file(move a)\n        close_file(move b)\n    }"), "E5014", leak},
		{fn("for i in 0..2 {\n        let n = probe()@?\n        close_file(move b)\n    }"), "E5014", leak},
		{fn("match probe() {\n        Some(value) {\n            let n = probe()@?\n            close_file(move a)\n        }\n        None {}\n    }"), "E5014", leak},
		{`fn f(file: move File, n: i64) {
    for i in 0..n {
        @for {
            if i == 1 {
                close_file(move file)
                break
            }
            close_file(move file)
        }
    }
}`, "E5015", mismatch},
		{fn("@if c {\n        close_file(move a)\n    }"), "E5015", mismatch},
		{fn("@for consume(move a) {\n        continue\n    }"), "E5015", mismatch},
		{fn("if c {\n        close_file(move a)\n        see(@a)\n    }"), "E5013", ""},
		{fn("@if c {\n        close_file(move a)\n        see(a)\n        close_file(move b)\n    }"), "E5015", mismatch},
	} {
		t.Run(tc.code, func(t *testing.T) {
			src, at := marked(t, resourceDecls+tc.source+"\n")
			tokens, d := lexer.Scan([]byte(src))
			if d != nil {
				t.Fatal(d)
			}
			tree, d := parser.Parse(tokens)
			if d == nil {
				d = Check(tree)
			}
			if d == nil || d.Code != tc.code || d.Position != at || d.Help != tc.help {
				t.Errorf("%s: got %#v, want %s at %v, help %q", tc.source, d, tc.code, at, tc.help)
			}
		})
	}
}

// 11.3 and 26.7. A borrowed resource costs 16, while an owner and its
// move each add the layout size, including the tag and alignment.
func TestResourceFrames(t *testing.T) {
	src := resourceDecls + `fn relay(x: move Result[File, [24]u8], y: ref File) -> Result[File, [24]u8] {
    see(y)
    return move x
}

fn pass(x: move File) -> File {
    return move x
}
`
	tree := parse(t, src)
	c, d := analyze(tree)
	if d != nil {
		t.Fatal(d)
	}
	for _, decl := range tree.Decls {
		if fn, ok := decl.(*ast.Function); ok {
			want := map[string]int64{"relay": 256 + 3*32 + 16 + 16, "pass": 256 + 3*8}[fn.Name.Text]
			if want != 0 && c.bodies[fn].FrameCost() != want {
				t.Errorf("%s cost %d, want %d", fn.Name.Text, c.bodies[fn].FrameCost(), want)
			}
		}
	}
	tokens, _ := lexer.Scan([]byte(src))
	notes, ds := Notices(tree, tokens, true, true)
	if ds != nil || len(notes) != 0 {
		t.Fatalf("notices %v, diagnostics %v", notes, ds)
	}
}

// 26.5. An unknown arm does not hide a disagreement between two
// known arms. If it is the only difference, it propagates to the next
// join, leaving the first bad read as the only error.
func TestResourceUnknownArms(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"close_file(move a)", "E5015"}, {"see(a)", "E5013"},
	} {
		src := resourceDecls + `union Choice {
    Left
    Middle
    Right
}

fn work(a: move File, c: Choice, b: bool) {
    if b {
        match c {
            Choice.Left {
                close_file(move a)
                see(a)
            }
            Choice.Middle {}
            Choice.Right {
                ` + tc.body + `
            }
        }
    }
}
`
		d := Check(parse(t, src))
		if d == nil || d.Code != tc.code || tc.code == "E5015" && d.Position.Column != 9 {
			t.Errorf("got %v, want %s", d, tc.code)
		}
	}
}

// 26.4–26.6. Bounds run once. A deferred read pins until the
// block ends. The successful path through ? has a new owner.
func TestResourceEvaluation(t *testing.T) {
	src := resourceDecls + `fn bound(x: move File) -> i64 {
    close_file(move x)
    return 3
}

fn work(a: move File, b: move File, c: bool) -> Option[File] {
    for i in 0..bound(move a) {
        defer see(b)
        if c {
            continue
        }
        break
    }
    let other = Some(move b)?
    defer close_file(move other)
    let f = (open_file())?
    see(other)
    return Some(move f)
}

fn result[T](x: T) -> Result[File, T] {
    return Err(copy(x))
}

fn use_result() {
    match result(1) {
        Ok(file) {
            close_file(move file)
        }
        Err(n) {
            print(n)
        }
    }
}
`
	if d := Check(parse(t, src)); d != nil {
		t.Fatal(d)
	}
}

// 12.6. Many owners remain in scope at each branch, deferred exit,
// and match arm. Each arm changes a different single owner.
func TestResourceScaling(t *testing.T) {
	const count = 6000
	var b strings.Builder
	b.WriteString(resourceDecls + "fn end(x: move Option[File]) {\n    for {}\n}\n\nunion Choice {\n")
	for i := range count {
		fmt.Fprintf(&b, "    Case%d\n", i)
	}
	b.WriteString("}\n\nfn work(c: Choice, stop: bool) {\n")
	for i := range count {
		fmt.Fprintf(&b, "    let x%d: Option[File] = None\n    defer end(move x%d)\n", i, i)
	}
	b.WriteString(strings.Repeat("    if stop {\n        return\n    }\n", count))
	for i := range count {
		fmt.Fprintf(&b, "    let y%d: Option[File] = None\n", i)
	}
	for i := range 200 {
		b.WriteString(strings.Repeat("    ", i+1) + "if stop {\n")
	}
	for i := range 200 {
		b.WriteString(strings.Repeat("    ", 200-i) + "}\n")
	}
	b.WriteString("    match c {\n")
	for i := range count {
		fmt.Fprintf(&b, "        Choice.Case%d {\n            end(move y%d)\n        }\n", i, i)
	}
	b.WriteString("    }\n}\n")
	if d := Check(parse(t, b.String())); d == nil || d.Code != "E5015" {
		t.Fatalf("want E5015 at match, got %v", d)
	}
}

// 12.6 and 26.5. Only the first ? has live owners to invalidate.
func TestResourcePropagationScaling(t *testing.T) {
	const count = 6000
	var b strings.Builder
	b.WriteString(resourceDecls + "fn work() -> Option[i64] {\n")
	for i := range count {
		fmt.Fprintf(&b, "    let x%d: Option[File] = None\n", i)
	}
	b.WriteString("    print(probe()@?)\n")
	b.WriteString(strings.Repeat("    print(probe()?)\n", count))
	b.WriteString("    return None\n}\n")
	source, at := marked(t, b.String())
	if d := Check(parse(t, source)); d == nil || d.Code != "E5014" || d.Position != at {
		t.Fatalf("want E5014 at %v, got %v", at, d)
	}
}

// Independent finite path search for 26.5 and 26.6. Loops in the action
// list have a condition. A back edge has to reproduce its input exactly, so
// exploring it a second time cannot add any new states.
type action struct {
	op          string
	owner       int
	body, other []action
}

func generateActions(r *rand.Rand, depth int, loop bool) []action {
	var list []action
	for range r.Intn(4) {
		ops := []string{"see", "close", "later", "pin", "?"}
		if depth > 0 {
			ops = append(ops, "if", "if", "for")
		}
		a := action{op: ops[r.Intn(len(ops))], owner: r.Intn(2)}
		switch a.op {
		case "if":
			a.body = generateActions(r, depth-1, loop)
			// The else branch always falls through, keeping later code reachable.
			a.other = generateActions(r, 0, false)
		case "for":
			a.body = generateActions(r, depth-1, true)
		}
		list = append(list, a)
	}
	if loop || depth > 0 {
		jumps := []string{"return"}
		if loop {
			jumps = append(jumps, "break", "continue")
		}
		if r.Intn(3) == 0 {
			list = append(list, action{op: jumps[r.Intn(len(jumps))]})
		}
	}
	return list
}

func writeActions(b *strings.Builder, list []action, indent string) {
	for _, a := range list {
		x := []string{"a", "b"}[a.owner]
		b.WriteString(indent)
		switch a.op {
		case "if", "for":
			b.WriteString(a.op + " c {\n")
			writeActions(b, a.body, indent+"    ")
			if len(a.other) > 0 {
				b.WriteString(indent + "} else {\n")
				writeActions(b, a.other, indent+"    ")
			}
			b.WriteString(indent + "}")
		case "see":
			fmt.Fprintf(b, "see(%s)", x)
		case "pin":
			fmt.Fprintf(b, "defer see(%s)", x)
		case "close":
			fmt.Fprintf(b, "close_file(move %s)", x)
		case "later":
			fmt.Fprintf(b, "defer close_file(move %s)", x)
		case "?":
			b.WriteString("print(probe()?)")
		case "return":
			b.WriteString("return None")
		default:
			b.WriteString(a.op)
		}
		b.WriteByte('\n')
	}
}

type tracePath struct {
	holds, pinned [2]bool
	jump          string
}

// Keep a separate copy of every path, even equal ones. Run actual
// pending actions in reverse order at each exit, including jumps.
func searchPaths(input tracePath, list []action) ([]tracePath, bool) {
	paths := []tracePath{input}
	var done []tracePath
	var deferred []action
	finish := func(p tracePath) bool {
		for i := len(deferred) - 1; i >= 0; i-- {
			a := deferred[i]
			if !p.holds[a.owner] {
				return false
			}
			if a.op == "later" {
				p.holds[a.owner] = false
			}
		}
		p.pinned = input.pinned
		done = append(done, p)
		return true
	}
	for _, a := range list {
		var next []tracePath
		for _, p := range paths {
			switch a.op {
			case "if", "for":
				for _, branch := range [][]action{a.body, a.other} {
					out, ok := searchPaths(p, branch)
					if !ok {
						return nil, false
					}
					for _, q := range out {
						if a.op == "for" && q.jump != "return" {
							if q.jump != "break" && p.holds != q.holds {
								return nil, false
							}
							q.jump = ""
						}
						if q.jump == "" {
							next = append(next, q)
						} else if !finish(q) {
							return nil, false
						}
					}
				}
			case "?":
				next = append(next, p)
				p.jump = "return"
				if !finish(p) {
					return nil, false
				}
			case "return", "break", "continue":
				p.jump = a.op
				if !finish(p) {
					return nil, false
				}
			default:
				i := a.owner
				if !p.holds[i] || p.pinned[i] && (a.op == "close" || a.op == "later") {
					return nil, false
				}
				if a.op == "close" {
					p.holds[i] = false
				}
				if a.op == "pin" || a.op == "later" {
					p.pinned[i] = true
				}
				next = append(next, p)
			}
		}
		if a.op == "pin" || a.op == "later" {
			deferred = append(deferred, a)
		}
		for _, q := range next {
			if q.holds != next[0].holds {
				return nil, false
			}
		}
		paths = next
	}
	for _, p := range paths {
		if !finish(p) {
			return nil, false
		}
	}
	return done, true
}

func TestOwnerPathSearch(t *testing.T) {
	r := rand.New(rand.NewSource(260506))
	const prefix = resourceDecls + "fn work(a: move File, b: move File, c: bool) -> Option[i64] {\n"
	accepted := 0
	for range 3000 {
		list := generateActions(r, 3, false)
		fallsThrough := len(list) == 0 || list[len(list)-1].op != "return"
		if fallsThrough {
			for i := range 2 {
				if r.Intn(3) != 0 {
					list = append(list, action{op: "close", owner: i})
				}
			}
		}
		var src strings.Builder
		src.WriteString(prefix)
		writeActions(&src, list, "    ")
		if fallsThrough {
			src.WriteString("    return None\n")
		}
		src.WriteString("}\n")
		paths, valid := searchPaths(tracePath{holds: [2]bool{true, true}}, list)
		for _, p := range paths {
			valid = valid && !p.holds[0] && !p.holds[1]
		}
		d := Check(parse(t, src.String()))
		if valid {
			accepted++
		}
		if valid != (d == nil) || d != nil && d.Code != "E5013" && d.Code != "E5014" && d.Code != "E5015" {
			t.Fatalf("search accepts=%t, checker=%v\n%s", valid, d, src.String())
		}
		// A valid fallthrough ends both owners. As a back edge it
		// disagrees with the inner header, making both owners unknown
		// on the break path. The outer header must see no disagreement.
		if valid && fallsThrough {
			src.Reset()
			src.WriteString(prefix + `    for c {
        @for {
            if c {
                close_file(move a)
                close_file(move b)
                break
            }
`)
			writeActions(&src, list, "            ")
			src.WriteString("        }\n    }\n    return None\n}\n")
			source, at := marked(t, src.String())
			if d := Check(parse(t, source)); d == nil || d.Code != "E5015" || d.Position != at {
				t.Fatalf("want E5015 at %v, got %v\n%s", at, d, source)
			}
		}
	}
	if accepted < 100 || accepted > 2900 {
		t.Fatal(accepted)
	}
}
