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

	rows := cPlace{check.PoolRowsPlace, "(*chdt_0)"}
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
