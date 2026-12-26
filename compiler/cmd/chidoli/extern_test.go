package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

func linkDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("TMPDIR", dir)
	return dir
}

// 10.9, 19.1–19.3. Check the input in C independently of the result.
func TestExternalTypes(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	var decl, body, c, lines strings.Builder
	c.WriteString("#include <stdint.h>\n#include <stdbool.h>\n#include <float.h>\n#include <stdlib.h>\n")
	for _, v := range []struct{ typ, ctype, lo, hi, cmin, cmax string }{
		{"i8", "int8_t", "-128", "127", "INT8_MIN", "INT8_MAX"},
		{"i16", "int16_t", "-32768", "32767", "INT16_MIN", "INT16_MAX"},
		{"i32", "int32_t", "-2147483648", "2147483647", "INT32_MIN", "INT32_MAX"},
		{"i64", "int64_t", "-9223372036854775808", "9223372036854775807", "INT64_MIN", "INT64_MAX"},
		{"u8", "uint8_t", "0", "255", "0", "UINT8_MAX"},
		{"u16", "uint16_t", "0", "65535", "0", "UINT16_MAX"},
		{"u32", "uint32_t", "0", "4294967295", "0", "UINT32_MAX"},
		{"u64", "uint64_t", "0", "18446744073709551615", "0", "UINT64_MAX"},
		{"f32", "float", "-3.4028234663852886e38", "3.4028234663852886e38", "-FLT_MAX", "FLT_MAX"},
		{"f64", "double", "-1.7976931348623157e308", "1.7976931348623157e308", "-DBL_MAX", "DBL_MAX"},
		{"bool", "bool", "false", "true", "false", "true"},
	} {
		name := "swap_" + v.typ
		lo, hi := v.lo, v.hi
		switch v.typ {
		case "f32":
			lo, hi = "0xff7fffff", "0x7f7fffff"
		case "f64":
			lo, hi = "0xffefffffffffffff", "0x7fefffffffffffff"
		}
		fmt.Fprintf(&lines, "call %s %s = %s\ncall %s %s = %s\n", name, lo, hi, name, hi, lo)
		fmt.Fprintf(&decl, "extern %q fn %s(x: %s) -> %s\n\n", name, name, v.typ, v.typ)
		fmt.Fprintf(&body, "    assert(%s(%s) == %s)\n    assert(%s(%s) == %s)\n", name, v.lo, v.hi, name, v.hi, v.lo)
		fmt.Fprintf(&c, "%s %s(%s x) { static int n; if (x != (n ? %s : %s)) exit(42); return n++ ? %s : %s; }\n", v.ctype, name, v.ctype, v.cmax, v.cmin, v.cmin, v.cmax)
	}
	testFile(t, "-types.c", c.String(), 0600)
	source := decl.String() + "fn main() {\n" + body.String() + "}\n"
	runProgram(t, source, "", "", "--link", "-types.c", "--sanitize")
	recordRun(t, bin, source, 0, "", "", "--link", "-types.c", "--sanitize", "--record", "r")
	requireFileContents(t, "r", header(source)+lines.String())
	recordRun(t, bin, source, 0, "", "", "--sanitize", "--replay", "r")
}

// 10.9, 14.6, 14.7 and 19.2.
func TestExternalEffects(t *testing.T) {
	linkDir(t)
	testFile(t, "effects.c", `#include <stdint.h>
#ifdef __APPLE__
#include <pthread.h>
#endif
static int64_t state;
int64_t step(void) {
#ifdef __APPLE__
    if (!pthread_main_np()) return -1;
#endif
    return ++state;
}
void pair(int64_t a, int64_t b) { state = 100 * state + 10 * a + b; }
void finish(void) { state *= 2; }
`, 0600)
	runProgram(t, `extern "step" fn step() -> i64

extern "pair" fn pair(a: i64, b: i64)

extern "finish" fn finish()

fn work() -> Option[i64] {
    defer finish()
    for i in 0..2 {
        pair(step(), step())
    }
    let x = checked_add(step(), 9223372036854775807)?
    return Some(x)
}

fn main() {
    match work() {
        None {
            print(step())
        }
        Some(value) {
            print(value)
        }
    }
}
`, "47491\n", "", "--link", "effects.c")
}

