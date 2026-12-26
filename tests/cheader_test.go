package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	cheaderChduSrc = `pub struct S {
    tag: u8
    val: i32
}

extern "ch_mod_fn" fn mod_fn(s: ref S) -> i32

extern "ch_no_args" fn mod_no_args() -> i32

pub fn call_mod(s: ref S) -> i32 {
    return mod_fn(s)
}
`

	cheaderMainSrc = `import chdu

type Meters = distinct f32

type Flag = distinct bool

struct S {
    head: u8
    body: i64
}

struct NULL {
    errno: i32
    long: u8
}

struct EOF {
    item_t: u16
    atomic_x: i32
}

struct Inner {
    tag: u8
    vals: [2]i16
}

struct Outer {
    inner: Inner
    int: [2][3]f32
    flag: Flag
}

resource Res

extern "ch_no_args" fn no_args() -> i32

extern "ch_no_ret" fn no_ret(
    a: i8,
    b: i16,
    c: i32,
    d: i64,
    e: u8,
    f: u16,
    g: u32,
    h: u64,
    x: f32,
    y: f64,
    ok: bool,
)

extern "ch_structs" fn use_structs(
    s: ref S,
    sm: mut S,
    n: ref NULL,
    e: mut EOF,
    o: ref Outer,
    im: mut Inner,
) -> i32

extern "ch_arrays" fn use_arrays(a: ref [4]u32, m: mut [2][3]f32) -> f32

extern "ch_slices" fn use_slices(
    ns: ref []i32,
    nm: mut []u8,
    ss: ref []Inner,
    am: mut [][3]f32,
) -> i64

extern "ch_str_names" fn use_str_names(
    atomic: ref str,
    atomic_len: i64,
    errno: i32,
    long: i32,
    item_t: i32,
    int: i32,
) -> i64

extern "ch_vec_distinct" fn use_vec_distinct(
    v2: ref Vec2,
    v3: mut Vec3,
    v4: ref Vec4,
    m: ref Meters,
    mm: mut Meters,
    fl: ref Flag,
) -> f32

extern "ch_res_open" fn res_open(seed: i32) -> Option[Res]

extern "ch_res_get" fn res_get(r: ref Res) -> i32

extern "ch_res_add" fn res_add(r: mut Res, delta: i32) -> i32

extern "ch_res_close" fn res_close(r: move Res)

extern "ch_no_ret_calls" fn no_ret_calls() -> i32

extern "ch_res_close_calls" fn res_close_calls() -> i32

fn main() {
    let ms = chdu.S{tag: 7, val: -123456}
    print(chdu.call_mod(ms))
    print(no_args())
    no_ret(-128, -32768, -2147483648, -9223372036854775808, 255, 65535, 4294967295, 18446744073709551615, 1.5, -2.25, true)

    let s = S{head: 9, body: -900}
    var sm = S{head: 1, body: 2}
    let n = NULL{errno: 5, long: 3}
    var e = EOF{item_t: 400, atomic_x: -40}
    let o = Outer{
        inner: Inner{tag: 4, vals: [10, -20]},
        int: [[1.0, 2.0, 3.0], [4.0, 5.0, 6.0]],
        flag: Flag(true),
    }
    var im = Inner{tag: 2, vals: [30, 40]}
    print(use_structs(s, mut sm, n, mut e, o, mut im))
    print(sm.head)
    print(sm.body)
    print(e.item_t)
    print(e.atomic_x)
    print(im.tag)
    print(im.vals[0])
    print(im.vals[1])

    let a: [4]u32 = [10, 20, 30, 40]
    var m: [2][3]f32 = [[1.0, 2.0, 3.0], [4.0, 5.0, 6.0]]
    print(use_arrays(a, mut m))
    print(m[0][0])
    print(m[0][1])
    print(m[0][2])
    print(m[1][0])
    print(m[1][1])
    print(m[1][2])

    let ns: [3]i32 = [2, 4, 6]
    var nm: [2]u8 = [1, 9]
    let ss: [2]Inner = [Inner{tag: 3, vals: [5, 0]}, Inner{tag: 8, vals: [0, -9]}]
    var am: [2][3]f32 = [[1.0, 2.0, 3.0], [4.0, 5.0, 6.0]]
    print(use_slices(ns, mut nm, ss, mut am))
    print(nm[0])
    print(nm[1])
    print(am[0][0])
    print(am[0][1])
    print(am[0][2])
    print(am[1][0])
    print(am[1][1])
    print(am[1][2])

    let ens: [0]i32 = []
    var enm: [0]u8 = []
    let ess: [0]Inner = []
    var eam: [0][3]f32 = []
    print(use_slices(ens, mut enm, ess, mut eam))

    print(use_str_names("hi", 100, 1, 2, 3, 4))
    print(use_str_names("", 100, 1, 2, 3, 4))

    let v2 = Vec2{x: 1.0, y: 2.0}
    var v3 = Vec3{x: 3.0, y: 4.0, z: 5.0}
    let v4 = Vec4{x: 6.0, y: 7.0, z: 8.0, w: 9.0}
    let mt = Meters(1.5)
    var mm = Meters(2.5)
    let fl = Flag(false)
    print(use_vec_distinct(v2, mut v3, v4, mt, mut mm, fl))
    print(v3.x)
    print(v3.y)
    print(v3.z)
    print(f32(mm))

    var maybe0 = res_open(0)
    match move maybe0 {
        Some(r) {
            var own = move r
            defer res_close(move own)
            print("unexpected")
        }
        None {
            print("none")
        }
    }
    var maybe1 = res_open(10)
    match move maybe1 {
        Some(r) {
            var own = move r
            defer res_close(move own)
            print(res_get(own))
            print(res_add(mut own, 5))
        }
        None {
            print("missing")
        }
    }
    print(no_ret_calls())
    print(res_close_calls())
}
`

	// Hand-worked from spec/v0.0.6/27-c-functions.md (27.6) in 23.3 module order (main, then chdu).
	cheaderWant = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct S {
    uint8_t head;
    int64_t body;
};
struct struct_NULL {
    int32_t errno_;
    uint8_t long_;
};
struct struct_EOF {
    uint16_t item_t_;
    int32_t atomic_x__;
};
struct Inner {
    uint8_t tag;
    int16_t vals[2];
};
struct Outer {
    struct Inner inner;
    float int_[2][3];
    bool flag;
};
struct Vec2 {
    float x;
    float y;
};
struct Vec3 {
    float x;
    float y;
    float z;
};
struct Vec4 {
    float x;
    float y;
    float z;
    float w;
};
struct Res;
struct chdu_S {
    uint8_t tag;
    int32_t val;
};
int32_t ch_no_args(void);
void ch_no_ret(int8_t a, int16_t b, int32_t c, int64_t d, uint8_t e, uint16_t f, uint32_t g, uint64_t h, float x, double y, bool ok);
int32_t ch_structs(const struct S *s, struct S *sm, const struct struct_NULL *n, struct struct_EOF *e, const struct Outer *o, struct Inner *im);
float ch_arrays(const uint32_t (*a)[4], float (*m)[2][3]);
int64_t ch_slices(const int32_t *ns, int64_t ns_len_, uint8_t *nm, int64_t nm_len_, const struct Inner *ss, int64_t ss_len_, float (*am)[3], int64_t am_len_);
int64_t ch_str_names(const uint8_t *atomic, int64_t atomic_len_, int64_t atomic_len__, int32_t errno_, int32_t long_, int32_t item_t_, int32_t int_);
float ch_vec_distinct(const struct Vec2 *v2, struct Vec3 *v3, const struct Vec4 *v4, const float *m, float *mm, const bool *fl);
struct Res *ch_res_open(int32_t seed);
int32_t ch_res_get(const struct Res *r);
int32_t ch_res_add(struct Res *r, int32_t delta);
void ch_res_close(struct Res *r);
int32_t ch_no_ret_calls(void);
int32_t ch_res_close_calls(void);
int32_t ch_mod_fn(const struct chdu_S *s);
#endif
`

	cheaderWantStdout = `-123449
