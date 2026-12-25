package tests

import (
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
			// Rule 12.10 point 3: R0102 omitted for '/' by 1, listed for 0.
			name: "rule_12_10/r0102_proof_vs_listed",
			src: "fn main() {\n" +
				"    let a: i64 = 10\n" +
				"    print(a / 1)\n" +
				"    print(a / 0)\n" +
				"}\n",
			want: "a.chi:4:13: zero check\n",
		},
		{
			// Rule 12.10 point 4: R0103 omitted for u8 >> 7, listed for u8 >> 8.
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
			// Rule 12.10 point 1: R0201 omitted for a[3] on [4]i32, listed for a[4].
			name: "rule_12_10/r0201_point1_proof_vs_listed",
			src: "fn main() {\n" +
				"    let a: [4]i32 = [1, 2, 3, 4]\n" +
				"    print(a[3])\n" +
				"    print(a[4])\n" +
				"}\n",
			want: "a.chi:4:12: bounds check\n",
		},
		{
			// Rule 12.10 point 2: R0201 omitted for a[i] in 0..4 on [4]i32, listed in 0..5.
			name: "rule_12_10/r0201_point2_proof_vs_listed",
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
			// Rule 12.10 point 2: R0201 omitted for s[i], t[i], l[i] in 0..x.len,
			// listed when the upper bound is another slice, string, or list's .len.
			name: "rule_12_10/r0201_point2_slice_list_str_len",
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
			// Rule 12.10 point 2: R0201 omitted for l[i] in 0..l.len when l is not
			// passed as mut in the loop body, listed when clear(mut l) is in the body.
			name: "rule_12_10/r0201_point2_list_changes",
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
			// Rule 12.10 point 4, 11.2: R0103 omitted for wrapping_shl(x, 7) on u8,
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
			// Rule 12.10 point 2: R0201 omitted for s[i] in 0..s.len when p.rows is
			// passed as a slice parameter, listed for p.rows[i] in 0..p.rows.len.
			name: "rule_12_10/r0201_point2_pool_rows",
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
}
