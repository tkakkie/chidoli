package interp

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSoaLayout(t *testing.T) {
	t.Parallel()

	tile := ComputeStructLayout("Tile", []StructField{
		{Name: "kind", Type: TypeU8},
		{Name: "height", Type: TypeF32},
		{Name: "links", Type: NewArrayType(TypeU16, 2)},
	})
	if tile.Size != 12 || tile.Align != 4 {
		t.Fatalf("Tile layout = (size %d, align %d), want (12, 4)", tile.Size, tile.Align)
	}

	gapped := ComputeStructLayout("Gapped", []StructField{
		{Name: "a", Type: TypeU8},
		{Name: "b", Type: TypeI64},
		{Name: "c", Type: TypeU8},
	})

	nested := ComputeStructLayout("Nested", []StructField{
		{Name: "flag", Type: TypeBool},
		{Name: "vec", Type: TypeVec3},
		{Name: "opt", Type: NewOptionType(TypeU8)},
		{Name: "handle", Type: NewHandleType(tile)},
		{Name: "wide", Type: TypeF64},
	})

	cases := []struct {
		name        string
		elem        *Type
		length      int64
		wantSize    int64
		wantAlign   int64
		wantOffsets []int64
	}{
		{
			name:        "tile_3",
			elem:        tile,
			length:      3,
			wantSize:    28,
			wantAlign:   4,
			wantOffsets: []int64{0, 4, 16},
		},
		{
			name:        "tile_0",
			elem:        tile,
			length:      0,
			wantSize:    3,
			wantAlign:   1,
			wantOffsets: []int64{0, 1, 2},
		},
		{
			name:        "tile_max_16mib",
			elem:        tile,
			length:      1864135,
			wantSize:    16777216,
			wantAlign:   4,
			wantOffsets: []int64{0, 1864136, 9320676},
		},
		{
			name:        "gapped_3",
			elem:        gapped,
			length:      3,
			wantSize:    40,
			wantAlign:   8,
			wantOffsets: []int64{0, 8, 32},
		},
		{
			name:        "gapped_0",
			elem:        gapped,
			length:      0,
			wantSize:    3,
			wantAlign:   1,
			wantOffsets: []int64{0, 1, 2},
		},
		{
			name:        "vec2_4",
			elem:        TypeVec2,
			length:      4,
			wantSize:    32,
			wantAlign:   4,
			wantOffsets: []int64{0, 16},
		},
		{
			name:        "vec2_0",
			elem:        TypeVec2,
			length:      0,
			wantSize:    2,
			wantAlign:   1,
			wantOffsets: []int64{0, 1},
		},
		{
			name:   "nested_3",
			elem:   nested,
			length: 3,
			// flag: 0..3 (align 1)
			// vec (size 12, align 4): 4..40
			// opt (Option[u8]: size 8, align 4): 40..64
			// handle (size 12, align 4): 64..100
			// wide (f64: size 8, align 8): 104..128
			wantSize:    128,
			wantAlign:   8,
			wantOffsets: []int64{0, 4, 40, 64, 104},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NewSoaArrayType(tc.elem, tc.length)
			if got.Size != tc.wantSize || got.Align != tc.wantAlign {
				t.Errorf("size/align = (%d, %d), want (%d, %d)",
					got.Size, got.Align, tc.wantSize, tc.wantAlign)
			}
			gotOffsets := make([]int64, len(tc.elem.Fields))
			for i := range tc.elem.Fields {
				gotOffsets[i] = got.Elem.SoaColOffset(got.Len, i)
			}
			if !slices.Equal(gotOffsets, tc.wantOffsets) {
				t.Errorf("SoaColOffset = %v, want %v", gotOffsets, tc.wantOffsets)
			}
		})
	}

	t.Run("soa_slice_size", func(t *testing.T) {
		t.Parallel()
		s := NewSoaSliceType(tile)
		if s.Size != 16 {
			t.Errorf("soa []Tile size = %d, want 16", s.Size)
		}
	})

	t.Run("soa_array_as_struct_field", func(t *testing.T) {
		t.Parallel()
		soa3 := NewSoaArrayType(tile, 3)
		holder := ComputeStructLayout("Holder", []StructField{
			{Name: "tag", Type: TypeU8},
			{Name: "tiles", Type: soa3},
			{Name: "tail", Type: TypeU8},
		})
		// tag at 0 (1 byte), tiles at 4 (28 bytes -> 32), tail at 32 (1 byte -> 33), rounded to 36.
		if holder.Size != 36 || holder.Align != 4 {
			t.Errorf("Holder size/align = (%d, %d), want (36, 4)", holder.Size, holder.Align)
		}
		if holder.Fields[0].Offset != 0 || holder.Fields[1].Offset != 4 || holder.Fields[2].Offset != 32 {
			t.Errorf("Holder field offsets = [%d, %d, %d], want [0, 4, 32]",
				holder.Fields[0].Offset, holder.Fields[1].Offset, holder.Fields[2].Offset)
		}
	})
}