77
14
11
22
401
41
6
31
42
52.5
11.5
12.5
13.5
14
15
16
9
7
8
97
98
99
-4
-5
-6
0
112
110
11.5
30
40
50
12.5
none
10
15
1
1
`
)

var cheaderFuncNames = []string{
	"ch_mod_fn",
	"ch_no_args",
	"ch_no_ret",
	"ch_structs",
	"ch_arrays",
	"ch_slices",
	"ch_str_names",
	"ch_vec_distinct",
	"ch_res_open",
	"ch_res_get",
	"ch_res_add",
	"ch_res_close",
	"ch_no_ret_calls",
	"ch_res_close_calls",
}

func setupCHeaderTest(t *testing.T) (r testRunner, listed bool, recVer string) {
	t.Helper()
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	sanitize, err := parseSanitizeEnv()
	if err != nil {
		t.Fatal(err)
	}
	requireImplDir(t, "compiler", cmdDir)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	listed = anySectionTestListed(allTests, required, suiteVersions, "27")
	if !listed && os.Getenv("CHIDOLI_ALL") != "1" {
		t.Skipf("no test of a 27/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}
	r = testRunner{
		kind:          implCompiler,
		bin:           buildImpl(t, cmdDir, "chidoli"),
		interp:        buildInterp(t),
		interpRecords: buildInterpRecords(t),
		timeout:       processTimeout,
		sanitize:      sanitize,
	}
	return r, listed, compilerRecordVersion(allTests, required)
}

func checkCHeaderResult(t *testing.T, r testRunner, listed bool, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if !listed {
		t.Skip(err.Error())
	}
	t.Fatal(err)
}

type detectedCC struct {
	name string
	path string
}

// detectCCompilers returns real Clang and real GCC found in PATH.
// On macOS, "gcc" can be Clang, so --version is checked.
func detectCCompilers() []detectedCC {
	var out []detectedCC
	if p, err := exec.LookPath("clang"); err == nil {
		if ver, err := exec.Command(p, "--version").CombinedOutput(); err == nil {
			if strings.Contains(strings.ToLower(string(ver)), "clang") {
				out = append(out, detectedCC{name: "clang", path: p})
			}
		}
	}
	for _, cand := range []string{"gcc", "gcc-15", "gcc-14", "gcc-13", "gcc-12"} {
		p, err := exec.LookPath(cand)
		if err != nil {
			continue
		}
		ver, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil {
			continue
		}
		if isRealGCC(string(ver)) {
			out = append(out, detectedCC{name: "gcc", path: p})
			break
		}
	}
	return out
}

// isRealGCC reports whether the answer to --version is GCC's. On macOS gcc is
// Clang under another name.
func isRealGCC(version string) bool {
	low := strings.ToLower(version)
	return !strings.Contains(low, "clang") && (strings.Contains(low, "gcc") || strings.Contains(low, "free software foundation"))
}

func isLinuxCI() bool {
	return runtime.GOOS == "linux" && os.Getenv("CI") == "true"
}

func requireCCompilers(t *testing.T) []detectedCC {
	t.Helper()
	ccs := detectCCompilers()
	have := make(map[string]bool, len(ccs))
	for _, cc := range ccs {
		have[cc.name] = true
	}
	for _, name := range []string{"clang", "gcc"} {
		if !have[name] {
			if isLinuxCI() {
				t.Errorf("%s not found on Linux CI", name)
			} else {
				t.Logf("%s not found", name)
			}
		}
	}
	if len(ccs) == 0 {
		if isLinuxCI() {
			t.FailNow()
		}
		t.Skip("no clang or gcc found")
	}
	return ccs
}

func supportsC23(r testRunner, dir, ccPath string) bool {
	probe := filepath.Join(dir, "c23_probe.c")
	if err := os.WriteFile(probe, []byte("struct s { int x; }; struct s { int x; }; int x;\n"), 0o644); err != nil {
		return false
	}
	res := r.execCmd(dir, ccPath, "-std=c23", "-fsyntax-only", probe)
	return res.startErr == nil && !res.timedOut && res.exitCode == 0
}

type c23Mutation struct {
	name string
	old  string
	new  string
	path string
}

func checkStrictC11OptLevels(
	t *testing.T,
	r testRunner,
	listed bool,
	stage func(*testing.T) (dir, entry, cFile string),
	want testHeader,
) {
	t.Helper()
	ccs := requireCCompilers(t)
	for _, cc := range ccs {
		cc := cc
		for _, opt := range []string{"-O0", "-O2", "-O3"} {
			opt := opt
			t.Run(cc.name+"/"+opt, func(t *testing.T) {
				t.Parallel()
				dir, entry, cFile := stage(t)
				objPath := filepath.Join(dir, "linked.o")
				ccRes := r.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", opt, "-c", cFile, "-o", objPath)
				if err := r.checkBuildOK(ccRes, cc.name+" "+opt, filepath.Base(cFile)); err != nil {
					checkCHeaderResult(t, r, listed, err)
				}
				runRes := r.execCmd(dir, r.bin, "run", entry, "--link", objPath, "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkRuntime(runRes, entry, want))
			})
		}
	}
}

func checkC23Compatibility(
	t *testing.T,
	r testRunner,
	listed bool,
	stage func(*testing.T) (dir, entry, cFile string),
	header string,
	funcNames []string,
	mutations []c23Mutation,
) {
	t.Helper()
	ccs := requireCCompilers(t)
	dir, entry, cFile := stage(t)
	emittedPath := filepath.Join(dir, "prog.c")
	exePath := filepath.Join(dir, "prog")
	buildRes := r.execCmd(dir, r.bin, "build", entry, "--link", cFile, "--emit-c", emittedPath, "-o", exePath, "--virtual-clock")
	checkCHeaderResult(t, r, listed, r.checkBuildOK(buildRes, "build --emit-c", entry))

	emitted, err := os.ReadFile(emittedPath)
	if err != nil {
		t.Fatalf("reading emitted C: %v", err)
	}
	var defines strings.Builder
	for _, fn := range funcNames {
		fmt.Fprintf(&defines, "#define chdx_%s %s\n", fn, fn)
	}
	combined := header + defines.String() + string(emitted)
	combinedPath := filepath.Join(dir, "combined.c")
	writeCLIFile(t, combinedPath, combined)

	muts := make([]c23Mutation, len(mutations))
	copy(muts, mutations)
	for i := range muts {
		m := &muts[i]
		badHeader := strings.Replace(header, m.old, m.new, 1)
		if badHeader == header {
			t.Fatalf("failed to apply mutation %s for negative C23 check", m.name)
		}
		m.path = filepath.Join(dir, "combined_bad_"+m.name+".c")
		writeCLIFile(t, m.path, badHeader+defines.String()+string(emitted))
	}

	c23Flags := []string{
		"-std=c23",
		"-D_POSIX_C_SOURCE=200809L",
		"-D_DEFAULT_SOURCE=1",
		"-D_DARWIN_C_SOURCE=1",
		"-w",
		"-fsyntax-only",
	}
	checked := 0
	for _, cc := range ccs {
		if !supportsC23(r, dir, cc.path) {
			if isLinuxCI() {
				t.Errorf("%s does not support -std=c23 on Linux CI", cc.name)
			} else {
				t.Logf("%s does not support -std=c23; skipping", cc.name)
			}
			continue
		}
		checked++
		okRes := r.execCmd(dir, cc.path, append(append([]string(nil), c23Flags...), combinedPath)...)
		if err := r.checkBuildOK(okRes, cc.name+" -std=c23", "combined.c"); err != nil {
			checkCHeaderResult(t, r, listed, err)
		}
		for _, m := range muts {
			badRes := r.execCmd(dir, cc.path, append(append([]string(nil), c23Flags...), m.path)...)
			if badRes.startErr != nil || badRes.timedOut || badRes.exitCode == 0 {
				checkCHeaderResult(t, r, listed, fmt.Errorf("%s -std=c23 unexpectedly accepted %s mismatch (exit=%d)", cc.name, m.name, badRes.exitCode))
			}
		}
	}
	if checked == 0 && !isLinuxCI() {
		t.Skip("no compiler with -std=c23 support")
	}
}

func stageCHeaderProgram(t *testing.T, dir string) string {
	t.Helper()
	writeCLIFile(t, filepath.Join(dir, "chdu.chi"), cheaderChduSrc)
	writeCLIFile(t, filepath.Join(dir, "main.chi"), cheaderMainSrc)
	cSrc, err := os.ReadFile(filepath.Join("testdata", "cheader.c"))
	if err != nil {
		t.Fatalf("reading testdata/cheader.c: %v", err)
	}
	cPath := filepath.Join(dir, "cheader.c")
	writeCLIFile(t, cPath, string(cSrc))
	return cPath
}

// TestCHeaderProgram tests rules 15.5, 27.1-27.6:
//   - exact byte-for-byte output of `chidoli check --c-header main.chi`
//   - compiling and running with cheader.c (including cheader.h before other headers)
//     with and without --sanitize, and with --record / --replay on compiler and interpreter
//   - compiling cheader.c with -std=c11 -Wall -Wextra -Werror -pedantic at -O0/-O2/-O3
//     with both Clang and GCC (each when available) and linking the resulting object
//   - C23 -fsyntax-only compatibility check of header + --emit-c with #define chdx_f f,
//     plus negative checks verifying that changing a field type, changing a parameter type,
//     changing a result type, or dropping const from a pointer parameter each fails C23.
func TestCHeaderProgram(t *testing.T) {
	r, listed, recVer := setupCHeaderTest(t)
	hdrWant := testHeader{kind: expectRun, stdout: cheaderWantStdout}
	stage := func(t *testing.T) (string, string, string) {
		t.Helper()
		dir := t.TempDir()
		cPath := stageCHeaderProgram(t, dir)
		writeCLIFile(t, filepath.Join(dir, "cheader.h"), cheaderWant)
		return dir, "main.chi", cPath
	}

	t.Run("header_exact", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		stageCHeaderProgram(t, dir)
		for _, name := range []string{"main.chi", "chdu.chi"} {
			fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", name)
			checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", name))
		}
		res := r.execCmd(dir, r.bin, "check", "--c-header", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(res, 0, "check --c-header", nil))
		if res.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
		}
		if res.stdout != cheaderWant {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(cheaderWant, res.stdout)))
		}
	})

	t.Run("run_link_and_record_replay", func(t *testing.T) {
		t.Parallel()
		dir, _, cPath := stage(t)

		// Plain run --link.
		res := r.execCmd(dir, r.bin, "run", "main.chi", "--link", cPath, "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", hdrWant))

		// With --sanitize.
		resSan := r.execCmd(dir, r.bin, "run", "main.chi", "--link", cPath, "--virtual-clock", "--sanitize")
		checkCHeaderResult(t, r, listed, r.checkRuntime(resSan, "main.chi", hdrWant))

		// Record and replay by compiler and interpreter (when not running ASan mode).
		if r.sanitize != sanitizeAddress {
			recRes := r.recordRun(dir, "main.chi", "--link", cPath)
			checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", hdrWant))
			for _, rp := range r.replayersFor(recVer) {
				repRes := r.replay(rp, dir, "main.chi", recordName)
				if err := r.checkRuntime(repRes, "main.chi", hdrWant); err != nil {
					checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
				}
			}
		}
	})

	t.Run("strict_c11_opt_levels", func(t *testing.T) {
		t.Parallel()
		checkStrictC11OptLevels(t, r, listed, stage, hdrWant)
	})

	t.Run("c23_compatibility", func(t *testing.T) {
		t.Parallel()
		mutations := []c23Mutation{
			{
				name: "field_type",
				old:  "    int32_t errno_;\n",
				new:  "    int64_t errno_;\n",
			},
			{
				name: "param_type",
				old:  "int32_t delta",
				new:  "int64_t delta",
			},
			{
				name: "result_type",
				old:  "int32_t ch_res_add(",
				new:  "int64_t ch_res_add(",
			},
			{
				name: "drop_const",
				old:  "int32_t ch_res_get(const struct Res *r);",
				new:  "int32_t ch_res_get(struct Res *r);",
			},
		}
		checkC23Compatibility(t, r, listed, stage, cheaderWant, cheaderFuncNames, mutations)
	})
}

// extractMarkdownBlocks extracts fenced code blocks preceded by a `filename`: line.
func extractMarkdownBlocks(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	lines := strings.Split(string(raw), "\n")
	blocks := make(map[string]string)
	lastName := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "`") {
			rest := line[1:]
			if end := strings.IndexByte(rest, '`'); end > 0 {
				lastName = rest[:end]
			}
		}
		if strings.HasPrefix(line, "```") && lastName != "" {
			var body strings.Builder
			for i++; i < len(lines) && !strings.HasPrefix(lines[i], "```"); i++ {
				body.WriteString(lines[i])
				body.WriteByte('\n')
			}
			blocks[lastName] = body.String()
			lastName = ""
		}
	}
	return blocks
}

