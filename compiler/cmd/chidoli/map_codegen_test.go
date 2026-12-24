package main

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Rule 25.4. Start after a one-byte allocation to exercise all the
// rounding, including the zero-capacity case.
func TestMapAllocationBoundaries(t *testing.T) {
	const template = `fn main() {
    arena a(%d) {
        let prefix: []u8 = alloc_zeroed(mut a, 1)
        let m: Map[%s] = alloc_map(mut a, %d)
        print(m.values.len)
        let ending: []u8 = alloc_zeroed(mut a, %d)
        print(ending.len)
    }
}
`
	for _, tc := range []struct {
		pair       string
		count, end int
	}{
		{"u8, u64", 0, 8},
		{"u64, u8", 1, 25},
		{"u8, u16", 2, 26},
		{"u8, u32", 3, 52},
		{"u8, u64", 4, 72},
		{"Handle[u8], [3]u64", 5, 248},
		{"u8, [0]u64", 3, 42},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.pair, tc.count), func(t *testing.T) {
			runProgram(t, fmt.Sprintf(template, tc.end, tc.pair, tc.count, 0), "0\n0\n", "", "--sanitize")
			runProgram(t, fmt.Sprintf(template, tc.end-1, tc.pair, tc.count, 0), "", "R0503", "--sanitize")
			runProgram(t, fmt.Sprintf(template, tc.end+1, tc.pair, tc.count, 1), "0\n1\n", "", "--sanitize")
			runProgram(t, fmt.Sprintf(template, tc.end, tc.pair, tc.count, 1), "0\n", "R0503", "--sanitize")
		})
	}
	for _, tc := range []struct {
		count int64
		stop  string
	}{
		{-1, "R0501"},
		{8, "R0503"}, // The cap/8 guard passes at 8, but the keys do not fit.
		{9, "R0503"},
		{1<<63 - 1, "R0503"},
	} {
		t.Run(fmt.Sprint(tc.count), func(t *testing.T) {
			runProgram(t, fmt.Sprintf(template, 64, "u8, u64", tc.count, 0), "", tc.stop, "--sanitize")
		})
	}
}

// Rules 25.3, 25.4 and 11.2. Results and stops reflect the order of the
// argument expressions, even when the destination has no table.
func TestMapEvaluationOrder(t *testing.T) {
	const helpers = `fn note(n: i64) -> i64 {
    print(n)
    return n
}

fn stop_after(n: i64, divisor: i64) -> i64 {
    print(n)
    return n / divisor
}

`
	const empty = `fn main() {
    arena a(0) {
        var m: Map[i64, i64] = alloc_map(mut a, note(0))
        let read = get(m, note(1))
        let gone = remove(mut m, note(2))
        clear(mut m)
        print(m.keys.len)
        let discarded = put(mut m, %s, %s)
    }
}
`
	for _, tt := range []struct{ key, value, out, stop string }{
		{"note(3)", "note(4)", "0\n1\n2\n0\n3\n4\n", "R0508"},
		{"note(3)", "stop_after(4, 0)", "0\n1\n2\n0\n3\n4\n", "R0102"},
		{"stop_after(3, 0)", "note(4)", "0\n1\n2\n0\n3\n", "R0102"},
	} {
		t.Run(tt.key+"/"+tt.value, func(t *testing.T) {
			runProgram(t, helpers+fmt.Sprintf(empty, tt.key, tt.value), tt.out, tt.stop, "--sanitize")
		})
	}
	const allocate = `fn main() {
    arena a(0) {
        let m: Map[u8, i64] = alloc_map(mut a, %s)
    }
}
`
	runProgram(t, helpers+fmt.Sprintf(allocate, "note(-1)"), "-1\n", "R0501", "--sanitize")
	runProgram(t, helpers+fmt.Sprintf(allocate, "note(1)"), "1\n", "R0503", "--sanitize")
	runProgram(t, helpers+fmt.Sprintf(allocate, "stop_after(-1, 0)"), "-1\n", "R0102", "--sanitize")
}

// Rules 6.12, 25.2 and 25.6. Validate the full index before addressing a
// row, including through a mutable slice borrow of the values.
func TestMapRowIndexLimits(t *testing.T) {
	const template = `fn edit(rows: mut []i64, i: u64) {
    rows[i] = 1
}

fn main() {
    arena a(32) {
        var m: Map[u8, i64] = alloc_map(mut a, 1)
        let prior = put(mut m, 7, 11)
        let wide: u64 = 18446744073709551615
        %s
    }
}
`
	for _, statement := range []string{"print(m.keys[-1])", "print(m.values[wide])", "edit(mut m.values, wide)"} {
		t.Run(statement, func(t *testing.T) {
			runProgram(t, fmt.Sprintf(template, statement), "", "R0201", "--sanitize")
		})
	}
}

