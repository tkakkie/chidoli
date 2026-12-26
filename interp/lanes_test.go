package interp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
)

func runLanesSrc(t *testing.T, src string) (string, *StopError) {
	t.Helper()
	cp := mustCheck(t, src)
	var buf bytes.Buffer
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(line []byte) error {
			buf.Write(line)
			return nil
		},
	})
	return buf.String(), stop
}

func TestLanesLayouts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ   *Type
		size  int64
		align int64
		len   int64
		elem  *Type
	}{
		{TypeF32x4, 16, 4, 4, TypeF32},
		{TypeF32x8, 32, 4, 8, TypeF32},
		{TypeBoolx4, 16, 4, 4, TypeBool},
		{TypeBoolx8, 32, 4, 8, TypeBool},
	}
	for _, c := range cases {
		if c.typ.Size != c.size || c.typ.Align != c.align || c.typ.Len != c.len || c.typ.Elem != c.elem {
			t.Errorf("%s: got size=%d align=%d len=%d elem=%v, want %d/%d/%d/%v",
				c.typ.Name, c.typ.Size, c.typ.Align, c.typ.Len, c.typ.Elem, c.size, c.align, c.len, c.elem)
		}
	}

	// Alignment is 4, not 16 or 32, in structs, unions, Option, Result, and soa columns.
	st := ComputeStructLayout("Mixed", []StructField{
		{Name: "a", Type: TypeU8},
		{Name: "v4", Type: TypeF32x4},
		{Name: "b", Type: TypeU8},
		{Name: "m8", Type: TypeBoolx8},
	})
	if st.Size != 56 || st.Align != 4 {
		t.Errorf("Mixed: size=%d align=%d, want 56/4", st.Size, st.Align)
	}
	wantOffs := []int64{0, 4, 20, 24}
	for i, w := range wantOffs {
		if st.Fields[i].Offset != w {
			t.Errorf("Mixed field %d offset=%d, want %d", i, st.Fields[i].Offset, w)
		}
	}

	opt4 := NewOptionType(TypeF32x4)
	if opt4.Size != 20 || opt4.Align != 4 || opt4.PayloadOff != 4 {
		t.Errorf("Option[f32x4]: size=%d align=%d off=%d, want 20/4/4", opt4.Size, opt4.Align, opt4.PayloadOff)
	}
	opt8 := NewOptionType(TypeF32x8)
	if opt8.Size != 36 || opt8.Align != 4 || opt8.PayloadOff != 4 {
		t.Errorf("Option[f32x8]: size=%d align=%d off=%d, want 36/4/4", opt8.Size, opt8.Align, opt8.PayloadOff)
	}
	res8 := NewResultType(TypeF32x8, TypeI64)
	if res8.Size != 40 || res8.Align != 8 || res8.PayloadOff != 8 {
		t.Errorf("Result[f32x8, i64]: size=%d align=%d off=%d, want 40/8/8", res8.Size, res8.Align, res8.PayloadOff)
	}

	soaElem := ComputeStructLayout("Row", []StructField{
		{Name: "tag", Type: TypeU8},
		{Name: "lanes", Type: TypeF32x4},
	})
	soaArr := NewSoaArrayType(soaElem, 3)
	// 3 * 1 = 3, rounded to 4 = 4, + 3 * 16 = 52.
	if soaArr.Size != 52 || soaArr.Align != 4 {
		t.Errorf("soa [3]Row: size=%d align=%d, want 52/4", soaArr.Size, soaArr.Align)
	}
	if off := soaElem.SoaColOffset(3, 1); off != 4 {
		t.Errorf("soa [3]Row col 1 offset=%d, want 4", off)
	}

	// Exact arena fit for Pool[f32x4], Map[i64, f32x8], and List[boolx4].
	const src = `fn main() {
    // Pool[f32x4] cap 2: slots 2*12=24 (align 8 -> 24), rows 2*16=32 (align 8 -> 24..56).
    arena a(56) {
        var p: Pool[f32x4] = alloc_pool(mut a, 2)
        let h = insert(mut p, filled(3.5))
        match get(p, h) {
            Some(v) {
                assert(v[3] == 3.5)
            }
            None {
                assert(false)
            }
        }
    }
    // Map[i64, f32x8] cap 2: table 4*4=16 (align 4), keys 2*8=16 (align 8 -> 16..32), vals 2*32=64 (align 4 -> 32..96).
    arena b(96) {
        var m: Map[i64, f32x8] = alloc_map(mut b, 2)
        let prev = put(mut m, 7, filled(2.25))
        match prev {
            None {}
            Some(v) {
                assert(false)
            }
        }
        match get(m, 7) {
            Some(v) {
                assert(v[7] == 2.25)
            }
            None {
                assert(false)
            }
        }
    }
    // List[boolx4] cap 3: 3*16=48 bytes.
    arena c(48) {
        var xs: List[boolx4] = alloc_list(mut c, 3)
        append(mut xs, filled(true))
        assert(all_of(xs[0]))
    }
}
`
	if _, stop := runLanesSrc(t, src); stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
}

