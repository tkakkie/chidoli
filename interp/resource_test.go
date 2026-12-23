package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runResSrc(t testing.TB, src string) (string, *StopError) {
	t.Helper()
	var out strings.Builder
	stop := Run(mustCheck(t, src), RunOptions{WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	return out.String(), stop
}

// TestResourceMovePositions checks 26.2, 26.3, 26.6 and 27.4: `move x` in
// every allowed position (user and extern arguments, Some, Ok, ok_or, after
// `=` of let and var, after return, after match, and in arguments of defer
// where the move happens when the deferred call runs).
func TestResourceMovePositions(t *testing.T) {
	t.Parallel()
	const src = `resource File

extern "open_file" fn open_file(name: ref str) -> Option[File]
extern "read_file" fn read_file(f: ref File) -> i64
extern "bump_file" fn bump_file(f: mut File)
extern "close_file" fn close_file(f: move File)

fn wrap_some(f: move File) -> Option[File] {
    return Some(move f)
}

fn wrap_ok(f: move File) -> Result[File, i64] {
    let other = move f
    return Ok(move other)
}

fn pass_through(opt: move Option[File]) -> Option[File] {
    return move opt
}

fn finish_result(r: move Result[File, i64]) {
    match move r {
        Ok(f) {
            close_file(move f)
        }
        Err(e) {
            print(e)
        }
    }
}

fn defer_nested_arg(f: move File) {
    close_file(move f)
}

fn run_result() -> Result[i64, i64] {
    let f3 = ok_or(open_file("three"), 77)?
    match wrap_ok(move f3) {
        Ok(f3_unwrapped) {
            close_file(move f3_unwrapped)
            return Ok(1)
        }
        Err(e) {
            return Err(e)
        }
    }
}

fn run_all() -> Option[i64] {
    // 1. After = (var), ref/mut after defer, move in defer runs on exit.
    var f1 = open_file("one")?
    defer defer_nested_arg(move f1)
    print(read_file(f1))
    bump_file(mut f1)

    // 2. move into Some, pass_through, ok_or, match, and extern close.
    let f2 = open_file("two")?
    let opt2 = pass_through(wrap_some(move f2))
    let res2 = ok_or(move opt2, 99)
    finish_result(move res2)

    // 3. move into let, Ok, return, and ? on Result[File, i64].
    match run_result() {
        Ok(v) {
            return Some(v)
        }
        Err(e) {
            print(e)
            return None
        }
    }
}

fn main() {
    match run_all() {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}
`
	body := strings.Join([]string{
		"call open_file x6f6e65 = #1",
		"call read_file #1 = 42",
		"call bump_file #1 =",
		"call open_file x74776f = #2",
		"call close_file #2 =",
		"call open_file x7468726565 = #3",
		"call close_file #3 =",
		"call close_file #1 =",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "42\n1\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestResourceOwnersThroughControlFlow checks 26.3, 26.5, 26.6 and 27.4:
// owners moving through functions, match, ?, loops (break/continue), and
// nested defers, with hand-written open/close records where the order and
// resource number of each close proves which resource was closed.
func TestResourceOwnersThroughControlFlow(t *testing.T) {
	t.Parallel()
	const src = `resource File

extern "open_file" fn open_file(tag: i64) -> Option[File]
extern "close_file" fn close_file(f: move File)

fn try_open_two(a: i64, b: i64) -> Option[i64] {
    let fa = open_file(a)?
    defer close_file(move fa)
    let fb = open_file(b)?
    defer close_file(move fb)
    return Some(a + b)
}

fn main() {
    // Both open (#1, #2); defers close in reverse order: #2 then #1.
    match try_open_two(10, 20) {
        Some(s) {
            print(s)
        }
        None {
            print(-1)
        }
    }
    // First opens (#3), second returns none; ? runs defer closing #3,
    // and none does not advance the next resource number.
    match try_open_two(30, 40) {
        Some(s) {
            print(s)
        }
        None {
            print(0)
        }
    }
    // Loop with defer, continue, and break: #4 (continue), #5 (normal), #6 (break).
    for i in 0..4 {
        let fl = open_file(i)
        match move fl {
            Some(f) {
                defer close_file(move f)
                if i == 0 {
                    continue
                }
                if i == 2 {
                    break
                }
            }
            None {
                print(999)
            }
        }
    }
}
`
	body := strings.Join([]string{
		"call open_file 10 = #1",
		"call open_file 20 = #2",
		"call close_file #2 =",
		"call close_file #1 =",
		"call open_file 30 = #3",
		"call open_file 40 = none",
		"call close_file #3 =",
		"call open_file 0 = #4",
		"call close_file #4 =",
		"call open_file 1 = #5",
		"call close_file #5 =",
		"call open_file 2 = #6",
		"call close_file #6 =",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "30\n0\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestResourceMixedParamsReplay checks 27.1, 27.2 and 27.4: ref R, mut R and
// move R combined with primitive, ref str, mut T, ref []T and mut []T in one
// call, verifying nothing is written after `=` for mut R.
func TestResourceMixedParamsReplay(t *testing.T) {
	t.Parallel()
	const src = `resource File

extern "open_f" fn open_f(name: ref str) -> Option[File]
extern "mix_res" fn mix_res(k: i32, r: ref File, out_n: mut i64, m: mut File, xs: ref []u8, buf: mut []u8, dead: move File) -> Option[File]
extern "close_f" fn close_f(f: move File)

fn main() {
    let f1 = open_f("a")
    var f2 = open_f("b")
    let f3 = open_f("c")
    match move f1 {
        Some(a) {
            match move f2 {
                Some(b_val) {
                    var b = move b_val
                    match move f3 {
                        Some(c) {
                            var out_n: i64 = 1
                            var buf: [2]u8 = [0, 0]
                            let f4 = mix_res(7, a, mut out_n, mut b, [3, 4], mut buf, move c)
                            print(out_n)
                            print(buf[0])
                            print(buf[1])
                            match move f4 {
                                Some(d) {
                                    close_f(move d)
                                }
                                None {}
                            }
                            close_f(move b)
                            close_f(move a)
                        }
                        None {
                            close_f(move b)
                            close_f(move a)
                        }
                    }
                }
                None {
                    match move f3 {
                        Some(c) {
                            close_f(move c)
                        }
                        None {}
                    }
                    close_f(move a)
                }
            }
        }
        None {
            match move f2 {
                Some(b) {
                    close_f(move b)
                }
                None {}
            }
            match move f3 {
                Some(c) {
                    close_f(move c)
                }
                None {}
            }
        }
    }
}
`
	body := strings.Join([]string{
		"call open_f x61 = #1",
		"call open_f x62 = #2",
		"call open_f x63 = #3",
		// mix_res: k=7, r=#1, out_n=1(8B), m=#2, xs=[3,4], buf=[0,0], dead=#3
		// result=#4, then out_n=42, buf=[65,66] (nothing for m: mut File).
		"call mix_res 7 #1 x0100000000000000 #2 x0304 x0000 #3 = #4 x2a00000000000000 x4142",
		"call close_f #4 =",
		"call close_f #2 =",
		"call close_f #1 =",
		"",
	}, "\n")
	out, stop := replaySrc(t, src, recordOf(src, body))
	want := "42\n65\n66\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestResourceReplayMismatch checks 18.4 and 27.4: every way a record `call`
// line with resources can fail to fit stops with R0601 at the call.
func TestResourceReplayMismatch(t *testing.T) {
	t.Parallel()
	const base = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "peek_f" fn peek_f(f: ref File)
extern "touch_f" fn touch_f(f: mut File)
extern "read_f" fn read_f(f: mut File, out: mut []u8) -> i64
extern "close_f" fn close_f(f: move File)
`
	cases := []struct {
		name string
		main string
		rec  string
		line int
	}{
		{
			name: "move_arg_wrong_number",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall close_f #2 =\n",
			line: 11,
		},
		{
			name: "ref_arg_wrong_number",
			main: `fn main() {
    match open_f() {
        Some(f) {
            peek_f(f)
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall peek_f #2 =\ncall close_f #1 =\n",
			line: 11,
		},
		{
			name: "mut_arg_wrong_number",
			main: `fn main() {
    match open_f() {
        Some(f_val) {
            var f = move f_val
            touch_f(mut f)
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall touch_f #2 =\ncall close_f #1 =\n",
			line: 12,
		},
		{
			name: "arg_prefix_number_mismatch",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall close_f #10 =\n",
			line: 11,
		},
		{
			name: "arg_none_instead_of_num",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall close_f none =\n",
			line: 11,
		},
		{
			name: "result_skips_number",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #2\n",
			line: 9,
		},
		{
			name: "result_reuses_number_after_close",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall close_f #1 =\ncall open_f = #1\n",
			line: 15,
		},
		{
			name: "result_skips_after_none",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = none\ncall open_f = #2\n",
			line: 15,
		},
		{
			name: "result_not_resource_or_none",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = 1\n",
			line: 9,
		},
		{
			name: "result_missing",
			main: `fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f =\n",
			line: 9,
		},
		{
			name: "extra_word_for_mut_resource_void",
			main: `fn main() {
    match open_f() {
        Some(f_val) {
            var f = move f_val
            touch_f(mut f)
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall touch_f #1 = #1\ncall close_f #1 =\n",
			line: 12,
		},
		{
			name: "extra_word_for_mut_resource_with_slice",
			main: `fn main() {
    match open_f() {
        Some(f_val) {
            var f = move f_val
            var buf: [1]u8 = [0]
            let n = read_f(mut f, mut buf)
            print(n)
            close_f(move f)
        }
        None {}
    }
}`,
			rec:  "call open_f = #1\ncall read_f #1 x00 = 1 #1 x2a\ncall close_f #1 =\n",
			line: 13,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := base + tc.main + "\n"
			_, stop := replaySrc(t, src, recordOf(src, tc.rec))
			if stop == nil || stop.Code != "R0601" {
				t.Fatalf("got stop %v, want R0601", place(stop))
			}
			if stop.Pos.Line != tc.line {
				t.Fatalf("got R0601 at line %d, want line %d", stop.Pos.Line, tc.line)
			}
		})
	}
}

// TestResourceRecordSyntaxValidation checks 18.4 and 27.4: pre-run record
// validation accepts `#1..#(2^63-1)` and `none` in v0.0.6, and rejects `#0`,
// `#01`, `#(2^63)`, `#`, and v0.0.5 records using `#1` or `none`.
func TestResourceRecordSyntaxValidation(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("a", 64)
	validV6 := []string{
		"call f #1 = #9223372036854775807\n",
		"call f = none\n",
	}
	for _, line := range validV6 {
		rec := "chidoli-record v0.0.6\nprogram " + hash + "\n" + line
		if _, err := checkRecordVersion(strings.NewReader(rec), "v0.0.6"); err != nil {
			t.Fatalf("expected valid v0.0.6 record for %q, got %v", line, err)
		}
	}
	invalidV6 := []string{
		"call f #0 =\n",
		"call f #01 =\n",
		"call f #9223372036854775808 =\n",
		"call f # =\n",
		"call f #-1 =\n",
	}
	for _, line := range invalidV6 {
		rec := "chidoli-record v0.0.6\nprogram " + hash + "\n" + line
		if _, err := checkRecordVersion(strings.NewReader(rec), "v0.0.6"); err == nil {
			t.Fatalf("expected invalid v0.0.6 record for %q", line)
		}
	}
	invalidV5 := []string{
		"call f #1 =\n",
		"call f = none\n",
	}
	for _, line := range invalidV5 {
		rec := "chidoli-record v0.0.5\nprogram " + hash + "\n" + line
		if _, err := checkRecordVersion(strings.NewReader(rec), "v0.0.5"); err == nil {
			t.Fatalf("expected invalid v0.0.5 record for %q", line)
		}
	}
}

// TestResourceOtherModule checks 23.5, 23.9, 26.1, 27.1 and 27.4: a pub
// resource declared in an imported module, used in Option/Result, passed to
// ref/mut externs in the importing module, and distinct across modules.
func TestResourceOtherModule(t *testing.T) {
	tmp := t.TempDir()
	ioSrc := `pub resource File

pub extern "io_open" fn open(name: ref str) -> Option[File]
pub extern "io_close" fn close(f: move File)
`
	mainSrc := `import io

extern "io_size" fn size(f: ref io.File) -> i64
extern "io_sync" fn sync(f: mut io.File)

fn open_or_err(name: ref str) -> Result[io.File, i64] {
    return ok_or(io.open(name), 7)
}

fn main() {
    match open_or_err("doc") {
        Ok(f_val) {
            var f = move f_val
            defer io.close(move f)
            print(size(f))
            sync(mut f)
        }
        Err(e) {
            print(e)
        }
    }
}
`
	writeFiles(t, tmp, map[string]string{
		"main.chi": mainSrc,
		"io.chi":   ioSrc,
	})
	t.Chdir(tmp)

	prog, err := LoadProgram("main.chi")
	if err != nil {
		t.Fatalf("LoadProgram: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	recText := recordOf(mainSrc+ioSrc,
		"call io_open x646f63 = #1\n"+
			"call io_size #1 = 128\n"+
			"call io_sync #1 =\n"+
			"call io_close #1 =\n")
	recPath := filepath.Join(tmp, "run.rec")
	if err := os.WriteFile(recPath, []byte(recText), 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecord(recPath, nil)
	if err != nil {
		t.Fatalf("OpenRecord: %v", err)
	}
	defer rec.Close()
	rec.SetProgramHash(RecordProgramHash("v0.0.6", prog.Modules))

	var out bytes.Buffer
	stop := Run(cp, RunOptions{
		Replay: rec,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
	})
	if stop != nil || out.String() != "128\n" {
		t.Fatalf("output %q, stop %q, want \"128\\n\", nil", out.String(), place(stop))
	}

	// 23.9: two resources with the same name in different modules are distinct types.
	writeFiles(t, tmp, map[string]string{
		"a.chi": "pub resource Res\n",
		"b.chi": "pub resource Res\n",
		"two.chi": `import a
import b

fn f(x: move a.Res, y: move b.Res) {}

fn main() {}
`,
	})
	prog2, err := LoadProgram("two.chi")
	if err != nil {
		t.Fatalf("LoadProgram two.chi: %v", err)
	}
	cp2, err := Check(prog2)
	if err != nil {
		t.Fatalf("Check two.chi: %v", err)
	}
	var fnF *FnDecl
	for _, f := range cp2.Program.Funcs {
		if f.Name == "f" {
			fnF = f
		}
	}
	if fnF == nil || len(fnF.ParamTypes) != 2 {
		t.Fatalf("missing f in two.chi")
	}
	if fnF.ParamTypes[0].Equal(fnF.ParamTypes[1]) {
		t.Fatalf("a.Res and b.Res must not be equal (23.9)")
	}
}

// TestV005MoveAndResourceNames checks 26.1 and 26.2: `move` and `resource` are
// keywords in v0.0.6 only, so v0.0.5 programs using them as names still run.
func TestV005MoveAndResourceNames(t *testing.T) {
	t.Parallel()
	const src = `struct Box {
    resource: i64
    move: i64
}

fn resource(move: i64) -> i64 {
    let resource = move + 1
    return resource + move
}

fn main() {
    var move = 10
    let b = Box{resource: 3, move: 4}
    move = move + b.resource + b.move
    print(resource(move))
}
`
	out, stop := runResSrc(t, src)
	want := "35\n"
	if out != want || stop != nil {
		t.Fatalf("output %q, stop %q, want %q, nil", out, place(stop), want)
	}
}

// TestResourceFrameCostR0401 checks 11.3, 26.1 and 26.7: size/alignment of R,
// Option[R], Result[R, E], exact frame cost of move/ref/mut resource parameters
// and `move x` expressions, and R0401 at the exact recursion depth.
func TestResourceFrameCostR0401(t *testing.T) {
	t.Parallel()
	const src = `resource File

extern "close_file" fn close_file(f: move File)

fn take_move(f: move File) -> Option[File] {
    return Some(move f)
}

fn take_ref_mut(a: ref File, b: mut File) {}

fn res_layout(r: move Result[File, u8], big: move Result[File, [3]i64]) {
    match move r {
        Ok(f) {
            close_file(move f)
        }
        Err(e) {}
    }
    match move big {
        Ok(f) {
            close_file(move f)
        }
        Err(e) {}
    }
}

fn deep(n: i64, opt: move Option[File]) {
    if n > 0 {
        deep(n - 1, move opt)
    } else {
        match move opt {
            Some(f) {
                close_file(move f)
            }
            None {}
        }
    }
}

fn main() {
    let a: Option[File] = None
    deep(10, move a)
    print(1)
}
`
	cp := mustCheck(t, src)
	byName := make(map[string]*FnDecl)
	for _, f := range cp.Program.Funcs {
		byName[f.Name] = f
	}
	// 26.1: R is size 8 align 8; Option[R] is size 16 align 8;
	// Result[R, u8] is size 16 align 8; Result[R, [3]i64] is size 32 align 8.
	resT := byName["take_move"].ParamTypes[0]
	if resT.Size != 8 || resT.Align != 8 {
		t.Fatalf("File layout (%d, %d), want (8, 8)", resT.Size, resT.Align)
	}
	optT := byName["take_move"].ReturnType
	if optT.Size != 16 || optT.Align != 8 {
		t.Fatalf("Option[File] layout (%d, %d), want (16, 8)", optT.Size, optT.Align)
	}
	resU8 := byName["res_layout"].ParamTypes[0]
	if resU8.Size != 16 || resU8.Align != 8 {
		t.Fatalf("Result[File, u8] layout (%d, %d), want (16, 8)", resU8.Size, resU8.Align)
	}
	resBig := byName["res_layout"].ParamTypes[1]
	if resBig.Size != 32 || resBig.Align != 8 {
		t.Fatalf("Result[File, [3]i64] layout (%d, %d), want (32, 8)", resBig.Size, resBig.Align)
	}

	// 11.3, 26.7:
	// take_move: 256 + 8 (move File param) + 16 (Option[File] ret) + 16 (Some) + 8 (move f) = 304.
	if got := byName["take_move"].FrameCost; got != 304 {
		t.Fatalf("take_move FrameCost = %d, want 304", got)
	}
	// take_ref_mut: 256 + 16 (ref File) + 16 (mut File) = 288.
	if got := byName["take_ref_mut"].FrameCost; got != 288 {
		t.Fatalf("take_ref_mut FrameCost = %d, want 288", got)
	}
	// deep: 256 (base) + 8 (param n) + 16 (param move opt) + 8 (payload f)
	//     + 17 (n > 0: 8 + 8 + 1) + 24 (n - 1: 8 + 8 + 8) + 16 (move opt arg)
	//     + 16 (move opt match subject) + 8 (move f arg) = 369.
	if got := byName["deep"].FrameCost; got != 369 {
		t.Fatalf("deep FrameCost = %d, want 369", got)
	}
	// main: 256 (base) + 16 (local a) + 16 (None) + 8 (10) + 16 (move a) + 8 (1 in print(1)) = 320.
	if got := byName["main"].FrameCost; got != 320 {
		t.Fatalf("main FrameCost = %d, want 320", got)
	}

	// Verify exact R0401 boundary: budget = 67108864.
	// main uses 320; remaining = 67108544; floor(67108544 / 369) = 181865 calls fit
	// (320 + 181865 * 369 = 67108505 <= 67108864; 181866 calls would make 67108874).
	// deep(181864, move a) makes 181865 calls -> fits.
	// deep(181865, move a) makes 181866 calls -> stops with R0401 at deep.
	const fitSrc = `resource File

extern "close_file" fn close_file(f: move File)

fn deep(n: i64, opt: move Option[File]) {
    if n > 0 {
        deep(n - 1, move opt)
    } else {
        match move opt {
            Some(f) {
                close_file(move f)
            }
            None {}
        }
    }
}

fn main() {
    let a: Option[File] = None
    deep(181864, move a)
    print(1)
}
`
	if out, stop := runResSrc(t, fitSrc); out != "1\n" || stop != nil {
		t.Fatalf("fitSrc: output %q, stop %q, want \"1\\n\", nil", out, place(stop))
	}
	const stopSrc = `resource File

extern "close_file" fn close_file(f: move File)

fn deep(n: i64, opt: move Option[File]) {
    if n > 0 {
        deep(n - 1, move opt)
    } else {
        match move opt {
            Some(f) {
                close_file(move f)
            }
            None {}
        }
    }
}

fn main() {
    let a: Option[File] = None
    deep(181865, move a)
    print(1)
}
`
	if _, stop := runResSrc(t, stopSrc); stop == nil || stop.Code != "R0401" || stop.Pos.Line != 7 {
		t.Fatalf("stopSrc: got %q, want R0401 at line 7", place(stop))
	}
}

// TestResourceExternWithoutReplay checks 12.5: a program with resource and
// extern declarations that makes no external call runs without --replay, and
// one that calls an external function without --replay ends with IsExternCall.
func TestResourceExternWithoutReplay(t *testing.T) {
	t.Parallel()
	const noCallSrc = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn main() {
    let opt: Option[File] = None
    match move opt {
        Some(f) {
            close_f(move f)
        }
        None {
            print(7)
        }
    }
}
`
	if out, stop := runResSrc(t, noCallSrc); out != "7\n" || stop != nil {
		t.Fatalf("noCallSrc: output %q, stop %q, want \"7\\n\", nil", out, place(stop))
	}

	const callSrc = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}
`
	_, stop := runResSrc(t, callSrc)
	if stop == nil || !stop.IsExtern || stop.Pos.Line != 7 {
		t.Fatalf("callSrc: got stop %+v, want IsExtern at line 7", stop)
	}
}

// TestResourceGenericAndRuntimeGuards checks 26.1, 26.2, 26.3 and 26.5:
// generic function parameters cannot have resource types, and broken resource
// rules at run time produce internal errors rather than silent wrong results.
func TestResourceGenericAndRuntimeGuards(t *testing.T) {
	t.Parallel()
	// 26.1: generic function with a ref File parameter beside T, and one with
	// a move parameter, both reach the checks in generics.go.
	const genRefFileSrc = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn touch[T](x: T, file: ref File) {}

fn main() {
    match open_f() {
        Some(f) {
            touch(1, f)
            close_f(move f)
        }
        None {}
    }
}
`
	toks, err := Lex([]byte(genRefFileSrc))
	if err != nil {
		t.Fatalf("Lex genRefFileSrc: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse genRefFileSrc: %v", err)
	}
	if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4020") || !strings.Contains(err.Error(), "generic function parameter cannot have resource type") {
		t.Fatalf("genRefFileSrc: got err %v, want E4020 generic resource param error", err)
	}

	const genMoveSrc = `resource File

fn take[T](x: T, opt: move Option[File]) {}

fn main() {
    let opt: Option[File] = None
    take(1, move opt)
}
`
	toks, err = Lex([]byte(genMoveSrc))
	if err != nil {
		t.Fatalf("Lex genMoveSrc: %v", err)
	}
	prog, err = Parse(toks)
	if err != nil {
		t.Fatalf("Parse genMoveSrc: %v", err)
	}
	if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4020") || !strings.Contains(err.Error(), "generic function parameter cannot have move mode") {
		t.Fatalf("genMoveSrc: got err %v, want E4020 generic move param error", err)
	}

	// 26.5: double move at run time triggers internal error (never silent).
	const doubleMoveSrc = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
            close_f(move f)
        }
        None {}
    }
}
`
	rec := recordOf(doubleMoveSrc, "call open_f = #1\ncall close_f #1 =\ncall close_f #1 =\n")
	_, stop := replaySrc(t, doubleMoveSrc, rec)
	if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
		t.Fatalf("doubleMoveSrc: got stop %+v, want internal moved resource error", stop)
	}

	// 26.5: ref use after move at run time triggers internal error.
	const useAfterMoveSrc = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "peek_f" fn peek_f(f: ref File)
extern "close_f" fn close_f(f: move File)

fn main() {
    match open_f() {
        Some(f) {
            close_f(move f)
            peek_f(f)
        }
        None {}
    }
}
`
	rec2 := recordOf(useAfterMoveSrc, "call open_f = #1\ncall close_f #1 =\ncall peek_f #1 =\n")
	_, stop = replaySrc(t, useAfterMoveSrc, rec2)
	if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
		t.Fatalf("useAfterMoveSrc: got stop %+v, want internal moved resource error", stop)
	}
}

// TestResourceAndMoveNewlines checks 2.4 and 2.12: `move` and `resource` are
// keywords in v0.0.6, so no NL stands after them at the end of a line, while
// v0.0.5 programs using `move` as a name at the end of a line still work.
func TestResourceAndMoveNewlines(t *testing.T) {
	t.Parallel()
	const v6Src = `resource
    File

extern "open_file" fn open_file(name: ref str) -> Option[File]
extern "close_file" fn close_file(
    f: move
        File,
)

fn take_opt(
    opt: move
        Option[File],
) -> Option[File] {
    let a = move
        opt
    var b = move
        a
    return move
        b
}

fn finish(
    opt: move
        Option[File],
) {
    let res = ok_or(
        move
            opt,
        7,
    )
    match move
        res {
        Ok(f) {
            close_file(
                move
                    f,
            )
        }
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    let f1 = open_file("one")
    let o1 = take_opt(
        move
            f1,
    )
    finish(
        move
            o1,
    )
    let f2 = open_file("two")
    finish(
        move
            f2,
    )
}
`
	body := strings.Join([]string{
		"call open_file x6f6e65 = #1",
		"call close_file #1 =",
		"call open_file x74776f = none",
		"",
	}, "\n")
	out, stop := replaySrc(t, v6Src, recordOf(v6Src, body))
	want := "7\n"
	if out != want || stop != nil {
		t.Fatalf("v6Src: output %q, stop %q, want %q, nil", out, place(stop), want)
	}

	// v0.0.5: `move` as a variable name at the end of a line, followed by a call.
	const v5CallSrc = `fn bump(x: i64) {
    print(x + 1)
}

fn main() {
    let move = 41
    let a = move
    bump(a)
}
`
	out, stop = runResSrc(t, v5CallSrc)
	if out != "42\n" || stop != nil {
		t.Fatalf("v5CallSrc: output %q, stop %q, want \"42\\n\", nil", out, place(stop))
	}

	// v0.0.5: `move` as a variable name at the end of a line, followed by an assignment.
	const v5AssignSrc = `fn main() {
    let move = 10
    var b = 0
    let a = move
    b = a + 5
    print(b)
}
`
	out, stop = runResSrc(t, v5AssignSrc)
	if out != "15\n" || stop != nil {
		t.Fatalf("v5AssignSrc: output %q, stop %q, want \"15\\n\", nil", out, place(stop))
	}
}

// TestResourceGuardCoverage checks runtime and checker guards for invalid
// resource programs (26.1, 26.2, 26.3, 26.4, 26.5).
func TestResourceGuardCoverage(t *testing.T) {
	t.Parallel()

	t.Run("second_move_option", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "close_f" fn close_f(f: move File)

fn drop_opt(o: move Option[File]) {
    match move o {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}

fn main() {
    let opt: Option[File] = None
    drop_opt(move opt)
    drop_opt(move opt)
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
			t.Fatalf("got stop %+v, want internal moved resource error", stop)
		}
	})

	t.Run("second_move_result", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "close_f" fn close_f(f: move File)

fn drop_res(r: move Result[File, i64]) {
    match move r {
        Ok(f) {
            close_f(move f)
        }
        Err(e) {}
    }
}

fn main() {
    let res: Result[File, i64] = Err(1)
    drop_res(move res)
    drop_res(move res)
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
			t.Fatalf("got stop %+v, want internal moved resource error", stop)
		}
	})

	t.Run("ref_use_moved_option", func(t *testing.T) {
		t.Parallel()
		// A program with `ref Option[File]` is rejected at check time (E4020),
		// so test both a moved Option[File] place read (`copy`) and a direct
		// `makeBorrow` ref borrow on a moved byte-stored Option[File].
		const src = `resource File

extern "close_f" fn close_f(f: move File)

fn drop_opt(o: move Option[File]) {
    match move o {
        Some(f) {
            close_f(move f)
        }
        None {}
    }
}

fn main() {
    let opt: Option[File] = None
    drop_opt(move opt)
    let dup = copy(opt)
    drop_opt(move dup)
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
			t.Fatalf("copy(opt) after move: got stop %+v, want internal moved resource error", stop)
		}
		optT := NewOptionType(NewResourceType("File", ""))
		ev := &evaluator{}
		p := placeRef{mem: &memObj{buf: make([]byte, optT.Size), moved: true}, typ: optT, whole: true}
		expectInternal(t, "makeBorrow/moved_option", "moved resource", func() {
			ev.makeBorrow(p, optT, false)
		})
	})

	t.Run("ref_use_moved_result", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "close_f" fn close_f(f: move File)

fn drop_res(r: move Result[File, i64]) {
    match move r {
        Ok(f) {
            close_f(move f)
        }
        Err(e) {}
    }
}

fn main() {
    let res: Result[File, i64] = Err(1)
    drop_res(move res)
    let dup = copy(res)
    drop_res(move dup)
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "moved resource") {
			t.Fatalf("copy(res) after move: got stop %+v, want internal moved resource error", stop)
		}
		resT := NewResultType(NewResourceType("File", ""), TypeI64)
		ev := &evaluator{}
		p := placeRef{mem: &memObj{buf: make([]byte, resT.Size), moved: true}, typ: resT, whole: true}
		expectInternal(t, "makeBorrow/moved_result", "moved resource", func() {
			ev.makeBorrow(p, resT, false)
		})
	})

	t.Run("move_while_mut_lent", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn take_both(a: mut File, b: move File) {
    close_f(move b)
}

fn main() {
    match open_f() {
        Some(f_val) {
            var f = move f_val
            take_both(mut f, move f)
        }
        None {}
    }
}
`
		rec := recordOf(src, "call open_f = #1\ncall close_f #1 =\n")
		_, stop := replaySrc(t, src, rec)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "mut borrow") {
			t.Fatalf("got stop %+v, want internal mut borrow error", stop)
		}
	})

	t.Run("move_while_ref_lent", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "open_f" fn open_f() -> Option[File]
extern "close_f" fn close_f(f: move File)

fn take_both(a: ref File, b: move File) {
    close_f(move b)
}

fn main() {
    match open_f() {
        Some(f) {
            take_both(f, move f)
        }
        None {}
    }
}
`
		rec := recordOf(src, "call open_f = #1\ncall close_f #1 =\n")
		_, stop := replaySrc(t, src, rec)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "conflicting borrows") {
			t.Fatalf("got stop %+v, want internal conflicting borrows error", stop)
		}
	})

	t.Run("resource_used_without_move", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

fn main() {
    let opt: Option[File] = None
    let other = opt
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "use of resource without move") {
			t.Fatalf("got stop %+v, want internal use of resource without move error", stop)
		}
	})

	t.Run("assign_to_resource", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

fn main() {
    var opt: Option[File] = None
    opt = None
}
`
		_, stop := runResSrc(t, src)
		if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "cannot assign to resource") {
			t.Fatalf("got stop %+v, want internal cannot assign to resource error", stop)
		}
	})

	t.Run("check_lent_resource_E6005", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

extern "close_f" fn close_f(f: move File)

fn bad(f: ref File) {
    close_f(move f)
}

fn main() {}
`
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E6005") {
			t.Fatalf("got err %v, want E6005", err)
		}
	})

	t.Run("check_array_of_resource_E4020", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

fn bad(a: ref [2]File) {}

fn main() {}
`
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4020") {
			t.Fatalf("got err %v, want E4020", err)
		}
	})

	t.Run("check_missing_initializer_E4022", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

fn main() {
    var opt: Option[File]
}
`
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4022") {
			t.Fatalf("got err %v, want E4022", err)
		}
	})

	t.Run("check_move_non_resource_E4034", func(t *testing.T) {
		t.Parallel()
		const src = `fn main() {
    let n = 1
    let m = move n
    print(m)
}
`
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4034") {
			t.Fatalf("got err %v, want E4034", err)
		}
	})

	t.Run("check_resource_param_without_mode_E4020", func(t *testing.T) {
		t.Parallel()
		const src = `resource File

fn bad(f: File) {}

fn main() {}
`
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := Check(prog); err == nil || !strings.Contains(err.Error(), "E4020") {
			t.Fatalf("got err %v, want E4020", err)
		}
	})
}
