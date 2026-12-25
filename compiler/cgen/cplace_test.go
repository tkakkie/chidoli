package cgen

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
)

// 14.6 and 20.4. The lowered designator is shared by all three operations.
func TestCPlaceOperations(t *testing.T) {
	for _, designator := range []string{"chdu_value", "(*chdt_0).rows[chdt_1]", "chdt_2.e[0]"} {
		p := cLvalue(designator)
		if got := p.load(); got != designator {
			t.Errorf("load = %q, want %q", got, designator)
		}
		if got, want := p.store("chdt_rhs"), designator+" = chdt_rhs;"; got != want {
			t.Errorf("store = %q, want %q", got, want)
		}
		if got, want := p.address(), "&"+designator; got != want {
			t.Errorf("address = %q, want %q", got, want)
		}
	}

	rows := cPlace{kind: check.RowsPlace, designator: "(*chdt_0)"}
	column := cPlace{kind: check.ColumnElementPlace}
	data, length := rows.rowsView()
	if data != "(*chdt_0).rows" || length != "(int64_t)(*chdt_0).len" {
		t.Errorf("rows view = (%q, %q)", data, length)
	}
	for _, tc := range []struct {
		name string
		call func()
	}{
		{"rows load", func() { rows.load() }},
		{"rows store", func() { rows.store("chdt_rhs") }},
		{"rows address", func() { rows.address() }},
		{"column address", func() { column.address() }},
		{"unknown kind", func() { (cPlace{kind: check.PlaceKind(255)}).load() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("operation did not panic")
				}
			}()
			tc.call()
		})
	}
}

func TestCColumnSlicePlaces(t *testing.T) {
	code := translateConstantData(t, `struct Tile {
    kind: u8
    links: [2]u16
}

fn pick() -> i64 {
    return 0
}

fn change(link: mut u16) {}

fn visit(tiles: mut soa []Tile) {
    change(mut tiles[pick()].links[pick()])
    tiles[1] = copy(tiles[0])
}

fn main() {
    var fixed: soa [3]Tile = zeroed()
    visit(mut fixed)
}
`)
	links := "((chd_arr_0_data *)(void *)(chdu_tiles.p + ((chdu_tiles.len * 1 + 1) & -2)))"
	for _, want := range []string{
		"typedef struct { unsigned char *p; int64_t len; } chd_cols_",
		"uint8_t chdu_kind[3];",
		"chdu_links[3];",
		"chdu_links) == 4",
		"(unsigned char *)(void *)&chdu_fixed",
		".chdu_links) = (*(const chd_arr_0 *)&" + links + "[(int64_t)INT64_C(0)]);",
		"(*(chd_arr_0 *)&" + links + "[(int64_t)INT64_C(1)]) = (*(const chd_arr_0 *)&chdt_",
		"chd_mut[0] = &" + links,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing generated C %q", want)
		}
	}
	if strings.Contains(code, "(chdu_Tile *)(void *)") {
		t.Error("generated C addresses a whole Tile in column storage")
	}
}

// A row of more than 16 bytes goes through a helper, arrays in it as wrappers.
func TestCColumnHelperArrays(t *testing.T) {
	code := translateConstantData(t, `struct Tile {
    kind: u8
    links: [8]u16
}

fn visit(tiles: mut soa []Tile) {
    tiles[1] = copy(tiles[0])
}

fn main() {
    var fixed: soa [3]Tile = zeroed()
    visit(mut fixed)
}
`)
	for _, want := range []string{
		"inline void chd_cols_0_read(",
		"(*(chd_arr_0 *)&value->chdu_links) = (*(const chd_arr_0 *)&((chd_arr_0_data *)(void *)(columns.p + offset))[i]);",
		"inline void chd_cols_0_write(",
		"(*(chd_arr_0 *)&((chd_arr_0_data *)(void *)(columns.p + offset))[i]) = (*(const chd_arr_0 *)&value->chdu_links);",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing generated C %q", want)
		}
	}
}

// 20.1 and 20.4. Lower a pool row in each of the three operations and
// borrow the rows as a slice without taking the address of the pool.
func TestCPoolRowPlaces(t *testing.T) {
	code := translateConstantData(t, `fn read_cell(x: ref i64) {}

fn change_cell(x: mut i64) {}

fn read_rows(xs: ref []i64) {}

fn main() {
    arena a(128) {
        var p: Pool[i64] = alloc_pool(mut a, 1)
        let h = insert(mut p, 0)
        p.rows[0] = 7
        let value = (p.rows)[0]
        read_cell((p.rows[0]))
        change_cell(mut p.rows[0])
        read_rows((p.rows))
    }
}
`)
	const row = "chdu_p.rows[(int64_t)INT64_C(0)]"
	for _, want := range []string{
		row + " = (int64_t)INT64_C(7);",
		" = " + row + ";",
		" = &" + row + ";",
		".p = chdu_p.rows;",
		".len = (int64_t)chdu_p.len;",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing generated C %q", want)
		}
	}
	if got := strings.Count(code, " = &"+row+";"); got != 2 {
		t.Errorf("found %d row addresses, want one each for ref and mut", got)
	}
}

// 20.1 and 20.4. Rows use the pool designator for a field or a borrowed pool.
func TestCPoolRowsReceivers(t *testing.T) {
	code := translateConstantData(t, `struct World {
    bodies: Pool[i64]
}

fn read_rows(xs: ref []i64) {}

fn change_rows(xs: mut []i64) {}

fn inspect(p: ref Pool[i64]) {
    read_rows((p.rows))
    let n = (p.rows).len
    let value = p.rows[0]
}

fn change(q: mut Pool[i64]) {
    change_rows(mut q.rows)
    let n = q.rows.len
    q.rows[0] = 7
}

fn main() {
    arena a(128) {
        var w = World{bodies: alloc_pool(mut a, 1)}
        let h = insert(mut w.bodies, 0)
        change_rows(mut w.bodies.rows)
        let n = w.bodies.rows.len
        let value = w.bodies.rows[0]
        inspect(w.bodies)
        change(mut w.bodies)
    }
}
`)
	const index = "[(int64_t)INT64_C(0)]"
	for _, tc := range []struct {
		pool, access string
	}{
		{"chdu_w.chdu_bodies", " = chdu_w.chdu_bodies.rows" + index + ";"},
		{"(*chdu_p)", " = (*chdu_p).rows" + index + ";"},
		{"(*chdu_q)", "(*chdu_q).rows" + index + " = (int64_t)INT64_C(7);"},
	} {
		for _, want := range []string{
			".p = " + tc.pool + ".rows;",
			".len = (int64_t)" + tc.pool + ".len;",
			tc.access,
		} {
			if !strings.Contains(code, want) {
				t.Errorf("missing generated C %q", want)
			}
		}
		if got := strings.Count(code, " = (int64_t)"+tc.pool+".len;"); got != 2 {
			t.Errorf("found %d length reads for %s, want one for the slice and one for the binding", got, tc.pool)
		}
	}
}
