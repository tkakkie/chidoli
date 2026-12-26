package main

import (
	"bytes"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

// Rule 11.8. Which functions the first compilation always inlines.
func TestInlinedFunctions(t *testing.T) {
	functionOfSize := func(tokens int) string {
		// Six declaration tokens and four for print(0). Each addition adds two.
		body := "    print(0" + strings.Repeat(" + 0", (tokens-10)/2) + ")\n"
		if tokens%2 != 0 {
			body += "    return\n"
		}
		return "fn leaf() {\n" + body + "}\n\n"
	}
	const twice = "fn main() {\n    var space: [512]i32 = zeroed()\n    leaf()\n    leaf()\n}\n"
	// Six tokens of leaf twice and 88 of mid, or 89 without its return.
	expandedTo100 := "fn leaf() {}\n\nfn mid() {\n    var room: [128]i32 = zeroed()\n    leaf()\n    leaf()\n    print(0" + strings.Repeat(" + 0", 30) + ")\n"
	const expandedCalls = "}\n\nfn main() {\n    var space: [900]i32 = zeroed()\n    mid()\n    mid()\n}\n"
	const chain = `fn leaf() {}

fn mid() {
    leaf()
}

fn top() {
    var room: [64]i32 = zeroed()
    mid()
}

fn main() {
    var room: [256]i32 = zeroed()
    top()
}
`
	const columns = `struct P {
    x: i64
}

fn leaf(x: i64) -> i64 {
    return x + 1
}

`
	const columnLoop = `fn f(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x = leaf(i)
    }
}

`
	for _, tc := range []struct{ name, source, want string }{
		{"one-call", "fn leaf() {}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"no-call", "fn leaf() {}\n\nfn main() {}\n", ""},
		{"P-calls", "fn leaf() {}\n\nfn main() {\n    leaf()\n    leaf()\n}\n", "chdu_leaf"},
		{"P-plus-one-calls", "fn leaf() {}\n\nfn main() {\n    leaf()\n    leaf()\n    leaf()\n}\n", ""},
		{"N-tokens", functionOfSize(100) + twice, "chdu_leaf"},
		{"N-plus-one-tokens", functionOfSize(101) + twice, ""},
		{"one-call-over-N", functionOfSize(101) + strings.Replace(twice, "    leaf()\n", "", 1), "chdu_leaf"},
		{"expanded-tokens", functionOfSize(46) + "fn mid() {\n    var room: [128]i32 = zeroed()\n    leaf()\n    leaf()\n}\n\n" +
			strings.ReplaceAll(twice, "leaf()", "mid()"), "chdu_leaf"},
		{"pub-N-tokens", "pub " + functionOfSize(99) + twice, "chdu_leaf"},
		{"pub-N-plus-one-tokens", "pub " + functionOfSize(100) + twice, ""},
		{"noalloc-N-tokens", "@noalloc\n" + functionOfSize(99) + twice, "chdu_leaf"},
		{"noalloc-N-plus-one-tokens", "@noalloc\n" + functionOfSize(100) + twice, ""},
		{"noalloc-pub-N-tokens", "@noalloc\npub " + functionOfSize(98) + twice, "chdu_leaf"},
		{"noalloc-pub-N-plus-one-tokens", "@noalloc\npub " + functionOfSize(99) + twice, ""},
		{"expanded-N-tokens", expandedTo100 + "    return\n" + expandedCalls, "chdu_leaf chdu_mid"},
		{"expanded-N-plus-one-tokens", strings.Replace(expandedTo100, "print(0", "print(0 + 0", 1) + expandedCalls, "chdu_leaf"},
		{"two-calls-on-one-line", "fn leaf(x: i64) -> i64 {\n    return x\n}\n\nfn main() {\n    var room: [64]i32 = zeroed()\n    print(leaf(leaf(1)))\n}\n", "chdu_leaf"},
		{"two-callers", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {\n    leaf()\n    other()\n}\n", "chdu_leaf"},
		{"competing-leaves", "fn z() {}\n\nfn a() {}\n\nfn main() {\n    z()\n    a()\n}\n", "chdu_a"},
		{"competing-leaves-by-bytes", "fn b() {}\n\nfn aa() {}\n\nfn main() {\n    b()\n    aa()\n}\n", "chdu_aa"},
		{"ready-callers-join-queue-tail", `fn a() {}

fn b() {}

fn left() {
    a()
}

fn right() {
    b()
}

fn top() {
    var room: [32]i32 = zeroed()
    left()
}

fn main() {
    var room: [96]i32 = zeroed()
    top()
    right()
}
`, "chdu_a chdu_b chdu_left chdu_right"},
		{"ready-callers-use-definition-order", `fn leaf() {}

fn z() {
    leaf()
}

fn a() {
    leaf()
}

fn main() {
    var room: [32]i32 = zeroed()
    a()
    z()
}
`, "chdu_leaf chdu_z"},
		{"frame-need-once-per-callee", `fn a() {}

fn b() {}

fn main() {
    var room: [32]i32 = zeroed()
    a()
    a()
    b()
}
`, "chdu_a chdu_b"},
		{"second-caller-lacks-room", `fn leaf() {
    var room: [32]i32 = zeroed()
}

fn roomy() {
    var room: [32]i32 = zeroed()
    leaf()
}

fn main() {
    leaf()
}
`, ""},
		{"first-caller-lacks-room", `fn leaf() {
    var room: [32]i32 = zeroed()
}

fn tight() {
    leaf()
}

fn main() {
    var room: [64]i32 = zeroed()
    leaf()
}
`, ""},
		{"frame-at-limit", "fn leaf() {\n    var a: [1]i32 = zeroed()\n}\n\nfn main() {\n    var a: [1]i32 = zeroed()\n    leaf()\n}\n", "chdu_leaf"},
		{"frame-over-limit", "fn leaf() {\n    var a: [2]i32 = zeroed()\n}\n\nfn main() {\n    var a: [1]i32 = zeroed()\n    leaf()\n}\n", ""},
		{"called-by-unused", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"defined-after-call", "fn main() {\n    leaf()\n}\n\nfn leaf() {}\n", "chdu_leaf"},
		{"chain", chain, "chdu_leaf chdu_mid chdu_top"},
		{"chain-frame-over-limit", "fn leaf() {}\n\nfn mid() {\n    leaf()\n}\n\nfn main() {\n    mid()\n}\n", "chdu_leaf"},
		{"unmarked-callee", "fn leaf() {}\n\nfn mid() {\n    leaf()\n    leaf()\n    leaf()\n}\n\nfn main() {\n    mid()\n}\n", ""},
		{"recursion", "fn f(n: i64) {\n    f(n)\n}\n\nfn main() {}\n", ""},
		{"mutual-recursion", "fn f() {\n    g()\n}\n\nfn g() {\n    f()\n}\n\nfn main() {\n    f()\n}\n", ""},
		{"main-called", "fn main() {}\n\nfn other() {\n    main()\n}\n", ""},
		{"main-only", "fn main() {}\n", ""},
		{"argument", "fn leaf(x: i64) -> i64 {\n    return x\n}\n\nfn f(x: i64) {\n    print(x)\n}\n\nfn main() {\n    var room: [64]i32 = zeroed()\n    f(leaf(1))\n}\n", "chdu_f chdu_leaf"},
		{"name-in-text", "fn leaf() {}\n\nfn main() {\n    print(\"chdu_leaf(\")\n    leaf()\n}\n", "chdu_leaf"},
		{"external", "extern \"external\" fn ext()\n\nfn leaf() {\n    ext()\n}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"defer-at-one-exit", "fn leaf() {}\n\nfn main() {\n    defer leaf()\n    print(1)\n}\n", "chdu_leaf"},
		{"defer-at-shared-exits", "fn leaf() {}\n\nfn f(x: Option[i64]) -> i64 {\n    defer leaf()\n    match x {\n        Some(v) {\n            return v\n        }\n        None {\n            return 0\n        }\n    }\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"loop-once", columns + "fn main() {\n    var s = 0\n    for i in 0..3 {\n        s = leaf(s)\n    }\n    print(s)\n}\n", "chdu_leaf"},
		{"loop-twice", columns + columnLoop + "fn main() {}\n", ""},
		{"loop-twice-and-another-call", columns + columnLoop + "fn main() {\n    print(leaf(0))\n}\n", ""},
		{"generic-uses", "fn one[T](x: T) {}\n\nfn two[T](x: T) {}\n\nfn main() {\n    var room: [256]i32 = zeroed()\n    one(true)\n    one(1)\n    two(1)\n    two(2)\n}\n", "chdg_1_chdu_one chdg_2_chdu_one chdg_3_chdu_two"},
		{"generic-uses-with-a-doubled-call", `struct P {
    x: bool
}

fn leaf[T](x: T) -> T {
    return copy(x)
}

fn f(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x = leaf(true)
    }
}

fn main() {
    var room: [256]i32 = zeroed()
    print(leaf(1))
    print(leaf(2))
}
`, "chdg_2_chdu_leaf"},
		{"generic-caller", "fn leaf() {}\n\nfn f[T](x: T) {\n    leaf()\n}\n\nfn main() {\n    f(true)\n}\n", "chdu_leaf"},
		{"generic-caller-with-two-uses", "fn leaf() {}\n\nfn f[T](x: T) {\n    leaf()\n}\n\nfn main() {\n    f(true)\n    f(1)\n}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, frames := translateStackSource(t, tc.source)
			if got := strings.Join(slices.Sorted(maps.Keys(frames.Inline)), " "); got != tc.want {
				t.Errorf("inlines %q, want %q", got, tc.want)
			}
			if strings.Contains(code, "always_inline)) inline void chdu_") {
				t.Error("the translation has a mark for inlining")
			}
			definitions := 0
			for _, line := range strings.SplitAfter(code, "\n") {
				if name, _ := cgen.InlineDefinition(line); frames.Inline[name] {
					definitions++
				}
			}
			if definitions != len(frames.Inline) {
				t.Errorf("found %d definitions to mark, want %d", definitions, len(frames.Inline))
			}
		})
	}
}

// inlineCC runs the real compiler and keeps the C of each compilation. After a
// marked compilation it does what INLINE says.
const inlineCC = `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
source= output= flags= last=
for arg do
    case "$last/$arg" in
        -o/*) output=$arg ;;
        */program.c) source=$arg ;;
        *) flags="$flags $arg" ;;
    esac
    last=$arg
done
if [ -z "$source" ]; then exec "$REAL_CC" "$@"; fi
case "$TMPDIR" in
    */inline) name=inline ;;
    */retry/retry) name=retry2 ;;
    */retry) name=retry ;;
    *) name=plain ;;
esac
echo "$name" >> "$KEEP/calls"
if [ "$name" = plain ] && [ -e "$TMPDIR/inline" ]; then
    echo "the marked compilation still takes space" >&2
    exit 1
fi
echo "$flags" > "$KEEP/$name.flags"
cp "$source" "$KEEP/$name.c"
case "$INLINE/$name" in
    third/retry2) fault=good ;;
    never/*|third/*) fault=large ;;
    */inline) fault=$INLINE ;;
    *) fault=good ;;
esac
case "$fault" in
    error) echo "inline diagnostic" >&2; exit 1 ;;
    crash) kill -KILL $$ ;;
    signal) kill -TERM "$PPID"; while :; do :; done ;;
    warning) echo "inline warning" >&2 ;;
    printed) echo "inline warning" ;;
esac
"$REAL_CC" "$@"
case "$fault" in warning|printed) echo rejected > "$output"; exit 0 ;; esac
report="${output%.o}.su"
if [ ! -e "$report" ]; then report="$output-program.su"; fi
case "$fault" in
    large) printf 'p.chi:1:chdu_mid\t99999999\tstatic\n' >> "$report" ;;
    unbounded) printf 'p.chi:1:chdu_leaf.cold\t16\tdynamic\n' >> "$report" ;;
    unknown) printf 'p.chi:1:chd_fake\t16\tstatic\n' >> "$report" ;;
    external) printf 'p.chi:1:chdu_twice\t99999999\tstatic\n' >> "$report" ;;
    missing) grep -v 'chdu_leaf' "$report" > "$KEEP/report"; cp "$KEEP/report" "$report" ;;
    unreadable) rm "$report"; mkdir "$report" ;;
    lost) rm "$report" ;;
    *) exit 0 ;;
esac
# A rejected result must not be used.
echo rejected > "$output"
`

const inlineSource = `extern "twice" fn twice(x: i32) -> i32

fn leaf(x: i32) -> i32 {
    return twice(x) + 1
}

fn mid(x: i32) -> i32 {
    var s = x
    for i in 0..4 {
        s = leaf(s)
    }
    return s
}

fn main() {
    print(mid(3))
}
`

// Rule 11.8. A large callee cannot crowd a small callee out of the first compilation.
func TestInlineLargeCallee(t *testing.T) {
	const source = `fn big(n: i64) {
    var a: [4096]i32 = zeroed()
    for i in 0..4096 {
        a[i] = i32(i)
    }
    let index = n & 4095
    assert(a[index] == i32(index))
}

fn small() {
    print(7)
}

fn main() {
    big(clock_ns())
    small()
}
`
	dir := t.TempDir()
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("KEEP", dir)
	t.Setenv("INLINE", "good")
	t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), inlineCC, 0700))
	runProgram(t, source, "7\n", "", "--no-cache")
	requireFileContents(t, filepath.Join(dir, "calls"), "inline\n")
	data, err := os.ReadFile(filepath.Join(dir, "inline.c"))
	if err != nil {
		t.Fatal(err)
	}
	marks := inlineMark.FindAllStringSubmatch(string(data), -1)
	if len(marks) != 1 || marks[0][1] != "chdu_small" {
		t.Fatalf("marked definitions: %v", marks)
	}
}

// Rule 11.8. The sprite loop's two helpers have no calls left after compilation.
func TestInlineSprites(t *testing.T) {
	dir := t.TempDir()
	workloads, err := filepath.Abs("../../../bench/runtime/workloads")
	if err != nil {
		t.Fatal(err)
	}
	cc := compilerName()
	t.Setenv("REAL_CC", cc)
	t.Setenv("KEEP", dir)
	t.Setenv("INLINE", "good")
	t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), inlineCC, 0700))
	var stderr bytes.Buffer
	args := []string{"build", filepath.Join(workloads, "sprites.chi"),
		"--link", filepath.Join(workloads, "sprites_draw.c"), "--no-cache", "-o", filepath.Join(dir, "sprites")}
	if code := run(args, &stderr); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}
	requireFileContents(t, filepath.Join(dir, "calls"), "inline\n")
	family, _, err := interrupts(nil).cCompilerFamily(cc, dir, &stderr)
	if err != nil {
		t.Fatalf("C compiler family: %v: %s", err, &stderr)
	}
	flags := generatedCFlags(cCompilerFlags(false, family, runtime.GOARCH), family)
	asmPath := filepath.Join(dir, "sprites.s")
	if out, err := exec.Command(cc, append(flags, "-S", filepath.Join(dir, "inline.c"), "-o", asmPath)...).CombinedOutput(); err != nil {
		t.Fatalf("assembly: %v: %s", err, out)
	}
	assembly, err := os.ReadFile(asmPath)
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?m)^\s*(?:bl|callq?)\s+_?chdu_(?:is_wall|update_sprites)(?:[.@\s]|$)`)
	if match := call.Find(assembly); match != nil {
		t.Fatalf("call in the first compilation: %s", match)
	}
}

// buildInline builds inlineSource, with its external function in C if link is set
// and otherwise with one in Chidoli.
func buildInline(t *testing.T, inline string, link bool, flags ...string) (code int, stderr, calls string) {
	t.Helper()
	t.Setenv("REAL_CC", compilerName())
	t.Chdir(t.TempDir())
	keep := t.TempDir()
	t.Setenv("KEEP", keep)
	t.Setenv("INLINE", inline)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("CC", testFile(t, "./cc", inlineCC, 0700))
	source := inlineSource
	args := append([]string{"build", "p.chi", "-o", "out", "--emit-c", "out.c"}, flags...)
	if link {
		args = append(args, "--link", "twice.c")
	} else {
		source = strings.Replace(source, "twice(x) + 1", "x * 2 + 1", 1)
		source = source[strings.Index(source, "fn leaf"):]
	}
	testFile(t, "p.chi", source, 0600)
	testFile(t, "ld", "linker", 0600)
	testFile(t, "twice.c", "#include <stdint.h>\nint32_t twice(int32_t x);\nint32_t twice(int32_t x) { return 2 * x; }\n", 0600)
	var output bytes.Buffer
	code = run(args, &output)
	data, err := os.ReadFile(filepath.Join(keep, "calls"))
	if err != nil {
		t.Fatalf("no compilation: %v; exit %d, %s", err, code, &output)
	}
	entries, err := os.ReadDir(os.Getenv("TMPDIR"))
	if err != nil || len(entries) != 0 {
		t.Errorf("temporary files after the build: %v, %v", entries, err)
	}
	return code, output.String(), strings.Join(strings.Fields(string(data)), " ")
}

var inlineMark = regexp.MustCompile(`(?m)^static __attribute__\(\(used\)\) __attribute__\(\(always_inline\)\) inline \w+ (\w+)\(.*\) \{$`)

// Rule 11.8. A good marked compilation is the only one and its result is used.
// After any failure or diagnostic of it the build is that of the C without the marks, and
// nothing of the failure is reported.
func TestInlinedBuilds(t *testing.T) {
	for _, tc := range []struct{ inline, calls string }{
		{"good", "inline"},
		{"warning", "inline plain"},
		{"printed", "inline plain"},
		{"error", "inline plain"},
		{"crash", "inline plain"},
		{"large", "inline plain"},
		{"unbounded", "inline plain"},
		{"unknown", "inline plain"},
		{"external", "inline plain"},
		{"missing", "inline plain"},
		{"unreadable", "inline plain"},
		{"lost", "inline plain"},
		{"third", "inline plain retry retry2"},
	} {
		for _, mode := range []struct {
			name  string
			link  bool
			flags []string
		}{{"link", true, nil}, {"alone", false, nil}, {"sanitize", false, []string{"--sanitize"}}} {
			if tc.inline == "external" && !mode.link {
				continue
			}
			t.Run(tc.inline+"/"+mode.name, func(t *testing.T) {
				code, stderr, calls := buildInline(t, tc.inline, mode.link, mode.flags...)
				if code != 0 || stderr != "" || calls != tc.calls {
					t.Fatalf("exit %d, stderr %q, compilations %q, want 0, nothing and %q", code, stderr, calls, tc.calls)
				}
				if out, err := exec.Command("./out").CombinedOutput(); err != nil || string(out) != "63\n" {
					t.Errorf("run: %v, %q, want 63", err, out)
				}
				marked, err := os.ReadFile(filepath.Join(os.Getenv("KEEP"), "inline.c"))
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, m := range inlineMark.FindAllStringSubmatch(string(marked), -1) {
					names = append(names, m[1])
				}
				if !slices.Equal(names, []string{"chdu_leaf"}) {
					t.Errorf("marked %q, want only chdu_leaf", names)
				}
				unmarked := strings.Replace(string(marked), "__attribute__((used)) __attribute__((always_inline)) inline ", "__attribute__((used)) ", 1)
				requireFileContents(t, "out.c", unmarked)
				if tc.calls != "inline" {
					requireFileContents(t, filepath.Join(os.Getenv("KEEP"), "plain.c"), unmarked)
				}
				flags, err := os.ReadFile(filepath.Join(os.Getenv("KEEP"), "inline.flags"))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range strings.Fields(tc.calls) {
					requireFileContents(t, filepath.Join(os.Getenv("KEEP"), name+".flags"), string(flags))
				}
			})
		}
	}
}

// Rule 11.8. A marked compilation that cannot even be prepared is one that failed.
func TestInlinedBuildUnprepared(t *testing.T) {
	for name, prepare := range map[string]func(source string){
		"directory": func(source string) {
			testFile(t, source, "", 0600)
			testFile(t, filepath.Join(filepath.Dir(source), "inline"), "in the way", 0600)
		},
		// The C of the translation cannot be read; the C compiler here does not.
		"file": func(source string) {
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			setupResults(t)
			source := filepath.Join(t.TempDir(), "program.c")
			prepare(source)
			frames := cgen.StackFrames{Inline: map[string]bool{"chdu_leaf": true}}
			written := &compilerDiagnostics{Writer: io.Discard}
			exe := filepath.Join(filepath.Dir(source), "program")
			t.Setenv("CC", testFile(t, "./cc", "#!/bin/sh\nwhile [ \"$1\" != -o ]; do shift; done\n: > \"$2.su\"\necho plain > \"$2\"\n", 0700))
			if code, err, stackErr := interrupts(nil).compileCheckedC("./cc", source, exe, nil, nil, written, frames, nil); code != 0 || err != nil || stackErr != nil {
				t.Fatalf("build: %d, %v, %v", code, err, stackErr)
			}
			requireFileContents(t, exe, "plain\n")
			if !written.written {
				t.Error("the result can be stored")
			}
		})
	}
}

// Rule 11.8. After the marked compilation there are three, and no more.
func TestInlinedBuildFails(t *testing.T) {
	code, stderr, calls := buildInline(t, "never", false)
	if want := "inline plain retry retry2"; code != 3 || calls != want || strings.Count(stderr, "internal error: C stack frames for chdu_mid exceed") != 1 {
		t.Errorf("exit %d, stderr %q, compilations %q, want 3 after %q", code, stderr, calls, want)
	}
	checkAbsent(t, "out")
}

// Rule 11.8. A signal during the marked compilation ends the build.
func TestInlinedBuildSignal(t *testing.T) {
	if code, stderr, calls := buildInline(t, "signal", false); code != 143 || calls != "inline" {
		t.Errorf("exit %d, stderr %q, compilations %q, want 143 after one", code, stderr, calls)
	}
	checkAbsent(t, "out")
}

// Rules 11.8 and 12.9. A failure of the C compiler that the next build may not
// have leaves no stored result; frames that do not fit are the same every time.
func TestInlinedBuildStoredResult(t *testing.T) {
	for _, tc := range []struct {
		inline  string
		entries int
	}{{"good", 1}, {"large", 1}, {"missing", 0}, {"warning", 0}, {"printed", 0}, {"error", 0}, {"crash", 0}, {"unreadable", 0}, {"lost", 0}} {
		t.Run(tc.inline, func(t *testing.T) {
			cc := compilerName()
			cache := setupResults(t)
			t.Setenv("CC", cc)
			if code, stderr, _ := buildInline(t, tc.inline, false); code != 0 {
				t.Fatalf("exit %d, %s", code, stderr)
			}
			resultEntries(t, cache, tc.entries)
		})
	}
}

// Rules 11.4 and 11.8. An inlined function's array is in the frame of a
// function that calls itself until the budget ends, and the budget ends first.
func TestInlinedStackStop(t *testing.T) {
	const array = `    var a: [500]i32 = zeroed()
    for i in 0..500 {
        a[i] = x + i32(i % 7)
    }
`
	source := "fn leaf(x: i32) -> i32 {\n" + array + `    return a[i64(x % 500)]
}

fn deep(x: i32) -> i32 {
` + array + `    return leaf(x) + a[3] - deep((x + 1) % 1000)
}

fn main() {
    print(deep(1))
}
`
	for _, flags := range [][]string{{"--no-cache"}, {"--sanitize", "--no-cache"}} {
		t.Run(flags[0], func(t *testing.T) {
			if _, frames := translateStackSource(t, source); !frames.Inline["chdu_leaf"] || len(frames.Inline) != 1 {
				t.Fatalf("inlines %v, want chdu_leaf", frames.Inline)
			}
			t.Setenv("REAL_CC", compilerName())
			t.Setenv("CC", testFile(t, filepath.Join(t.TempDir(), "cc"), `#!/bin/sh
case "$*" in *program.c*) case "$TMPDIR" in */inline) ;; *) echo "unexpected compilation" >&2; exit 1 ;; esac ;; esac
exec "$REAL_CC" "$@"
`, 0700))
			runProgram(t, source, "", "R0401", flags...)
		})
	}
}