func TestMapTypeSyntaxHelp(t *testing.T) {
	const source = "fn f(m: ref Map) {}\n\nfn main() {}\n"
	var diagnostics bytes.Buffer
	exit := checkSource(options{source: "map.chi"}, []byte(source), io.Discard, &diagnostics)
	const want = "error[E2001] map.chi:1:16: expected [ after Map\nhelp: Write the types in square brackets: `Map[K, V]`.\n"
	if exit != 1 || diagnostics.String() != want {
		t.Fatalf("check exited %d, got %q, want %q", exit, &diagnostics, want)
	}
}

// Rules 14.16 and 25.6. A full row, its nested elements and a borrowed
// slice of rows all reach the same storage. Column values retain their layout.
func TestMapArrayRows(t *testing.T) {
	const source = `struct Item {
    amount: i64
    mark: u8
}

fn edit(rows: mut [][2][3]u8) {
    rows[0][1][2] += 1
    rows[1] = copy(rows[0])
}

fn main() {
    arena a(512) {
        var m: Map[bool, [2][3]u8] = alloc_map(mut a, 2)
        let first = put(mut m, true, [[1, 2, 3], [4, 5, 6]])
        let second = put(mut m, false, [[10, 20, 30], [40, 50, 60]])
        edit(mut m.values)
        let gone = remove(mut m, true)
        print(m.values[0][1][2])
        match get(m, false) {
            Some(v) {
                print(v[0][0])
            }
            None {}
        }
        var rows: Map[u8, [3]u8] = alloc_map(mut a, 1)
        let prior_row = put(mut rows, 7, copy(m.values[0][1]))
        var nested: Map[u16, [2][3]u8] = alloc_map(mut a, 1)
        let prior_nested = put(mut nested, 8, copy(m.values[0]))
        print(rows.values[0][2])
        print(nested.values[0][1][2])
        var columns: Map[u8, soa [2]Item] = alloc_map(mut a, 2)
        var value: soa [2]Item = zeroed()
        value[1].amount = 9
        let old = put(mut columns, 7, copy(value))
        columns.values[0][0].mark = 8
        match get(columns, 7) {
            Some(v) {
                print(v[1].amount)
                print(v[0].mark)
            }
            None {}
        }
    }
}
`
	runProgram(t, source, "7\n1\n7\n7\n9\n8\n", "", "--sanitize")
}

// Rules 14.16 and 25.6. The map alone makes the C arrays of its value here,
// each from that of its element and each with its layout checked.
func TestMapArrayStorageNested(t *testing.T) {
	const source = `fn main() {
    arena a(64) {
        var m: Map[u8, [2][3]u8] = alloc_map(mut a, 1)
        let old = put(mut m, 7, [[1, 2, 3], [4, 5, 6]])
        print(m.values[0][1][2])
    }
}
`
	runProgram(t, source, "6\n", "")
	var c bytes.Buffer
	_, d, err := sourceToC(options{source: "map.chi"}, []byte(source), func() (io.Writer, error) {
		return &c, nil
	})
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	elem := "uint8_t"
	for _, dim := range []struct{ length, size int }{{3, 3}, {2, 6}} {
		typedef := regexp.MustCompile(fmt.Sprintf(`typedef %s (\w+_data)\[%d\];`, elem, dim.length)).FindSubmatch(c.Bytes())
		if typedef == nil {
			t.Fatalf("no C array of %d %s", dim.length, elem)
		}
		elem = string(typedef[1])
		if want := fmt.Sprintf("_Static_assert(sizeof(%s) == %d ", elem, dim.size); !strings.Contains(c.String(), want) {
			t.Errorf("no assertion %q", want)
		}
	}
	if !regexp.MustCompile(`CHD_DEFINE_MAP\(\w+, uint8_t, ` + elem + `, `).Match(c.Bytes()) {
		t.Errorf("the rows of the map are not %s", elem)
	}
}

// Rules 14.16 and 25.6. Array dimensions in C grow with the shared depth
// plus the number of map types.
func TestMapArrayStorageGrowth(t *testing.T) {
	const depth, maps = 980, 64
	value := strings.Repeat("[1]", depth) + "u8"
	var source strings.Builder
	for i := range maps {
		fmt.Fprintf(&source, "type Key%d = distinct u16\n\nfn map_%d(m: ref Map[Key%d, %s]) {}\n\n", i, i, i, value)
	}
	source.WriteString("fn main() {}\n")
	var c bytes.Buffer
	_, d, err := sourceToC(options{source: "map.chi"}, []byte(source.String()), func() (io.Writer, error) {
		return &c, nil
	})
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	if got := bytes.Count(c.Bytes(), []byte("\nCHD_DEFINE_MAP(")); got != maps {
		t.Fatalf("generated %d map types, want %d", got, maps)
	}
	if got, limit := bytes.Count(c.Bytes(), []byte("[1]")), 3*depth+4*maps; got > limit {
		t.Fatalf("generated %d unit dimensions for %d maps at depth %d, want at most %d", got, maps, depth, limit)
	}
}