func TestLanesFrameCosts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		fn   string
		want int64
	}{
		{
			name: "lane_index_of_place",
			// 256 + param v(16) + param k(8) + ret(4) + k(8) + v[k](4) (v excluded as place receiver)
			src:  "fn f(v: f32x4, k: i64) -> f32 {\n    return v[k]\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 16 + 8 + 4 + 8 + 4,
		},
		{
			name: "lane_index_of_non_place",
			// 256 + param a(16) + param b(16) + ret(4) + a(16) + b(16) + (a+b)(16) + 0(8) + (a+b)[0](4)
			src:  "fn f(a: f32x4, b: f32x4) -> f32 {\n    return (a + b)[0]\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 16 + 16 + 4 + 16 + 16 + 16 + 8 + 4,
		},
		{
			name: "lane_index_as_ref_arg",
			// v[0] is not a place (28.3), so it is not excluded as a ref arg:
			// 256 + param v(16) + ref overhead(16) + 0(8) + v[0](4) (v excluded as place receiver of [0])
			src:  "fn take(x: ref f32) {}\nfn f(v: f32x4) {\n    take(v[0])\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 16 + 16 + 8 + 4,
		},
		{
			name: "load4_and_store4_on_place",
			// 256 + param xs(16, mut) + local v(16)
			// + load4(xs, 0): result(16) + ref overhead(16) + 0(8) (xs excluded)
			// + store4(mut xs, 0, v): result(0) + mut overhead(16) + 0(8) + v(16) (xs excluded)
			src:  "fn f(xs: mut [4]f32) {\n    let v = load4(xs, 0)\n    store4(mut xs, 0, v)\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 16 + 16 + (16 + 16 + 8) + (16 + 8 + 16),
		},
		{
			name: "select_mask_f32x8",
			// 256 + param m(32) + param a(32) + param b(32) + ret(32)
			// + select(m, a, b): result(32) + m(32) + a(32) + b(32)
			src:  "fn f(m: boolx8, a: f32x8, b: f32x8) -> f32x8 {\n    return select(m, a, b)\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 32 + 32 + 32 + 32 + 32 + 32 + 32 + 32,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cp := mustCheck(t, c.src)
			var found *FnDecl
			for _, fn := range cp.Program.Funcs {
				if fn.Name == c.fn {
					found = fn
					break
				}
			}
			if found == nil {
				t.Fatalf("function %q not found", c.fn)
			}
			if found.FrameCost != c.want {
				t.Errorf("FrameCost = %d, want %d", found.FrameCost, c.want)
			}
		})
	}
}

