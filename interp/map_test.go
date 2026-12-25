package interp_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

func TestMapAllocOrderAndExactBytes(t *testing.T) {
	t.Parallel()

	t.Run("negative_cap_r0501_before_r0503", func(t *testing.T) {
		t.Parallel()
		// Even in a 0-byte arena (already full), negative n stops with R0501 first (25.4).
		src := `fn main() {
    arena a(0) {
        let m: Map[u8, i64] = alloc_map(mut a, -1)
        print(m.keys.len)
    }
}
`
		_, stop := runProgramCollectWrites(t, src)
		if stop == nil || stop.Code != "R0501" || stop.Pos.Line != 3 || stop.Pos.Col != 31 {
			t.Fatalf("got stop=%+v, want R0501 at 3:31", stop)
		}
	})

	t.Run("negative_cap_r0501_before_r0503_rounded_table_start", func(t *testing.T) {
		t.Parallel()
		// 25.4: arena(1) with 1 byte used cannot fit tableStart=4, but negative n still stops with R0501.
		src := `fn main() {
    arena a(1) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        let m: Map[u8, i64] = alloc_map(mut a, -1)
        print(pad.len + m.keys.len)
    }
}
`
		_, stop := runProgramCollectWrites(t, src)
		if stop == nil || stop.Code != "R0501" || stop.Pos.Line != 4 || stop.Pos.Col != 31 {
			t.Fatalf("got stop=%+v, want R0501 at 4:31", stop)
		}
	})

	t.Run("zero_cap_rounding_exact", func(t *testing.T) {
		t.Parallel()
		// 25.4: used=1, Map[u8, i64] cap 0 rounds to 8: fits in 8, R0503 in 7.
		mk := func(arenaCap string) string {
			return `fn main() {
    arena a(` + arenaCap + `) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        let m: Map[u8, i64] = alloc_map(mut a, 0)
        print(pad.len + m.keys.len)
    }
}
`
		}
		writes, stop := runProgramCollectWrites(t, mk("8"))
		if stop != nil {
			t.Fatalf("arena(8): unexpected stop: %+v", stop)
		}
		if got := string(bytes.Join(writes, nil)); got != "1\n" {
			t.Fatalf("arena(8): got %q, want %q", got, "1\n")
		}
		_, stop = runProgramCollectWrites(t, mk("7"))
		if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 4 || stop.Pos.Col != 31 {
			t.Fatalf("arena(7): got stop=%+v, want R0503 at 4:31", stop)
		}
	})

	t.Run("nonzero_used_alignment_exact", func(t *testing.T) {
		t.Parallel()
		// used=1, n=3, Map[u8, i64]: table 4..35 (b=8, 32 bytes), keys 36..38, vals 40..63 -> end=64.
		mk := func(arenaCap string) string {
			return `fn main() {
    arena a(` + arenaCap + `) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        var m: Map[u8, i64] = alloc_map(mut a, 3)
        let r = put(mut m, 1, 42)
        print(pad.len + m.values[0])
    }
}
`
		}
		writes, stop := runProgramCollectWrites(t, mk("64"))
		if stop != nil {
			t.Fatalf("arena(64): unexpected stop: %+v", stop)
		}
		if got := string(bytes.Join(writes, nil)); got != "43\n" {
			t.Fatalf("arena(64): got %q, want %q", got, "43\n")
		}
		_, stop = runProgramCollectWrites(t, mk("63"))
		if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 4 || stop.Pos.Col != 31 {
			t.Fatalf("arena(63): got stop=%+v, want R0503 at 4:31", stop)
		}
	})

	for _, tc := range []struct {
		name, typ, n    string
		fits, tooLittle string
	}{
		// used=1: the table starts at 4 (25.4): 4..12, the key at 12, the value at 13.
		{"table_start_rounded", "u8, u8", "1", "14", "13"},
		// used=1: table 4..36, keys from 40, not 36, to 64, values to 67.
		{"keys_aligned_to_8", "i64, u8", "3", "67", "66"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mk := func(arenaCap string) string {
				return `fn main() {
    arena a(` + arenaCap + `) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        let m: Map[` + tc.typ + `] = alloc_map(mut a, ` + tc.n + `)
        print(pad.len + m.keys.len)
    }
}
`
			}
			if _, stop := runProgramCollectWrites(t, mk(tc.fits)); stop != nil {
				t.Fatalf("arena(%s): unexpected stop: %+v", tc.fits, stop)
			}
			_, stop := runProgramCollectWrites(t, mk(tc.tooLittle))
			if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 4 {
				t.Fatalf("arena(%s): got stop=%+v, want R0503 at line 4", tc.tooLittle, stop)
			}
		})
	}

	t.Run("huge_table_r0503", func(t *testing.T) {
		t.Parallel()
		// 25.4: the largest tables whose size (1<<63 bytes) fits in 64 bits.
		// Larger ones stop at the same place.
		for _, n := range []string{"1152921504606846975", "1152921504606846976"} {
			src := `fn main() {
    arena a(256) {
        let m: Map[u8, u8] = alloc_map(mut a, ` + n + `)
        print(m.keys.len)
    }
}
`
			_, stop := runProgramCollectWrites(t, src)
			if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 3 || stop.Pos.Col != 30 {
				t.Fatalf("n=%s: got stop=%+v, want R0503 at 3:30", n, stop)
			}
		}
	})
}

