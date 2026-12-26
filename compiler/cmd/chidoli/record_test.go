package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func header(src string) string {
	sum := fmt.Sprintf("%x\n", sha256.Sum256([]byte(src)))
	return fmt.Sprintf("chidoli-record v0.1.0\nprogram %x\n", sha256.Sum256([]byte(sum)))
}

func recordRun(t *testing.T, bin, src string, code int, out, diagnostic string, args ...string) string {
	t.Helper()
	testFile(t, "p.chi", src, 0600)
	cmd := testCommand(t, bin, append([]string{"run", "p.chi"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || stdout.String() != out ||
		!strings.HasPrefix(stderr.String(), diagnostic) || (diagnostic == "" && stderr.Len() != 0) {
		t.Fatalf("%v: %v stdout %q stderr %q, want %d %q %q", args, err, &stdout, &stderr, code, out, diagnostic)
	}
	return stderr.String()
}

// 18.5, 11.2, 13.2.
func TestRecordExample(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

fn main() {
    print(absolute(-3))
    print(root(2.25))
}
`
	testFile(t, "r", strings.Repeat("old", 100), 0600)
	recordRun(t, bin, src, 0, "3\n1.5\n", "", "--record", "r")
	requireFileContents(t, "r", header(src)+"call abs -3 = 3\ncall sqrt 0x4002000000000000 = 0x3ff8000000000000\n")
	recordRun(t, bin, src, 0, "3\n1.5\n", "", "--replay", "r")
	recordRun(t, bin, src+"// changed\n", 0, "3\n1.5\n", "", "--replay", "r")
	for _, tc := range []struct{ src, out, stop string }{
		{strings.Replace(src, "-3", "-4", 1), "", "stop[R0601] p.chi:6:11: "},
		{strings.Replace(src, "    print(root(2.25))\n", "", 1), "3\n", "stop[R0602] p.chi:5:4: "},
	} {
		msg := recordRun(t, bin, tc.src, 101, tc.out, tc.stop, "--replay", "r")
		if !strings.Contains(msg, "program is not the one that was recorded") {
			t.Error(msg)
		}
	}
}

// 18.3, 18.4, 19.5. Each inner call consumes its line before its caller.
func TestRecordCalls(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	testFile(t, "impl.c", `#include <stdint.h>
#include <stdlib.h>
#include <math.h>
#ifdef __APPLE__
#include <pthread.h>
#endif
void pair(int64_t x, int64_t y) {
#ifdef __APPLE__
    if (!pthread_main_np()) abort();
#endif
    if (x != 0 || y != 1000) abort();
}
double value(void) { return -NAN; }
double echo(double x) { return x; }
float small(float x) { return x; }
void done(void) {}
`, 0600)
	const src = `extern "pair" fn pair(x: i64, y: i64)

extern "value" fn value() -> f64

extern "echo" fn echo(x: f64) -> f64

extern "small" fn small(x: f32) -> f32

extern "done" fn done()

fn main() {
    pair(clock_ns(), clock_ns())
    print(echo(value()))
    print(echo(-0.0))
    print(echo(1.0 / 0.0))
    print(echo(-1.0 / 0.0))
    print(small(f32(value())))
    print(small(-0.0))
    print(small(1.0 / 0.0))
    print(small(-1.0 / 0.0))
    done()
}
`
	const out = "nan\n-0\ninf\n-inf\nnan\n-0\ninf\n-inf\n"
	recordRun(t, bin, src, 0, out, "", "--record", "r", "--virtual-clock", "--sanitize", "--link", "impl.c")
	requireFileContents(t, "r", header(src)+`clock 0
clock 1000
call pair 0 1000 =
call value = nan
call echo nan = nan
call echo 0x8000000000000000 = 0x8000000000000000
call echo 0x7ff0000000000000 = 0x7ff0000000000000
call echo 0xfff0000000000000 = 0xfff0000000000000
call value = nan
call small nan = nan
call small 0x80000000 = 0x80000000
call small 0x7f800000 = 0x7f800000
call small 0xff800000 = 0xff800000
call done =
`)
	testFile(t, "impl.c", "#error must not compile", 0600)
	recordRun(t, bin, src, 0, out, "", "--replay", "r", "--sanitize", "--link", "impl.c")
}

// 18.4. The result below differs from the argument and the symbol does not exist.
func TestReplayFit(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "missing_c_fn" fn fetch(x: f32) -> i8

extern "other" fn other()

fn main() {
    print(fetch(-0.0))
    other()
    print(clock_ns())
}
`
	const call = "call missing_c_fn 0x80000000 = 42\n"
	const pair = call + "call other =\n"
	const all = pair + "clock -7\n"
	replay := func(lines string, code int, out, stop string) {
		t.Helper()
		testFile(t, "r", header(src)+lines, 0600)
		msg := recordRun(t, bin, src, code, out, stop, "--replay", "r")
		if strings.Contains(msg, "not the one") {
			t.Error(msg)
		}
	}
	replay(all, 0, "42\n-7\n", "")
	for _, bad := range []string{"",
		"clock 0\n",
		"call other 0x80000000 = 42\n",
		"call missing_c_fn = 42\n",
		"call missing_c_fn 0x80000000 1 = 42\n",
		"call missing_c_fn 0x00000000 = 42\n",
		"call missing_c_fn 0x80000000 =\n",
		strings.TrimSuffix(call, "\n"),
		"call missing_c_fn 0x80000000 = true\n",
		"call missing_c_fn 0x80000000 = 128\n"} {
		replay(bad, 101, "", "stop[R0601] p.chi:6:11: ")
	}
	replay(call+"call other = false\n", 101, "42\n", "stop[R0601] p.chi:7:5: ")
	for _, line := range []string{"clock true\n", "clock 9223372036854775808\n", "call other =\n"} {
		replay(pair+line, 101, "42\n", "stop[R0601] p.chi:8:11: ")
	}
	for _, extra := range []string{"clock 0\n", "\x00incomplete"} {
		replay(all+extra, 101, "42\n-7\n", "stop[R0602] p.chi:5:4: ")
	}
	// 12.1. The nested return must leave the last clock for the first call.
	const nested = `fn main() {
    if clock_ns() == 0 {
        main()
        print(clock_ns())
    }
    return
}
`
	testFile(t, "r", header(nested)+"clock 0\nclock 1\nclock 2\n", 0600)
	recordRun(t, bin, nested, 0, "2\n", "", "--replay", "r")
}

// 18.4, 11.2. Each result is made of valid record values but does not fit the type.
func TestReplayResultType(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	for _, tc := range []struct{ typ, value string }{
		{"u8", "-1"}, {"u8", "256"},
		{"u16", "-1"}, {"u16", "65536"},
		{"u32", "-1"}, {"u32", "4294967296"},
		{"u64", "-1"}, {"u64", "-9223372036854775808"},
		{"i8", "-129"}, {"i8", "128"},
		{"i16", "-32769"}, {"i16", "32768"},
		{"i32", "-2147483649"}, {"i32", "2147483648"},
		{"i64", "9223372036854775808"}, {"i64", "18446744073709551615"},
		{"f32", "0x0000000000000000"}, {"f32", "1000000000"},
		{"f64", "0x00000000"}, {"f64", "100000000000000000"},
		{"f64", "0x3f800000 1234567"},
		{"bool", "0"},
		{"i64", "true"}, {"i64", "nan"}, {"i64", "0x00000000"},
		{"u64", "true"}, {"u64", "nan"}, {"u64", "0x0000000000000000"},
	} {
		t.Run(tc.typ+"/"+tc.value, func(t *testing.T) {
			src := "extern \"f\" fn f() -> " + tc.typ + "\n\nfn main() {\n    print(f())\n}\n"
			testFile(t, "r", header(src)+"call f = "+tc.value+"\n", 0600)
			recordRun(t, bin, src, 101, "", "stop[R0601] p.chi:4:11: ", "--replay", "r")
		})
	}
}

// 18.4, 27.4. An extra word after the expected outputs stops at the call.
func TestReplayExtraResultWord(t *testing.T) {
	linkDir(t)
	const src = `resource File

type Count = distinct u8

extern "no_result" fn no_result()

extern "get_bool" fn get_bool() -> bool

extern "get_i8" fn get_i8() -> i8

extern "get_i16" fn get_i16() -> i16

extern "get_i32" fn get_i32() -> i32

extern "get_i64" fn get_i64() -> i64

extern "get_u8" fn get_u8() -> u8

extern "get_u16" fn get_u16() -> u16

extern "get_u32" fn get_u32() -> u32

extern "get_u64" fn get_u64() -> u64

extern "get_f32" fn get_f32() -> f32

extern "get_f64" fn get_f64() -> f64

extern "adjust" fn adjust(count: mut Count)

extern "update" fn update(count: mut Count, byte: mut u8) -> f64

extern "acquire" fn acquire() -> Option[File]

extern "release" fn release(file: move File)

fn probe() {
    match acquire() {
        Some(file) {
            release(move file)
        }
        None {}
    }
}

fn main() {
    no_result()
    let b = get_bool()
    let s8 = get_i8()
    let s16 = get_i16()
    let s32 = get_i32()
    let s64 = get_i64()
    let n8 = get_u8()
    let n16 = get_u16()
    let n32 = get_u32()
    let n64 = get_u64()
    let f = get_f32()
    let d = get_f64()
    var count = Count(0)
    var byte: u8 = 0
    adjust(mut count)
    let written = update(mut count, mut byte)
    probe()
    probe()
}
`
	cases := []struct {
		name, call, outputs, at string
		badOutputs              []string
	}{
		{"no_result", "no_result", "", "47:5", []string{"5"}},
		{"bool", "get_bool", "true", "48:13", []string{"true 5"}},
		{"i8", "get_i8", "-1", "49:14", []string{"-1 5"}},
		{"i16", "get_i16", "-1", "50:15", []string{"-1 5"}},
		{"i32", "get_i32", "-1", "51:15", []string{"-1 5"}},
		{"i64", "get_i64", "-1", "52:15", []string{"-1 5"}},
		{"u8", "get_u8", "1", "53:14", []string{"1 5"}},
		{"u16", "get_u16", "1", "54:15", []string{"1 5"}},
		{"u32", "get_u32", "1", "55:15", []string{"1 5"}},
		{"u64", "get_u64", "1", "56:15", []string{"1 5"}},
		{"f32", "get_f32", "0x3f800000", "57:13", []string{"0x3f800000 5"}},
		// The two words and their space total 18 characters, the length of one f64 word.
		{"f64", "get_f64", "0x3ff0000000000000", "58:13", []string{"0x3f800000 1234567"}},
		{"distinct_mut", "adjust x00", "x01", "61:5", []string{"x01 5"}},
		{"result_and_mut", "update x01 x00", "0x3ff0000000000000 x02 x03", "62:19", []string{"0x3ff0000000000000 x02 x03 5"}},
		{"option_none", "acquire", "none", "38:11", []string{"none 5"}},
		{"option_some", "acquire", "#1", "38:11", []string{"#1 x00", "#1 5", "#1 none", "#1 #2"}},
		{"resource_argument", "release #1", "", "40:13", []string{"5"}},
	}
	lines := make([]string, len(cases))
	for i, tc := range cases {
		lines[i] = strings.TrimSuffix("call "+tc.call+" = "+tc.outputs, " ")
	}
	record := func() string { return header(src) + strings.Join(lines, "\n") + "\n" }
	opts := options{
		command: "build", source: testFile(t, "p.chi", src, 0600), exe: "./program",
		replay: testFile(t, "r", record(), 0600), noCache: true,
	}
	outputs, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer outputs.cleanup()
	var stderr bytes.Buffer
	if code := compileSource(opts, []byte(src), outputs, &stderr, nil); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}
	if out, err := testCommand(t, opts.exe, opts.replay).CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("valid replay: %v, output %q", err, out)
	}
	for i, tc := range cases {
		valid := lines[i]
		for _, bad := range tc.badOutputs {
			t.Run(tc.name+"/"+bad, func(t *testing.T) {
				lines[i] = "call " + tc.call + " = " + bad
				defer func() { lines[i] = valid }()
				testFile(t, opts.replay, record(), 0600)
				if err := copyRecord(opts.replay, "checked"); err != nil {
					t.Fatalf("validate record: %v", err)
				}
				out, err := testCommand(t, opts.exe, "checked").CombinedOutput()
				checkExit(t, err, 101)
				want := "stop[R0601] p.chi:" + tc.at + ": call differs from record\n"
				if string(out) != want {
					t.Errorf("output %q, want %q", out, want)
				}
			})
		}
	}
}

// 18.4, 11.2. The argument matches, but the outer call does not.
func TestReplayNestedLocation(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "f" fn f(x: i64) -> i64

fn main() {
    print(f(clock_ns()))
}
`
	testFile(t, "r", header(src)+"clock 0\ncall f 1 = 2\n", 0600)
	recordRun(t, bin, src, 101, "", "stop[R0601] p.chi:4:11: ", "--replay", "r")
}

// 18.3, 19.5. No later call can flush the clock line.
func TestRecordClockStop(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = "fn main() {\n    assert(clock_ns() != 0)\n}\n"
	recordRun(t, bin, src, 101, "", "stop[R0301] p.chi:2:5: ", "--record", "r", "--virtual-clock")
	requireFileContents(t, "r", header(src)+"clock 0\n")
}

// 12.4, 19.5. A failed print still ends the program while recording.
func TestRecordBrokenPipe(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = "fn main() {\n    print(1)\n}\n"
	testFile(t, "p.chi", src, 0600)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := testCommand(t, bin, "run", "p.chi", "--record", "r")
	cmd.Stdout = w
	checkExit(t, cmd.Run(), 103)
	requireFileContents(t, "r", header(src))
}

// 18.3, 18.5. Disable core files and use the file size limit to force a write error.
func TestRecordStops(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `extern "end_call" fn end_call(x: i64)

fn main() {
    print(clock_ns())
    end_call(5)
    assert(false)
}
`
	for _, tc := range []struct {
		body string
		code int
		stop string
	}{
		{"", 101, "stop[R0301] p.chi:6:5: "},
		{"abort();", 128 + int(syscall.SIGABRT), ""},
		{"_Exit(37);", 37, ""},
		{"if (setrlimit(RLIMIT_FSIZE, &zero)) _Exit(42);", 103, ""},
	} {
		testFile(t, "end.c", `#include <stdlib.h>
#include <stdint.h>
#include <sys/resource.h>
void end_call(int64_t x) {
    struct rlimit zero = {0, 0};
    if (x != 5 || setrlimit(RLIMIT_CORE, &zero)) _Exit(42);
    `+tc.body+"\n}\n", 0600)
		recordRun(t, bin, src, tc.code, "0\n", tc.stop, "--record", "r", "--link", "end.c", "--virtual-clock")
		want := header(src) + "clock 0\ncall end_call 5 ="
		stop := "stop[R0601] p.chi:5:5: "
		if tc.code == 101 {
			want += "\n"
			stop = tc.stop
		}
		requireFileContents(t, "r", want)
		recordRun(t, bin, src, 101, "0\n", stop, "--replay", "r")
	}
}

// 18.2, 18.4. Invalid input must win over a source error.
func TestRecordValidation(t *testing.T) {
	linkDir(t)
	testFile(t, "bad.chi", "?", 0600)
	h := header("")
	bad := []string{"", "\n",
		strings.Replace(h, "v0.1.0", "v0.0.7", 1),
		strings.TrimSuffix(h, "\n"),
		h[:len(h)-2] + "\n",
		h[:len(h)-2] + "A\n",
		h[:len(h)-1] + "0\n",
		strings.Replace(h, "program ", "program  ", 1)}
	for _, s := range []string{"", "clock", "clock 1 2", "clock =", "clock 0 ", "clock  0", "clock\t0", "clock 1\r",
		" clock 1", "call", "call  =", "call 0x =", "call a-b =", "call a", "call a  =",
		"call a = ", "call a = =", "call a = 1  2", "call a =1", "call a 2= 3",
		"call " + strings.Repeat("x", 256) + " =",
		"call x " + strings.Repeat("1 ", 70000) + "= +0",
		"call x " + strings.Repeat("0", 100000) + " =",
		"program " + strings.Repeat("f", 64), "chidoli-record v0.1.0", "\x00"} {
		bad = append(bad, h+"clock 0\n"+s+"\n")
	}
	for _, s := range []string{"0x0000000", "0x000000000", "0x7f800001", "0xffc00000", "0x7ff0000000000001", "0xffffffffffffffff",
		"0xABCDEF01", "0xzzzzzzzz", "0X00000000", "1.0", "inf", "NaN", "TRUE",
		"00", "-01", "-0", "+1", "-", "18446744073709551616", "-9223372036854775809",
		"x0", "xFF", "#0", "#01", "#+1", "#9223372036854775808"} {
		bad = append(bad, h+"clock "+s+"\n", h+"call _ "+s+" =\n", h+"call _ = "+s+"\n")
	}
	for i, s := range bad {
		testFile(t, "r", s, 0600)
		var stderr bytes.Buffer
		if code := run([]string{"run", "--replay", "r", "bad.chi"}, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "usage error:") {
			t.Errorf("case %d: exit %d: %s", i, code, &stderr)
		}
	}
	good := h + "clock true\ncall main -3 = 3\ncall " + strings.Repeat("_", 255) +
		strings.Repeat(" 0", 100000) + " = nan\n" +
		"call values x" + strings.Repeat("0f", 100000) + " #9223372036854775807 = none x x1234\n" +
		strings.Repeat("\x00!", 100000)
	testFile(t, "r", good, 0600)
	if err := copyRecord("r", "copy"); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, "copy", good)
	if err := copyRecord("r", "."); err == nil {
		t.Fatal("copy failure ignored")
	}
}

// 12.2, 12.3, 18.1.
func TestRecordPaths(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	testFile(t, "p.chi", "?", 0600)
	testFile(t, "a.c", "", 0600)
	testFile(t, "r", header(""), 0600)
	if err := os.Link("a.c", "alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("p.chi", "sym"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo("pipe", 0600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--record", "--replay"} {
		for _, cmd := range []string{"check", "build", "fmt"} {
			checkExit(t, testCommand(t, bin, cmd, "p.chi", flag, "r").Run(), 2)
		}
		for _, args := range [][]string{{flag}, {flag, ""}, {flag, "r", flag, "r"}, {flag + "=r"}, {flag, "."}, {flag, "pipe"}, {flag, "/dev/null"}} {
			checkExit(t, testCommand(t, bin, append([]string{"run", "p.chi"}, args...)...).Run(), 2)
		}
	}
	for _, args := range [][]string{{"--record", "sym"},
		{"--record", "p.chi"},
		{"--record", "alias", "--link", "a.c"},
		{"--replay", "missing"},
		{"--replay", "r", "--virtual-clock"},
		{"--record", "x", "--replay", "r"},
		{"--replay", "r", "--link", "alias"},
		{"--replay", "r", "--link", "missing.c"}} {
		checkExit(t, testCommand(t, bin, append([]string{"run", "p.chi"}, args...)...).Run(), 2)
	}
	for _, stdout := range []bool{true, false} {
		f, err := os.Create("stream")
		if err != nil {
			t.Fatal(err)
		}
		cmd := testCommand(t, bin, "run", "--record", "stream", "p.chi")
		if stdout {
			cmd.Stdout = f
		} else {
			cmd.Stderr = f
		}
		checkExit(t, cmd.Run(), 2)
		f.Close()
	}
	checkExit(t, testCommand(t, bin, "run", "--record", "r", "p.chi").Run(), 1)
	requireFileContents(t, "r", header(""))
	testFile(t, "p.chi", "extern \"does_not_exist_here\" fn absent()\n\nfn main() {}\n", 0600)
	checkExit(t, testCommand(t, bin, "run", "--record", "r", "p.chi").Run(), 2)
	requireFileContents(t, "r", header(""))
	testFile(t, "p.chi", "fn main() {}\n", 0600)
	checkExit(t, testCommand(t, bin, "run", "--record", "missing/r", "p.chi").Run(), 2)
	if out, err := testCommand(t, bin, "run", "--record", "--sanitize", "p.chi").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	requireFileContents(t, "--sanitize", header("fn main() {}\n"))
}

// 12.3, 18.1, 27.4.
func TestRecordPathBytes(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = "fn main() {\n    print(42)\n}\n"
	for _, flag := range []string{"--record", "--replay"} {
		for _, suffix := range []string{"\x01", "\t", "\n", "\x1f"} {
			t.Run(fmt.Sprintf("%s/%02x", flag, suffix), func(t *testing.T) {
				path := strings.TrimPrefix(flag, "--") + "-" + suffix
				defer checkAbsent(t, path)
				diagnostic := fmt.Sprintf("usage error: invalid path for %s: %q\n", flag, path)
				recordRun(t, bin, src, 2, "", diagnostic, flag, path)
			})
		}
	}
	recordRun(t, bin, src, 2, "", "usage error: invalid path for --replay:",
		"--link", "missing.c", "--replay", "record-\n")
	// A byte that is not UTF-8 is allowed too. Not every file system has such
	// names, so the directory is missing and only the kind of error counts.
	for _, flag := range []string{"--record", "--replay"} {
		out, err := testCommand(t, bin, "run", flag, "missing/\xff", "p.chi").CombinedOutput()
		checkExit(t, err, 2)
		if text := string(out); strings.Contains(text, "invalid path") || !strings.Contains(text, "missing/") {
			t.Errorf("%s: want the error of a missing directory, got %q", flag, text)
		}
	}
	for _, suffix := range []string{" ", "\x7f", "é"} {
		t.Run(fmt.Sprintf("%02x", suffix), func(t *testing.T) {
			path := "record-" + suffix
			recordRun(t, bin, src, 0, "42\n", "", "--record", path)
			requireFileContents(t, path, header(src))
			recordRun(t, bin, src, 0, "42\n", "", "--replay", path)
		})
	}
}

func TestRecordFromUnresolvableWorkingDirectory(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "up")
	inner := filepath.Join(parent, "in")
	makeResultsTestDir(t, inner)
	t.Chdir(inner)
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0700); err != nil {
			t.Error(err)
		}
	})
	if _, err := resolvePath("n.rec"); err == nil {
		t.Skip("working directory is still resolvable")
	}
	const source = "fn main() {}\n"
	testFile(t, "ok.chi", source, 0600)
	var stderr bytes.Buffer
	if code := run([]string{"run", "ok.chi", "--no-cache", "--record", "n.rec"}, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr %q, want a successful run", code, &stderr)
	}
	requireFileContents(t, "n.rec", header(source))
}

// Rule 18.1 writes a new record when inherited ACLs deny reading its status.
func TestRecordWithInheritedStatDenyACL(t *testing.T) {
	for _, right := range []string{"readattr", "readsecurity"} {
		t.Run(right, func(t *testing.T) {
			dir := t.TempDir()
			setTestACL(t, dir, "everyone deny "+right+",file_inherit,only_inherit")
			const src = "fn main() {}\n"
			source := testFile(t, filepath.Join(t.TempDir(), "main.chi"), src, 0600)
			record := filepath.Join(dir, "run.rec")
			var stderr bytes.Buffer
			if code := run([]string{"run", source, "--no-cache", "--record", record}, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit %d, stderr %q, want a successful run", code, &stderr)
			}
			requireFileContents(t, record, header(src))
		})
	}
}

func TestRecordRetriesExclusiveCreationAfterDisappearance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "n.rec")
	attempts := 0
	f, created, err := openRecordOutputWith(path, func(name string, flags int, mode os.FileMode) (*os.File, error) {
		if flags&os.O_EXCL != 0 {
			attempts++
			if attempts == 1 {
				// Another process creates and removes the record before the next open.
				return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrExist}
			}
		}
		return os.OpenFile(name, flags, mode)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if attempts != 2 || created == "" {
		t.Fatalf("got %d exclusive attempts and cleanup path %q, want two attempts and a cleanup path", attempts, created)
	}
}

func recordCC(t *testing.T) {
	t.Helper()
	dir := linkDir(t)
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	t.Setenv("REAL_CC", cc)
	t.Setenv("CC", dir+"/cc")
}

const recordCCScript = "#!/bin/sh\nset -e\nif [ \"$1\" = --version ]; then exec \"$REAL_CC\" \"$@\"; fi\n"

// 18.1. Recheck the opened record before truncating it.
func TestRecordSourceLink(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	const src = "fn main() {}\n"
	testFile(t, "r", "old", 0600)
	testFile(t, "cc", recordCCScript+"rm r\nln p.chi r\nexec \"$REAL_CC\" \"$@\"\n", 0700)
	recordRun(t, bin, src, 2, "", "usage error:", "--record", "r")
	requireFileContents(t, "p.chi", src)
	requireFileContents(t, "r", src)
}

// 18.1. The file checked and truncated by the compiler receives the record.
func TestRecordKeepsCheckedFile(t *testing.T) {
	linkDir(t)
	const src = "fn main() {\n    assert(clock_ns() == 0)\n}\n"
	testFile(t, "p.chi", src, 0600)
	testFile(t, "r", "old record\n", 0600)
	const replacement = "replacement contents\n"
	testFile(t, "replacement", replacement, 0600)
	t.Cleanup(func() { testBeforeRecordedRun = nil })
	testBeforeRecordedRun = func() {
		requireFileContents(t, "r", "")
		if err := os.Rename("r", "checked"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename("replacement", "r"); err != nil {
			t.Fatal(err)
		}
	}

	var stderr bytes.Buffer
	args := []string{"run", "p.chi", "--record", "r", "--virtual-clock", "--no-cache"}
	if code := run(args, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("run exited with %d, stderr %q", code, &stderr)
	}
	requireFileContents(t, "checked", header(src)+"clock 0\n")
	requireFileContents(t, "r", replacement)
}

// 18.1. Start the recorded executable directly to exercise its descriptor checks.
func TestRecordRuntimeDescriptor(t *testing.T) {
	linkDir(t)
	const src = `extern "record_cloexec" fn record_cloexec() -> bool

fn main() {
    print(record_cloexec())
}
`
	source := testFile(t, "p.chi", src, 0600)
	link := testFile(t, "descriptor.c", `#include <fcntl.h>
#include <stdbool.h>
bool record_cloexec(void) {
    int flags = fcntl(3, F_GETFD);
    return flags >= 0 && (flags & FD_CLOEXEC) != 0;
}
`, 0600)
	// Use the normal build pipeline with recording enabled internally to keep
	// the executable for direct launches with different descriptors.
	opts := options{command: "build", source: source, exe: "./program", record: "r", links: []string{link}}
	outputs, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer outputs.cleanup()
	var stderr bytes.Buffer
	if code := compileSource(opts, []byte(src), outputs, &stderr, nil); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}

	reject := func(t *testing.T, descriptor *os.File) {
		t.Helper()
		cmd := testCommand(t, opts.exe, opts.record)
		cmd.ExtraFiles = []*os.File{descriptor}
		out, err := cmd.CombinedOutput()
		checkExit(t, err, 103)
		if len(out) != 0 {
			t.Errorf("unexpected output: %q", out)
		}
	}
	t.Run("missing", func(t *testing.T) {
		reject(t, nil)
	})
	t.Run("read-only", func(t *testing.T) {
		path := testFile(t, "read-only", "", 0600)
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		reject(t, file)
		requireFileContents(t, path, "")
	})
	t.Run("pipe", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		reject(t, w)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if data, err := io.ReadAll(r); err != nil || len(data) != 0 {
			t.Errorf("record pipe: read %q, error %v", data, err)
		}
	})
	t.Run("close-on-exec", func(t *testing.T) {
		file, err := os.Create(opts.record)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		cmd := testCommand(t, opts.exe, opts.record)
		cmd.ExtraFiles = []*os.File{file}
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != "true\n" {
			t.Fatalf("run returned %v with output %q, want success and true", err, out)
		}
		requireFileContents(t, opts.record, header(src)+"call record_cloexec = true\n")
	})
}

// 18.1, 19.5. Change the original after validation, then remove the copy
// on a separate run. The path used by the executable must be the copy.
func TestReplayCopy(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	const src = "fn main() {\n    print(clock_ns())\n}\n"
	for _, tc := range []struct {
		action, out string
		code        int
	}{
		{"rm r", "123\n", 0},
		{`rm "$TMPDIR/replay"`, "", 103},
	} {
		testFile(t, "cc", recordCCScript+tc.action+"\nexec \"$REAL_CC\" \"$@\"\n", 0700)
		testFile(t, "r", header(src)+"clock 123\n", 0600)
		recordRun(t, bin, src, tc.code, tc.out, "", "--replay", "r")
	}
}

// 18.4, 19.5. Force a refill at every byte of a number of the greatest length.
// Read a directory to exercise ferror after opening the stream successfully.
func TestReplayReads(t *testing.T) {
	dir := linkDir(t)
	var c, stderr bytes.Buffer
	c.WriteString("#define main chd_test_program\n")
	_, d, err := sourceToC(options{source: "p.chi", replay: "r"}, []byte("fn main() {}\n"), func() (io.Writer, error) { return &c, nil })
	if err != nil || d != nil {
		t.Fatalf("translate: %v %v", d, err)
	}
	c.WriteString(`
#undef main
int main(int argc, char **argv) {
    if (argc != 2) return 1;
    chd_record = fopen(argv[1], "rb");
    if (!chd_record || setvbuf(chd_record, NULL, _IONBF, 0) != 0) return 2;
    return chd_trace_clock(1, 4) != INT64_MIN || chd_next() != EOF;
}
`)
	file := testFile(t, filepath.Join(dir, "replay.c"), c.String(), 0600)
	exe := filepath.Join(dir, "program")
	if code, err := interrupts(nil).compileC(compilerName(), file, exe, false, &stderr); code != 0 || err != nil {
		t.Fatalf("compile: %d %v\n%s", code, err, &stderr)
	}
	testFile(t, "r", "clock -9223372036854775808\n", 0600)
	if out, err := testCommand(t, exe, "r").CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("split value: %v %q", err, out)
	}
	checkExit(t, testCommand(t, exe, dir).Run(), 103)
}

// 19.2, 19.5. Exercise the largest prefix, including the wrapper frame
// check, and verify that replay emits neither symbol declarations nor keepers.
func TestRecordMaximumCall(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	name := strings.Repeat("a", 255)
	const max = "18446744073709551615"
	var params, args, cParams strings.Builder
	for i := 0; i < 127; i++ {
		fmt.Fprintf(&params, "    x%d: u64,\n", i)
		args.WriteString("        " + max + ",\n")
		if i > 0 {
			cParams.WriteString(", ")
		}
		fmt.Fprintf(&cParams, "uint64_t x%d", i)
	}
	src := fmt.Sprintf("extern %q fn many(\n%s)\n\nfn main() {\n    many(\n%s    )\n}\n", name, &params, &args)
	testFile(t, "many.c", fmt.Sprintf("#include <stdint.h>\nvoid %s(%s) {}\n", name, &cParams), 0600)
	recordRun(t, bin, src, 0, "", "", "--record", "r", "--link", "many.c", "--sanitize")
	requireFileContents(t, "r", header(src)+"call "+name+strings.Repeat(" "+max, 127)+" =\n")
	recordRun(t, bin, src, 0, "", "", "--replay", "r", "--sanitize")
	var c bytes.Buffer
	costs, d, err := sourceToC(options{source: "p.chi", replay: "never-in-c"}, []byte(src), func() (io.Writer, error) { return &c, nil })
	if err != nil || d != nil {
		t.Fatalf("translate: %v %v", d, err)
	}
	if cost, ok := costs["chdu_many"]; !ok || cost != 0 || costs["chdu_main"] != 256+127*8 {
		t.Fatal(costs)
	}
	for _, s := range []string{"chdx_", "chd_keep_", "never-in-c"} {
		if strings.Contains(c.String(), s) {
			t.Errorf("unexpected %q in replay", s)
		}
	}
}

// 18.1. An input removed during the build cannot alias the new record.
func TestRecordRemovedSource(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	const src = "fn main() {\n    print(1)\n}\n"
	testFile(t, "cc", recordCCScript+"\"$REAL_CC\" \"$@\"\nrm p.chi\n", 0700)
	recordRun(t, bin, src, 0, "1\n", "", "--record", "r", "--no-cache")
	requireFileContents(t, "r", header(src))
}

// 18.1 and 23.14. A record cannot recreate a removed module through a symlink.
func TestRecordRejectsRemovedModulePath(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	testFile(t, "a.chi", "pub let value = 1\n", 0600)
	testFile(t, "cc", recordCCScript+"rm a.chi\nln -s a.chi r\nexec \"$REAL_CC\" \"$@\"\n", 0700)
	recordRun(t, bin, "import a\nfn main() {}\n", 2, "", "usage error: --record must be distinct", "--record", "r", "--no-cache")
	if _, err := os.Stat("a.chi"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed module path: %v", err)
	}
}

// 18.1. Renaming a link input during the build preserves its identity.
func TestRecordRejectsRenamedLink(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	const helper = "int helper(void) { return 1; }\n"
	testFile(t, "helper.c", helper, 0600)
	testFile(t, "cc", recordCCScript+"\"$REAL_CC\" \"$@\"\nif [ -e helper.c ]; then mv helper.c r; fi\n", 0700)
	recordRun(t, bin, "fn main() {}\n", 2, "", "usage error: --record must be distinct", "--record", "r", "--link", "helper.c", "--no-cache")
	requireFileContents(t, "r", helper)
}

// 18.1. A link input becomes unreachable if its directory becomes a file.
func TestRecordReplacedLinkDirectory(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	if err := os.Mkdir("inputs", 0700); err != nil {
		t.Fatal(err)
	}
	testFile(t, "inputs/helper.c", "int helper(void) { return 1; }\n", 0600)
	testFile(t, "cc", recordCCScript+"\"$REAL_CC\" \"$@\"\nmv inputs saved\n: > inputs\n", 0700)
	const src = "fn main() {\n    print(1)\n}\n"
	recordRun(t, bin, src, 0, "1\n", "", "--record", "r", "--link", "inputs/helper.c", "--no-cache")
	requireFileContents(t, "r", header(src))
}

// 18.1. A link input that becomes a symlink loop cannot alias the record.
func TestRecordLinkBecomesSymlinkLoop(t *testing.T) {
	bin := testCLI(t)
	recordCC(t)
	testFile(t, "helper.c", "int helper(void) { return 1; }\n", 0600)
	testFile(t, "cc", recordCCScript+`
"$REAL_CC" "$@"
if [ ! -L helper.c ]; then
    rm helper.c
    ln -s helper.c helper.c
fi
`, 0700)
	const src = "fn main() {\n    print(1)\n}\n"
	recordRun(t, bin, src, 0, "1\n", "", "--record", "r", "--link", "helper.c", "--no-cache")
	requireFileContents(t, "r", header(src))
}