func TestLanesFloatPrecisionAndSpecials(t *testing.T) {
	t.Parallel()
	// 1. Unfused a*b + c in f32: (1 + 2^-23)*(1 - 2^-24) = 1 + 2^-24 - 2^-47
	// rounds to 1.0 in f32, so (a*b) + (-1.0) == 0.0, whereas a fused FMA would
	// give 2^-24 - 2^-47.
	// 2. Subnormals preserved (1.4012985e-45 = 2^-149, smallest f32 subnormal).
	// 3. -0.0 preserved through filled, load, store, negation, select, and sqrt(-0.0).
	// 4. NaN comparisons and select(a < b, a, b) picking b on NaN or equal.
	const src = `fn main() {
    let a: f32x4 = filled(1.0000001192092896)
    let b: f32x4 = filled(0.9999999403953552)
    let c: f32x4 = filled(-1.0)
    let unfused = a * b + c
    print(unfused[0])
    print(unfused[3])

    // Smallest f32 subnormal: 2^-149 = 1.4012985e-45
    let tiny: f32x8 = filled(1.4012985e-45)
    let two_tiny = tiny + tiny
    let back_tiny = two_tiny - tiny
    print(back_tiny[0] == tiny[0])
    print(back_tiny[7] > 0.0)
    var sub_arr: [8]f32 = zeroed()
    store8(mut sub_arr, 0, tiny)
    let reloaded = load8(sub_arr, 0)
    print(reloaded[5] == tiny[5])

    // -0.0 preservation
    let nz: f32x4 = filled(-0.0)
    let pz: f32x4 = zeroed()
    print(nz[0])
    print((-nz)[0])
    print((-pz)[0])
    print(sqrt(nz)[0])
    var zbuf: [4]f32 = zeroed()
    store4(mut zbuf, 0, nz)
    let zload = load4(zbuf, 0)
    print(zload[2])
    let m: boolx4 = load4([1.0, 0.0, 1.0, 0.0], 0) > pz
    let sel_z = select(m, nz, pz)
    print(sel_z[0])
    print(sel_z[1])
    print(all_of(nz == pz))

    // NaN in comparisons, !=, sqrt of negative, and select(a < b, a, b)
    let nan4: f32x4 = sqrt(filled(-1.0))
    let one4: f32x4 = filled(1.0)
    print(any_of(nan4 == nan4))
    print(all_of(nan4 != nan4))
    print(any_of(nan4 < one4))
    print(any_of(nan4 <= one4))
    print(any_of(nan4 > one4))
    print(any_of(nan4 >= one4))
    let min_nan_left = select(nan4 < one4, nan4, one4)
    let min_nan_right = select(one4 < nan4, one4, nan4)
    print(min_nan_left[0])
    print(min_nan_right[0])
}
`
	out, stop := runLanesSrc(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := strings.Join([]string{
		"0",
		"0",
		"true",
		"true",
		"true",
		"-0",
		"0",
		"-0",
		"-0",
		"-0",
		"-0",
		"0",
		"true",
		"false",
		"true",
		"false",
		"false",
		"false",
		"false",
		"1",
		"nan",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestLanesLoadStoreUnsignedAndPoolMapSources(t *testing.T) {
	t.Parallel()
	// Unsigned u64 max must not overflow i + 4 or i + 8.
	for _, tc := range []struct {
		call string
		pos  Pos
	}{
		{"let v = load4(xs, 18446744073709551615)", Pos{Line: 6, Col: 13}},
		{"let v = load8(xs, 18446744073709551615)", Pos{Line: 6, Col: 13}},
		{"store4(mut xs, 18446744073709551615, v4)", Pos{Line: 6, Col: 5}},
		{"store8(mut xs, 18446744073709551615, v8)", Pos{Line: 6, Col: 5}},
	} {
		src := fmt.Sprintf(`fn main() {
    var xs: [8]f32 = zeroed()
    let v4: f32x4 = filled(1.0)
    let v8: f32x8 = filled(2.0)
    let idx: u64 = 18446744073709551615
    %s
}
`, strings.ReplaceAll(tc.call, "18446744073709551615", "idx"))
		_, stop := runLanesSrc(t, src)
		if stop == nil || stop.Code != "R0201" || stop.Pos != tc.pos {
			t.Fatalf("%s: got stop %+v, want R0201 at %d:%d", tc.call, stop, tc.pos.Line, tc.pos.Col)
		}
	}

	// load4/store4 on pool.rows and map.values, and array literal for load4.
	const src = `fn main() {
    let lit = load4([10.0, 20.0, 30.0, 40.0], 0)
    print(lit[2])
    let ten: f32x4 = filled(10.0)
    let two: f32x4 = filled(2.0)
    arena a(256) {
        var p: Pool[f32] = alloc_pool(mut a, 4)
        let h0 = insert(mut p, 1.0)
        let h1 = insert(mut p, 2.0)
        let h2 = insert(mut p, 3.0)
        let h3 = insert(mut p, 4.0)
        let pv = load4(p.rows, 0) + ten
        store4(mut p.rows, 0, pv)
        print(p.rows[3])

        var m: Map[i32, f32] = alloc_map(mut a, 4)
        let o0 = put(mut m, 1, 5.0)
        let o1 = put(mut m, 2, 6.0)
        let o2 = put(mut m, 3, 7.0)
        let o3 = put(mut m, 4, 8.0)
        let mv = load4(m.values, 0) * two
        store4(mut m.values, 0, mv)
        print(m.values[0])
    }
}
`
	out, stop := runLanesSrc(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "30\n14\n10\n" {
		t.Fatalf("got %q, want %q", out, "30\n14\n10\n")
	}
}

func TestLanesBorrowAndUninitWatch(t *testing.T) {
	t.Parallel()
	// This test exercises the run-time watch only (for the checker,
	// take(v[0], mut v) is E5009 under 28.3 and 8.7): evaluating v[0] into a
	// ref parameter before borrowing mut v does not trip the watch.
	const okSrc = `fn take(x: ref f32, v: mut f32x4) {
    v += filled(x)
}

fn main() {
    var v: f32x4 = filled(2.0)
    take(v[0], mut v)
    print(v[0])
}
`
	out, stop := runLanesSrc(t, okSrc)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "4\n" {
		t.Fatalf("got %q, want %q", out, "4\n")
	}

	cases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "lane_index_conflicts_with_pending_mut_borrow",
			src: `fn take(v: mut f32x4, x: ref f32) {
    v += filled(x)
}

fn main() {
    var v: f32x4 = filled(2.0)
    take(mut v, v[0])
}
`,
			wantMsg: "read of place with pending mut borrow",
		},
		{
			name: "lane_index_of_uninit",
			src: `fn main() {
    var v: f32x4
    print(v[0])
}
`,
			wantMsg: "read of uninitialized memory",
		},
		{
			name: "store8_overlap_load8",
			src: `fn main() {
    var xs: [8]f32 = zeroed()
    store8(mut xs, 0, load8(xs, 0))
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "load4_mut_in_index_arg",
			src: `fn bump(xs: mut []f32) -> i64 {
    xs[0] = 9.0
    return 0
}

fn main() {
    var xs: [4]f32 = zeroed()
    let v = load4(xs, bump(mut xs))
    print(v[0])
}
`,
			wantMsg: "conflicting borrows",
		},
		{
			name: "store4_ref_in_index_arg",
			src: `fn read0(xs: ref []f32) -> i64 {
    return i64(xs[0])
}

fn main() {
    var xs: [4]f32 = zeroed()
    store4(mut xs, read0(xs), filled(1.0))
}
`,
			wantMsg: "conflicting borrows",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, stop := runLanesSrc(t, c.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, c.wantMsg) {
				t.Fatalf("got stop %+v, want internal error containing %q", stop, c.wantMsg)
			}
		})
	}
}

func TestLanesReplayAndRecord(t *testing.T) {
	t.Parallel()
	const src = `extern "scale_buf" fn scale_buf(xs: mut []f32, factor: f32) -> i32

union Packet {
    Empty
    Quad(f32x4)
}

fn apply_and_defer(xs: mut [4]f32, p: Packet) {
    match p {
        Empty {}
        Quad(v) {
            let scaled: f32x4 = sqrt(v) * filled(2.0)
            defer store4(mut xs, 0, scaled)
        }
    }
}

fn main() {
    let t0 = clock_ns()
    var xs: [4]f32 = [1.0, 4.0, 9.0, 16.0]
    let rc = scale_buf(mut xs, 1.0)
    assert(rc == 4)
    let v = load4(xs, 0)
    let p = Packet.Quad(v)
    apply_and_defer(mut xs, p)
    let out = load4(xs, 0)
    let five: f32x4 = filled(5.0)
    let m = out > five
    print(t0)
    print(count_of(m))
    print(out[3])
}
`
	f32Hex := func(fs ...float32) string {
		var b bytes.Buffer
		b.WriteByte('x')
		var tmp [4]byte
		for _, f := range fs {
			binary.LittleEndian.PutUint32(tmp[:], math.Float32bits(f))
			fmt.Fprintf(&b, "%02x%02x%02x%02x", tmp[0], tmp[1], tmp[2], tmp[3])
		}
		return b.String()
	}
	inHex := f32Hex(1.0, 4.0, 9.0, 16.0)
	outHex := f32Hex(4.0, 9.0, 16.0, 25.0)
	factorHex := fmt.Sprintf("0x%08x", math.Float32bits(1.0))

	hash := recordProgramHash([]byte(src))
	recText := fmt.Sprintf("chidoli-record %s\nprogram %x\nclock 12345\ncall scale_buf %s %s = 4 %s\n",
		DefaultRecordVersion, hash, inHex, factorHex, outHex)
	rec, err := newRecord(strings.NewReader(recText), fmt.Sprintf("%x", hash), []byte(src), DefaultRecordVersion)
	if err != nil {
		t.Fatalf("newRecord: %v", err)
	}
	cp := mustCheck(t, src)
	var buf bytes.Buffer
	stop := Run(cp, RunOptions{
		Replay: rec,
		WriteLine: func(line []byte) error {
			buf.Write(line)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	// sqrt([4, 9, 16, 25]) * 2 = [4, 6, 8, 10]; count > 5.0 is 3; out[3] is 10.
	if got, want := buf.String(), "12345\n3\n10\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLanesUnexpectedKindPanics(t *testing.T) {
	t.Parallel()
	bad := &Type{Kind: TypeKind(999), Name: "bad"}
	expectPanic := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		fn()
	}
	expectPanic("storage", func() { _ = bad.storage() })
	expectPanic("numClass", func() { _ = bad.numClass() })
	expectPanic("IsView", func() { _ = bad.IsView() })
	expectPanic("isIndexable", func() { _ = bad.isIndexable() })
	expectPanic("Equal", func() { _ = bad.Equal(&Type{Kind: TypeKind(999)}) })
	expectPanic("IsTagged", func() { _ = bad.IsTagged() })
	expectPanic("MaskType", func() { _ = TypeF32.MaskType() })
	expectPanic("evalSqrt", func() { _ = evalSqrt(TypeBoolx4, Value{}) })
	expectPanic("evalLanesBin", func() { _ = evalLanesBin(TokPercent, TypeF32x4, zeroVal(TypeF32x4), zeroVal(TypeF32x4)) })
	expectPanic("evalMaskBin", func() { _ = evalMaskBin(TokCaret, zeroVal(TypeBoolx4), zeroVal(TypeBoolx4)) })
}