func TestExternalExamples(t *testing.T) {
	linkDir(t)
	const decl = `extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

`
	runProgram(t, decl+`fn main() {
    print(absolute(-3))
    print(root(2.25))
}
`, "3\n1.5\n", "")
	for _, tc := range []struct{ before, body, code string }{
		{"", "absolute(-3)", "E4017"},
		{"", "print(absolute(1.0))", "E4001"},
		{"", "print(absolute())", "E4007"},
		{"", "var x: i32 = 1\n    print(absolute(mut x))", "E4021"},
		{"let size = absolute(-3)", "", "E7002"},
		{"extern \"show\" fn show(text: str)", "", "E4020"},
		{"extern \"abs\" fn size_of(x: i32) -> i32", "", "E3007"},
	} {
		src := decl
		if tc.before != "" {
			src += tc.before + "\n\nfn main() {}\n"
		} else {
			src += "fn main() {\n    " + tc.body + "\n}\n"
		}
		testFile(t, "bad.chi", src, 0600)
		var stderr bytes.Buffer
		if code := run([]string{"check", "bad.chi"}, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "error["+tc.code+"]") {
			t.Errorf("%s: exit %d: %s", src, code, &stderr)
		}
	}
}

// 4.8, 11.3, 11.8, 14.7, 14.9 and 19.1–19.3.
func TestExternalSymbolsAndFrames(t *testing.T) {
	dir := linkDir(t)
	testFile(t, "names.c", `#include <stdint.h>
#define STR1(x) #x
#define STR(x) STR1(x)
int32_t keyword(int32_t) __asm__(STR(__USER_LABEL_PREFIX__) "switch");
int32_t keyword(int32_t x) { return x+1; }
// This frame belongs to --link, even though its name matches a wrapper.
__attribute__((noinline)) int32_t chdu_next(void) {
    volatile unsigned char data[20000];
    for (int i = 0; i < 20000; i++) data[i] = 42;
    return data[19999];
}
int32_t EOF(void) { return chdu_next(); }
`, 0600)
	const source = `extern "switch" fn next(x: i32) -> i32

extern "EOF" fn end() -> i32

extern "write" fn unused()

fn main() {
    print(next(end()))
}
`
	emitted := filepath.Join(dir, "generated.c")
	const link = "names.c"
	original, path := buildProgram(t, source, "--link", link, "--emit-c", emitted)
	raw, err := os.ReadFile(emitted)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"#define CHD_MAIN_COST 264\n", "extern int32_t chdx_switch(int32_t) __asm__(",
		"__USER_LABEL_PREFIX__", "chdx_EOF(void)", "const chd_params_next *chd_args",
		"chd_params_next chdt_", ".chdu_x = ", "__attribute__((noinline)) int32_t chdu_next",
		"__attribute__((used)) = &chdx_write;",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(text, "R0401") || strings.Contains(text, "chd_params_end") || strings.Contains(text, "int32_t keyword(") {
		t.Fatal("unexpected stack check, empty argument struct or linked C in emitted file")
	}
	for _, size := range []int{16384, 16385} {
		testFile(t, "wrapper.su", "x:1:chdu_next\t"+strconv.Itoa(size)+"\tstatic\n", 0600)
		failures, err := checkStackReports(cgen.StackFrames{Costs: map[string]int64{"chdu_next": 0}}, "wrapper.c", "wrapper.su")
		if err != nil || (len(failures) == 0) != (size == 16384) {
			t.Errorf("frame %d: %v, %v", size, failures, err)
		}
	}
	// 12.2. The emitted file can be rebuilt with just its link inputs.
	exe := filepath.Join(dir, "rebuilt")
	opts := options{source: path, emitC: emitted, virtualClock: true, links: []string{link}}
	rebuildEmittedC(t, opts, source, exe)
	for _, image := range []string{original, exe} {
		cmd := exec.Command(image)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); err != nil || string(out) != "43\n" || stderr.Len() != 0 {
			t.Fatalf("%s: %v, stdout %q, stderr %q, want stdout %q and empty stderr", image, err, out, &stderr, "43\n")
		}
	}
}

