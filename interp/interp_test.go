package interp_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

func useStandardGC(t *testing.T) {
	t.Helper()
	prev := debug.SetGCPercent(100)
	t.Cleanup(func() {
		debug.SetGCPercent(prev)
	})
}

func checkProgram(t *testing.T, src string) *interp.CheckedProgram {
	t.Helper()
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, err := interp.Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return cp
}

func findFunc(t *testing.T, cp *interp.CheckedProgram, name string) *interp.FnDecl {
	t.Helper()
	for _, fn := range cp.Program.Funcs {
		if fn.Name == name {
			return fn
		}
	}
	t.Fatalf("function %q not found", name)
	return nil
}

func TestFrameCosts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
		fn   string
		want int64
	}{
		{
			name: "empty_fn",
			src:  "fn main() {}\n",
			fn:   "main",
			want: 256,
		},
		{
			name: "params_and_return",
			// 256 + param a(4) + param b(8) + ret(4) + expr a(4) = 276
			src:  "fn f(a: i32, b: f64) -> i32 {\n    return a\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 4 + 8 + 4 + 4,
		},
		{
			name: "chain_of_operators",
			// 256 + params(16 + 4) + ret(1) + a, b, a, 1 (32) + a + b, a + b - a (16)
			// + the comparison(1) + s << s (4) and its operands(8) + s << s == s (1) + s(4) + and(1)
			src:  "fn f(a: i64, b: i64, s: u32) -> bool {\n    return a + b - a > 1 and s << s == s\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 20 + 1 + 32 + 16 + 1 + 4 + 8 + 1 + 4 + 1,
		},
		{
			name: "zeroed_and_local_11_3_example",
			// 256 + local a(16) + expr zeroed()(16) = 288
			src:  "fn main() {\n    var a: [4]i32 = zeroed()\n}\n",
			fn:   "main",
			want: 256 + 16 + 16,
		},
		{
			name: "type_length_expr_adds_nothing",
			// 256 + local a(16) + expr zeroed()(16) = 288 (2 + 2 in type adds 0)
			src:  "fn main() {\n    let a: [2 + 2]i32 = zeroed()\n}\n",
			fn:   "main",
			want: 256 + 16 + 16,
		},
		{
			name: "binary_expr_counts_all_subexprs",
			// 256 + param x(8) + ret(8) + expr x(8) + expr 1(8) + expr (x+1)(8) = 296
			src:  "fn f(x: i64) -> i64 {\n    return x + 1\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 8 + 8 + 8 + 8 + 8,
		},
		{
			name: "place_field_receiver_excluded",
			// Point size = 8. 256 + param p(8) + ret(4) + expr p.x(4) = 272 (p excluded)
			src: "struct Point {\n    x: f32\n    y: f32\n}\n" +
				"fn f(p: Point) -> f32 {\n    return p.x\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 8 + 4 + 4,
		},
		{
			name: "paren_place_receiver_excluded_and_parens_free",
			// 256 + param p(8) + ret(4) + expr ((p)).x(4) = 272; parens add 0
			src: "struct Point {\n    x: f32\n    y: f32\n}\n" +
				"fn f(p: Point) -> f32 {\n    return (((p)).x)\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 8 + 4 + 4,
		},
		{
			name: "non_place_receiver_make_grid_11_3_example",
			// make_grid() -> [2][2]i32 (size 16); [0] -> [2]i32 (size 8); [0] -> i32 (size 4); two 0s (8 each).
			// 256 + ret(4) + make_grid()(16) + [0](8) + [0](4) + 0(8) + 0(8) = 304
			src: "fn make_grid() -> [2][2]i32 {\n    return zeroed()\n}\n" +
				"fn f() -> i32 {\n    return make_grid()[0][0]\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 4 + 16 + 8 + 4 + 8 + 8,
		},
		{
			name: "folded_minus_vs_paren_minus",
			// folded -128: 256 + local a(1) + lit -128(1) + local b(1) + lit 127(1) + unary -(1) = 261
			src:  "fn main() {\n    let a: i8 = -128\n    let b: i8 = -(127)\n}\n",
			fn:   "main",
			want: 256 + 1 + 1 + 1 + 1 + 1,
		},
		{
			name: "assign_target_excluded_but_indices_count",
			// 256 + var a(16) + zeroed()(16) + target index 0(8) + rhs 1(4) + target index 1(8) + rhs 2(4) = 312
			src: "fn main() {\n    var a: [4]i32 = zeroed()\n" +
				"    a[0] = 1\n    a[1] += 2\n}\n",
			fn:   "main",
			want: 256 + 16 + 16 + 8 + 4 + 8 + 4,
		},
		{
			name: "copy_operand_excluded_but_copy_and_indices_count",
			// a: [2][4]i32 (32); b: [4]i32 (16)
			// 256 + a(32) + zeroed(32) + b(16) + copy(16) + index 0(8) = 360
			src: "fn main() {\n    let a: [2][4]i32 = zeroed()\n" +
				"    let b = copy(a[0])\n}\n",
			fn:   "main",
			want: 256 + 32 + 32 + 16 + 16 + 8,
		},
		{
			name: "void_calls_add_zero_args_count",
			// 256 + print arg 1(8) + assert arg true(1) = 265
			src:  "fn main() {\n    print(1)\n    assert(true)\n}\n",
			fn:   "main",
			want: 256 + 8 + 1,
		},
		{
			name: "for_range_loop_var_and_bounds",
			// 256 + loop var i(8) + start 0(8) + end 10(8) = 280
			src:  "fn main() {\n    for i in 0..10 {}\n}\n",
			fn:   "main",
			want: 256 + 8 + 8 + 8,
		},
		{
			name: "place_len_excludes_receiver",
			// 256 + var a(16) + zeroed(16) + a.len(8) = 296
			src: "fn main() {\n    var a: [4]i32 = zeroed()\n" +
				"    print(a.len)\n}\n",
			fn:   "main",
			want: 256 + 16 + 16 + 8,
		},
		{
			name: "v002_mode_params_and_arena_and_views",
			// f(a: mut [100]i32, b: ref []i32, ar: mut Arena) -> i64:
			// 256 + 3*16 (mode params) + 8 (ret) + b.len(8) = 320
			src: "fn f(a: mut [100]i32, b: ref []i32, ar: mut Arena) -> i64 {\n" +
				"    return b.len\n}\nfn main() {}\n",
			fn:   "f",
			want: 256 + 16 + 16 + 16 + 8 + 8,
		},
		{
			name: "v002_arena_stmt_views_and_builtin_mode_args",
			// 256
			// + arena(24) + cap 64(8)
			// + var s: []i32 (16) + alloc_zeroed(16) + mut a mode arg(16) + 4(8)
			// + var l: List[i32] (24) + alloc_list(24) + mut a mode arg(16) + 2(8)
			// + append: mut l mode arg(16) + 1(4)
			// + print("hi"): mode arg(16) + "hi"(16)
			// + let msg: str (16) + "ok"(16)
			// + print(msg): mode arg(16) (msg is place -> 0)
			src: "fn main() {\n" +
				"    arena a(64) {\n" +
				"        var s: []i32 = alloc_zeroed(mut a, 4)\n" +
				"        var l: List[i32] = alloc_list(mut a, 2)\n" +
				"        append(mut l, 1)\n" +
				"        print(\"hi\")\n" +
				"        let msg: str = \"ok\"\n" +
				"        print(msg)\n" +
				"    }\n" +
				"}\n",
			fn:   "main",
			want: 256 + 24 + 8 + 16 + 16 + 16 + 8 + 24 + 24 + 16 + 8 + 16 + 4 + 16 + 16 + 16 + 16 + 16,
		},
		{
			name: "v002_mode_arg_place_counts_only_indices",
			// 256 + var a: [4]i32(16) + zeroed(16) + touch mode arg(16) + index 1(8) = 312
			src: "fn touch(x: mut i32) {\n    x += 1\n}\n" +
				"fn main() {\n    var a: [4]i32 = zeroed()\n    touch(mut a[1])\n}\n",
			fn:   "main",
			want: 256 + 16 + 16 + 16 + 8,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cp := checkProgram(t, tc.src)
			fn := findFunc(t, cp, tc.fn)
			if fn.FrameCost != tc.want {
				t.Fatalf("cost(%s) = %d, want %d", tc.fn, fn.FrameCost, tc.want)
			}
		})
	}
}