func TestSoaFrameCost(t *testing.T) {
	t.Parallel()

	src := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn by_val(t: soa [3]Tile) -> soa [3]Tile {
    return copy(t)
}

fn by_slice(s: mut soa []Tile) -> u8 {
    s[0].kind = 1
    return s[0].kind
}

fn use_arena() {
    arena a(28) {
        var s: soa []Tile = alloc_zeroed(mut a, 3)
        let x = by_slice(mut s)
        print(x)
    }
}

fn main() {
    var tiles: soa [3]Tile = zeroed()
    let k = by_slice(mut tiles)
    let cp = by_val(copy(tiles))
    print(k + cp[0].kind)
}
`
	cp := mustCheck(t, src)
	fnByName := make(map[string]*FnDecl)
	for _, fn := range cp.Program.Funcs {
		fnByName[fn.Name] = fn
	}

	// by_val:
	//   base 256
	//   param t: soa [3]Tile -> 28
	//   return soa [3]Tile -> 28
	//   return copy(t) -> copy result 28 (operand t excluded)
	//   total = 256 + 28 + 28 + 28 = 340
	if got := fnByName["by_val"].FrameCost; got != 340 {
		t.Errorf("cost(by_val) = %d, want 340", got)
	}

	// by_slice:
	//   base 256
	//   param s: mut soa []Tile -> 16
	//   return u8 -> 1
	//   s[0].kind = 1 -> target excluded except index 0 (8); rhs 1 (1)
	//   return s[0].kind -> s[0].kind (1), index 0 (8); s and s[0] are place receivers
	//   total = 256 + 16 + 1 + 9 + 9 = 291
	if got := fnByName["by_slice"].FrameCost; got != 291 {
		t.Errorf("cost(by_slice) = %d, want 291", got)
	}

	// use_arena:
	//   base 256
	//   arena a(28) -> 24 + 8 (28)
	//   var s: soa []Tile = alloc_zeroed(mut a, 3) -> 16 (s) + 16 (call) + 16 (mut a) + 8 (3)
	//   let x = by_slice(mut s) -> 1 (x) + 1 (call) + 16 (mut s)
	//   print(x) -> 0 (print) + 1 (x)
	//   total = 256 + 32 + 56 + 18 + 1 = 363
	if got := fnByName["use_arena"].FrameCost; got != 363 {
		t.Errorf("cost(use_arena) = %d, want 363", got)
	}

	// main:
	//   base 256
	//   var tiles: soa [3]Tile = zeroed() -> 28 (tiles) + 28 (zeroed)
	//   let k = by_slice(mut tiles) -> 1 (k) + 1 (call) + 16 (mut tiles)
	//   let cp = by_val(copy(tiles)) -> 28 (cp) + 28 (call) + 28 (copy)
	//   print(k + cp[0].kind) -> 0 (print) + 1 (+) + 1 (k) + 1 (cp[0].kind) + 8 (0)
	//   total = 256 + 56 + 18 + 84 + 11 = 425
	if got := fnByName["main"].FrameCost; got != 425 {
		t.Errorf("cost(main) = %d, want 425", got)
	}
}

func TestSoaBorrowWatch(t *testing.T) {
	t.Parallel()

	accepted := []struct {
		name    string
		src     string
		wantOut string
	}{
		{
			name: "disjoint_columns_same_index",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: ref i32) {
    a += b
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    ps[0] = Pair{x: 10, y: 5}
    add(mut ps[0].x, ps[0].y)
    print(ps[0].x)
}
`,
			wantOut: "15\n",
		},
		{
			name: "disjoint_columns_diff_index_slice",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: ref i32) {
    a += b
}

