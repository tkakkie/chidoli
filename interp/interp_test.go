package interp_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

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

	usageCases := []struct {
		name string
		args []string
	}{
		{"no_args", nil},
		{"two_files", []string{okFile, okFile}},
		{"repeated_virtual_clock", []string{okFile, "--virtual-clock", "--virtual-clock"}},
		{"unknown_option", []string{okFile, "--unknown"}},
		{"equals_option", []string{"--virtual-clock=1", okFile}},
		{"dash_file", []string{"-ok.chi"}},
		{"bad_extension", []string{badExt}},
		{"dot_chi_only", []string{dotChi}},
		{"trailing_slash", []string{okFile + "/"}},
		{"control_byte_in_path", []string{filepath.Join(dir, "a\x01.chi")}},
		{"missing_file", []string{filepath.Join(dir, "missing.chi")}},
		{"directory_as_file", []string{dirChi}},
	}
	for _, tc := range usageCases {
		t.Run("usage_"+tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(bin, tc.args...)
			err := cmd.Run()
			var ee *exec.ExitError
			if err == nil || !errorAsExit(err, &ee) || ee.ExitCode() != 2 {
				t.Fatalf("args %v: got err=%v, want exit code 2", tc.args, err)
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

func errorAsExit(err error, target **exec.ExitError) bool {
	if ee, ok := err.(*exec.ExitError); ok {
		*target = ee
		return true
	}
	return false
}