func TestStructAndArrayLayouts(t *testing.T) {
	t.Parallel()
	src := `struct Padded {
    a: i8
    b: i64
    c: i8
}

struct WithZero {
    z: [0]i64
    x: i16
}

fn main() {}
`
	cp := checkProgram(t, src)
	var padded, withZero *interp.Type
	for _, sd := range cp.Program.Structs {
		switch sd.Name {
		case "Padded":
			padded = sd.Resolved
		case "WithZero":
			withZero = sd.Resolved
		}
	}
	if padded.Size != 24 || padded.Align != 8 {
		t.Fatalf("Padded: size=%d align=%d, want 24, 8", padded.Size, padded.Align)
	}
	if padded.Fields[0].Offset != 0 || padded.Fields[1].Offset != 8 || padded.Fields[2].Offset != 16 {
		t.Fatalf("Padded offsets: %v, want 0, 8, 16", padded.Fields)
	}
	if withZero.Fields[0].Type.Size != 1 || withZero.Fields[0].Type.Align != 1 {
		t.Fatalf("[0]i64: size=%d align=%d, want 1, 1", withZero.Fields[0].Type.Size, withZero.Fields[0].Type.Align)
	}
	if withZero.Size != 4 || withZero.Align != 2 || withZero.Fields[1].Offset != 2 {
		t.Fatalf("WithZero: size=%d align=%d offset[1]=%d, want 4, 2, 2",
			withZero.Size, withZero.Align, withZero.Fields[1].Offset)
	}
}

func buildInterpBin(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "interp")
	cmd := exec.Command("go", "build", "-o", bin, "./interp/cmd/interp")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build interp failed: %v\n%s", err, out)
	}
	return bin
}

func TestCLIUsageAndExitCodes(t *testing.T) {
	t.Parallel()
	bin := buildInterpBin(t)
	dir := t.TempDir()
	okFile := filepath.Join(dir, "ok.chi")
	if err := os.WriteFile(okFile, []byte("fn main() {\n    print(clock_ns())\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	badExt := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(badExt, []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dotChi := filepath.Join(dir, ".chi")
	if err := os.WriteFile(dotChi, []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirChi := filepath.Join(dir, "dir.chi")
	if err := os.Mkdir(dirChi, 0o755); err != nil {
		t.Fatal(err)
	}
	dashFile := filepath.Join(dir, "-ok.chi")
	if err := os.WriteFile(dashFile, []byte("fn main() {\n    print(1)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrlFile := filepath.Join(dir, "a\x01.chi")
	if err := os.WriteFile(ctrlFile, []byte("fn main() {\n    print(1)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	usageCases := []struct {
		name string
		args []string
	}{
		{"no_args", nil},
		{"empty_arg", []string{""}},
		{"empty_arg_before_file", []string{"", okFile}},
		{"empty_arg_after_file", []string{okFile, ""}},
		{"two_files", []string{okFile, okFile}},
		{"repeated_virtual_clock", []string{okFile, "--virtual-clock", "--virtual-clock"}},
		{"unknown_option", []string{okFile, "--unknown"}},
		{"equals_option", []string{"--virtual-clock=1", okFile}},
		{"dash_file", []string{"-ok.chi"}},
		{"bad_extension", []string{badExt}},
		{"dot_chi_only", []string{dotChi}},
		{"trailing_slash", []string{okFile + "/"}},
		{"control_byte_in_path", []string{"a\x01.chi"}},
		{"missing_file", []string{filepath.Join(dir, "missing.chi")}},
		{"directory_as_file", []string{dirChi}},
	}
	for _, tc := range usageCases {
		t.Run("usage_"+tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			cmd := exec.Command(bin, tc.args...)
			cmd.Dir = dir
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			var ee *exec.ExitError
			if err == nil || !errorAsExit(err, &ee) || ee.ExitCode() != 2 {
				t.Fatalf("args %v: got err=%v, want exit code 2", tc.args, err)
			}
			// A crash of the Go run time also exits with 2.
			if !strings.HasPrefix(stderr.String(), "usage error") {
				t.Fatalf("args %v: got stderr=%q, want a usage error", tc.args, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("args %v: got stdout=%q, want empty", tc.args, stdout.String())
			}
		})
	}

	t.Run("option_before_file", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, "--virtual-clock", okFile)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("unexpected error: %v (stderr=%q)", err, stderr.String())
		}
		if stdout.String() != "0\n" || stderr.String() != "" {
			t.Fatalf("got stdout=%q stderr=%q, want \"0\\n\", \"\"", stdout.String(), stderr.String())
		}
	})

	t.Run("real_clock_runs", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, okFile)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("unexpected error: %v (stderr=%q)", err, stderr.String())
		}
		if stdout.Len() == 0 || stderr.String() != "" {
			t.Fatalf("got stdout=%q stderr=%q", stdout.String(), stderr.String())
		}
	})

	t.Run("broken_stdout_pipe_exits_103", func(t *testing.T) {
		t.Parallel()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close() // close read end so writing to w gets EPIPE
		defer w.Close()

		cmd := exec.Command(bin, okFile, "--virtual-clock")
		cmd.Stdout = w
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err = cmd.Run()
		var ee *exec.ExitError
		if err == nil || !errorAsExit(err, &ee) || ee.ExitCode() != 103 {
			t.Fatalf("broken pipe: got err=%v, want exit code 103 (stderr=%q)", err, stderr.String())
		}
	})
}