fn main() {
    arena a(64) {
        var ps: soa []Pair = alloc_zeroed(mut a, 2)
        ps[0] = Pair{x: 10, y: 1}
        ps[1] = Pair{x: 20, y: 7}
        add(mut ps[0].x, ps[1].y)
        print(ps[0].x)
    }
}
`,
			wantOut: "17\n",
		},
		{
			// E5009 by 21.4; only the byte watch accepts it.
			name: "mut_field_and_read_other_element",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: Pair) {
    a += b.x
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    ps[0] = Pair{x: 10, y: 1}
    ps[1] = Pair{x: 25, y: 2}
    add(mut ps[0].x, ps[1])
    print(ps[0].x)
}
`,
			wantOut: "35\n",
		},
	}

	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != tc.wantOut {
				t.Fatalf("stdout = %q, want %q", out, tc.wantOut)
			}
		})
	}

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "same_column_same_index_mut_ref",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: ref i32) {
    a += b
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    add(mut ps[0].x, ps[0].x)
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "same_column_same_index_mut_mut",
			src: `struct Pair {
    x: i32
    y: i32
}

fn swap_i(a: mut i32, b: mut i32) {
    let t = a
    a = b
    b = t
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    swap_i(mut ps[0].x, mut ps[0].x)
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "whole_soa_array_and_field",
			src: `struct Pair {
    x: i32
    y: i32
}

fn f(all: mut soa []Pair, one: ref i32) {
    all[0].x += one
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    f(mut ps, ps[0].y)
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "whole_soa_slice_and_field",
			src: `struct Pair {
    x: i32
    y: i32
}

fn f(all: mut soa []Pair, one: ref i32) {
    all[0].x += one
}

fn main() {
    arena a(64) {
        var ps: soa []Pair = alloc_zeroed(mut a, 2)
        f(mut ps, ps[1].x)
    }
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "mut_field_and_read_whole_same_element",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: Pair) {
    a += b.x
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    add(mut ps[0].x, ps[0])
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "mut_second_column_and_read_whole_same_element_array",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: Pair) {
    a += b.x
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    add(mut ps[1].y, ps[1])
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "mut_second_column_and_read_whole_same_element_slice",
			src: `struct Pair {
    x: i32
    y: i32
}

fn add(a: mut i32, b: Pair) {
    a += b.x
}

fn main() {
    arena a(64) {
        var ps: soa []Pair = alloc_zeroed(mut a, 2)
        add(mut ps[1].y, ps[1])
    }
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "mut_and_ref_zero_len_soa_array",
			src: `struct Pair {
    x: i32
    y: i32
}

fn f(a: mut soa []Pair, b: ref soa []Pair) {
    print(a.len + b.len)
}

fn main() {
    var ps: soa [0]Pair = zeroed()
    f(mut ps, ps)
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "mut_and_ref_zero_len_soa_slice",
			src: `struct Pair {
    x: i32
    y: i32
}

fn f(a: mut soa []Pair, b: ref soa []Pair) {
    print(a.len + b.len)
}

fn main() {
    arena a(0) {
        var ps: soa []Pair = alloc_zeroed(mut a, 0)
        f(mut ps, ps)
    }
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "direct_borrow_of_soa_element",
			src: `struct Pair {
    x: i32
    y: i32
}

fn show(p: ref Pair) {
    print(p.x)
}

fn main() {
    var ps: soa [2]Pair = zeroed()
    show(ps[0])
}
`,
			wantMsg: "cannot borrow element of column array or slice",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("got stop=%+v, want internal error containing %q", stop, tc.wantMsg)
			}
		})
	}
}

func TestSoaUninitWatch(t *testing.T) {
	t.Parallel()

	accepted := []struct {
		name    string
		src     string
		wantOut string
	}{
		{
			name: "len_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    print(tiles.len)
}
`,
			wantOut: "3\n",
		},
		{
			name: "whole_init_then_field_write",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    tiles = zeroed()
    tiles[1].kind = 7
    print(tiles[1].kind)
}
`,
			wantOut: "7\n",
		},
	}

	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop, _ := runCollect(t, tc.src)
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			if out != tc.wantOut {
				t.Fatalf("stdout = %q, want %q", out, tc.wantOut)
			}
		})
	}

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "read_elem_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    let t = tiles[0]
    print(t.kind)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "read_field_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    print(tiles[0].kind)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "partial_init_elem_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    tiles[0] = Tile{kind: 1, height: 2.0}
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "partial_init_field_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    tiles[0].kind = 1
}
`,
			wantMsg: "partial initialization of uninitialized variable",
		},
		{
			name: "compound_assign_field_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa [3]Tile
    tiles[0].kind += 1
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "borrow_uninit_soa_array_as_ref_slice",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn show(ts: ref soa []Tile) {
    print(ts.len)
}

fn main() {
    var tiles: soa [3]Tile
    show(tiles)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "borrow_uninit_soa_array_as_mut_slice",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn touch(ts: mut soa []Tile) {
    print(ts.len)
}

fn main() {
    var tiles: soa [3]Tile
    touch(mut tiles)
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "borrow_field_of_uninit_soa_array",
			src: `struct Tile {
    kind: u8
    height: f32
}

fn nudge(k: mut u8) {
    k += 1
}

fn main() {
    var tiles: soa [3]Tile
    nudge(mut tiles[0].kind)
}
`,
			wantMsg: "read of uninitialized memory",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("got stop=%+v, want internal error containing %q", stop, tc.wantMsg)
			}
		})
	}
}

func TestSoaPlaceBoundWatch(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "read_list_soa_elem_field_after_clear",
			src: `struct Tile {
    kind: u8
    links: [2]u16
}

fn reset(l: mut List[soa [2]Tile]) -> i64 {
    clear(mut l)
    return 0
}

fn main() {
    arena a(128) {
        var xs: List[soa [2]Tile] = alloc_list(mut a, 4)
        append(mut xs, zeroed())
        print(xs[0][1].links[reset(mut xs)])
    }
}
`,
			wantMsg: "access to list element 0 past length 0",
		},
		{
			name: "assign_list_soa_elem_field_after_clear",
			src: `struct Tile {
    kind: u8
    links: [2]u16
}

fn reset(l: mut List[soa [2]Tile]) -> u8 {
    clear(mut l)
    return 7
}

fn main() {
    arena a(128) {
        var xs: List[soa [2]Tile] = alloc_list(mut a, 4)
        append(mut xs, zeroed())
        xs[0][1].kind = reset(mut xs)
    }
}
`,
			wantMsg: "assignment to list element 0 past length 0",
		},
		{
			name: "read_pool_soa_elem_field_after_remove",
			src: `struct Tile {
    kind: u8
    links: [2]u16
}

fn drop_row(p: mut Pool[soa [2]Tile], h: Handle[soa [2]Tile]) -> i64 {
    let gone = remove(mut p, h)
    return 0
}