// Rules 23.6, 23.9, 24.4 and 25.1. Both arguments of Map cross module
// boundaries, as does a generic function with a map parameter.
func TestMapModulesAndGenerics(t *testing.T) {
	const main = `import model
import tables

fn main() {
    arena a(512) {
        var m: Map[model.Id, model.Row] = alloc_map(mut a, 3)
        let key = model.Id(-2)
        let row = model.Row{weight: 42}
        let old = tables.store(mut m, key, row)
        match tables.read(m, key) {
            Some(v) {
                print(v.weight)
            }
            None {}
        }
        var p: Pool[model.Row] = alloc_pool(mut a, 1)
        let h = insert(mut p, row)
        match tables.round_trip(mut a, h, row) {
            Some(v) {
                print(v.weight)
            }
            None {}
        }
    }
}
`
	const model = `pub type Id = distinct i64

pub struct Row {
    weight: i64
}
`
	const tables = `import model

pub fn store[T](m: mut Map[model.Id, T], key: model.Id, value: ref T) -> Option[T] {
    return put(mut m, key, copy(value))
}

pub fn read(m: ref Map[model.Id, model.Row], key: model.Id) -> Option[model.Row] {
    return get(m, key)
}

pub fn round_trip[T](a: mut Arena, h: Handle[T], value: ref T) -> Option[T] {
    var m: Map[Handle[T], T] = alloc_map(mut a, 2)
    let old = put(mut m, h, copy(value))
    return remove(mut m, h)
}
`
	path := writeModules(t, map[string]string{"main": main, "model": model, "tables": tables})
	exe := filepath.Join(filepath.Dir(path), "program")
	var diagnostics bytes.Buffer
	if code := run([]string{"build", path, "--sanitize", "-o", exe}, &diagnostics); code != 0 {
		t.Fatalf("build exited %d: %s", code, &diagnostics)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "42\n42\n" {
		t.Fatalf("run: %v, output %q", err, out)
	}
	for _, typ := range []string{"Map[Hidden, u8]", "Map[u8, Hidden]"} {
		module := "type Hidden = distinct u8\n\npub fn read(m: ref " + typ + ") {}\n"
		path := writeModules(t, map[string]string{"main": "import other\n\nfn main() {}\n", "other": module})
		diagnostics.Reset()
		source := []byte("import other\n\nfn main() {}\n")
		if code := checkSource(options{source: path}, source, io.Discard, &diagnostics); code != 1 ||
			!strings.HasPrefix(diagnostics.String(), "error[E3011] "+filepath.Join(filepath.Dir(path), "other.chi")+":3:20:") {
			t.Errorf("%s: exit %d, diagnostics %s", typ, code, &diagnostics)
		}
	}
}

// Rules 24.4 and 25.1. The map parameter's only use of T is in its key.
func TestMapGenericHandleKey(t *testing.T) {
	const source = `fn f[T](h: Handle[T], m: ref Map[Handle[T], i64]) -> i64 {
    match get(m, h) {
        Some(value) {
            return value
        }
        None {
            return -1
        }
    }
}

fn main() {
    arena a(256) {
        var bytes: Pool[u8] = alloc_pool(mut a, 1)
        var words: Pool[i64] = alloc_pool(mut a, 1)
        let b = insert(mut bytes, 1)
        let w = insert(mut words, 2)
        var bm: Map[Handle[u8], i64] = alloc_map(mut a, 1)
        var wm: Map[Handle[i64], i64] = alloc_map(mut a, 1)
        let old_byte = put(mut bm, b, 17)
        let old_word = put(mut wm, w, 29)
        print(f(b, bm))
        print(f(w, wm))
    }
}
`
	runProgram(t, source, "17\n29\n", "", "--sanitize")
}

// Rules 11.3, 12.7, 12.10 and 24.8. Map headers cost 40 bytes.
// A borrowed map place costs just its mode slot, and an unused generic
// body can still have a bounds check in the list.
func TestMapFrameCostsAndListings(t *testing.T) {
	const source = `fn stash[T](m: mut Map[u8, T], value: ref T) -> Option[T] {
    return put(mut m, 1, copy(value))
}

fn unused[T](m: ref Map[u8, T], i: i64) -> T {
    return copy(m.values[i])
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 1)
        let value = 9
        let r = stash(mut m, value)
        print(m.values[0])
    }
}
`
	opts := options{source: "map.chi", checks: true, layout: true}
	var c, notices, diagnostics bytes.Buffer
	costs, d, err := sourceToC(opts, []byte(source), func() (io.Writer, error) { return &c, nil })
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	symbol := regexp.MustCompile(`chdg_[0-9]+_chdu_stash`).FindString(c.String())
	if symbol == "" || costs[symbol] != 345 || costs["chdu_main"] != 488 {
		t.Errorf("costs = %v, want stash 345 and main 488", costs)
	}
	if code := checkSource(opts, []byte(source), &notices, &diagnostics); code != 0 {
		t.Fatalf("check exited %d: %s", code, &diagnostics)
	}
	const want = "map.chi:2:26: copy of 8 bytes\nmap.chi:6:25: bounds check\nmap.chi:14:23: bounds check\n"
	if notices.String() != want {
		t.Errorf("check output = %q, want %q", &notices, want)
	}
}