// 12.2, 12.3, 12.8. All usage errors precede the source diagnostic.
func TestLinkUsage(t *testing.T) {
	linkDir(t)
	testFile(t, "bad.o.chi", "?", 0600)
	for _, path := range []string{"bad.o", "bad.cpp", "bad.C", "bad.c", "bad.so", "bad.a", "bad.dylib", "bad.tbd"} {
		testFile(t, path, "keep", 0600)
	}
	if err := os.Link("bad.c", "alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("bad.o", "sym"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("dir.a", 0700); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		testFile(t, "unreadable.c", "", 0000)
		var stderr bytes.Buffer
		if code := run([]string{"run", "bad.o.chi", "--link", "unreadable.c"}, &stderr); code != 2 {
			t.Errorf("unreadable file: exit %d: %s", code, &stderr)
		}
	}
	for _, args := range [][]string{
		{"check", "--link", "bad.c"}, {"fmt", "--link", "bad.c"}, {"run", "--link"}, {"run", "--link=bad.c"},
		{"run", "--link", "bad.cpp"}, {"run", "--link", "bad.C"}, {"run", "--link", "missing.o"}, {"build", "--link", "dir.a"},
		{"build", "--link", "bad.o"}, {"build", "--link", "bad.o", "-o", "sym"},
		{"build", "--link", "bad.c", "--emit-c", "alias"}, {"build", "--link", "bad.c", "-o", "bad.c"},
	} {
		args = append([]string{args[0], "bad.o.chi"}, args[1:]...)
		var stderr bytes.Buffer
		if code := run(args, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "usage error:") {
			t.Errorf("%v: exit %d: %s", args, code, &stderr)
		}
	}
	requireFileContents(t, "bad.c", "keep")
	requireFileContents(t, "bad.o", "keep")
	var stderr bytes.Buffer
	if code := run([]string{"run", "--link", "bad.c", "--link", "bad.o", "bad.o.chi", "--link", "bad.so", "--link", "bad.dylib", "--link", "bad.a", "--link", "bad.tbd"}, &stderr); code != 1 {
		t.Errorf("valid suffixes: exit %d: %s", code, &stderr)
	}
}

// 12.8, 12.9. The leading @ is part of the file name, and a quoted
// include still starts its search beside that file.
func TestLinkAtPrefixedSource(t *testing.T) {
	linkDir(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("Clang is unavailable")
	}
	t.Setenv("CHIDOLI_TEST_CLANG", clang)
	driver := testFile(t, filepath.Join(t.TempDir(), "clang"), `#!/bin/sh
for input do
    case "${input##*/}" in
        @*.c) echo "response-file-like source reached the driver" >&2; exit 2 ;;
    esac
done
exec "$CHIDOLI_TEST_CLANG" "$@"
`, 0700)
	t.Setenv("CC", driver)
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("XDG_CACHE_HOME", cache)
	if err := os.Mkdir("d", 0700); err != nil {
		t.Fatal(err)
	}
	const source = "extern \"linked\" fn linked() -> i32\n\nfn main() {\n    print(linked())\n}\n"
	for _, path := range []string{
		"@eat.c", "d/@eat.c", "d/@with space.c", `d/@back\slash.c`,
		`d/@with"quote.c`, `d/@with">.c`, "d/@a??-b.c", "d/@with\nnewline.c",
	} {
		t.Run(path, func(t *testing.T) {
			testFile(t, filepath.Join(filepath.Dir(path), "0.c"), "#define LINKED_VALUE 42\n", 0600)
			testFile(t, path, "#include \"0.c\"\n#include <stdint.h>\nint32_t linked(void) { return LINKED_VALUE; }\n", 0600)
			runProgram(t, source, "42\n", "", "--link", path)
			checkAbsent(t, cache)
		})
	}
}