fn main() {
    arena a(256) {
        var p: Pool[soa [2]Tile] = alloc_pool(mut a, 4)
        let h = insert(mut p, zeroed())
        print(p.rows[0][1].links[drop_row(mut p, h)])
    }
}
`,
			wantMsg: "access to pool row 0 past length 0",
		},
		{
			name: "assign_pool_soa_elem_field_after_remove",
			src: `struct Tile {
    kind: u8
    links: [2]u16
}

fn drop_row(p: mut Pool[soa [2]Tile], h: Handle[soa [2]Tile]) -> u8 {
    let gone = remove(mut p, h)
    return 7
}

fn main() {
    arena a(256) {
        var p: Pool[soa [2]Tile] = alloc_pool(mut a, 4)
        let h = insert(mut p, zeroed())
        p.rows[0][1].kind = drop_row(mut p, h)
    }
}
`,
			wantMsg: "assignment to pool row 0 past length 0",
		},
	}

	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
			}
		})
	}
}

func TestSoaClosedArenaAndUninitSliceWatch(t *testing.T) {
	t.Parallel()

	tile := ComputeStructLayout("Tile", []StructField{
		{Name: "kind", Type: TypeU8},
		{Name: "height", Type: TypeF32},
		{Name: "links", Type: NewArrayType(TypeU16, 2)},
	})
	soa2 := NewSoaArrayType(tile, 2)
	soaSlice := NewSoaSliceType(tile)

	t.Run("uninit_soa_slice_len", func(t *testing.T) {
		t.Parallel()
		src := `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa []Tile
    print(tiles.len)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || stop.Msg != "access through uninitialized column slice" {
			t.Fatalf("got stop=%+v, want uninitialized column slice", stop)
		}
	})

	t.Run("uninit_soa_slice_index", func(t *testing.T) {
		t.Parallel()
		src := `struct Tile {
    kind: u8
    height: f32
}

fn main() {
    var tiles: soa []Tile
    print(tiles[0].kind)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || stop.Msg != "access through uninitialized column slice" {
			t.Fatalf("got stop=%+v, want uninitialized column slice", stop)
		}
	})

	t.Run("uninit_soa_slice_borrow", func(t *testing.T) {
		t.Parallel()
		src := `struct Tile {
    kind: u8
    height: f32
}

fn show(ts: ref soa []Tile) {
    print("not reached")
}

fn main() {
    var tiles: soa []Tile
    show(tiles)
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || !stop.IsInternal || stop.Msg != "access through uninitialized column slice" {
			t.Fatalf("got stop=%+v, want uninitialized column slice", stop)
		}
	})

	ar := &arenaObj{closed: true}
	mem := &memObj{arena: ar, buf: make([]byte, soa2.Size)}
	sv := &soaSliceView{
		mem:       mem,
		off:       0,
		length:    2,
		elemType:  tile,
		totalSize: soa2.Size,
	}

	t.Run("closed_arena_checkRef_soa_slice", func(t *testing.T) {
		t.Parallel()
		expectInternal(t, "checkRef/TySoaSlice/closed_arena", "access through closed arena", func() {
			checkRef(TySoaSlice, sv)
		})
	})

	t.Run("closed_arena_read_soa_elem", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		ev.pushPlace(placeRef{mem: mem, off: 0, typ: tile, soaLen: soa2.Len, soaIndex: 0})
		expectInternal(t, "opReadPlace/soa_elem/closed_arena", "access through closed arena", func() {
			runVMCode(ev, []instr{
				{op: opReadPlace},
				{op: opReturnVoid},
			})
		})
	})

	t.Run("closed_arena_borrow_soa_array_as_slice", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		p := placeRef{mem: mem, off: 0, typ: soa2}
		expectInternal(t, "makeBorrow/soa_array/closed_arena", "access through closed arena", func() {
			ev.makeBorrow(p, soaSlice, false)
		})
	})

	t.Run("closed_arena_borrow_soa_slice", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		p := placeRef{typ: soaSlice, ref: sv}
		expectInternal(t, "makeBorrow/soa_slice/closed_arena", "access through closed arena", func() {
			ev.makeBorrow(p, soaSlice, false)
		})
	})
}