// TestCLIReplayCopyFails checks that a record that cannot be copied whole is a
// usage error before the program starts (18.1, 12.5). A limit on the size of
// files stands for a full disk: no byte, or a block, which holds the first two
// lines (18.2) and more.
func TestCLIReplayCopyFails(t *testing.T) {
	t.Parallel()
	bin := buildInterpBin(t)
	dir := t.TempDir()
	body := strings.Repeat("clock 5\n", 1000)
	for name, data := range map[string]string{
		"a.chi": "fn main() {\n    for i in 0..1000 {\n        assert(clock_ns() == 5)\n        if i == 0 {\n            print(1)\n        }\n    }\n}\n",
		"a.rec": "chidoli-record v0.1.0\nprogram " + strings.Repeat("0", 64) + "\n" + body,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		limit, stdout string
		code          int
	}{
		{"unlimited", "1\n", 0},
		{"0", "", 2},
		{"1", "", 2},
	} {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command("sh", "-c", `ulimit -f "$1" && exec "$0" a.chi --replay a.rec`, bin, tc.limit)
		cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
		if code := cmd.ProcessState.ExitCode(); code != tc.code || stdout.String() != tc.stdout ||
			strings.HasPrefix(stderr.String(), "usage error") != (tc.code == 2) {
			t.Errorf("limit %s: exit code %d, stdout %q, stderr %q, want %d, %q", tc.limit, code, stdout.String(), stderr.String(), tc.code, tc.stdout)
		}
	}
}

func errorAsExit(err error, target **exec.ExitError) bool {
	if ee, ok := err.(*exec.ExitError); ok {
		*target = ee
		return true
	}
	return false
}

func runProgramCollectWrites(t *testing.T, src string) ([][]byte, *interp.StopError) {
	t.Helper()
	cp := checkProgram(t, src)
	var writes [][]byte
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			cp := make([]byte, len(b))
			copy(cp, b)
			writes = append(writes, cp)
			return nil
		},
	})
	return writes, stop
}

func TestStringPrintZeroAndControlBytes(t *testing.T) {
	t.Parallel()
	// Rule 12.4 and 15.2: strings with zero bytes and control characters written unchanged in one write.
	src := `fn main() {
    print("a\u{0}b\u{1}\t\n\u{1F}\u{7F}z")
    arena a(64) {
        var bytes: [5]u8 = [0, 7, 10, 0, 65]
        let s = copy_string(mut a, bytes)
        print(s)
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 2 {
		t.Fatalf("got %d writes, want 2", len(writes))
	}
	want0 := []byte{'a', 0x00, 'b', 0x01, '\t', '\n', 0x1F, 0x7F, 'z', '\n'}
	if !bytes.Equal(writes[0], want0) {
		t.Fatalf("write[0] = %x, want %x", writes[0], want0)
	}
	want1 := []byte{0x00, 0x07, 0x0A, 0x00, 'A', '\n'}
	if !bytes.Equal(writes[1], want1) {
		t.Fatalf("write[1] = %x, want %x", writes[1], want1)
	}
}

func TestArenaLazyCapacityAndBudgetReturn(t *testing.T) {
	t.Parallel()
	// 1 GiB arena does not allocate capacity, and budget is returned on normal exit,
	// break, continue, and return. Huge count stops with R0503 before allocating.
	src := `fn open_and_return() -> i64 {
    arena a(1073741824) {
        let s: []u8 = alloc_zeroed(mut a, 4)
        return s.len
    }
}

fn main() {
    print(open_and_return())
    for i in 0..3 {
        arena a(1073741824) {
            if i == 0 {
                continue
            }
            if i == 1 {
                break
            }
        }
    }
    arena b(1073741824) {
        let x: []i64 = alloc_zeroed(mut b, 2)
        print(x.len)
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 2 || string(writes[0]) != "4\n" || string(writes[1]) != "2\n" {
		t.Fatalf("unexpected writes: %q", writes)
	}

	// Huge count must stop with R0503 without allocating memory.
	hugeSrc := `fn main() {
    arena a(1073741824) {
        let n: i64 = 9223372036854775807
        let s: []i64 = alloc_zeroed(mut a, n)
        print(s.len)
    }
}
`
	_, stop = runProgramCollectWrites(t, hugeSrc)
	if stop == nil || stop.Code != "R0503" {
		t.Fatalf("huge count: got stop=%+v, want R0503", stop)
	}
}

func TestAllocArenaNegBeforeR0503(t *testing.T) {
	t.Parallel()
	// Rule 10.5, 11.2: with used=1 in arena(1), rounding to i64 alignment (8)
	// exceeds capacity, but negative n must still stop with R0501 before R0503.
	for _, tc := range []struct {
		name string
		stmt string
		col  int
	}{
		{"alloc_zeroed", "let s: []i64 = alloc_zeroed(mut a, -1)\n        print(pad.len + s.len)", 24},
		{"alloc_filled", "let s: []i64 = alloc_filled(mut a, -1, 0)\n        print(pad.len + s.len)", 24},
		{"alloc_list", "let s: List[i64] = alloc_list(mut a, -1)\n        print(pad.len + s.len)", 28},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := `fn main() {
    arena a(1) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        ` + tc.stmt + `
    }
}
`
			_, stop := runProgramCollectWrites(t, src)
			if stop == nil || stop.Code != "R0501" || stop.Pos.Line != 4 || stop.Pos.Col != tc.col {
				t.Fatalf("got stop=%+v, want R0501 at 4:%d", stop, tc.col)
			}
		})
	}
}

func TestRuntimeMemorySafetyChecks(t *testing.T) {
	t.Parallel()
	bin := buildInterpBin(t)

	// Static checks reject these programs (closed-arena escapes and rule 8.7
	// E5009 borrow conflicts); the interpreter's check.go does not enforce
	// those checks, so Run catches them as internal errors.
	internalCases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name:    "closed_arena_slice_read",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: []i32
    arena a(64) {
        var s: []i32 = alloc_zeroed(mut a, 4)
        leaked = s
    }
    print(leaked[0])
}
`,
		},
		{
			name:    "closed_arena_slice_write",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: []i32
    arena a(64) {
        var s: []i32 = alloc_zeroed(mut a, 4)
        leaked = s
    }
    leaked[0] = 1
}
`,
		},
		{
			name:    "closed_arena_slice_len",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: []i32
    arena a(64) {
        var s: []i32 = alloc_zeroed(mut a, 4)
        leaked = s
    }
    print(leaked.len)
}
`,
		},
		{
			name:    "closed_arena_list_len",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: List[i32]
    arena a(64) {
        var l: List[i32] = alloc_list(mut a, 4)
        leaked = l
    }
    print(leaked.len)
}
`,
		},
		{
			name:    "closed_arena_str_len",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: str
    arena a(64) {
        let s = copy_string(mut a, [65, 66])
        leaked = s
    }
    print(leaked.len)
}
`,
		},
		{
			name:    "closed_arena_list_clear",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: List[i32]
    arena a(64) {
        var l: List[i32] = alloc_list(mut a, 4)
        leaked = l
    }
    clear(mut leaked)
}
`,
		},
		{
			name:    "closed_arena_copy_string_src_slice",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: []u8
    arena a(64) {
        var s: []u8 = alloc_filled(mut a, 2, 65)
        leaked = s
    }
    arena b(64) {
        let s = copy_string(mut b, leaked)
        print(s)
    }
}
`,
		},
		{
			name:    "closed_arena_is_utf8_slice",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: []u8
    arena a(64) {
        var s: []u8 = alloc_filled(mut a, 2, 65)
        leaked = s
    }
    print(is_utf8(leaked))
}
`,
		},
		{
			name:    "closed_arena_is_utf8_list",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: List[u8]
    arena a(64) {
        var l: List[u8] = alloc_list(mut a, 4)
        append(mut l, 65)
        leaked = l
    }
    print(is_utf8(leaked))
}
`,
		},
		{
			name:    "closed_arena_returned_str_print",
			wantMsg: "access through closed arena",
			src: `fn leak() -> str {
    arena a(64) {
        let s = copy_string(mut a, [65, 66])
        return s
    }
}