func TestLinkFailures(t *testing.T) {
	linkDir(t)
	testFile(t, "main.chi", "extern \"absent_chidoli_symbol\" fn unused()\n\nfn main() {}\n", 0600)
	testFile(t, "one.c", "void absent_chidoli_symbol(void) {}\n", 0600)
	testFile(t, "two.c", "void absent_chidoli_symbol(void) {}\n", 0600)
	var stderr bytes.Buffer
	if code := run([]string{"check", "main.chi"}, &stderr); code != 0 {
		t.Fatal(&stderr)
	}
	for _, args := range [][]string{{"run", "main.chi"}, {"build", "main.chi", "--link", "one.c", "--link", "two.c"}} {
		stderr.Reset()
		if code := run(args, &stderr); code != 2 || !strings.Contains(stderr.String(), "absent_chidoli_symbol") || !strings.Contains(stderr.String(), "usage error: C compiler") {
			t.Errorf("%v: exit %d: %s", args, code, &stderr)
		}
	}
}

// 12.8, 12.9 and 19.4. Both archives can satisfy the same reference.
// The first one must win, including on linkers that rescan archives.
func TestLinkOrder(t *testing.T) {
	bin := testCLI(t)
	dir := linkDir(t)
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	tool := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
	}
	for _, name := range []string{"one", "two"} {
		value := "1"
		if name == "two" {
			value = "2"
		}
		testFile(t, name+".c", "int pick(void) {return "+value+";}\n", 0600)
		tool(cc, "-c", name+".c", "-o", name+".o")
		tool("ar", "rcs", name+".a", name+".o")
	}
	testFile(t, "obj.c", "int obj(void) {return 3;}\n", 0600)
	tool(cc, "-c", "obj.c", "-o", "obj.o")
	testFile(t, "lib.c", "int shared(void) {return 4;}\n", 0600)
	lib := filepath.Join(dir, "libtest.so")
	if runtime.GOOS == "darwin" {
		lib = filepath.Join(dir, "libtest.dylib")
	}
	tool(cc, "-shared", "lib.c", "-o", lib)
	testFile(t, "main.chi", `extern "total" fn total() -> i32

fn main() {
    print(total())
}
`, 0600)
	for i, tc := range []struct{ a, b, add, want string }{{"one", "two", "5", "13\n"}, {"two", "one", "5", "14\n"}, {"two", "one", "6", "15\n"}} {
		testFile(t, "program.c", "int pick(void),obj(void),shared(void);\nint total(void) {return pick()+obj()+shared()+"+tc.add+";}\n", 0600)
		cmd := testCommand(t, bin, "run", "--link", "program.c", "main.chi", "--link", "obj.o", "--link", tc.a+".a", "--link", tc.b+".a", "--link", lib)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); err != nil || string(out) != tc.want {
			t.Fatalf("run %d: %v: %s, stderr %s", i, err, out, &stderr)
		}
	}
}

// 14.10 applies to the separate translation unit too.
func TestLinkSanitize(t *testing.T) {
	linkDir(t)
	testFile(t, "cast.c", "int convert(double x) {return (int)x;}\n", 0600)
	exe, _ := buildProgram(t, "extern \"convert\" fn convert(x: f64) -> i32\n\nfn main() {\n    print(convert(1.0e40))\n}\n", "--sanitize", "--link", "cast.c")
	out, err := exec.Command(exe).CombinedOutput()
	checkExit(t, err, 102)
	if !bytes.Contains(out, []byte("cast.c:")) {
		t.Errorf("missing sanitizer diagnostic: %s", out)
	}
}

// 14.7. Observe print's thread without declaring an external function.
func TestMainThread(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS main thread")
	}
	linkDir(t)
	testFile(t, "thread.c", `#include <pthread.h>
#include <unistd.h>
ssize_t write(int fd, const void *data, size_t n) {
    _exit(fd == STDOUT_FILENO && pthread_main_np() ? 42 : 1);
}
`, 0600)
	exe, _ := buildProgram(t, "fn main() {\n    print(true)\n}\n", "--link", "thread.c")
	checkExit(t, exec.Command(exe).Run(), 42)
}