func TestSoaLayoutMatchesSpec212(t *testing.T) {
	t.Parallel()

	inner3 := ComputeStructLayout("Inner3", []StructField{
		{Name: "a", Type: TypeU8},
		{Name: "b", Type: TypeU8},
		{Name: "c", Type: TypeU8},
	})
	innerMixed := ComputeStructLayout("InnerMixed", []StructField{
		{Name: "k", Type: TypeU16},
		{Name: "v", Type: TypeI64},
		{Name: "f", Type: TypeBool},
	})

	structs := []*Type{
		ComputeStructLayout("Asc", []StructField{
			{Name: "a", Type: TypeU8},
			{Name: "b", Type: TypeU16},
			{Name: "c", Type: TypeI32},
			{Name: "d", Type: TypeI64},
		}),
		ComputeStructLayout("Desc", []StructField{
			{Name: "a", Type: TypeF64},
			{Name: "b", Type: TypeF32},
			{Name: "c", Type: TypeI16},
			{Name: "d", Type: TypeBool},
		}),
		ComputeStructLayout("Interleaved", []StructField{
			{Name: "a", Type: TypeU8},
			{Name: "b", Type: TypeI64},
			{Name: "c", Type: TypeU16},
			{Name: "d", Type: TypeF32},
			{Name: "e", Type: TypeU8},
			{Name: "f", Type: TypeI16},
			{Name: "g", Type: TypeF64},
			{Name: "h", Type: TypeBool},
		}),
		ComputeStructLayout("NestedAndArrays", []StructField{
			{Name: "s3", Type: inner3},
			{Name: "arr2u16", Type: NewArrayType(TypeU16, 3)},
			{Name: "empty", Type: NewArrayType(TypeI64, 0)},
			{Name: "sm", Type: innerMixed},
			{Name: "arr5u8", Type: NewArrayType(TypeU8, 5)},
			{Name: "vec", Type: TypeVec3},
			{Name: "tail", Type: TypeU8},
		}),
	}

	for _, elem := range structs {
		t.Run(elem.Name, func(t *testing.T) {
			t.Parallel()
			for n := int64(0); n <= 17; n++ {
				// Direct from 21.2: a struct whose fields are [n]F in order.
				directFields := make([]StructField, len(elem.Fields))
				for i, f := range elem.Fields {
					directFields[i] = StructField{Name: f.Name, Type: NewArrayType(f.Type, n)}
				}
				want := ComputeStructLayout("Direct", directFields)
				got := NewSoaArrayType(elem, n)
				if got.Size != want.Size || got.Align != want.Align {
					t.Fatalf("len=%d: size/align = (%d, %d), want (%d, %d)",
						n, got.Size, got.Align, want.Size, want.Align)
				}
				for i := range elem.Fields {
					if off := elem.SoaColOffset(n, i); off != want.Fields[i].Offset {
						t.Fatalf("len=%d col %d (%s): offset = %d, want %d",
							n, i, elem.Fields[i].Name, off, want.Fields[i].Offset)
					}
				}
			}
		})
	}
}

func TestSoaLayoutTableCountBounded(t *testing.T) {
	t.Parallel()

	elem := ComputeStructLayout("Wide", []StructField{
		{Name: "a", Type: TypeU8},
		{Name: "b", Type: TypeU16},
		{Name: "c", Type: TypeF32},
		{Name: "d", Type: TypeI64},
		{Name: "e", Type: TypeBool},
	})
	if got := elem.soaLayoutTables(); got != 0 {
		t.Fatalf("initial tables = %d, want 0", got)
	}

	// Length 0 builds no table.
	_ = NewSoaArrayType(elem, 0)
	if got := elem.soaLayoutTables(); got != 0 {
		t.Fatalf("after len=0 tables = %d, want 0", got)
	}

	// Many occurrences of the same type build only sizePrefix + one pad table.
	for range 500 {
		_ = NewSoaArrayType(elem, 3)
	}
	if got := elem.soaLayoutTables(); got != 2 {
		t.Fatalf("after 500 occurrences of len=3 tables = %d, want 2", got)
	}

	// All 8 residues build 1 + 7 = 8 tables; further lengths do not grow it.
	for n := int64(1); n <= 8; n++ {
		_ = NewSoaArrayType(elem, n)
	}
	after8 := elem.soaLayoutTables()
	if after8 != 8 {
		t.Fatalf("after lengths 1..8 tables = %d, want 8", after8)
	}
	for n := int64(9); n <= 200; n++ {
		_ = NewSoaArrayType(elem, n)
	}
	if got := elem.soaLayoutTables(); got != after8 {
		t.Fatalf("after lengths 9..200 tables = %d, want %d", got, after8)
	}

	// Runtime allocations in arenas do not grow the table count.
	src := `struct Wide {
    a: u8
    b: u16
    c: f32
    d: i64
    e: bool
}

fn touch(p0: ref soa [1]Wide, p1: ref soa [1]Wide, p2: ref soa [1]Wide) -> u8 {
    return p0[0].a + p1[0].a + p2[0].a
}

fn main() {
    var w: soa [1]Wide = filled(Wide{a: 1, b: 2, c: 3.0, d: 4, e: true})
    print(touch(w, w, w))
    var total: i64 = 0
    for n in 0..32 {
        arena a(4096) {
            var s: soa []Wide = alloc_filled(mut a, n, Wide{a: 2, b: 3, c: 4.0, d: 5, e: true})
            total += s.len
        }
    }
    print(total)
}
`
	cp := mustCheck(t, src)
	wideType := cp.Program.Structs[0].Resolved
	beforeRun := wideType.soaLayoutTables()
	if beforeRun != 2 {
		t.Fatalf("before run tables = %d, want 2 (sizePrefix + pad[1])", beforeRun)
	}
	out, stop, _ := runCheckedCollect(cp)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "3\n496\n" {
		t.Fatalf("got %q, want %q", out, "3\n496\n")
	}
	afterRun := wideType.soaLayoutTables()
	if afterRun != 8 {
		t.Fatalf("after 32 runtime allocations tables = %d, want 8", afterRun)
	}
	// Running again does not build any more tables.
	out2, stop2, _ := runCheckedCollect(cp)
	if stop2 != nil || out2 != "3\n496\n" {
		t.Fatalf("second run: out=%q stop=%+v", out2, stop2)
	}
	if got := wideType.soaLayoutTables(); got != afterRun {
		t.Fatalf("after second run tables = %d, want %d", got, afterRun)
	}
}