fn main() {
    let s = leak()
    print(s)
}
`,
		},
		{
			name:    "closed_arena_leaked_str_print",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: str
    arena a(64) {
        let s = copy_string(mut a, [65, 66])
        leaked = s
    }
    print(leaked)
}
`,
		},
		{
			name:    "closed_arena_list_append",
			wantMsg: "access through closed arena",
			src: `fn main() {
    var leaked: List[i32]
    arena a(64) {
        var l: List[i32] = alloc_list(mut a, 4)
        leaked = l
    }
    append(mut leaked, 1)
}
`,
		},
		{
			name:    "closed_arena_borrowed_place",
			wantMsg: "access through closed arena",
			src: `fn bump(x: mut i32) {
    x += 1
}

fn main() {
    var leaked: []i32
    arena a(64) {
        var s: []i32 = alloc_zeroed(mut a, 4)
        leaked = s
    }
    bump(mut leaked[0])
}
`,
		},
		{
			name:    "overlapping_mut_mut_scalar",
			wantMsg: "conflicting borrows in call to swap",
			src: `fn swap(a: mut i32, b: mut i32) {
    let t = a
    a = b
    b = t
}

fn main() {
    var x: i32 = 1
    swap(mut x, mut x)
}
`,
		},
		{
			name:    "overlapping_mut_ref_scalar",
			wantMsg: "conflicting borrows in call to add_to",
			src: `fn add_to(a: mut i32, b: ref i32) {
    a += b
}

fn main() {
    var x: i32 = 1
    add_to(mut x, x)
}
`,
		},
		{
			name:    "overlapping_mut_struct_and_field",
			wantMsg: "conflicting borrows in call to f",
			src: `struct Point {
    x: i32
    y: i32
}

fn f(p: mut Point, x: ref i32) {
    p.x += x
}

fn main() {
    var p = Point{x: 1, y: 2}
    f(mut p, p.x)
}
`,
		},
		{
			name:    "overlapping_mut_same_array_element",
			wantMsg: "conflicting borrows in call to f",
			src: `fn f(a: mut i32, b: mut i32) {
    a += 1
    b += 1
}

fn main() {
    var arr: [2]i32 = [1, 2]
    let i: i64 = 1
    let j: i64 = 1
    f(mut arr[i], mut arr[j])
}
`,
		},
		{
			name:    "overlapping_mut_list_and_ref_slice",
			wantMsg: "conflicting borrows in call to f",
			src: `fn f(l: mut List[i32], s: ref []i32) {
    append(mut l, i32(s.len))
}

fn main() {
    arena a(64) {
        var l: List[i32] = alloc_list(mut a, 4)
        f(mut l, l)
    }
}
`,
		},
		{
			name:    "overlapping_mut_mut_arena",
			wantMsg: "conflicting borrows in call to f",
			src: `fn f(a: mut Arena, b: mut Arena) {
    let s: []u8 = alloc_zeroed(mut a, 1)
    let t: []u8 = alloc_zeroed(mut b, 1)
    print(s.len + t.len)
}

fn main() {
    arena a(64) {
        f(mut a, mut a)
    }
}
`,
		},
		{
			name:    "pending_borrow_list_elem_cleared_in_later_arg",
			wantMsg: "conflicting borrows in call to reset",
			src: `fn reset(xs: mut List[i64]) -> i64 {
    clear(mut xs)
    return 0
}

fn show(x: ref i64, ignored: i64) {
    print(x)
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 42)
        show(xs[0], reset(mut xs))
    }
}
`,
		},
		{
			name:    "pending_borrow_append_and_nested_reset",
			wantMsg: "conflicting borrows in call to reset",
			src: `fn reset(xs: mut List[i64]) -> i64 {
    clear(mut xs)
    return 1
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 42)
        append(mut xs, reset(mut xs))
    }
}
`,
		},
		{
			name:    "pending_borrow_builtin_alloc_conflicts_with_outer_mut_arena",
			wantMsg: "conflicting borrows in call to alloc_zeroed",
			src: `fn use_arena(a: mut Arena, s: ref []u8) {
    let t: []u8 = alloc_zeroed(mut a, s.len)
    print(t.len)
}

fn main() {
    arena a(64) {
        use_arena(mut a, alloc_zeroed(mut a, 2))
    }
}
`,
		},
		{
			name:    "pending_borrow_builtin_is_utf8_conflicts_with_outer_mut_elem",
			wantMsg: "conflicting borrows in call to is_utf8",
			src: `fn take(x: mut u8, ok: bool) {
    if ok {
        x = 66
    }
}

fn main() {
    arena a(64) {
        var xs: List[u8] = alloc_list(mut a, 4)
        append(mut xs, 65)
        take(mut xs[0], is_utf8(xs))
    }
}
`,
		},
		{
			name:    "pending_borrow_builtin_copy_string_conflicts_with_outer_mut_elem",
			wantMsg: "conflicting borrows in call to copy_string",
			src: `fn take(x: mut u8, n: i64) {
    x = u8(n)
}

fn main() {
    arena a(64) {
        var xs: List[u8] = alloc_list(mut a, 4)
        append(mut xs, 65)
        take(mut xs[0], copy_string(mut a, xs).len)
    }
}
`,
		},
	}

	for _, tc := range internalCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop := runProgramCollectWrites(t, tc.src)
			if stop == nil || !stop.IsInternal || stop.Msg != tc.wantMsg {
				t.Fatalf("Run: got stop=%+v, want IsInternal=true with Msg=%q", stop, tc.wantMsg)
			}
			// Also verify CLI exit code (3, differing from 0, 101, 103, 104) and stderr message.
			dir := t.TempDir()
			file := filepath.Join(dir, tc.name+".chi")
			if err := os.WriteFile(file, []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			cmd := exec.Command(bin, file)
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			var ee *exec.ExitError
			if err == nil || !errorAsExit(err, &ee) {
				t.Fatalf("CLI: expected non-zero exit, got err=%v", err)
			}
			code := ee.ExitCode()
			if code != 3 {
				t.Fatalf("CLI: exit code %d, want 3", code)
			}
			wantStderr := "internal: " + tc.wantMsg + "\n"
			if stderr.String() != wantStderr {
				t.Fatalf("CLI: stderr=%q, want %q", stderr.String(), wantStderr)
			}
		})
	}

	// Disjoint fields and multiple ref borrows must succeed.
	t.Run("disjoint_fields_and_double_ref_ok", func(t *testing.T) {
		t.Parallel()
		src := `struct Point {
    x: i32
    y: i32
}

fn add_y(x: mut i32, y: ref i32) {
    x += y
}

fn sum_refs(a: ref i32, b: ref i32) -> i32 {
    return a + b
}

fn main() {
    var p = Point{x: 3, y: 4}
    add_y(mut p.x, p.y)
    print(sum_refs(p.x, p.x))
}
`
		writes, stop := runProgramCollectWrites(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if len(writes) != 1 || string(writes[0]) != "14\n" {
			t.Fatalf("got writes=%q, want [\"14\\n\"]", writes)
		}
	})

	t.Run("pending_borrows_no_alarm", func(t *testing.T) {
		t.Parallel()
		noAlarmCases := []struct {
			name string
			src  string
			want []string
		}{
			{
				name: "nested_calls_disjoint_fields",
				src: `struct Pair {
    x: i64
    y: i64
}

fn bump(v: mut i64) -> i64 {
    v += 10
    return v
}

fn combine(a: mut i64, b: i64) {
    a += b
}

fn main() {
    var p = Pair{x: 1, y: 2}
    combine(mut p.x, bump(mut p.y))
    print(p.x)
    print(p.y)
}
`,
				want: []string{"13\n", "12\n"},
			},
			{
				name: "ref_beside_ref",
				src: `fn read_len(xs: ref []i64) -> i64 {
    return xs.len
}

fn add_ref(x: ref i64, extra: i64) -> i64 {
    return x + extra
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 40)
        append(mut xs, 2)
        print(add_ref(xs[0], read_len(xs)))
    }
}
`,
				want: []string{"42\n"},
			},
			{
				name: "recursion_passes_on_mut_param",
				src: `fn fill_down(xs: mut List[i64], n: i64) {
    if n == 0 {
        return
    }
    append(mut xs, n)
    fill_down(mut xs, n - 1)
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        fill_down(mut xs, 3)
        print(xs.len)
        print(xs[0] + xs[1] + xs[2])
    }
}
`,
				want: []string{"3\n", "6\n"},
			},
			{
				// Rule 8.7 rejects these statements, but each borrow has ended
				// before the next one starts, so there is no wrong access.
				name: "nested_call_same_arena_and_list_after_finished_arg",
				src: `fn alloc_n(a: mut Arena, n: i64) -> i64 {
    let s: []u8 = alloc_zeroed(mut a, n)
    return s.len
}

fn use_arena_after(prev: i64, a: mut Arena) -> i64 {
    let s: []u8 = alloc_zeroed(mut a, prev)
    return s.len
}

fn push_and_len(xs: mut List[i64], v: i64) -> i64 {
    append(mut xs, v)
    return xs.len
}

fn use_list_after(prev: i64, xs: mut List[i64]) -> i64 {
    append(mut xs, prev)
    return xs.len
}

fn sum2(x: i64, y: i64) -> i64 {
    return x + y
}

fn main() {
    arena a(128) {
        print(use_arena_after(alloc_n(mut a, 3), mut a))
        var xs: List[i64] = alloc_list(mut a, 6)
        print(use_list_after(push_and_len(mut xs, 10), mut xs))
        print(sum2(push_and_len(mut xs, 20), push_and_len(mut xs, 30)))
    }
}
`,
				want: []string{"3\n", "2\n", "7\n"},
			},
		}

		for _, tc := range noAlarmCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				writes, stop := runProgramCollectWrites(t, tc.src)
				if stop != nil {
					t.Fatalf("unexpected stop: %+v", stop)
				}
				if len(writes) != len(tc.want) {
					t.Fatalf("got %d writes (%q), want %d (%q)", len(writes), writes, len(tc.want), tc.want)
				}
				for i, w := range tc.want {
					if string(writes[i]) != w {
						t.Fatalf("write[%d] = %q, want %q", i, string(writes[i]), w)
					}
				}
			})
		}
	})
}

