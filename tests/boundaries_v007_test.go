package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBoundariesV007ChecksList checks rules 30.1, 30.2, 28.4 and 12.10 on the
// exact standard output of `chidoli check --checks`.
func TestBoundariesV007ChecksList(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			// Rules 30.1, 30.2 (item 6), 12.10: loops that never run.
			// - a0 has N = 0, so a0[i] in 0..0 keeps its bounds check (line 5 col 17).
			// - a4 has N = 4 > 0, so a4[i] in 3..1 (al=3>=0, bh=1<=4) and 4..4 (al=4>=0, bh=4<=4)
			//   omit their bounds checks even though neither loop runs.
			// - i in 3..1 has l > h, so its range falls back to i64; i + 0 does not overflow
			//   but is not the loop variable i, so a4[i + 0] keeps its bounds check (line 9 col 17).
			name: "rule_30_1_30_2/dead_loop_array_len_zero_vs_four",
			src: "fn main() {\n" +
				"    let a0: [0]i32 = zeroed()\n" +
				"    let a4: [4]i32 = zeroed()\n" +
				"    for i in 0..0 {\n" +
				"        print(a0[i])\n" +
				"    }\n" +
				"    for i in 3..1 {\n" +
				"        print(a4[i])\n" +
				"        print(a4[i + 0])\n" +
				"    }\n" +
				"    for i in 4..4 {\n" +
				"        print(a4[i])\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:5:17: bounds check\n" +
				"a.chi:9:17: bounds check\n",
		},
		{
			// Rules 30.1, 30.2, 12.10: a range that is empty after cutting to the type
			// goes back to the range of the type.
			// - x + y (u8: [200,200]+[100,100]=[300,300]) keeps overflow check (line 4 col 15)
			//   and z gets u8 range [0,255]: a[z] keeps bounds check (line 5 col 12),
			//   10 / z keeps zero check (line 6 col 14), i8(z) keeps conversion check (line 7 col 11).
			// - p + q (i8: [100,100]+[100,100]=[200,200]) keeps overflow check (line 10 col 15)
			//   and s gets i8 range [-128,127]: 10 / s keeps zero check (line 11 col 14;
			//   10 > -128 proves R0101 needless), s / -1 keeps overflow check (line 12 col 13).
			name: "rule_30_1_30_2/cut_empty_range_falls_back_to_type",
			src: "fn check_cut(a: ref [4]i32) {\n" +
				"    let x: u8 = 200\n" +
				"    let y: u8 = 100\n" +
				"    let z = x + y\n" +
				"    print(a[z])\n" +
				"    print(10 / z)\n" +
				"    print(i8(z))\n" +
				"    let p: i8 = 100\n" +
				"    let q: i8 = 100\n" +
				"    let s = p + q\n" +
				"    print(10 / s)\n" +
				"    print(s / -1)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:4:15: overflow check\n" +
				"a.chi:5:12: bounds check\n" +
				"a.chi:6:14: zero check\n" +
				"a.chi:7:11: conversion check\n" +
				"a.chi:10:15: overflow check\n" +
				"a.chi:11:14: zero check\n" +
				"a.chi:12:13: overflow check\n",
		},
		{
			// Rules 30.2 (item 2), 12.10: unsigned divisors with range [0, 3] keep zero check
			// for '/' and '%' in every width (u8, u16, u32, u64), while range [1, 3] omits it.
			name: "rule_30_2/unsigned_div_rem_from_zero_vs_one",
			src: "fn main() {\n" +
				"    let c = clock_ns() == 0\n" +
				"    let z8: u8 = select(c, 0, 3)\n" +
				"    let o8: u8 = select(c, 1, 3)\n" +
				"    print(10 / z8)\n" +
				"    print(10 % z8)\n" +
				"    print(10 / o8)\n" +
				"    print(10 % o8)\n" +
				"    let z16: u16 = select(c, 0, 3)\n" +
				"    let o16: u16 = select(c, 1, 3)\n" +
				"    print(10 / z16)\n" +
				"    print(10 % z16)\n" +
				"    print(10 / o16)\n" +
				"    print(10 % o16)\n" +
				"    let z32: u32 = select(c, 0, 3)\n" +
				"    let o32: u32 = select(c, 1, 3)\n" +
				"    print(10 / z32)\n" +
				"    print(10 % z32)\n" +
				"    print(10 / o32)\n" +
				"    print(10 % o32)\n" +
				"    let z64: u64 = select(c, 0, 3)\n" +
				"    let o64: u64 = select(c, 1, 3)\n" +
				"    print(10 / z64)\n" +
				"    print(10 % z64)\n" +
				"    print(10 / o64)\n" +
				"    print(10 % o64)\n" +
				"}\n",
			want: "a.chi:5:14: zero check\n" +
				"a.chi:6:14: zero check\n" +
				"a.chi:11:14: zero check\n" +
				"a.chi:12:14: zero check\n" +
				"a.chi:17:14: zero check\n" +
				"a.chi:18:14: zero check\n" +
				"a.chi:23:14: zero check\n" +
				"a.chi:24:14: zero check\n",
		},
		{
			// Rules 28.3, 28.4, 30.2, 12.10: load4, load8, store4 and store8 always keep
			// their bounds check at the built-in name, even with constant 0 or loop variable i
			// in 0..1 on [8]f32; lane indexing w4[0] and w8[i] have their checks omitted.
			// w4[clock_ns()] has the range of i64 (30.1), so its check stays.
			name: "rule_28_4/loads_stores_always_in_checks_list",
			src: "fn main() {\n" +
				"    var a: [8]f32 = zeroed()\n" +
				"    let v4 = load4(a, 0)\n" +
				"    let v8 = load8(a, 0)\n" +
				"    store4(mut a, 0, v4)\n" +
				"    store8(mut a, 0, v8)\n" +
				"    for i in 0..1 {\n" +
				"        let w4 = load4(a, i)\n" +
				"        let w8 = load8(a, i)\n" +
				"        store4(mut a, i, w4)\n" +
				"        store8(mut a, i, w8)\n" +
				"        print(w4[0] + w8[i])\n" +
				"        print(w4[clock_ns()])\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:3:14: bounds check\n" +
				"a.chi:4:14: bounds check\n" +
				"a.chi:5:5: bounds check\n" +
				"a.chi:6:5: bounds check\n" +
				"a.chi:8:18: bounds check\n" +
				"a.chi:9:18: bounds check\n" +
				"a.chi:10:9: bounds check\n" +
				"a.chi:11:9: bounds check\n" +
				"a.chi:13:17: bounds check\n",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), tc.src)
			res := runner.execCmd(dir, runner.bin, "check", "--checks", "a.chi")
			if err := runner.checkExecOK(res, 0, "check --checks", nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != tc.want {
				t.Fatalf("stdout =\n%q\nwant:\n%q", res.stdout, tc.want)
			}
			if res.stderr != "" {
				t.Fatalf("stderr = %q, want none", res.stderr)
			}
		})
	}
}