func TestSoaFilledAndVecCompoundAssign(t *testing.T) {
	t.Parallel()

	t.Run("filled_and_alloc_filled_mixed_sizes", func(t *testing.T) {
		t.Parallel()
		src := `struct Mixed {
    a: u8
    b: u16
    c: f32
    d: i64
}

fn main() {
    let init = Mixed{a: 7, b: 300, c: 1.5, d: 1000000}
    let arr: soa [5]Mixed = filled(init)
    print(arr[0].a)
    print(arr[4].b)
    print(arr[2].c)
    print(arr[4].d)
    arena mem(512) {
        let sl: soa []Mixed = alloc_filled(mut mem, 7, init)
        print(sl[0].a)
        print(sl[6].b)
        print(sl[3].c)
        print(sl[6].d)
    }
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		want := "7\n300\n1.5\n1000000\n7\n300\n1.5\n1000000\n"
		if out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
	})

	t.Run("compound_assign_whole_soa_vec_elem", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    var arr: soa [3]Vec3 = filled(Vec3{x: 1.0, y: 2.0, z: 3.0})
    arr[1] += Vec3{x: 10.0, y: 20.0, z: 30.0}
    arr[1] *= 2.0
    arr[1] -= Vec3{x: 2.0, y: 4.0, z: 6.0}
    arr[1] /= 2.0
    print(arr[0].x)
    print(arr[1].x)
    print(arr[1].y)
    print(arr[1].z)
    print(arr[2].z)
    arena mem(256) {
        var sl: soa []Vec2 = alloc_filled(mut mem, 3, Vec2{x: 4.0, y: 6.0})
        sl[1] += Vec2{x: 2.0, y: 4.0}
        sl[1] /= 2.0
        print(sl[0].x)
        print(sl[1].x)
        print(sl[1].y)
        print(sl[2].y)
    }
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		// arr[1]: (1+10)*2=22, -2=20, /2=10; (2+20)*2=44, -4=40, /2=20; (3+30)*2=66, -6=60, /2=30
		// sl[1]: (4+2)/2=3; (6+4)/2=5
		want := "1\n10\n20\n30\n3\n4\n3\n5\n6\n"
		if out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
	})
}

func TestSoaPaddedElemReadWriteAndWatch(t *testing.T) {
	t.Parallel()

	// Rule 21.2, 21.3: Mixed has column paddings (0, 1, 1, 5) at length 5.
	// Writing a whole element and reading by field checks writeSoaElem;
	// writing by field and reading a whole element checks readSoaElem.
	t.Run("whole_and_field_roundtrip_len5", func(t *testing.T) {
		t.Parallel()
		src := `struct Mixed {
    a: u8
    b: u16
    c: f32
    d: i64
}

fn main() {
    var arr: soa [5]Mixed = filled(Mixed{a: 1, b: 2, c: 0.5, d: 100})
    arr[2] = Mixed{a: 11, b: 222, c: 3.5, d: 4444444444}
    print(arr[2].a)
    print(arr[2].b)
    print(arr[2].c)
    print(arr[2].d)
    arr[3].a = 55
    arr[3].b = 666
    arr[3].c = 7.25
    arr[3].d = 8888888888
    let m = arr[3]
    print(m.a)
    print(m.b)
    print(m.c)
    print(m.d)
    arena mem(80) {
        var sl: soa []Mixed = alloc_filled(mut mem, 5, Mixed{a: 1, b: 2, c: 0.5, d: 100})
        sl[2] = Mixed{a: 12, b: 223, c: 4.5, d: 5555555555}
        print(sl[2].a)
        print(sl[2].b)
        print(sl[2].c)
        print(sl[2].d)
        sl[3].a = 56
        sl[3].b = 667
        sl[3].c = 8.25
        sl[3].d = 9999999999
        let sm = sl[3]
        print(sm.a)
        print(sm.b)
        print(sm.c)
        print(sm.d)
    }
}
`
		out, stop, _ := runCollect(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		want := "11\n222\n3.5\n4444444444\n55\n666\n7.25\n8888888888\n12\n223\n4.5\n5555555555\n56\n667\n8.25\n9999999999\n"
		if out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
	})

	// Rule 21.2, 21.4: checkPlace checks exact byte ranges for every padded column
	// element at length 5: bytes directly before and after do not conflict, while
	// every byte of each column element conflicts.
	// Expected starts from 21.2 for Mixed, length 5, index 2: a = 2, b = 10, c = 24, d = 56.
	t.Run("checkPlace_padded_column_bytes_len5", func(t *testing.T) {
		t.Parallel()
		mixed := ComputeStructLayout("Mixed", []StructField{
			{Name: "a", Type: TypeU8},
			{Name: "b", Type: TypeU16},
			{Name: "c", Type: TypeF32},
			{Name: "d", Type: TypeI64},
		})
		soa5 := NewSoaArrayType(mixed, 5)
		mem := &memObj{buf: make([]byte, soa5.Size)}
		p := placeRef{mem: mem, off: 0, typ: mixed, soaLen: 5, soaIndex: 2}
		wantStarts := [...]int64{2, 10, 24, 56}

		for fi, f := range mixed.Fields {
			start := wantStarts[fi]
			end := start + f.Type.Size

			// Bytes directly before and directly after the column element: no conflict.
			ev := &evaluator{}
			ev.mutBorrows.add(borrowRec{mem: mem, start: start - 1, end: start}, &ev.indexSteps)
			ev.mutBorrows.add(borrowRec{mem: mem, start: end, end: end + 1}, &ev.indexSteps)
			ev.checkPlace(p, "read", true)

			// Every byte of the column element: conflict.
			for b := start; b < end; b++ {
				evConflict := &evaluator{}
				evConflict.mutBorrows.add(borrowRec{mem: mem, start: b, end: b + 1}, &evConflict.indexSteps)
				expectInternal(t, fmt.Sprintf("checkPlace/%s/byte_%d", f.Name, b), "read of place with pending mut borrow", func() {
					evConflict.checkPlace(p, "read", true)
				})
			}
		}
	})
}

func TestSoaArenaAlloc(t *testing.T) {
	t.Parallel()

	// Rule 21.6, 10.5: n * sizePrefix overflows 64 bits (hi != 0, lo == 0, pad == 0).
	t.Run("mul_overflow_hi_nonzero", func(t *testing.T) {
		t.Parallel()
		src := `struct One {
    x: i64
}

fn main() {
    arena a(64) {
        let s: soa []One = alloc_zeroed(mut a, 2305843009213693952)
        print(s.len)
    }
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" || stop.Pos != (Pos{Line: 7, Col: 28}) {
			t.Fatalf("got stop=%+v, want R0503 at 7:28", stop)
		}
	})

	// Rule 21.6, 21.2: only the final struct-alignment padding does not fit.
	// Tail has sizePrefix 9 and align 8; for n=1, lo=9, totalPad=7, totalSize=16.
	t.Run("only_final_padding_does_not_fit", func(t *testing.T) {
		t.Parallel()
		shortSrc := `struct Tail {
    a: i64
    b: u8
}

fn main() {
    arena a(15) {
        let s: soa []Tail = alloc_zeroed(mut a, 1)
        print(s.len)
    }
}
`
		_, stop, _ := runCollect(t, shortSrc)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" || stop.Pos != (Pos{Line: 8, Col: 29}) {
			t.Fatalf("arena(15): got stop=%+v, want R0503 at 8:29", stop)
		}

		exactSrc := `struct Tail {
    a: i64
    b: u8
}

fn main() {
    arena a(16) {
        var s: soa []Tail = alloc_zeroed(mut a, 1)
        s[0] = Tail{a: 42, b: 7}
        print(s[0].a)
        print(s[0].b)
    }
}
`
		out, stop, _ := runCollect(t, exactSrc)
		if stop != nil {
			t.Fatalf("arena(16): unexpected stop: %+v", stop)
		}
		if out != "42\n7\n" {
			t.Fatalf("arena(16): got %q, want %q", out, "42\n7\n")
		}
	})

	// Rule 21.6: Tile of 21.2 with n=3 needs 28 bytes (lo=27, totalPad=1).
	t.Run("spec_21_6_exact_and_one_short", func(t *testing.T) {
		t.Parallel()
		shortZeroed := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(27) {
        var tiles: soa []Tile = alloc_zeroed(mut a, 3)
        print(tiles.len)
    }
}
`
		_, stop, _ := runCollect(t, shortZeroed)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" {
			t.Fatalf("alloc_zeroed arena(27): got stop=%+v, want R0503", stop)
		}

		shortFilled := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(27) {
        var tiles: soa []Tile = alloc_filled(mut a, 3, Tile{kind: 1, height: 2.0, links: [3, 4]})
        print(tiles.len)
    }
}
`
		_, stop, _ = runCollect(t, shortFilled)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" {
			t.Fatalf("alloc_filled arena(27): got stop=%+v, want R0503", stop)
		}

		exactSrc := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(28) {
        var tiles: soa []Tile = alloc_zeroed(mut a, 3)
        let empty: soa []Tile = alloc_zeroed(mut a, 0)
        tiles[2] = Tile{kind: 9, height: 1.5, links: [5, 6]}
        print(tiles.len)
        print(empty.len)
        print(tiles[2].kind)
    }
    arena b(28) {
        let tiles: soa []Tile = alloc_filled(mut b, 3, Tile{kind: 4, height: 2.5, links: [7, 8]})
        print(tiles[2].kind)
        print(tiles[2].height)
    }
}
`
		out, stop, _ := runCollect(t, exactSrc)
		if stop != nil {
			t.Fatalf("arena(28): unexpected stop: %+v", stop)
		}
		if out != "3\n0\n9\n4\n2.5\n" {
			t.Fatalf("arena(28): got %q, want %q", out, "3\n0\n9\n4\n2.5\n")
		}
	})

	// Rule 21.6: a second allocation after a padded column slice must not overlap
	// the first and fits only if arena.used includes the padding (Mixed, n=5 -> 80 bytes,
	// followed by 8 u8s -> 88 bytes total).
	t.Run("second_alloc_after_padded_exact_used_no_overlap", func(t *testing.T) {
		t.Parallel()
		exactSrc := `struct Mixed {
    a: u8
    b: u16
    c: f32
    d: i64
}