// TestManyGlobalConstantsCheckWork counts allocations, not time: evaluating a
// constant must not copy the other globals, which would take about n*n of them.
// It does not run in parallel, because the count covers the whole process.
func TestManyGlobalConstantsCheckWork(t *testing.T) {
	const n = 20000
	var sb strings.Builder
	sb.Grow(n * 24)
	sb.WriteString("let c0: i64 = 1\n")
	for i := 1; i < n; i++ {
		fmt.Fprintf(&sb, "let c%d: i64 = c%d + 1\n", i, i-1)
	}
	fmt.Fprintf(&sb, "fn main() {\n    print(c%d)\n}\n", n-1)

	toks, err := interp.Lex([]byte(sb.String()))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cp, err := interp.Check(prog)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if allocs := after.Mallocs - before.Mallocs; allocs > 100*n {
		t.Fatalf("Check of %d global constants made %d allocations, want at most %d", n, allocs, 100*n)
	}
	var writes [][]byte
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	want := fmt.Sprintf("%d\n", n)
	if len(writes) != 1 || string(writes[0]) != want {
		t.Fatalf("got writes=%q, want [%q]", writes, want)
	}
}

func TestClosedArenaDropsMemoryDuringRecursion(t *testing.T) {
	useStandardGC(t)
	const (
		depth     = 16
		chunkSize = 16 * 1024 * 1024 // 16 MiB per frame; 256 MiB total across active stack frames
	)
	src := fmt.Sprintf(`fn rec(n: i64) {
    if n == 0 {
        print(0)
        return
    }
    arena a(%d) {
        var s: []u8 = alloc_zeroed(mut a, %d)
        s[0] = u8(n)
        s[%d] = u8(n)
    }
    rec(n - 1)
}

fn main() {
    rec(%d)
}
`, chunkSize, chunkSize, chunkSize-1, depth)

	cp := checkProgram(t, src)
	runtime.GC()
	runtime.GC()
	var before, atLeaf runtime.MemStats
	runtime.ReadMemStats(&before)

	var writes [][]byte
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&atLeaf)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 1 || string(writes[0]) != "0\n" {
		t.Fatalf("got writes=%q, want [\"0\\n\"]", writes)
	}
	const maxRetained = 64 * 1024 * 1024 // far below 256 MiB if closed arenas had retained memory
	if atLeaf.HeapAlloc > before.HeapAlloc+maxRetained {
		t.Fatalf("closed arenas retained memory: HeapAlloc=%d (before=%d, delta=%d), want delta <= %d",
			atLeaf.HeapAlloc, before.HeapAlloc, atLeaf.HeapAlloc-before.HeapAlloc, maxRetained)
	}

	// Verify with a tracking allocator that every closed arena is released before recursing.
	var allocCount, freeCount int
	var liveBytes, liveAtLeaf int64
	writes = nil
	stop = interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			liveAtLeaf = liveBytes
			return nil
		},
		AllocArena: func(size int64) ([]byte, error) {
			allocCount++
			liveBytes += size
			return make([]byte, size), nil
		},
		FreeArena: func(buf []byte) {
			freeCount++
			liveBytes -= int64(len(buf))
		},
	})
	if stop != nil {
		t.Fatalf("tracking run: unexpected stop: %+v", stop)
	}
	if len(writes) != 1 || string(writes[0]) != "0\n" {
		t.Fatalf("tracking run: got writes=%q, want [\"0\\n\"]", writes)
	}
	if allocCount != depth || freeCount != depth {
		t.Fatalf("allocCount=%d freeCount=%d, want %d each", allocCount, freeCount, depth)
	}
	if liveAtLeaf != 0 {
		t.Fatalf("live arena bytes at leaf = %d, want 0", liveAtLeaf)
	}
}

