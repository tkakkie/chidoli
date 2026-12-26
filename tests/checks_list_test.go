package tests

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCompilerChecksList checks rules 11.2 and 12.10 on the exact
// standard output of `chidoli check --checks`.
func TestCompilerChecksList(t *testing.T) {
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
			// Rule 12.10: example program.
			name: "rule_12_10/spec_example",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    var sum: i32 = 0\n" +
				"    for i in 0..a.len {\n" +
				"        sum += a[i]\n" +
				"    }\n" +
				"    let k = clock_ns() % 4\n" +
				"    print(a[k] / 2)\n" +
				"    print(a[3])\n" +
				"}\n",
			want: "a.chi:5:13: overflow check\n" +
				"a.chi:8:12: bounds check\n",
		},
		{
			// Rule 11.2, 12.10: handle_at(p, 0) in main reports bounds check at handle_at.
			name: "rule_11_2/handle_at_in_main",
			src: "fn main() {\n" +
				"    arena world(64) {\n" +
				"        var p: Pool[i64] = alloc_pool(mut world, 2)\n" +
				"        let h = insert(mut p, 7)\n" +
				"        let same = handle_at(p, 0)\n" +
				"        assert(h == same)\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:5:20: bounds check\n",
		},
		{
			// Rule 11.2, 12.10: handle_at before '[' on the same line, ordered by column.
			name: "rule_12_10/handle_at_before_index_same_line",
			src: "fn main() {\n" +
				"    arena world(64) {\n" +
				"        var p: Pool[i64] = alloc_pool(mut world, 2)\n" +
				"        let h = insert(mut p, 7)\n" +
				"        assert(handle_at(p, 0) == h and p.rows[0] == 7)\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:5:16: bounds check\n" +
				"a.chi:5:47: bounds check\n",
		},
		{
			// Rule 11.2, 12.10: '[' before handle_at on the same line, ordered by column.
			name: "rule_12_10/index_before_handle_at_same_line",
			src: "fn main() {\n" +
				"    arena world(64) {\n" +
				"        var p: Pool[i64] = alloc_pool(mut world, 2)\n" +
				"        let h = insert(mut p, 7)\n" +
				"        assert(p.rows[0] == 7 and handle_at(p, 0) == h)\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:5:22: bounds check\n" +
				"a.chi:5:35: bounds check\n",
		},
		{
			// Rule 12.10: functions that are never called still count.
			name: "rule_12_10/handle_at_uncalled_function",
			src: "fn unused(p: ref Pool[i64]) -> Handle[i64] {\n" +
				"    return handle_at(p, 0)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:2:12: bounds check\n",
		},
		{
			// Rule 12.10, 30.1: R0101 omitted by types alone for unsigned '/', listed for signed '/'.
			// For two codes at one place, the lower one (R0101) comes before R0102.
			// Operands are parameters so their range is that of their type.
			name: "rule_12_10/r0101_types_vs_listed",
			src: "fn divs(u: u64, v: u64, x: i64, y: i64) {\n" +
				"    print(u / v)\n" +
				"    print(x / y)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:2:13: zero check\n" +
				"a.chi:3:13: overflow check\n" +
				"a.chi:3:13: zero check\n",
		},
		{
			// Rule 12.10, 30.1, 30.2: R0101 omitted for signed '/' by -2, listed for -1.
			// Operand is a parameter so its range is that of its type.
			name: "rule_12_10/r0101_proof_vs_listed",
			src: "fn div_neg(a: i64) {\n" +
				"    print(a / -2)\n" +
				"    print(a / -1)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:3:13: overflow check\n",
		},
		{
			// Rule 30.2 item 2: R0102 omitted for '/' by 1, listed for 0.
			name: "rule_12_10/r0102_proof_vs_listed",
			src: "fn main() {\n" +
				"    let a: i64 = 10\n" +
				"    print(a / 1)\n" +
				"    print(a / 0)\n" +
				"}\n",
			want: "a.chi:4:13: zero check\n",
		},
		{
			// Rule 30.2 item 4: R0103 omitted for u8 >> 7, listed for u8 >> 8.
			name: "rule_12_10/r0103_proof_vs_listed",
			src: "fn main() {\n" +
				"    let x: u8 = 1\n" +
				"    print(x >> 7)\n" +
				"    print(x >> 8)\n" +
				"}\n",
			want: "a.chi:4:13: shift check\n",
		},
		{
			// Rule 12.10, 30.1: R0104 omitted by types alone for i32 -> i64, listed for i32 -> i16.
			// Operand is a parameter so its range is that of its type.
			name: "rule_12_10/r0104_types_vs_listed",
			src: "fn conv(x: i32) {\n" +
				"    print(i64(x))\n" +
				"    print(i16(x))\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:3:11: conversion check\n",
		},
		{
			// Rule 30.2 item 6: R0201 omitted for a[3] on [4]i32, listed for a[4].
			name: "rule_30_2/item6_known_index",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    print(a[3])\n" +
				"    print(a[4])\n" +
				"}\n",
			want: "a.chi:4:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 omitted for a[i] in 0..4 on [4]i32, listed in 0..5.
			name: "rule_30_2/item6_loop_index",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    for i in 0..4 {\n" +
				"        print(a[i])\n" +
				"    }\n" +
				"    for i in 0..5 {\n" +
				"        print(a[i])\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:7:16: bounds check\n",
		},
		{
			// Rule 30.2 item 7: R0201 omitted for s[i], t[i], l[i] in 0..x.len,
			// listed when the upper bound is another slice, string, or list's .len.
			name: "rule_12_10/r0201_loop_slice_list_str_len",
			src: "fn check_views(s: ref []i32, other: ref []i32, t: ref str, other_str: ref str) {\n" +
				"    for i in 0..s.len {\n" +
				"        print(s[i])\n" +
				"    }\n" +
				"    for i in 0..other.len {\n" +
				"        print(s[i])\n" +
				"    }\n" +
				"    for i in 0..t.len {\n" +
				"        print(t[i])\n" +
				"    }\n" +
				"    for i in 0..other_str.len {\n" +
				"        print(t[i])\n" +
				"    }\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    arena a(128) {\n" +
				"        let s: []i32 = alloc_zeroed(mut a, 2)\n" +
				"        var l: List[i32] = alloc_list(mut a, 2)\n" +
				"        var l2: List[i32] = alloc_list(mut a, 2)\n" +
				"        check_views(s, s, \"hi\", \"hi\")\n" +
				"        for i in 0..l.len {\n" +
				"            print(l[i])\n" +
				"        }\n" +
				"        for i in 0..l2.len {\n" +
				"            print(l[i])\n" +
				"        }\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:6:16: bounds check\n" +
				"a.chi:12:16: bounds check\n" +
				"a.chi:26:20: bounds check\n",
		},
		{
			// Rule 30.2 item 7: R0201 omitted for l[i] in 0..l.len when l is not
			// passed as mut in the loop body, listed when clear(mut l) is in the body.
			name: "rule_12_10/r0201_loop_list_changes",
			src: "fn main() {\n" +
				"    arena a(128) {\n" +
				"        var l: List[i32] = alloc_list(mut a, 2)\n" +
				"        for i in 0..l.len {\n" +
				"            print(l[i])\n" +
				"        }\n" +
				"        for i in 0..l.len {\n" +
				"            print(l[i])\n" +
				"            clear(mut l)\n" +
				"        }\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:8:20: bounds check\n",
		},
		{
			// Rule 30.2 item 4, 11.2: R0103 omitted for wrapping_shl(x, 7) on u8,
			// listed at wrapping_shl for wrapping_shl(x, 8).
			name: "rule_12_10/r0103_wrapping_shl_proof_vs_listed",
			src: "fn main() {\n" +
				"    let x: u8 = 1\n" +
				"    print(wrapping_shl(x, 7))\n" +
				"    print(wrapping_shl(x, 8))\n" +
				"}\n",
			want: "a.chi:4:11: shift check\n",
		},
		{
			// Rule 30.2 item 7: R0201 omitted for s[i] in 0..s.len when p.rows is
			// passed as a slice parameter, listed for p.rows[i] in 0..p.rows.len.
			name: "rule_12_10/r0201_loop_pool_rows",
			src: "fn show(s: ref []i64) {\n" +
				"    for i in 0..s.len {\n" +
				"        print(s[i])\n" +
				"    }\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    arena world(64) {\n" +
				"        var p: Pool[i64] = alloc_pool(mut world, 2)\n" +
				"        show(p.rows)\n" +
				"        for i in 0..p.rows.len {\n" +
				"            print(p.rows[i])\n" +
				"        }\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:12:25: bounds check\n",
		},
		{
			// Rule 12.10: program with no remaining checks produces no output.
			name: "rule_12_10/no_checks",
			src: "fn main() {\n" +
				"    let a: [2]i32 = [1, 2]\n" +
				"    print(a[0])\n" +
				"}\n",
			want: "",
		},
		{
			// Rule 30.2: example program from section 30.2.
			// y in [0, 7], x in [0, 15], width = 16 -> y*width+x in [0, 127].
			// k in [-127, 127] keeps its check; k & 127 in [0, 127] does not.
			name: "rule_30_2/spec_example",
			src: "let width: i64 = 16\n" +
				"let height: i64 = 8\n" +
				"\n" +
				"fn main() {\n" +
				"    var tiles: [width * height]i32 = zeroed()\n" +
				"    for y in 0..height {\n" +
				"        for x in 0..width {\n" +
				"            tiles[y * width + x] = i32(x) + 1\n" +
				"        }\n" +
				"    }\n" +
				"    let k = clock_ns() % 128\n" +
				"    print(tiles[k & 127])\n" +
				"    print(tiles[k])\n" +
				"}\n",
			want: "a.chi:13:16: bounds check\n",
		},
		{
			// Rule 30.2 item 1: R0101 of '+' on i8 [-128, 127].
			// i in [0, 126] -> i + 1 in [1, 127] (proved);
			// b in [0, 127] -> b + 1 in [1, 128] (kept).
			name: "rule_30_2/item1_add",
			src: "fn main() {\n" +
				"    let a: i8 = 127\n" +
				"    for i in 0..a {\n" +
				"        print(i + 1)\n" +
				"    }\n" +
				"    let b = i8(clock_ns() & 127)\n" +
				"    print(b + 1)\n" +
				"}\n",
			want: "a.chi:7:13: overflow check\n",
		},
		{
			// Rule 30.2 item 1: R0101 of '-' on i8 [-128, 127].
			// p in [-127, 0] -> p - 1 in [-128, -1] (proved);
			// q in [-128, -1] -> q - 1 in [-129, -2] (kept).
			name: "rule_30_2/item1_sub",
			src: "fn main() {\n" +
				"    let p = i8(-127 + (clock_ns() & 127))\n" +
				"    print(p - 1)\n" +
				"    let q = i8(-128 + (clock_ns() & 127))\n" +
				"    print(q - 1)\n" +
				"}\n",
			want: "a.chi:5:13: overflow check\n",
		},
		{
			// Rule 30.2 item 1: R0101 of '*' on i8 [-128, 127].
			// p in [0, 63] -> p * 2 in [0, 126] (proved);
			// q in [1, 64] -> q * 2 in [2, 128] (kept).
			name: "rule_30_2/item1_mul",
			src: "fn main() {\n" +
				"    let p = i8(clock_ns() & 63)\n" +
				"    print(p * 2)\n" +
				"    let q = i8((clock_ns() & 63) + 1)\n" +
				"    print(q * 2)\n" +
				"}\n",
			want: "a.chi:5:13: overflow check\n",
		},
		{
			// Rule 30.2 item 1: R0101 of unary '-' on i8 [-128, 127].
			// p in [-127, 0] -> -p in [0, 127] (proved);
			// q in [-128, -1] -> -q in [1, 128] (kept).
			name: "rule_30_2/item1_neg",
			src: "fn main() {\n" +
				"    let p = i8(-127 + (clock_ns() & 127))\n" +
				"    print(-p)\n" +
				"    let q = i8(-128 + (clock_ns() & 127))\n" +
				"    print(-q)\n" +
				"}\n",
			want: "a.chi:5:11: overflow check\n",
		},
		{
			// Rule 30.2 item 1: R0101 of '<<' on u8 [0, 255].
			// p in [0, 127] -> p << 1 in [0, 254] (proved; 1 < 8 also proves R0103);
			// q in [1, 128] -> q << 1 in [2, 256] (R0101 kept; 1 < 8 still proves R0103).
			name: "rule_30_2/item1_shl",
			src: "fn main() {\n" +
				"    let p = u8(clock_ns() & 127)\n" +
				"    print(p << 1)\n" +
				"    let q = u8((clock_ns() & 127) + 1)\n" +
				"    print(q << 1)\n" +
				"}\n",
			want: "a.chi:5:13: overflow check\n",
		},
		{
			// Rule 30.2 item 5: R0104 of i64 -> u8 [0, 255] proved by range, not types.
			// a in [0, 255] (proved); b in [1, 256] (kept).
			name: "rule_30_2/item5_conv_range",
			src: "fn main() {\n" +
				"    let a = clock_ns() & 255\n" +
				"    print(u8(a))\n" +
				"    let b = (clock_ns() & 255) + 1\n" +
				"    print(u8(b))\n" +
				"}\n",
			want: "a.chi:5:11: conversion check\n",
		},
		{
			// Rule 30.2 item 5: R0104 proved away for four select conversions
			// whose ranges fit in the target integer types.
			name: "rule_30_2/item5_conv_narrow_select",
			src: "fn main() {\n" +
				"    for t in 0..2 {\n" +
				"        let low = t == 0\n" +
				"        let x: i64 = select(low, -128, 127)\n" +
				"        print(i8(x))\n" +
				"    }\n" +
				"    for t in 0..2 {\n" +
				"        let low = t == 0\n" +
				"        let x: i64 = select(low, 0, 255)\n" +
				"        print(u8(x))\n" +
				"    }\n" +
				"    for t in 0..2 {\n" +
				"        let low = t == 0\n" +
				"        let x: u64 = select(low, 1, 32767)\n" +
				"        print(i16(x))\n" +
				"    }\n" +
				"    for t in 0..2 {\n" +
				"        let low = t == 0\n" +
				"        let x: i32 = select(low, 2, 65535)\n" +
				"        print(u16(x))\n" +
				"    }\n" +
				"}\n",
			want: "",
		},
		{
			// Rule 30.1, 30.2 item 5: array elements have the range of their type,
			// so the same four narrowing conversions keep their R0104 checks.
			name: "rule_30_2/item5_conv_narrow_array_elem",
			src: "fn main() {\n" +
				"    var a1: [2]i64 = [-128, 127]\n" +
				"    for t in 0..2 {\n" +
				"        print(i8(a1[t]))\n" +
				"    }\n" +
				"    var a2: [2]i64 = [0, 255]\n" +
				"    for t in 0..2 {\n" +
				"        print(u8(a2[t]))\n" +
				"    }\n" +
				"    var a3: [2]u64 = [1, 32767]\n" +
				"    for t in 0..2 {\n" +
				"        print(i16(a3[t]))\n" +
				"    }\n" +
				"    var a4: [2]i32 = [2, 65535]\n" +
				"    for t in 0..2 {\n" +
				"        print(u16(a4[t]))\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:4:15: conversion check\n" +
				"a.chi:8:15: conversion check\n" +
				"a.chi:12:15: conversion check\n" +
				"a.chi:16:15: conversion check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through '%'.
			// ok in [0, 3] (proved); bad in [0, 4] (kept).
			name: "rule_30_2/item6_rem",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let ok = (clock_ns() & 7) % 4\n" +
				"    print(a[ok])\n" +
				"    let bad = (clock_ns() & 7) % 5\n" +
				"    print(a[bad])\n" +
				"}\n",
			want: "a.chi:6:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through '&'.
			// ok in [0, 3] (proved); bad in [0, 4] (kept).
			name: "rule_30_2/item6_and",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let ok = clock_ns() & 3\n" +
				"    print(a[ok])\n" +
				"    let bad = clock_ns() & 4\n" +
				"    print(a[bad])\n" +
				"}\n",
			want: "a.chi:6:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through '>>'.
			// ok in [0, 3] from [0, 15] >> 2 (proved); bad in [0, 4] from [0, 16] >> 2 (kept).
			name: "rule_30_2/item6_shr",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let ok = (clock_ns() & 15) >> 2\n" +
				"    print(a[ok])\n" +
				"    let bad = (clock_ns() & 16) >> 2\n" +
				"    print(a[bad])\n" +
				"}\n",
			want: "a.chi:6:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through '/'.
			// ok in [0, 3] from [0, 15] / 4 (proved); bad in [0, 4] from [0, 16] / 4 (kept).
			name: "rule_30_2/item6_div",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let ok = (clock_ns() & 15) / 4\n" +
				"    print(a[ok])\n" +
				"    let bad = (clock_ns() & 16) / 4\n" +
				"    print(a[bad])\n" +
				"}\n",
			want: "a.chi:6:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through select.
			// ok in [0, 3] (proved); bad in [0, 4] (kept).
			name: "rule_30_2/item6_select",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let c = clock_ns() == 0\n" +
				"    let ok = select(c, 0, 3)\n" +
				"    print(a[ok])\n" +
				"    let bad = select(c, 0, 4)\n" +
				"    print(a[bad])\n" +
				"    let first = select(c, 4, 0)\n" +
				"    print(a[first])\n" +
				"}\n",
			want: "a.chi:7:12: bounds check\na.chi:9:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved through a chain of two let bindings.
			// x1, x2 in [0, 3] (proved); y1, y2 in [0, 4] (kept).
			name: "rule_30_2/item6_let_chain",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    let x1 = clock_ns() & 3\n" +
				"    let x2 = x1\n" +
				"    print(a[x2])\n" +
				"    let y1 = clock_ns() & 4\n" +
				"    let y2 = y1\n" +
				"    print(a[y2])\n" +
				"}\n",
			want: "a.chi:8:12: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 proved for a sum of a loop variable and a constant.
			// i in [0, 2] -> i + 1 in [1, 3] (proved); i in [0, 3] -> i + 1 in [1, 4] (kept).
			name: "rule_30_2/item6_loop_plus_const",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    for i in 0..3 {\n" +
				"        print(a[i + 1])\n" +
				"    }\n" +
				"    for i in 0..4 {\n" +
				"        print(a[i + 1])\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:7:16: bounds check\n",
		},
		{
			// Rule 30.2 item 6: R0201 on f32x4 lanes with range indices.
			// ok in [0, 3] (proved); bad in [0, 4] (kept).
			name: "rule_30_2/item6_lanes",
			src: "fn main() {\n" +
				"    let v: f32x4 = zeroed()\n" +
				"    let ok = clock_ns() & 3\n" +
				"    print(v[ok])\n" +
				"    let bad = clock_ns() & 4\n" +
				"    print(v[bad])\n" +
				"}\n",
			want: "a.chi:6:12: bounds check\n",
		},
		{
			// Rule 30.2 item 4: op= form '>>=' on u8 (bit width 8).
			// ok in [0, 7] (proved); bad in [1, 8] (kept).
			name: "rule_30_2/op_assign",
			src: "fn main() {\n" +
				"    var x: u8 = 1\n" +
				"    let ok = u8(clock_ns() & 7)\n" +
				"    x >>= ok\n" +
				"    let bad = u8((clock_ns() & 7) + 1)\n" +
				"    x >>= bad\n" +
				"    print(x)\n" +
				"}\n",
			want: "a.chi:6:7: shift check\n",
		},
		{
			// Rule 30.2 item 7: covers only an x that is the name of a slice,
			// column slice, list or string, so w.cells.rows[i] keeps its check.
			name: "rule_30_2/pool_struct_field_len",
			src: "struct World {\n" +
				"    cells: Pool[i64]\n" +
				"    len: i64\n" +
				"}\n" +
				"\n" +
				"fn main() {\n" +
				"    arena mem(256) {\n" +
				"        var w = World{cells: alloc_pool(mut mem, 4), len: 2}\n" +
				"        let h = insert(mut w.cells, 7)\n" +
				"        for i in 0..w.len {\n" +
				"            print(w.cells.rows[i])\n" +
				"        }\n" +
				"    }\n" +
				"}\n",
			want: "a.chi:11:31: bounds check\n",
		},
		{
			// Rule 30.2 item 6: for i in 0..-5 over a fixed array has al >= 0 and bh <= N,
			// so the bounds check is omitted even though the loop never runs.
			name: "rule_30_2/array_loop_neg_end",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    for i in 0..-5 {\n" +
				"        print(a[i])\n" +
				"    }\n" +
				"}\n",
			want: "",
		},
		{
			// Rule 30.1, 30.2 item 2: low + low has [-200, -200], which cuts to empty in i8,
			// so sum falls back to [-128, 127] and 10 / sum keeps its zero check.
			name: "rule_30_1/cut_empty_range_keeps_zero_check",
			src: "fn main() {\n" +
				"    let low: i8 = -100\n" +
				"    let sum = low + low\n" +
				"    print(10 / sum)\n" +
				"}\n",
			want: "a.chi:3:19: overflow check\n" +
				"a.chi:4:14: zero check\n",
		},
		{
			// Rule 30.1, 30.2 item 2: u64 >= 2^63 shifted right by n in [0, 64] has low bound 0
			// (since n can equal the bit width 64), so division by it keeps its zero check.
			name: "rule_30_1/u64_shr_width_keeps_zero_check",
			src: "fn f(c: bool) {\n" +
				"    let a: u64 = 9223372036854775808\n" +
				"    let n: u64 = select(c, 0, 64)\n" +
				"    let d: u64 = a >> n\n" +
				"    print(1 / d)\n" +
				"}\n" +
				"\n" +
				"fn main() {}\n",
			want: "a.chi:4:20: shift check\n" +
				"a.chi:5:13: zero check\n",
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

	// Rule 12.10, 21.1: 0..os.len proves os[i], 0..n does not; nested soa [3]Inner is proved in both.
	t.Run("rule_12_10/soa_slice_len_var_and_nested", func(t *testing.T) {
		t.Parallel()
		rel := compilerVersion(t) + "/12/checks_soa_slice_len_var_and_nested_valid.chi"
		res := runner.execCmd("", runner.bin, "check", "--checks", rel)
		if err := runner.checkExecOK(res, 0, "check --checks", nil); err != nil {
			t.Fatal(err)
		}
		want := rel + ":18:11: bounds check\n" +
			rel + ":19:11: bounds check\n" +
			rel + ":20:11: bounds check\n" +
			rel + ":21:11: bounds check\n" +
			rel + ":22:11: bounds check\n" +
			rel + ":23:11: bounds check\n" +
			rel + ":27:25: overflow check\n" +
			rel + ":27:30: overflow check\n" +
			rel + ":33:27: bounds check\n" +
			rel + ":34:25: overflow check\n" +
			rel + ":34:30: overflow check\n" +
			rel + ":34:34: bounds check\n"
		if res.stdout != want {
			t.Fatalf("stdout =\n%q\nwant:\n%q", res.stdout, want)
		}
		if res.stderr != "" {
			t.Fatalf("stderr = %q, want none", res.stderr)
		}
	})

	// Rule 30.1, 30.2, 31.3: ranges of byte literals.
	// Skipped while compiler/conformance.txt does not list v0.1.0/31/all_bytes_run.chi.
	t.Run("rule_30_1/byte_literals", func(t *testing.T) {
		all, err := discoverTests(suiteVersions...)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := loadConformanceListMode("../compiler/conformance.txt", all, true)
		if err != nil {
			t.Fatal(err)
		}
		if !listed["v0.1.0/31/all_bytes_run.chi"] {
			t.Skip("compiler/conformance.txt does not list v0.1.0/31/all_bytes_run.chi")
		}
		byteCases := []struct {
			name string
			src  string
			want string
		}{
			{
				name: "index_proved",
				src: "fn main() {\n" +
					"    let a: [66]i64 = zeroed()\n" +
					"    print(a['A'])\n" +
					"}\n",
				want: "",
			},
			{
				name: "add_proved",
				src: "fn main() {\n" +
					"    print('z' + 133)\n" +
					"}\n",
				want: "",
			},
			{
				name: "sub_proved",
				src: "fn main() {\n" +
					"    print('0' - 48)\n" +
					"}\n",
				want: "",
			},
			{
				name: "shl_proved",
				src: "fn main() {\n" +
					"    let x: u16 = 1\n" +
					"    print(x << '\\t')\n" +
					"}\n",
				want: "",
			},
			{
				name: "index_listed",
				src: "fn main() {\n" +
					"    let a: [65]i64 = zeroed()\n" +
					"    print(a['A'])\n" +
					"}\n",
				want: "a.chi:3:12: bounds check\n",
			},
			{
				name: "add_listed",
				src: "fn main() {\n" +
					"    print('z' + 134)\n" +
					"}\n",
				want: "a.chi:2:15: overflow check\n",
			},
		}
		for _, tc := range byteCases {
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
	})
}

// TestCompilerChecksListOfBytePrograms checks which checks the ranges of byte
// literals (30.1, 31.3) leave in programs of the suite: running them does not
// show it.
func TestCompilerChecksListOfBytePrograms(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})
	for name, want := range map[string]string{
		"21/soa_noalloc_byte_loop_run":          "a.chi:24:27: overflow check\n",
		"30/byte_distinct_u8_proved_run":        "",
		"30/byte_for_break_continue_proved_run": "a.chi:17:11: overflow check\n",
		"30/byte_mask_plus_proved_run":          "",
		"30/byte_outer_inner_loop_proved_run":   "a.chi:10:24: overflow check\na.chi:15:13: overflow check\n",
		"30/byte_select_range_proved_run":       "",
		"30/byte_shl_diff_proved_run":           "",
	} {
		src, err := os.ReadFile(filepath.Join("v0.1.0", filepath.FromSlash(name)+".chi"))
		if err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), string(src))
			res := runner.execCmd(dir, runner.bin, "check", "--checks", "a.chi")
			if err := runner.checkExecOK(res, 0, "check --checks", nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != want {
				t.Fatalf("stdout =\n%q\nwant:\n%q", res.stdout, want)
			}
			if res.stderr != "" {
				t.Fatalf("stderr = %q, want none", res.stderr)
			}
		})
	}
}