fn main() {
    arena a(88) {
        let m: soa []Mixed = alloc_filled(mut a, 5, Mixed{a: 7, b: 300, c: 1.5, d: 123456789012345})
        let tail: []u8 = alloc_filled(mut a, 8, 99)
        print(m[4].d)
        print(tail[0])
        print(tail[7])
    }
}
`
		out, stop, _ := runCollect(t, exactSrc)
		if stop != nil {
			t.Fatalf("arena(88): unexpected stop: %+v", stop)
		}
		if out != "123456789012345\n99\n99\n" {
			t.Fatalf("arena(88): got %q, want %q", out, "123456789012345\n99\n99\n")
		}

		shortSrc := `struct Mixed {
    a: u8
    b: u16
    c: f32
    d: i64
}

fn main() {
    arena a(87) {
        let m: soa []Mixed = alloc_zeroed(mut a, 5)
        let tail: []u8 = alloc_zeroed(mut a, 8)
        print(m.len + tail.len)
    }
}
`
		_, stop, _ = runCollect(t, shortSrc)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" {
			t.Fatalf("arena(87): got stop=%+v, want R0503", stop)
		}
	})

	// Rule 21.6, 10.5: n * sizePrefix fits in 64 bits (9n = 2^64 - 7),
	// but product plus padding (7) overflows 64 bits.
	t.Run("mul_plus_padding_overflow", func(t *testing.T) {
		t.Parallel()
		src := `struct Tail {
    a: i64
    b: u8
}