// Requests for no elements take no space (10.5), so however many an open
// arena serves, they must not pile up in the interpreter either.
func TestEmptyRequestsRetainNoMemory(t *testing.T) {
	useStandardGC(t)
	cp := checkProgram(t, `fn main() {
    arena a(0) {
        for i in 0..500000 {
            let s: []u8 = alloc_zeroed(mut a, 0)
        }
        print(1)
    }
}
`)
	runtime.GC()
	var before, atPrint runtime.MemStats
	runtime.ReadMemStats(&before)
	var writes [][]byte
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			runtime.GC()
			runtime.ReadMemStats(&atPrint)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if len(writes) != 1 || string(writes[0]) != "1\n" {
		t.Fatalf("got writes=%q, want [\"1\\n\"]", writes)
	}
	const maxRetained = 8 * 1024 * 1024 // 500,000 records would take over 20 MiB
	if atPrint.HeapAlloc > before.HeapAlloc+maxRetained {
		t.Fatalf("empty requests retained %d bytes, want at most %d", atPrint.HeapAlloc-before.HeapAlloc, maxRetained)
	}
}

func TestArenaOSRefusalStopsWithMemErr(t *testing.T) {
	t.Parallel()

	t.Run("refused_at_opening_keeps_prior_output", func(t *testing.T) {
		t.Parallel()
		cp := checkProgram(t, `fn main() {
    print(1)
    arena a(64) {
        print(2)
    }
    print(3)
}
`)
		var writes [][]byte
		stop := interp.Run(cp, interp.RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				writes = append(writes, append([]byte(nil), b...))
				return nil
			},
			AllocArena: func(int64) ([]byte, error) {
				return nil, errors.New("os refused memory")
			},
			FreeArena: func([]byte) {},
		})
		if stop == nil || !stop.IsMemErr || stop.IsWriteErr || stop.IsInternal || stop.Code != "" {
			t.Fatalf("got stop=%+v, want IsMemErr=true only", stop)
		}
		if len(writes) != 1 || string(writes[0]) != "1\n" {
			t.Fatalf("got writes=%q, want [\"1\\n\"]", writes)
		}
	})

	t.Run("refused_on_second_arena_releases_first", func(t *testing.T) {
		t.Parallel()
		cp := checkProgram(t, `fn main() {
    arena a(64) {
        print(10)
        arena b(64) {
            print(20)
        }
    }
    print(30)
}
`)
		var writes [][]byte
		var allocs, frees int
		stop := interp.Run(cp, interp.RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				writes = append(writes, append([]byte(nil), b...))
				return nil
			},
			AllocArena: func(size int64) ([]byte, error) {
				allocs++
				if allocs == 2 {
					return nil, errors.New("os refused second arena")
				}
				return make([]byte, size), nil
			},
			FreeArena: func([]byte) {
				frees++
			},
		})
		if stop == nil || !stop.IsMemErr {
			t.Fatalf("got stop=%+v, want IsMemErr=true", stop)
		}
		if len(writes) != 1 || string(writes[0]) != "10\n" {
			t.Fatalf("got writes=%q, want [\"10\\n\"]", writes)
		}
		if frees != 1 {
			t.Fatalf("frees=%d, want 1 (first arena must be released on unwind)", frees)
		}
	})
}

func TestManyOneByteRequestsRetainBoundedMemory(t *testing.T) {
	useStandardGC(t)
	const count = 1000000
	src := fmt.Sprintf(`fn main() {
    arena a(%d) {
        var sum: i64 = 0
        for i in 0..%d {
            var s: []u8 = alloc_zeroed(mut a, 1)
            s[0] = u8(i %% 251)
            sum += i64(s[0])
        }
        print(sum)
    }
}
`, count, count)
	cp := checkProgram(t, src)
	runtime.GC()
	runtime.GC()
	var before, atPrint runtime.MemStats
	runtime.ReadMemStats(&before)
	var writes [][]byte
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			writes = append(writes, append([]byte(nil), b...))
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&atPrint)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	var wantSum int64
	for i := int64(0); i < count; i++ {
		wantSum += i % 251
	}
	want := fmt.Sprintf("%d\n", wantSum)
	if len(writes) != 1 || string(writes[0]) != want {
		t.Fatalf("got writes=%q, want [%q]", writes, want)
	}
	const maxRetained = 8 * 1024 * 1024 // 1,000,000 separate memObj records would exceed 50 MiB
	if atPrint.HeapAlloc > before.HeapAlloc+maxRetained {
		t.Fatalf("one-byte requests retained %d bytes, want at most %d",
			atPrint.HeapAlloc-before.HeapAlloc, maxRetained)
	}
}

