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
        let h2_gen1 = insert(mut p2, 10)
        let gone = remove(mut p1, h1_gen1)
        // Reuses slot 0 of p1 with generation 2.
        let h1_gen2 = insert(mut p1, 20)
        let zero: Handle[i32] = zeroed()

        var m: Map[Handle[i32], i64] = alloc_map(mut a, 4)
        let r1 = put(mut m, h1_gen1, 101)
        let r2 = put(mut m, h1_gen2, 102)
        let r3 = put(mut m, h2_gen1, 201)
        let r4 = put(mut m, zero, 999)

        print(m.keys.len)
        show(get(m, h1_gen1))
        show(get(m, h1_gen2))
        show(get(m, h2_gen1))
        show(get(m, zero))
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if got, want := string(bytes.Join(writes, nil)), "4\n101\n102\n201\n999\n"; got != want {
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