// 14.7, 14.9. The initial build checks frames. Rebuild without the main
// stack size linker flag to exercise the runtime check of the OS stack size.
func TestMainStackSize(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS main stack")
	}
	dir := linkDir(t)
	buildProgram(t, "fn main() {\n    print(true)\n}\n", "--emit-c", "generated.c")
	cc := compilerName()
	var stdout, stderr bytes.Buffer
	family, code, err := interrupts(nil).cCompilerFamily(cc, dir, &stderr)
	if code != 0 || err != nil {
		t.Fatalf("identify C compiler: exit %d, %v\n%s", code, err, &stderr)
	}
	args := generatedCFlags(cCompilerFlags(false, family, runtime.GOARCH), family)
	args = append(args, "generated.c", "-o", "rebuilt", "-lm")
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("rebuild: %v: %s", err, out)
	}
	cmd := exec.Command("./rebuilt")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	checkExit(t, cmd.Run(), 3)
	const diagnostic = "internal error: unexpected main stack size\n"
	if stdout.Len() != 0 || stderr.String() != diagnostic {
		t.Errorf("stdout %q, stderr %q, want empty stdout and stderr %q", &stdout, &stderr, diagnostic)
	}
}

// 14.7. Bypass the Chidoli stack budget to reach the guard region.
func TestExternalStackOverflow(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		darwinOnly   bool
	}{
		{
			name: "recursive",
			source: `void overflow(void) {
    static void (*volatile again)(void) = overflow;
    again();
}
`,
		},
		{
			name:       "large_frame",
			darwinOnly: true,
			// Land inside the 64 MiB guard of the 328 MiB main stack.
			source: `void overflow(void) {
    static volatile unsigned int size = 300u * 1024u * 1024u;
    volatile unsigned char frame[size];
    frame[0] = 0;
}
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.darwinOnly && runtime.GOOS != "darwin" {
				t.Skip("macOS main stack guard")
			}
			linkDir(t)
			testFile(t, "overflow.c", tc.source, 0600)
			exe, _ := buildProgram(t, "extern \"overflow\" fn overflow()\n\nfn main() {\n    overflow()\n}\n", "--link", "overflow.c")
			out, err := exec.Command(exe).CombinedOutput()
			checkExit(t, err, 3)
			if string(out) != "internal error: stack overflow\n" {
				t.Fatalf("unexpected diagnostic: %q", out)
			}
		})
	}
}

// 10.9, 12.3, 14.7, 18.3 and 18.5. A signal outside the stack
// guard and arena region is an internal error and leaves an incomplete call.
func TestExternalUnexpectedSignal(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const source = `extern "fault" fn fault()

fn main() {
    fault()
    print("returned")
}
`
	const diagnostic = "internal error: unexpected signal\n"
	runFault := func(t *testing.T, signal string, flags ...string) {
		t.Helper()
		testFile(t, "fault.c", `#include <signal.h>
void fault(void) { raise(`+signal+`); }
`, 0600)
		args := append([]string{"--link", "fault.c"}, flags...)
		if got := recordRun(t, bin, source, 3, "", diagnostic, args...); got != diagnostic {
			t.Errorf("stderr = %q, want exactly %q", got, diagnostic)
		}
	}
	for _, signal := range []string{"SIGSEGV", "SIGBUS"} {
		t.Run("ordinary/"+signal, func(t *testing.T) {
			runFault(t, signal)
		})
	}
	t.Run("record_and_replay", func(t *testing.T) {
		runFault(t, "SIGSEGV", "--record", "r")
		requireFileContents(t, "r", header(source)+"call fault =")
		recordRun(t, bin, source, 101, "", "stop[R0601] p.chi:4:5: ", "--replay", "r")
	})
}