func TestArenaViewsDistinguishableAndZeroed(t *testing.T) {
	t.Parallel()

	t.Run("distinct_live_views_including_empty_do_not_conflict", func(t *testing.T) {
		t.Parallel()
		src := `fn two_slices(a: mut []i32, b: ref []i32) -> i64 {
    return a.len + b.len
}

fn two_lists(a: mut List[i32], b: ref List[i32]) -> i64 {
    return a.len + b.len
}

fn slice_and_list(a: mut []i32, b: ref List[i32]) -> i64 {
    return a.len + b.len
}

fn main() {
    arena ar(128) {
        var e1: []i32 = alloc_zeroed(mut ar, 0)
        var e2: []i32 = alloc_zeroed(mut ar, 0)
        var s1: []i32 = alloc_filled(mut ar, 2, 7)
        var s2: []i32 = alloc_zeroed(mut ar, 2)
        var l1: List[i32] = alloc_list(mut ar, 0)
        var l2: List[i32] = alloc_list(mut ar, 4)
        append(mut l2, 9)
        print(two_slices(mut e1, e2))
        print(two_slices(mut e1, s1))
        print(two_slices(mut s1, s2))
        print(two_lists(mut l1, l2))
        print(slice_and_list(mut e1, l2))
        print(s1[0] + s2[0] + l2[0])
    }
}
`
		writes, stop := runProgramCollectWrites(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		const want = "0\n2\n4\n1\n1\n16\n"
		if got := string(bytes.Join(writes, nil)); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("forwarded_empty_views_over_two_levels_do_not_conflict", func(t *testing.T) {
		t.Parallel()
		src := `fn leaf_slices(a: ref []i32, b: mut []i32) -> i64 {
    b[0] += 1
    return a.len + i64(b[0])
}

fn mid_slices(a: ref []i32, b: mut []i32) -> i64 {
    return leaf_slices(a, mut b)
}

fn top_slices(a: ref []i32, b: mut []i32) -> i64 {
    return mid_slices(a, mut b)
}

fn leaf_str(s: ref str, b: mut []i32) -> i64 {
    b[0] += 1
    return s.len + i64(b[0])
}

fn mid_str(s: ref str, b: mut []i32) -> i64 {
    return leaf_str(s, mut b)
}

fn top_str(s: ref str, b: mut []i32) -> i64 {
    return mid_str(s, mut b)
}

fn leaf_empty_mut(a: ref []i32, b: mut []i32) -> i64 {
    return a.len + b.len
}

fn mid_empty_mut(a: ref []i32, b: mut []i32) -> i64 {
    return leaf_empty_mut(a, mut b)
}

fn top_empty_mut(a: ref []i32, b: mut []i32) -> i64 {
    return mid_empty_mut(a, mut b)
}

fn main() {
    arena ar(128) {
        let cap0_list: List[i32] = alloc_list(mut ar, 0)
        let empty_slice: []i32 = alloc_zeroed(mut ar, 0)
        let empty_bytes: []u8 = alloc_zeroed(mut ar, 0)
        let empty_str: str = copy_string(mut ar, empty_bytes)
        var non_empty: []i32 = alloc_filled(mut ar, 2, 10)
        let cap4_empty_list: List[i32] = alloc_list(mut ar, 4)
        var zero_arr_slice: [][0]i32 = alloc_zeroed(mut ar, 1)
        var zero_arr: [0]i32 = []

        print(top_slices(cap0_list, mut non_empty))
        print(top_slices(cap4_empty_list, mut non_empty))
        print(top_slices(empty_slice, mut non_empty))
        print(top_str(empty_str, mut non_empty))
        print(top_str("", mut non_empty))
        print(top_slices(zero_arr, mut non_empty))
        print(top_slices(zero_arr_slice[0], mut non_empty))
        print(top_empty_mut(empty_slice, mut zero_arr_slice[0]))
        print(top_empty_mut(cap0_list, mut zero_arr))
    }
}
`
		writes, stop := runProgramCollectWrites(t, src)
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		const want = "11\n12\n13\n14\n15\n16\n17\n0\n0\n"
		if got := string(bytes.Join(writes, nil)); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("same_empty_view_still_conflicts", func(t *testing.T) {
		t.Parallel()
		// Static checks reject these programs (E5009, rule 8.7); the
		// interpreter's check.go does not enforce E5009, so Run catches
		// each aliasing conflict as an internal error.
		for _, tc := range []struct {
			name    string
			src     string
			wantMsg string
		}{
			{
				name: "empty_slice",
				src: `fn f(a: mut []i32, b: ref []i32) {}
fn main() {
    arena ar(64) {
        var e: []i32 = alloc_zeroed(mut ar, 0)
        f(mut e, e)
    }
}
`,
				wantMsg: "conflicting borrows in call to f",
			},
			{
				name: "empty_list",
				src: `fn f(a: mut List[i32], b: ref List[i32]) {}
fn main() {
    arena ar(64) {
        var l: List[i32] = alloc_list(mut ar, 0)
        f(mut l, l)
    }
}
`,
				wantMsg: "conflicting borrows in call to f",
			},
			{
				name: "forwarded_empty_list_cap0_as_slice",
				src: `fn leaf(a: mut []i32, b: ref []i32) {}
fn mid(s: mut []i32) {
    leaf(mut s, s)
}
fn top(s: mut []i32) {
    mid(mut s)
}
fn main() {
    arena ar(64) {
        var l: List[i32] = alloc_list(mut ar, 0)
        top(mut l)
    }
}
`,
				wantMsg: "conflicting borrows in call to leaf",
			},
			{
				name: "forwarded_empty_list_cap4_as_slice",
				src: `fn leaf(a: mut []i32, b: ref []i32) {}
fn mid(s: mut []i32) {
    leaf(mut s, s)
}
fn top(s: mut []i32) {
    mid(mut s)
}
fn main() {
    arena ar(64) {
        var l: List[i32] = alloc_list(mut ar, 4)
        top(mut l)
    }
}
`,
				wantMsg: "conflicting borrows in call to leaf",
			},
			{
				name: "forwarded_empty_slice",
				src: `fn leaf(a: mut []i32, b: ref []i32) {}
fn mid(s: mut []i32) {
    leaf(mut s, s)
}
fn top(s: mut []i32) {
    mid(mut s)
}
fn main() {
    arena ar(64) {
        var e: []i32 = alloc_zeroed(mut ar, 0)
        top(mut e)
    }
}
`,
				wantMsg: "conflicting borrows in call to leaf",
			},
			{
				name: "zero_len_array_direct",
				src: `fn f(a: mut []i32, b: ref []i32) {}
fn main() {
    var a: [0]i32 = []
    f(mut a, a)
}
`,
				wantMsg: "conflicting borrows in call to f",
			},
			{
				name: "forwarded_zero_len_array_as_slice",
				src: `fn leaf(a: mut []i32, b: ref []i32) {}
fn mid(s: mut []i32) {
    leaf(mut s, s)
}
fn top(s: mut []i32) {
    mid(mut s)
}
fn main() {
    var a: [0]i32 = []
    top(mut a)
}
`,
				wantMsg: "conflicting borrows in call to leaf",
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
	})

	t.Run("unsupported_platform_refuses_to_build", func(t *testing.T) {
		t.Parallel()
		// Rule 1.3 supports only macOS and Linux; rule 11.7 requires arena
		// allocation to be able to report OS refusal, so the interpreter
		// must not build on unsupported platforms.
		cmd := exec.Command("go", "build", ".")
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("go build for GOOS=windows succeeded unexpectedly:\n%s", out)
		}
		for _, name := range []string{"osAllocArena", "osFreeArena"} {
			if !strings.Contains(string(out), "undefined: "+name) {
				t.Errorf("go build for GOOS=windows failed for another reason than the missing %s:\n%s", name, out)
			}
		}
	})

	t.Run("alloc_zeroed_clears_dirty_arena_memory", func(t *testing.T) {
		t.Parallel()
		cp := checkProgram(t, `fn main() {
    arena ar(64) {
        let a: []u8 = alloc_zeroed(mut ar, 3)
        let b: []i64 = alloc_zeroed(mut ar, 2)
        print(i64(a[0]) + i64(a[2]) + b[0] + b[1])
    }
}
`)
		var writes [][]byte
		stop := interp.Run(cp, interp.RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				writes = append(writes, append([]byte(nil), b...))
				return nil
			},
			AllocArena: func(size int64) ([]byte, error) {
				buf := make([]byte, size)
				for i := range buf {
					buf[i] = 0xAA
				}
				return buf, nil
			},
			FreeArena: func([]byte) {},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if len(writes) != 1 || string(writes[0]) != "0\n" {
			t.Fatalf("got writes=%q, want [\"0\\n\"]", writes)
		}
	})
}

func TestDeepExpressionRecursionStopsR0401(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		src      string
		wantLine int
		wantCol  int
	}{
		{
			name: "nested_parens",
			src: "fn f() -> i64 {\n" +
				"    return " + strings.Repeat("(", 200) + "f()" + strings.Repeat(")", 200) + "\n" +
				"}\n\nfn main() {\n    let x = f()\n    print(x)\n}\n",
			wantLine: 2,
			wantCol:  11 + 200 + 1,
		},
		{
			name: "nested_array_lit_index",
			src: "fn f() -> i8 {\n" +
				"    return " + strings.Repeat("[", 64) + "f()" + strings.Repeat("][0]", 64) + "\n" +
				"}\n\nfn main() {\n    let x = f()\n    print(x)\n}\n",
			wantLine: 2,
			wantCol:  11 + 64 + 1,
		},
		{
			name: "nested_struct_lit_field",
			src: "struct Box {\n    v: i8\n}\n\nfn f() -> i8 {\n" +
				"    return " + strings.Repeat("Box{v: ", 64) + "f()" + strings.Repeat("}.v", 64) + "\n" +
				"}\n\nfn main() {\n    let x = f()\n    print(x)\n}\n",
			wantLine: 6,
			wantCol:  11 + 64*len("Box{v: ") + 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop := runProgramCollectWrites(t, tc.src)
			if stop == nil {
				t.Fatalf("expected R0401 stop, got nil")
			}
			if stop.Code != "R0401" {
				t.Fatalf("got stop %+v, want R0401", stop)
			}
			if stop.Pos.Line != tc.wantLine || stop.Pos.Col != tc.wantCol {
				t.Fatalf("got pos %d:%d, want %d:%d", stop.Pos.Line, stop.Pos.Col, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestNestedArenasBudgetReturnOnBreakContinueReturn(t *testing.T) {
	t.Parallel()
	// Each arena takes 256 MiB; 4 open at once is the full 1 GiB budget.
	// Returning, breaking, and continuing out of 4 nested arenas must return
	// the entire budget so a subsequent 1 GiB arena succeeds.
	src := `fn ret_nested() -> i64 {
    arena a(268435456) {
        arena b(268435456) {
            arena c(268435456) {
                arena d(268435456) {
                    let s: []u8 = alloc_zeroed(mut d, 8)
                    return s.len
                }
            }
        }
    }
}

fn main() {
    print(ret_nested())
    for i in 0..4 {
        print(10 + i)
        arena a(268435456) {
            arena b(268435456) {
                arena c(268435456) {
                    arena d(268435456) {
                        if i < 2 {
                            continue
                        }
                        break
                    }
                }
            }
        }
    }
    var n: i64 = 0
    for n < 3 {
        n += 1
        print(20 + n)
        arena a(536870912) {
            arena b(536870912) {
                if n == 1 {
                    continue
                }
                break
            }
        }
    }
    arena full(1073741824) {
        let s: []u8 = alloc_zeroed(mut full, 3)
        print(s.len)
    }
}
`
	writes, stop := runProgramCollectWrites(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	// Both loops go on after continue and end at the first break.
	const want = "8\n10\n11\n12\n21\n22\n3\n"
	if got := string(bytes.Join(writes, nil)); got != want {
		t.Fatalf("got writes %q, want %q", got, want)
	}
}

// 3, 6.3: the operators of a chain apply from the inside out, also around a
// literal with a folded sign.
func TestUnaryChainOrder(t *testing.T) {
	t.Parallel()
	writes, stop := runProgramCollectWrites(t, `fn main() {
    let x: i64 = 5
    let whole: i64 = -~-7
    let float: f64 = - -1.5
    print(-~x)
    print(~-x)
    print(whole)
    print(float)
    print(not not (x == 5))
}
`)
	if stop != nil {
		t.Fatalf("unexpected stop: %v", stop)
	}
	const want = "6\n4\n-6\n1.5\ntrue\n"
	if got := string(bytes.Join(writes, nil)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// 6.5, 13.2: a stop in a chain is at its own operator, not at the first one.
func TestUnaryChainStopPosition(t *testing.T) {
	t.Parallel()
	_, stop := runProgramCollectWrites(t, `fn main() {
    var x: i8 = -128
    print(~-x)
}
`)
	if stop == nil || stop.Code != "R0101" || stop.Pos.Line != 3 || stop.Pos.Col != 12 {
		t.Fatalf("got %+v, want R0101 at 3:12", stop)
	}
}

func TestStringPrintReusesBuffer(t *testing.T) {
	// 12.4: printing a 1 MiB string 16 times reuses one output buffer and
	// allocates less than 3 MB; a failed write still stops with IsWriteErr.
	const prints = 16
	const strLen = 1 << 20
	payload := strings.Repeat("x", strLen)
	src := "fn main() {\n    let s = \"" + payload + "\"\n    for i in 0..16 {\n        print(s)\n    }\n}\n"
	cp := checkProgram(t, src)

	var count int
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	stop := interp.Run(cp, interp.RunOptions{
		WriteLine: func(b []byte) error {
			if len(b) != strLen+1 || b[0] != 'x' || b[strLen-1] != 'x' || b[strLen] != '\n' {
				return errors.New("unexpected print bytes")
			}
			count++
			return nil
		},
	})
	runtime.ReadMemStats(&after)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if count != prints {
		t.Fatalf("got %d prints, want %d", count, prints)
	}
	allocDelta := after.TotalAlloc - before.TotalAlloc
	t.Logf("16 prints of 1 MiB string: Run TotalAlloc delta = %d bytes (%.2f MB)", allocDelta, float64(allocDelta)/1e6)
	const maxAlloc = 3_000_000
	if allocDelta >= maxAlloc {
		t.Fatalf("Run allocated %d bytes (%.2f MB), want < %d bytes (3 MB)", allocDelta, float64(allocDelta)/1e6, maxAlloc)
	}

	// Failed write keeps IsWriteErr behavior (12.4).
	var calls int
	stop = interp.Run(cp, interp.RunOptions{
		WriteLine: func(b []byte) error {
			calls++
			if calls == 3 {
				return errors.New("broken pipe")
			}
			return nil
		},
	})
	if stop == nil || !stop.IsWriteErr {
		t.Fatalf("got stop=%+v, want IsWriteErr=true", stop)
	}
	if calls != 3 {
		t.Fatalf("WriteLine called %d times, want 3", calls)
	}
}