func TestMapPutEvalOrderAndFullReplace(t *testing.T) {
	t.Parallel()

	// 25.3: arguments of put are evaluated left to right before checking capacity.
	src := `fn key_side() -> u8 {
    print(10)
    return 99
}

fn val_side() -> i64 {
    print(20)
    return 999
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 1)
        let r1 = put(mut m, 1, 100)
        // Replacing existing key in a full map succeeds in place.
        match put(mut m, 1, 200) {
            Some(old) {
                print(old)
            }
            None {}
        }
        print(m.values[0])
        // New key in full map evaluates k then v, then stops with R0508.
        let r2 = put(mut m, key_side(), val_side())
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop == nil || stop.Code != "R0508" || stop.Pos.Line != 24 || stop.Pos.Col != 18 {
		t.Fatalf("got stop=%+v, want R0508 at 24:18", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "100\n200\n10\n20\n"; got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestMapHandleKeysCompareAllThreeParts(t *testing.T) {
	t.Parallel()

	// 25.1, 5.17: handles compare by (pool id, slot, generation).
	src := `fn show(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    arena a(512) {
        var p1: Pool[i32] = alloc_pool(mut a, 2)
        var p2: Pool[i32] = alloc_pool(mut a, 2)
        let h1_gen1 = insert(mut p1, 10)
        let h1_slot1 = insert(mut p1, 30)
        let h2_gen1 = insert(mut p2, 10)
        let gone = remove(mut p1, h1_gen1)
        // Reuses slot 0 of p1 with generation 2.
        let h1_gen2 = insert(mut p1, 20)
        let zero: Handle[i32] = zeroed()

        var m: Map[Handle[i32], i64] = alloc_map(mut a, 5)
        let r1 = put(mut m, h1_gen1, 101)
        let r2 = put(mut m, h1_gen2, 102)
        let r3 = put(mut m, h1_slot1, 103)
        let r4 = put(mut m, h2_gen1, 201)
        let r5 = put(mut m, zero, 999)

        print(m.keys.len)
        show(get(m, h1_gen1))
        show(get(m, h1_gen2))
        show(get(m, h1_slot1))
        show(get(m, h2_gen1))
        show(get(m, zero))
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "5\n101\n102\n103\n201\n999\n"; got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestMapHandleClearAndRemove(t *testing.T) {
	t.Parallel()

	// 25.1, 25.3: handle keys have their own lookup index; clear and remove
	// must drop handle entries so subsequent get and put do not see stale rows.
	src := `fn show(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    arena a(512) {
        var p: Pool[i64] = alloc_pool(mut a, 4)
        let h = insert(mut p, 1)
        let g = insert(mut p, 2)
        let f = insert(mut p, 3)

        var m: Map[Handle[i64], i64] = alloc_map(mut a, 4)
        let r1 = put(mut m, h, 10)
        clear(mut m)
        show(get(m, h))
        let r2 = put(mut m, g, 20)
        let r3 = put(mut m, h, 30)
        print(m.keys.len)
        print(m.values[0])
        print(m.values[1])
        show(get(m, g))
        show(get(m, h))

        let r4 = put(mut m, f, 40)
        show(remove(mut m, g))
        show(get(m, g))
        print(m.keys.len)
        print(m.values[0])
        show(get(m, f))
        show(get(m, h))
        show(put(mut m, g, 50))
        print(m.keys.len)
        print(m.values[0])
        print(m.values[2])
        show(get(m, f))
        show(get(m, g))
        show(put(mut m, h, 60))
        print(m.keys.len)
        show(get(m, h))
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "-1\n2\n20\n30\n20\n30\n20\n-1\n2\n40\n40\n30\n-1\n3\n40\n50\n40\n50\n30\n3\n60\n"
	if got := string(bytes.Join(writes, nil)); got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestMapBorrowWatcherAndReadOnlyKeys(t *testing.T) {
	t.Parallel()

	t.Run("disjoint_keys_and_values_including_cap0", func(t *testing.T) {
		t.Parallel()
		src := `fn mix(to: mut []i64, from: ref []u8) -> i64 {
    return to.len + from.len
}

fn main() {
    arena a(128) {
        var m0: Map[u8, i64] = alloc_map(mut a, 0)
        var m1: Map[u8, i64] = alloc_map(mut a, 2)
        let r = put(mut m1, 7, 11)
        print(mix(mut m0.values, m0.keys))
        print(mix(mut m1.values, m1.keys))
    }
}
`
		writes, stop := runProgramCollectWrites(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if got, want := string(bytes.Join(writes, nil)), "0\n2\n"; got != want {
			t.Fatalf("got stdout=%q, want %q", got, want)
		}
	})

	t.Run("saved_place_survives_in_place_put_replace", func(t *testing.T) {
		t.Parallel()
		// A put that only replaces an existing key's value moves no row.
		src := `fn replace_other(m: mut Map[u8, i64]) -> i64 {
    let old = put(mut m, 2, 25)
    return 99
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        let r2 = put(mut m, 2, 20)
        m.values[0] = replace_other(mut m)
        print(m.values[0])
        print(m.values[1])
    }
}
`
		writes, stop := runProgramCollectWrites(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if got, want := string(bytes.Join(writes, nil)), "99\n25\n"; got != want {
			t.Fatalf("got stdout=%q, want %q", got, want)
		}
	})

	for _, tc := range []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "put_mut_map_reads_own_key",
			src: `fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        let r2 = put(mut m, m.keys[0], 20)
    }
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "mut_map_and_ref_keys_cap0",
			src: `fn f(m: mut Map[u8, i64], ks: ref []u8) {}
fn main() {
    arena a(64) {
        var m: Map[u8, i64] = alloc_map(mut a, 0)
        f(mut m, m.keys)
    }
}
`,
			wantMsg: "conflicting borrows in call to f",
		},
		{
			name: "ref_keys_and_mut_map_cap0",
			src: `fn f(ks: ref []u8, m: mut Map[u8, i64]) {}
fn main() {
    arena a(64) {
        var m: Map[u8, i64] = alloc_map(mut a, 0)
        f(m.keys, mut m)
    }
}
`,
			wantMsg: "conflicting borrows in call to f",
		},
		{
			name: "mut_values_and_ref_values",
			src: `fn f(a: mut []i64, b: ref []i64) {}
fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        f(mut m.values, m.values)
    }
}
`,
			wantMsg: "conflicting borrows in call to f",
		},
		{
			name: "assign_to_map_key_readonly",
			src: `fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r = put(mut m, 1, 10)
        m.keys[0] = 2
    }
}
`,
			wantMsg: "cannot assign to read-only place",
		},
		{
			name: "saved_place_invalidated_by_put_new_key",
			src: `fn add_new(m: mut Map[u8, i64]) -> i64 {
    let added = put(mut m, 2, 20)
    return 99
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        m.values[0] = add_new(mut m)
    }
}
`,
			wantMsg: "assignment to map row 0 after map was modified",
		},
		{
			name: "saved_place_invalidated_by_clear",
			src: `fn wipe(m: mut Map[u8, i64]) -> i64 {
    clear(mut m)
    return 99
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        m.values[0] = wipe(mut m)
    }
}
`,
			wantMsg: "assignment to map row 0 after map was modified",
		},
		{
			name: "saved_place_invalidated_by_remove",
			src: `fn erase(m: mut Map[u8, i64]) -> i64 {
    let gone = remove(mut m, 1)
    return 99
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        let r2 = put(mut m, 2, 20)
        m.values[0] = erase(mut m)
    }
}
`,
			wantMsg: "assignment to map row 0 after map was modified",
		},
		{
			name: "saved_place_invalidated_by_remove_then_put",
			src: `fn swap_rows(m: mut Map[u8, i64]) -> i64 {
    let gone = remove(mut m, 1)
    let added = put(mut m, 3, 30)
    return 99
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r1 = put(mut m, 1, 10)
        let r2 = put(mut m, 2, 20)
        m.values[0] = swap_rows(mut m)
    }
}
`,
			wantMsg: "assignment to map row 0 after map was modified",
		},
		{
			name: "map_keys_slice_reborrowed_mut",
			src: `fn overwrite(xs: mut []u8) {
    xs[0] = 9
}

fn pass_on(xs: ref []u8) {
    overwrite(mut xs)
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r = put(mut m, 1, 10)
        pass_on(m.keys)
    }
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
		{
			name: "map_keys_slice_of_slice_reborrowed_mut",
			src: `fn overwrite(xs: mut []u8) {
    xs[0] = 9
}

fn step2(xs: ref []u8) {
    overwrite(mut xs)
}

fn step1(xs: ref []u8) {
    step2(xs)
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r = put(mut m, 1, 10)
        step1(m.keys)
    }
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
		{
			name: "map_keys_slice_element_borrowed_mut",
			src: `fn bump(k: mut u8) {
    k = 9
}

fn tamper(xs: ref []u8) {
    bump(mut xs[0])
}

fn main() {
    arena a(128) {
        var m: Map[u8, i64] = alloc_map(mut a, 2)
        let r = put(mut m, 1, 10)
        tamper(m.keys)
    }
}
`,
			wantMsg: "cannot borrow read-only place as mut",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop := runProgramCollectWrites(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
			}
		})
	}
}

