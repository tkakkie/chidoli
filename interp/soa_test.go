package interp

import (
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
			if !slices.Equal(got.ColOffsets, tc.wantOffsets) {
				t.Errorf("ColOffsets = %v, want %v", got.ColOffsets, tc.wantOffsets)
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
		mem:        mem,
		off:        0,
		length:     2,
		elemType:   tile,
		colOffsets: soa2.ColOffsets,
		totalSize:  soa2.Size,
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
		ev.pushPlace(placeRef{mem: mem, off: 0, typ: tile, soaColOffs: soa2.ColOffsets, soaIndex: 0})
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