func extractFencedBlocks(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	lines := strings.Split(string(raw), "\n")
	var blocks []string
	for i := 0; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "```") {
			var body strings.Builder
			for i++; i < len(lines) && !strings.HasPrefix(lines[i], "```"); i++ {
				body.WriteString(lines[i])
				body.WriteByte('\n')
			}
			blocks = append(blocks, body.String())
		}
	}
	return blocks
}

func extractFirstCodeBlock(t *testing.T, path string) string {
	t.Helper()
	blocks := extractFencedBlocks(t, path)
	if len(blocks) == 0 {
		t.Fatalf("no fenced code block found in %s", path)
	}
	return blocks[0]
}

// TestSpecificationCFiles tests rules 15.5, 27.6, Appendices C and F, and the quick reference program,
// as well as the Font/Mark example and `void send(...)` line in 27.6 and the C11 system-header names of 15.5.
func TestSpecificationCFiles(t *testing.T) {
	r, listed, recVer := setupCHeaderTest(t)

	ver := currentVersion()
	appCBlocks := extractFencedBlocks(t, filepath.Join("..", "spec", ver, "appendix-c-room-sample.md"))
	if len(appCBlocks) < 2 {
		t.Fatalf("appendix-c-room-sample.md: expected at least 2 fenced code blocks, got %d", len(appCBlocks))
	}
	blocks := extractMarkdownBlocks(t, filepath.Join("..", "spec", ver, "appendix-f-level-sample.md"))
	for _, name := range []string{"level.chi", "pools.chi", "main.chi", "level.c"} {
		if blocks[name] == "" {
			t.Fatalf("appendix-f-level-sample.md: missing block for %s", name)
		}
	}
	qrMain := extractFirstCodeBlock(t, filepath.Join("..", "spec", ver+"-quick-reference.md"))

	t.Run("appendix_c", func(t *testing.T) {
		t.Parallel()
		want := testHeader{
			kind:   expectRun,
			stdout: "room read\n8\n200\nroom read\na door without a number\nroom read\n120\n",
		}
		stageAppC := func(t *testing.T) (string, string, string) {
			t.Helper()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "main.chi"), appCBlocks[0])
			writeCLIFile(t, filepath.Join(dir, "draw_tile.c"), appCBlocks[1])
			return dir, "main.chi", "draw_tile.c"
		}
		dir, _, _ := stageAppC(t)
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "main.chi"))

		hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(hdrRes, 0, "check --c-header", nil))
		if hdrRes.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", hdrRes.stderr))
		}
		const wantHeader = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