fn main() {
    arena a(64) {
        let s: soa []Tail = alloc_zeroed(mut a, 2049638230412172401)
        print(s.len)
    }
}
`
		_, stop, _ := runCollect(t, src)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" || stop.Pos != (Pos{Line: 8, Col: 29}) {
			t.Fatalf("got stop=%+v, want R0503 at 8:29", stop)
		}
	})

	// Rule 21.6, 10.5: column allocation starting when arena.used > 0 and unaligned.
	t.Run("unaligned_arena_used", func(t *testing.T) {
		t.Parallel()
		exactSrc := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(32) {
        let head: []u8 = alloc_filled(mut a, 3, 77)
        let tiles: soa []Tile = alloc_filled(mut a, 3, Tile{kind: 9, height: 2.5, links: [11, 22]})
        print(head[0])
        print(head[2])
        print(tiles[0].kind)
        print(tiles[2].height)
        print(tiles[2].links[1])
    }
}
`
		out, stop, _ := runCollect(t, exactSrc)
		if stop != nil {
			t.Fatalf("arena(32): unexpected stop: %+v", stop)
		}
		want := "77\n77\n9\n2.5\n22\n"
		if out != want {
			t.Fatalf("arena(32): got %q, want %q", out, want)
		}

		shortSrc := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(31) {
        let head: []u8 = alloc_filled(mut a, 3, 77)
        let tiles: soa []Tile = alloc_zeroed(mut a, 3)
        print(head.len + tiles.len)
    }
}
`
		_, stop, _ = runCollect(t, shortSrc)
		if stop == nil || stop.IsInternal || stop.Code != "R0503" {
			t.Fatalf("arena(31): got stop=%+v, want R0503", stop)
		}

		zeroLenSrc := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(4) {
        let head: []u8 = alloc_filled(mut a, 3, 11)
        let empty: soa []Tile = alloc_zeroed(mut a, 0)
        let tail: []u8 = alloc_filled(mut a, 1, 22)
        print(head[0])
        print(head[2])
        print(empty.len)
        print(tail[0])
    }
}
`
		out, stop, _ = runCollect(t, zeroLenSrc)
		if stop != nil {
			t.Fatalf("arena(4): unexpected stop: %+v", stop)
		}
		wantZero := "11\n11\n0\n22\n"
		if out != wantZero {
			t.Fatalf("arena(4): got %q, want %q", out, wantZero)
		}
	})

	// Rule 21.6, 10.5, 11.2: with used=1 in arena(1), rounding to Tile alignment (4)
	// exceeds capacity, but negative n must still stop with R0501 before R0503.
	t.Run("negative_count_r0501_before_r0503", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			stmt string
		}{
			{"alloc_zeroed", "let tiles: soa []Tile = alloc_zeroed(mut a, -1)"},
			{"alloc_filled", "let tiles: soa []Tile = alloc_filled(mut a, -1, Tile{kind: 1, height: 2.0, links: [3, 4]})"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				src := `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(1) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        ` + tc.stmt + `
        print(pad.len + tiles.len)
    }
}
`
				_, stop, _ := runCollect(t, src)
				if stop == nil || stop.IsInternal || stop.Code != "R0501" || stop.Pos.Line != 10 || stop.Pos.Col != 33 {
					t.Fatalf("got stop=%+v, want R0501 at 10:33", stop)
				}
			})
		}
	})
}
