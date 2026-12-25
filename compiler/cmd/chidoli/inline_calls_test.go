package main

import (
	"bytes"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

// Rule 11.8. Which functions the first compilation always inlines.
func TestInlinedFunctions(t *testing.T) {
	const columns = `struct P {
    x: i64
}

fn leaf(x: i64) -> i64 {
    return x + 1
}

`
	for _, tc := range []struct{ name, source, want string }{
		{"one-call", "fn leaf() {}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"no-call", "fn leaf() {}\n\nfn main() {}\n", ""},
		{"two-calls", "fn leaf() {}\n\nfn main() {\n    leaf()\n    leaf()\n}\n", ""},
		{"two-callers", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {\n    leaf()\n    other()\n}\n", ""},
		{"called-by-unused", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"defined-after-call", "fn main() {\n    leaf()\n}\n\nfn leaf() {}\n", "chdu_leaf"},
		{"chain", "fn leaf() {}\n\nfn mid() {\n    leaf()\n}\n\nfn main() {\n    mid()\n}\n", "chdu_leaf"},
		{"recursion", "fn f(n: i64) {\n    f(n)\n}\n\nfn main() {}\n", ""},
		{"main-called", "fn main() {}\n\nfn other() {\n    main()\n}\n", ""},
		{"main-only", "fn main() {}\n", ""},
		{"argument", "fn leaf(x: i64) -> i64 {\n    return x\n}\n\nfn f(x: i64) {\n    print(x)\n}\n\nfn main() {\n    f(leaf(1))\n}\n", "chdu_f chdu_leaf"},
		{"name-in-text", "fn leaf() {}\n\nfn main() {\n    print(\"chdu_leaf(\")\n    leaf()\n}\n", "chdu_leaf"},
		{"external", "extern \"external\" fn ext()\n\nfn leaf() {\n    ext()\n}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"defer-at-one-exit", "fn leaf() {}\n\nfn main() {\n    defer leaf()\n    print(1)\n}\n", "chdu_leaf"},
		{"defer-at-shared-exits", "fn leaf() {}\n\nfn f(x: Option[i64]) -> i64 {\n    defer leaf()\n    match x {\n        Some(v) {\n            return v\n        }\n        None {\n            return 0\n        }\n    }\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"loop-once", columns + "fn main() {\n    var s = 0\n    for i in 0..3 {\n        s = leaf(s)\n    }\n    print(s)\n}\n", "chdu_leaf"},
		{"loop-twice", columns + "fn f(ps: mut soa []P, n: i64) {\n    for i in 0..n {\n        ps[i].x = leaf(i)\n    }\n}\n\nfn main() {}\n", ""},
		{"generic-uses", "fn one[T](x: T) {}\n\nfn two[T](x: T) {}\n\nfn main() {\n    one(true)\n    one(1)\n    two(1)\n    two(2)\n}\n", "chdg_1_chdu_one chdg_2_chdu_one"},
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
