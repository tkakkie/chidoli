package check

import (
	"slices"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestArgumentHelp(t *testing.T) {
	const stringHelp = "A string is always valid UTF-8. These take what fits `ref []u8`."
	for _, tt := range []struct{ body, code, help string }{
		{"arena frame(64) {\n    let x: []i32 = alloc_zeroed(@frame, 0)\n}", "E4021", "The function changes this argument. Write `mut x`."},
		{"var x = 1\nprint(@mut x)", "E4021", "The function does not change this argument. Write it without `mut`."},
		{"let s = \"a\"\nprint(is_utf8((@s)))", "E4001", stringHelp},
		{"arena frame(64) {\n    let x = copy_string(mut frame, @\"a\")\n}", "E4001", stringHelp},
	} {
		t.Run(tt.body, func(t *testing.T) {
			source, at := marked(t, inMain(tt.body))
			got := Check(parse(t, source))
			if got == nil || got.Code != tt.code || got.Position != at || got.Help != tt.help {
				t.Fatalf("got %+v, want %s at %v with help %q", got, tt.code, at, tt.help)
			}
		})
	}
}

// Check all diagnostics for 6.20 and 20.1 before 13.3 selects one.
func TestArgumentModeDependencies(t *testing.T) {
	const prefix = `fn change(x: mut i64) {}

fn f(items: mut []i64) {}

fn probe(b: mut Pool[i64], view: mut []i64) {
    let row: [1]i64 = zeroed()
`
	for _, tc := range []struct {
		call  string
		codes []string
	}{
		{"print(mut row.len)", []string{"E4021"}},
		{"print(mut row[missing].len)", []string{"E4021", "E3001"}},
		{"print(mut row[0])", []string{"E4021"}},
		{"print(mut row)", []string{"E4021"}},
		{"print(mut b.rows)", []string{"E4021"}},
		{"print(mut b.rows.len)", []string{"E4021"}},
		{"print(mut b.rows.cap)", []string{"E4021", "E4029"}},
		{"f(b.rows)", []string{"E4021"}},
		{"f((b.rows))", []string{"E4021"}},
		{"f(view)", []string{"E4021"}},
		{"f(row)", []string{"E4021"}},
		{"change(row.len)", []string{"E4021"}},
		{"change((row.len))", []string{"E4021"}},
		{"change(zeroed())", []string{"E4021"}},
		{"change(print(1))", []string{"E4021", "E4017"}},
		{"change(mut row.len)", []string{"E5008"}},
		{"change(mut row[0])", []string{"E5003"}},
	} {
		t.Run(tc.call, func(t *testing.T) {
			src := prefix + "    " + tc.call + "\n}\n\nfn main() {}\n"
			tree := parse(t, src)
			var codes []string
			c := newChecker(tree, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
			c.checkTypes(tree, nil)
			if !slices.Equal(codes, tc.codes) {
				t.Fatalf("got %v, want %v", codes, tc.codes)
			}
		})
	}
}

func TestBorrowArgumentTypes(t *testing.T) {
	const declarations = `struct Box {
    row: [2]i32
    len: i32
}
struct Point {
    x: i32
}
struct Offset {
    x: i32
}
let global_row: [2]i32 = zeroed()
fn read_slice(xs: ref []i32) {}
fn write_slice(xs: mut []i32) {}
fn write_list(xs: mut List[i32]) {}
fn write_number(x: mut i32) {}
fn read_array(xs: ref [2]i32) {}
fn read_list(xs: ref List[i32]) {}
fn read_points(xs: ref []Point) {}
fn probe(frame: mut Arena, xs: mut []i32, ls: mut List[i32], box: mut Box) {
    var row: [2]i32 = zeroed()
    var grid: [1][2]i32 = zeroed()
    var local_slice: []i32 = alloc_zeroed(mut frame, 2)
    var local_list: List[i32] = alloc_list(mut frame, 2)
    var wide_slice: []i64 = alloc_zeroed(mut frame, 2)
    var wide_list: List[i64] = alloc_list(mut frame, 2)
    let offsets: []Offset = alloc_zeroed(mut frame, 2)
    let s = "a"
    `
	for _, tt := range []struct{ call, code string }{
		{"read_slice(xs)", ""},
		{"read_slice((local_slice))", ""},
		{"read_slice(((box).row))", ""},
		{"read_slice(grid[0])", ""},
		{"read_slice(global_row)", ""},
		{"read_slice(ls)", ""},
		{"read_slice((local_list))", ""},
		{"read_slice(([1, 2]))", ""},
		{"read_slice([])", ""},
		{"read_slice(alloc_zeroed(mut frame, 2))", ""},
		{"read_slice(alloc_filled(mut frame, 2, 1))", ""},
		{"read_slice(@copy(row))", "E4001"},
		{"read_slice(@wide_slice)", "E4001"},
		{"read_points(@offsets)", "E4001"},
		{"write_slice(mut xs)", ""},
		{"write_slice(mut local_slice)", ""},
		{"write_slice(mut row)", ""},
		{"write_slice(mut box.row)", ""},
		{"write_slice(mut grid[0])", ""},
		{"write_slice(mut ls)", ""},
		{"write_slice(mut local_list)", ""},
		{"write_slice(mut @wide_slice)", "E4001"},
		{"write_list(mut ls)", ""},
		{"write_list(mut local_list)", ""},
		{"write_list(mut @local_slice)", "E4001"},
		{"write_list(mut @row)", "E4001"},
		{"write_list(mut @wide_list)", "E4001"},
		{"read_array(row)", ""},
		{"read_list(ls)", ""},
		{"read_list(@wide_list)", "E4001"},
		{"print(s)", ""},
		{"write_number(mut box.len)", ""},
		{"write_number(mut @row.len)", "E5008"},
		{"write_number(mut @xs.len)", "E5008"},
		{"write_number(mut @ls.len)", "E5008"},
		{"write_number(mut @s.len[missing])", "E5008"},
	} {
		t.Run(tt.call, func(t *testing.T) {
			checkCallDiagnostics(t, declarations+tt.call+"\n}\nfn main() {}", tt.code)
		})
	}
}

func TestCallShapeDependencies(t *testing.T) {
	for _, tt := range []struct{ body, code string }{
		{"arena frame(64) {\n    let x = @alloc_filled(mut frame, 1, zeroed())\n}", "E4009"},
		{"arena frame(64) {\n    let x: List[i32] = @alloc_filled(mut frame, 1, 0)\n}", "E4001"},
		{"arena frame(64) {\n    let x: []i32 = alloc_filled(mut frame, @missing, 0)\n}", "E3001"},
		{"arena frame(64) {\n    let x: []i32 = alloc_filled(mut frame, 1, @missing)\n}", "E3001"},
		{"arena frame(64) {\n    let x: List[i32] = @alloc_list(mut frame)\n}", "E4007"},
		{"arena frame(64) {\n    let x: List[i32] = alloc_list(mut frame, @missing)\n}", "E3001"},
		{"arena frame(64) {\n    let x: []i32 = @alloc_filled(mut frame, 1)\n}", "E4007"},
		{"arena frame(64) {\n    let x: []i32 = alloc_filled(mut @no_arena, 1, 0)\n}", "E3001"},
		{"var x = 1\nlet y: i32 = @filled(mut x)", "E4001"},
		{"var x = 1\nlet y = bool(@mut x)", "E4021"},
		{"let y: str = @select(true, \"a\", \"b\")", "E4001"},
		{"let y = select(true, @missing, 0)", "E3001"},
		{"@print(0, 1)", "E4007"},
		{"print(@missing)", "E3001"},
		{"@sink(0, 1)", "E4007"},
		{"sink(@missing)", "E3001"},
		{"let row: [1]i32 = zeroed()\nsink(@mut row)", "E4021"},
		{"arena frame(64) {\n    let x: []i32 = alloc_zeroed(@zeroed(), 1)\n}", "E4021"},
		{"arena frame(64) {\n    let ls: List[i32] = alloc_list(mut frame, 1)\n    append(mut @ls, zeroed())\n}", "E5003"},
		{"arena frame(64) {\n    var ls: List[i32] = alloc_list(mut frame, 1)\n    let x = @append(mut ls, 0)\n}", "E4017"},
		{"arena frame(64) {\n    var ls: List[i32] = alloc_list(mut frame, 1)\n    append(mut ls, @missing)\n}", "E3001"},
		{"arena frame(64) {\n    @alloc_filled(missing)\n}", "E4017"},
	} {
		t.Run(tt.body, func(t *testing.T) {
			checkCallDiagnostics(t, inMain(tt.body), tt.code)
		})
	}
}

func TestMutArgumentInConstantContext(t *testing.T) {
	checkCallDiagnostics(t, "let number = 1\nlet bad = i32(@mut number)\nfn main() {}", "E4021")
	checkCallDiagnostics(t, "let row: [1]i32 = zeroed()\nlet bad = i32(row@.len)\nfn main() {}", "E7002")
}

func checkCallDiagnostics(t *testing.T, source, expected string) {
	t.Helper()
	// Mark the diagnostic anchor specified by rule 13.3.
	var at lexer.Position
	if expected != "" {
		source, at = marked(t, source)
	}
	got := Check(parse(t, source))
	if expected == "" {
		if got != nil {
			t.Fatal(got.Format("test.chi"))
		}
	} else if got == nil || got.Code != expected || got.Position != at {
		t.Fatalf("got %+v, want %s at %v", got, expected, at)
	}
}