// TestBoundariesV007LoadStoreIndexTypes checks rule 28.4 for load4, load8,
// store4 and store8 with indices of every integer type at the last valid place,
// one after it, negative (for signed types), and very large (type max), on both
// the compiler and the reference interpreter.
func TestBoundariesV007LoadStoreIndexTypes(t *testing.T) {
	comp := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})
	interpBin := buildInterp(t)
	interp := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}

	type intTypeInfo struct {
		name   string
		signed bool
		minLit string
		maxLit string
	}
	intTypes := []intTypeInfo{
		{name: "i8", signed: true, minLit: "-128", maxLit: "127"},
		{name: "i16", signed: true, minLit: "-32768", maxLit: "32767"},
		{name: "i32", signed: true, minLit: "-2147483648", maxLit: "2147483647"},
		{name: "i64", signed: true, minLit: "-9223372036854775808", maxLit: "9223372036854775807"},
		{name: "u8", signed: false, maxLit: "255"},
		{name: "u16", signed: false, maxLit: "65535"},
		{name: "u32", signed: false, maxLit: "4294967295"},
		{name: "u64", signed: false, maxLit: "18446744073709551615"},
	}

	type opInfo struct {
		name   string
		arrLen int
		last   int
		isLoad bool
	}
	ops := []opInfo{
		{name: "load4", arrLen: 6, last: 2, isLoad: true},
		{name: "load8", arrLen: 10, last: 2, isLoad: true},
		{name: "store4", arrLen: 6, last: 2, isLoad: false},
		{name: "store8", arrLen: 10, last: 2, isLoad: false},
	}

	runBoth := func(t *testing.T, src string, hdr testHeader) {
		t.Helper()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)

		resComp := comp.execCmd(dir, comp.bin, "run", "--virtual-clock", "a.chi")
		if err := comp.checkRuntime(resComp, "a.chi", hdr); err != nil {
			t.Errorf("compiler: %v", err)
		}

		resInterp := interp.execCmd(dir, interp.bin, "--virtual-clock", "a.chi")
		if err := interp.checkRuntime(resInterp, "a.chi", hdr); err != nil {
			t.Errorf("interp: %v", err)
		}
	}

	// Valid: last valid place for every integer type, across all four built-ins.
	for _, it := range intTypes {
		it := it
		t.Run("valid_last/"+it.name, func(t *testing.T) {
			t.Parallel()
			src := fmt.Sprintf("fn main() {\n"+
				"    var a4: [6]f32 = [0.0, 1.0, 2.0, 3.0, 4.0, 5.0]\n"+
				"    var a8: [10]f32 = [0.0, 1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0]\n"+
				"    let k: %s = 2\n"+
				"    let v4 = load4(a4, k)\n"+
				"    let v8 = load8(a8, k)\n"+
				"    store4(mut a4, k, v4 + v4)\n"+
				"    store8(mut a8, k, v8 + v8)\n"+
				"    for i in 0..6 {\n"+
				"        print(a4[i])\n"+
				"    }\n"+
				"    for i in 0..10 {\n"+
				"        print(a8[i])\n"+
				"    }\n"+
				"}\n", it.name)
			runBoth(t, src, testHeader{kind: expectRun, stdout: "0\n1\n4\n6\n8\n10\n0\n1\n4\n6\n8\n10\n12\n14\n16\n18\n"})
		})
	}

	// Stops (R0201): one after last place, negative (-1 and type min), and type max.
	type stopCase struct {
		kind string
		lit  string
	}
	for _, op := range ops {
		for _, it := range intTypes {
			cases := []stopCase{
				{kind: "past_end", lit: fmt.Sprintf("%d", op.last+1)},
				{kind: "max", lit: it.maxLit},
			}
			if it.signed {
				cases = append(cases,
					stopCase{kind: "neg_one", lit: "-1"},
					stopCase{kind: "min", lit: it.minLit},
				)
			}
			for _, sc := range cases {
				op, it, sc := op, it, sc
				t.Run(fmt.Sprintf("%s/%s/%s", op.name, it.name, sc.kind), func(t *testing.T) {
					t.Parallel()
					var src string
					var col int
					if op.isLoad {
						// Line 4: "    let v = load4(a, k)" -> load4/load8 at col 13.
						src = fmt.Sprintf("fn main() {\n"+
							"    var a: [%d]f32 = zeroed()\n"+
							"    let k: %s = %s\n"+
							"    let v = %s(a, k)\n"+
							"    print(v[0])\n"+
							"}\n", op.arrLen, it.name, sc.lit, op.name)
						col = 13
					} else {
						// Line 4: "    store4(mut a, k, filled(1.0))" -> store4/store8 at col 5.
						src = fmt.Sprintf("fn main() {\n"+
							"    var a: [%d]f32 = zeroed()\n"+
							"    let k: %s = %s\n"+
							"    %s(mut a, k, filled(1.0))\n"+
							"}\n", op.arrLen, it.name, sc.lit, op.name)
						col = 5
					}
					runBoth(t, src, testHeader{
						kind:   expectStop,
						code:   "R0201",
						line:   4,
						column: col,
					})
				})
			}
		}
	}
}