func TestV005BackwardsCompatMapAndPut(t *testing.T) {
	t.Parallel()

	// v0.0.5 programs may declare `struct Map` and `fn put`.
	src := `struct Map {
    width: i32
}

fn put(n: i32) {
    print(n)
}

fn main() {
    let m: Map = Map{width: 42}
    put(m.width)
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got := string(bytes.Join(writes, nil)); got != "42\n" {
		t.Fatalf("got %q, want %q", got, "42\n")
	}
}

func TestMapRemoveClearAndKeyTypes(t *testing.T) {
	t.Parallel()

	// 25.1, 25.3: remove moves last row into gap and updates lookup; clear empties
	// and allows new rows; signed, bool, and distinct keys all work.
	src := `type Id = distinct i32

fn show(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn main() {
    arena a(1024) {
        var m: Map[i32, i64] = alloc_map(mut a, 3)
        let a1 = put(mut m, -10, 100)
        let a2 = put(mut m, 0, 200)
        let a3 = put(mut m, 5, 300)
        show(remove(mut m, -10))
        // Last row (5 -> 300) moved to row 0 and is still found by get even after row 2 is reused.
        let a3b = put(mut m, 9, 900)
        print(m.keys.len)
        print(m.keys[0])
        print(m.values[0])
        show(get(m, 5))
        show(get(m, 9))
        show(get(m, -10))
        show(get(m, 0))

        clear(mut m)
        print(m.keys.len)
        show(get(m, 5))
        let a4 = put(mut m, -1, 42)
        print(m.keys.len)
        show(get(m, -1))

        var bm: Map[bool, i64] = alloc_map(mut a, 2)
        let b1 = put(mut bm, true, 11)
        let b2 = put(mut bm, false, 22)
        show(get(bm, true))
        show(get(bm, false))

        var dm: Map[Id, i64] = alloc_map(mut a, 2)
        let d1 = put(mut dm, Id(-7), 77)
        let d2 = put(mut dm, Id(8), 88)
        show(get(dm, Id(-7)))
        show(get(dm, Id(8)))
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := "100\n3\n5\n300\n300\n900\n-1\n200\n0\n-1\n1\n42\n11\n22\n77\n88\n"
	if got := string(bytes.Join(writes, nil)); got != want {
		t.Fatalf("got stdout=%q, want %q", got, want)
	}
}

func TestMapInvalidKeyStopsCheck(t *testing.T) {
	t.Parallel()

	src := `fn main() {
    arena a(64) {
        let m: Map[f32, i64] = alloc_map(mut a, 2)
        print(m.keys.len)
    }
}
`
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = interp.Check(prog)
	if err == nil || !strings.Contains(err.Error(), "E4020") {
		t.Fatalf("got err=%v, want E4020", err)
	}
}