void draw_tile(int32_t x, int32_t y, int32_t color);
#endif
`
		if hdrRes.stdout != wantHeader {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(wantHeader, hdrRes.stdout)))
		}

		t.Run("run_and_record_replay", func(t *testing.T) {
			t.Parallel()
			cdir, _, _ := stageAppC(t)
			runRes := r.execCmd(cdir, r.bin, "run", "main.chi", "--link", "draw_tile.c", "--virtual-clock")
			checkCHeaderResult(t, r, listed, r.checkRuntime(runRes, "main.chi", want))
			if r.sanitize != sanitizeAddress {
				recRes := r.recordRun(cdir, "main.chi", "--link", "draw_tile.c")
				checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", want))
				for _, rp := range r.replayersFor(recVer) {
					repRes := r.replay(rp, cdir, "main.chi", recordName)
					if err := r.checkRuntime(repRes, "main.chi", want); err != nil {
						checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
					}
				}
			}
		})
		t.Run("strict_c11_opt_levels", func(t *testing.T) {
			t.Parallel()
			checkStrictC11OptLevels(t, r, listed, stageAppC, want)
		})
		t.Run("c23_compatibility", func(t *testing.T) {
			t.Parallel()
			checkC23Compatibility(t, r, listed, stageAppC, hdrRes.stdout, []string{"draw_tile"}, nil)
		})
	})

	t.Run("appendix_f", func(t *testing.T) {
		t.Parallel()
		stageAppF := func(t *testing.T) string {
			t.Helper()
			dir := t.TempDir()
			for _, name := range []string{"level.chi", "pools.chi", "main.chi", "level.c"} {
				writeCLIFile(t, filepath.Join(dir, name), blocks[name])
			}
			return dir
		}

		// fmt --check accepts each .chi file.
		dir := stageAppF(t)
		for _, name := range []string{"level.chi", "pools.chi", "main.chi"} {
			res := r.execCmd(dir, r.bin, "fmt", "--check", name)
			checkCHeaderResult(t, r, listed, r.checkBuildOK(res, "fmt --check", name))
		}

		// level.c begins with exactly what `check --c-header main.chi` writes.
		hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(hdrRes, 0, "check --c-header", nil))
		if hdrRes.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", hdrRes.stderr))
		}
		if !strings.HasSuffix(hdrRes.stdout, "#endif\n") {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected header to end with #endif\\n, got %q", hdrRes.stdout))
		}
		if !strings.HasPrefix(blocks["level.c"], hdrRes.stdout) {
			checkCHeaderResult(t, r, listed, fmt.Errorf("Appendix F level.c does not start with check --c-header output:\ngot:\n%s", hdrRes.stdout))
		}

		stageAppFECE := func(t *testing.T) (string, string, string) {
			t.Helper()
			cdir := stageAppF(t)
			writeCLIFile(t, filepath.Join(cdir, "level.txt"), "E.C.E\n")
			return cdir, "main.chi", "level.c"
		}
		t.Run("strict_c11_opt_levels", func(t *testing.T) {
			t.Parallel()
			checkStrictC11OptLevels(t, r, listed, stageAppFECE, testHeader{kind: expectRun, stdout: "1\n0\n4\n2\n"})
		})
		t.Run("c23_compatibility", func(t *testing.T) {
			t.Parallel()
			checkC23Compatibility(t, r, listed, stageAppFECE, hdrRes.stdout, []string{"level_open", "level_read", "level_close"}, nil)
		})

		cases := []struct {
			name    string
			hasFile bool
			content string
			want    testHeader
		}{
			{
				name:    "level_ECE",
				hasFile: true,
				content: "E.C.E\n",
				want:    testHeader{kind: expectRun, stdout: "1\n0\n4\n2\n"},
			},
			{
				name:    "no_file",
				hasFile: false,
				want:    testHeader{kind: expectRun, stdout: "no level\n"},
			},
			{
				name:    "too_long_64_bytes",
				hasFile: true,
				content: strings.Repeat("E", 64),
				want:    testHeader{kind: expectRun, stdout: "the level is too long\n"},
			},
			{
				name:    "too_long_65_bytes",
				hasFile: true,
				content: strings.Repeat("E", 65),
				want:    testHeader{kind: expectRun, stdout: "the level is too long\n"},
			},
			{
				name:    "stops_fewer_than_2_distinct_bytes",
				hasFile: true,
				content: "E",
				want:    testHeader{kind: expectStop, code: "R0201", line: 51, column: 26, stdout: "0\n0\n1\n"},
			},
			{
				name:    "stops_17_distinct_bytes",
				hasFile: true,
				content: "abcdefghijklmnopq",
				want:    testHeader{kind: expectStop, code: "R0508", line: 19, column: 23, stdout: ""},
			},
			{
				name:    "stops_17_enemies",
				hasFile: true,
				content: strings.Repeat("E", 17) + ".",
				want:    testHeader{kind: expectStop, code: "R0506", line: 33, column: 25, stdout: ""},
			},
			{
				name:    "stops_17_coins",
				hasFile: true,
				content: strings.Repeat("C", 17) + ".",
				want:    testHeader{kind: expectStop, code: "R0506", line: 35, column: 25, stdout: ""},
			},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				cdir := stageAppF(t)
				if tc.hasFile {
					writeCLIFile(t, filepath.Join(cdir, "level.txt"), tc.content)
				}
				runRes := r.execCmd(cdir, r.bin, "run", "main.chi", "--link", "level.c", "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkRuntime(runRes, "main.chi", tc.want))

				if r.sanitize != sanitizeAddress {
					recRes := r.recordRun(cdir, "main.chi", "--link", "level.c")
					checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", tc.want))
					for _, rp := range r.replayersFor(recVer) {
						repRes := r.replay(rp, cdir, "main.chi", recordName)
						if err := r.checkRuntime(repRes, "main.chi", tc.want); err != nil {
							checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
						}
					}
				}
			})
		}
	})

	t.Run("quick_reference", func(t *testing.T) {
		t.Parallel()
		qrC := strings.ReplaceAll(blocks["level.c"], "struct level_File", "struct File")
		fmtDir := t.TempDir()
		writeCLIFile(t, filepath.Join(fmtDir, "main.chi"), qrMain)
		fmtRes := r.execCmd(fmtDir, r.bin, "fmt", "--check", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "main.chi"))

		hdrRes := r.execCmd(fmtDir, r.bin, "check", "--c-header", "main.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(hdrRes, 0, "check --c-header", nil))
		if hdrRes.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", hdrRes.stderr))
		}
		const wantHeader = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct File;
struct File *level_open(const uint8_t *path, int64_t path_len_);
int64_t level_read(struct File *file, uint8_t *out, int64_t out_len_);
void level_close(struct File *file);
#endif
`
		if hdrRes.stdout != wantHeader {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(wantHeader, hdrRes.stdout)))
		}

		stageQR42 := func(t *testing.T) (string, string, string) {
			t.Helper()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "main.chi"), qrMain)
			writeCLIFile(t, filepath.Join(dir, "level.c"), qrC)
			writeCLIFile(t, filepath.Join(dir, "a.txt"), "42")
			return dir, "main.chi", "level.c"
		}
		t.Run("strict_c11_opt_levels", func(t *testing.T) {
			t.Parallel()
			checkStrictC11OptLevels(t, r, listed, stageQR42, testHeader{kind: expectRun, stdout: "2\n"})
		})
		t.Run("c23_compatibility", func(t *testing.T) {
			t.Parallel()
			checkC23Compatibility(t, r, listed, stageQR42, hdrRes.stdout, []string{"level_open", "level_read", "level_close"}, nil)
		})

		for _, tc := range []struct {
			name    string
			hasFile bool
			content string
			want    testHeader
		}{
			{"with_42", true, "42", testHeader{kind: expectRun, stdout: "2\n"}},
			{"no_file", false, "", testHeader{kind: expectRun, stdout: "none\n"}},
			{"too_long_64_bytes", true, strings.Repeat("a", 64), testHeader{kind: expectRun, stdout: "none\n"}},
		} {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeCLIFile(t, filepath.Join(dir, "main.chi"), qrMain)
				writeCLIFile(t, filepath.Join(dir, "level.c"), qrC)
				if tc.hasFile {
					writeCLIFile(t, filepath.Join(dir, "a.txt"), tc.content)
				}
				res := r.execCmd(dir, r.bin, "run", "main.chi", "--link", "level.c", "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", tc.want))

				if r.sanitize != sanitizeAddress {
					recRes := r.recordRun(dir, "main.chi", "--link", "level.c")
					checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", tc.want))
					for _, rp := range r.replayersFor(recVer) {
						repRes := r.replay(rp, dir, "main.chi", recordName)
						if err := r.checkRuntime(repRes, "main.chi", tc.want); err != nil {
							checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
						}
					}
				}
			})
		}
	})

	t.Run("section_27_6_font_mark", func(t *testing.T) {
		t.Parallel()
		const src = `resource Font

struct Mark {
    at: Vec2
    long: [2]u8
}

extern "font_open" fn open_font(path: ref str) -> Option[Font]

extern "font_draw" fn draw(font: ref Font, marks: ref []Mark, scale: f32)

extern "font_close" fn close_font(font: move Font)

fn main() {}
`
		const want = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct Font;
struct Vec2 {
    float x;
    float y;
};
struct Mark {
    struct Vec2 at;
    uint8_t long_[2];
};
struct Font *font_open(const uint8_t *path, int64_t path_len_);
void font_draw(const struct Font *font, const struct Mark *marks, int64_t marks_len_, float scale);
void font_close(struct Font *font);
#endif
`
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "a.chi"))
		res := r.execCmd(dir, r.bin, "check", "--c-header", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(res, 0, "check --c-header", nil))
		if res.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
		}
		if res.stdout != want {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(want, res.stdout)))
		}
	})

	t.Run("section_27_6_send", func(t *testing.T) {
		t.Parallel()
		const src = `extern "send" fn send(long: ref [][3]f32, int: ref str)

fn main() {}
`
		const want = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
void send(const float (*long_)[3], int64_t long_len_, const uint8_t *int_, int64_t int_len_);
#endif
`
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "a.chi"))
		res := r.execCmd(dir, r.bin, "check", "--c-header", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(res, 0, "check --c-header", nil))
		if res.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
		}
		if res.stdout != want {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(want, res.stdout)))
		}
	})

	t.Run("c11_system_headers", func(t *testing.T) {
		t.Parallel()
		const src = `resource FILE

struct DIR {
    printf: i32
    main: u8
    stdin: i64
}

let count = 1 + 2

extern "use_names" fn use_names(f: ref FILE, d: ref DIR, pts: ref [count]Vec2, buf: ref [0x2]u8)

fn main() {}
`
		const want = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct FILE;
struct DIR {
    int32_t printf;
    uint8_t main;
    int64_t stdin_;
};
struct Vec2 {
    float x;
    float y;
};
void use_names(const struct FILE *f, const struct DIR *d, const struct Vec2 (*pts)[3], const uint8_t (*buf)[2]);
#endif
`
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), src)
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "a.chi"))
		res := r.execCmd(dir, r.bin, "check", "--c-header", "a.chi")
		checkCHeaderResult(t, r, listed, r.checkExecOK(res, 0, "check --c-header", nil))
		if res.stderr != "" {
			checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
		}
		if res.stdout != want {
			checkCHeaderResult(t, r, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(want, res.stdout)))
		}
		writeCLIFile(t, filepath.Join(dir, "names.h"), res.stdout)
		cPath := filepath.Join(dir, "check_names.c")
		writeCLIFile(t, cPath, "#include \"names.h\"\n#include <stdio.h>\n#include <dirent.h>\n")
		for _, cc := range requireCCompilers(t) {
			ccRes := r.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", "-fsyntax-only", cPath)
			if err := r.checkBuildOK(ccRes, cc.name+" -std=c11", "check_names.c"); err != nil {
				checkCHeaderResult(t, r, listed, err)
			}
		}
	})
}