// TestBoundariesV007NoallocEmitC checks rule 29.5: the C emitted by
// `chidoli build --emit-c` at the same path does not change when every
// `@noalloc` mark is replaced by an empty line (preserving line numbers).
func TestBoundariesV007NoallocEmitC(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	withMarks := "@noalloc\n" +
		"extern \"abs\" fn c_abs(x: i32) -> i32\n" +
		"\n" +
		"@noalloc\n" +
		"fn id[T](x: T) -> T {\n" +
		"    return copy(x)\n" +
		"}\n" +
		"\n" +
		"@noalloc\n" +
		"fn sum_slice(xs: ref []i32) -> i32 {\n" +
		"    var total: i32 = 0\n" +
		"    for i in 0..xs.len {\n" +
		"        total += c_abs(id(xs[i]))\n" +
		"    }\n" +
		"    return total\n" +
		"}\n" +
		"\n" +
		"fn main() {\n" +
		"    arena mem(128) {\n" +
		"        let xs: []i32 = alloc_filled(mut mem, 4, -3)\n" +
		"        print(sum_slice(xs))\n" +
		"    }\n" +
		"}\n"

	withoutMarks := strings.ReplaceAll(withMarks, "@noalloc\n", "\n")
	if withMarks == withoutMarks {
		t.Fatal("internal error: expected @noalloc marks to be removed")
	}

	dir := t.TempDir()
	srcPath := filepath.Join(dir, "a.chi")

	// Build with @noalloc marks.
	writeCLIFile(t, srcPath, withMarks)
	res1 := runner.execCmd(dir, runner.bin, "build", "--no-cache", "a.chi", "--emit-c", "with.c", "-o", "with_bin")
	if err := runner.checkExecOK(res1, 0, "build with @noalloc", nil); err != nil {
		t.Fatal(err)
	}

	// Build at the exact same path with empty lines replacing @noalloc.
	writeCLIFile(t, srcPath, withoutMarks)
	res2 := runner.execCmd(dir, runner.bin, "build", "--no-cache", "a.chi", "--emit-c", "without.c", "-o", "without_bin")
	if err := runner.checkExecOK(res2, 0, "build without @noalloc", nil); err != nil {
		t.Fatal(err)
	}

	c1, err := os.ReadFile(filepath.Join(dir, "with.c"))
	if err != nil {
		t.Fatal(err)
	}
	c2, err := os.ReadFile(filepath.Join(dir, "without.c"))
	if err != nil {
		t.Fatal(err)
	}
	if string(c1) != string(c2) {
		t.Fatalf("rule 29.5: C changed when @noalloc was replaced by empty lines:\n%s", diffOutput(string(c1), string(c2)))
	}

	want := testHeader{kind: expectRun, stdout: "12\n"}
	for _, bin := range []string{"with_bin", "without_bin"} {
		runRes := runner.execCmd(dir, filepath.Join(dir, bin))
		if err := runner.checkRuntime(runRes, "a.chi", want); err != nil {
			t.Fatalf("run %s: %v", bin, err)
		}
	}
}
