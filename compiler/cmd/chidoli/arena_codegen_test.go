package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestImplicitByteSliceAllocation(t *testing.T) {
	for _, tc := range []struct{ name, source, stdout string }{
		{"is_utf8/zeroed", `fn main() {
    arena a(1024) {
        print(is_utf8(alloc_zeroed(mut a, 4)))
    }
}
`, "true\n"},
		{"is_utf8/filled", `fn main() {
    arena a(1024) {
        print(is_utf8(alloc_filled(mut a, 4, 65)))
    }
}
`, "true\n"},
		{"zeroed/reused", `fn main() {
    arena dirty(65537) {
        let bytes: []u8 = alloc_filled(mut dirty, 65537, 65)
    }
    arena reused(65537) {
        let bytes: []u8 = alloc_zeroed(mut reused, 65537)
        print(bytes[0])
        print(bytes[65536])
    }
}
`, "0\n0\n"},
		{"copy_string/filled", `fn main() {
    arena a(1024) {
        arena b(1024) {
            print(copy_string(mut a, alloc_filled(mut b, 4, 65)))
        }
    }
}
`, "AAAA\n"},
		{"copy_string/large", `fn main() {
    arena a(65537) {
        arena b(65537) {
            let copied: str = copy_string(mut a, alloc_filled(mut b, 65537, 65))
            print(copied[65536])
        }
    }
}
`, "65\n"},
		{"copy_string/empty", `fn main() {
    arena a(0) {
        let bytes: []u8 = alloc_zeroed(mut a, 0)
        print(copy_string(mut a, bytes))
    }
}
`, "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProgram(t, tc.source, tc.stdout, "")
		})
	}
}

// 14.5, 14.9, 14.13. Invalid counts and empty copies build without warnings.
func TestAllocationCodegen(t *testing.T) {
	type allocationCase struct{ name, typ, count, allocation string }
	cases := []allocationCase{
		{"zero_i32", "[]i32", "-2", "alloc_zeroed(mut a, n)"},
		{"zero_u8", "[]u8", "-1", "alloc_zeroed(mut a, n)"},
		{"zero_i64", "[]i64", "-9223372036854775808", "alloc_zeroed(mut a, n)"},
		{"zero_struct", "[]Pair", "-2", "alloc_zeroed(mut a, n)"},
		{"fill_i64", "[]i64", "-9223372036854775808", "alloc_filled(mut a, n, 0)"},
		{"fill_struct", "[]Pair", "-1", "alloc_filled(mut a, n, Pair{x: 1, y: 2})"},
		{"copy_string", "str", "-2", "copy_string(mut b, alloc_filled(mut a, n, 65))"},
		{"copy_string/empty_literal", "str", "", "copy_string(mut a, [])"},
	}
	for _, typ := range []string{"i32", "i64"} {
		for _, count := range []string{"9223372036854775807", "4611686018427387904", "2305843009213693953"} {
			cases = append(cases,
				allocationCase{"zero_" + typ + "/" + count, "[]" + typ, count, "alloc_zeroed(mut a, n)"},
				allocationCase{"fill_" + typ + "/" + count, "[]" + typ, count, "alloc_filled(mut a, n, 0)"})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			emptyCopy := tc.count == ""
			var declarations, open, close, indent string
			if tc.typ == "[]Pair" {
				declarations = "struct Pair {\n    x: u8\n    y: i64\n}\n\n"
			}
			if tc.typ == "str" && !emptyCopy {
				open, close, indent = "        arena b(256) {\n", "        }\n", "    "
			}
			prefix := fmt.Sprintf("%sfn main() {\n    arena a(256) {\n%s", declarations, open)
			prefix += indent + "        let w: []i32 = alloc_zeroed(mut a, 4)\n"
			prints := indent + "        print(w.len)\n" + indent + "        print(v.len)\n"
			if emptyCopy {
				prints = "        assert(w.len == 4)\n        print(v)\n"
			} else {
				prefix += fmt.Sprintf("%s        let n: i64 = %s\n", indent, tc.count)
			}
			line := fmt.Sprintf("%s        let v: %s = %s", indent, tc.typ, tc.allocation)
			source := prefix + line + "\n" + prints + close + "    }\n}\n"

			dir := t.TempDir()
			path := testFile(t, filepath.Join(dir, "source.chi"), source, 0600)
			exe, cFile := filepath.Join(dir, "program"), filepath.Join(dir, "program.c")
			var stderr bytes.Buffer
			args := []string{"build", path, "-o", exe, "--emit-c", cFile}
			if code := recoverInternal(&stderr, func() int { return run(args, &stderr) }); code != 0 || stderr.Len() != 0 {
				t.Fatalf("build exited %d with stderr %q", code, &stderr)
			}

			emitted, err := os.ReadFile(cFile)
			if err != nil {
				t.Fatal(err)
			}
			_, body, found := strings.Cut(string(emitted), " chdu_main(void) {")
			main, _, closed := strings.Cut(body, "\n}\n")
			// The empty array literal has its own memset for initialization.
			if !found || !closed || (!emptyCopy && strings.Contains(main, "memset(")) ||
				strings.Contains(main, "memcpy(") {
				t.Fatalf("expected generated main to use runtime helpers for allocation zeroing and string copying, got %q", main)
			}

			cmd := testCommand(t, exe)
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if emptyCopy {
				if err != nil || string(out) != "\n" || stderr.Len() != 0 {
					t.Fatalf("run returned %v, stdout %q and stderr %q, want an empty line", err, out, &stderr)
				}
				return
			}
			exit, stopped := err.(*exec.ExitError)
			code, message := "R0501", "negative allocation count"
			if !strings.HasPrefix(tc.count, "-") {
				code, message = "R0503", "allocation exceeds arena capacity"
			}
			want := fmt.Sprintf("stop[%s] %s:%d:%d: %s\n",
				code, path, strings.Count(prefix, "\n")+1, strings.Index(line, "alloc_")+1, message)
			if !stopped || exit.ExitCode() != 101 || len(out) != 0 || stderr.String() != want {
				t.Fatalf("run returned %v, stdout %q and stderr %q, want exit 101 and %q", err, out, &stderr, want)
			}
		})
	}
}

func TestArenaAddressSpaceLimit(t *testing.T) {
	exe, _ := buildProgram(t, `fn main() {
    print("ready")
    arena memory(1) {}
    print("opened")
}
`)
	// 768 MiB fits the thread stack, but leaves less than the arena region.
	cmd := exec.Command("/bin/sh", "-c", `ulimit -v 786432 || exit 77; exec "$1"`, "sh", exe)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	exit, ok := err.(*exec.ExitError)
	if ok && exit.ExitCode() == 77 && runtime.GOOS == "darwin" {
		t.Skip("macOS does not enforce this address-space limit")
	}
	if !ok || exit.ExitCode() != 104 || out.String() != "ready\n" || stderr.Len() != 0 {
		t.Fatalf("run returned %v, stdout = %q, stderr = %q; want ready then silent exit 104", err, &out, &stderr)
	}
}

func TestArenaRegion(t *testing.T) {
	const source = `fn main() {
    for i in 0..1000000 {
        arena frame(1) {
            let b: []u8 = alloc_zeroed(mut frame, 1)
            assert(b[0] == 0)
        }
    }
}
`
	dir := t.TempDir()
	cFile := filepath.Join(dir, "arena.c")
	buildProgram(t, source, "--emit-c", cFile)
	emitted, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	// Instrument mmap after its system declaration and before its runtime uses.
	const marker = "static uint8_t *chd_region;"
	before, after, ok := strings.Cut(string(emitted), marker)
	if !ok {
		t.Fatal("cannot locate the start of the emitted runtime")
	}
	const instrument = `
static int chd_test_mappings;
static const char *chd_test_mode;

static void *chd_test_mmap(void *chd_addr, size_t chd_size, int chd_prot,
                           int chd_flags, int chd_fd, off_t chd_offset) {
    if (chd_prot == (PROT_READ | PROT_WRITE)) {
        if (++chd_test_mappings != 1) abort();
        if (strcmp(chd_test_mode, "refuse") == 0) return MAP_FAILED;
        if (strcmp(chd_test_mode, "fault") == 0) chd_prot = PROT_NONE;
    }
    return mmap(chd_addr, chd_size, chd_prot, chd_flags, chd_fd, chd_offset);
}
#define mmap chd_test_mmap
#define main chd_test_program
`
	const entry = `
#undef main
int main(int chd_argc, char **chd_argv) {
    if (chd_argc != 2) abort();
    chd_test_mode = chd_argv[1];
    int chd_status = chd_test_program();
    return chd_test_mappings == 1 ? chd_status : 99;
}
`
	if err := os.WriteFile(cFile, []byte(before+instrument+marker+after+entry), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "instrumented")
	var stderr bytes.Buffer
	if _, err := interrupts(nil).compileC(compilerName(), cFile, exe, false, &stderr); err != nil {
		t.Fatalf("instrumented build failed: %v\n%s", err, &stderr)
	}
	for _, tc := range []struct {
		mode string
		exit int
	}{{"reuse", 0}, {"refuse", 104}, {"fault", 104}} {
		t.Run(tc.mode, func(t *testing.T) {
			out, err := exec.Command(exe, tc.mode).CombinedOutput()
			exit := 0
			if e, ok := err.(*exec.ExitError); ok {
				exit = e.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != tc.exit || len(out) != 0 {
				t.Fatalf("exit = %d, output = %q; want silent exit %d", exit, out, tc.exit)
			}
		})
	}
}

func TestArenaReturn(t *testing.T) {
	runProgram(t, `fn read() -> i64 {
    arena outer(536870911) {
        let a: []i64 = alloc_filled(mut outer, 1, 17)
        arena inner(536870913) {
            let b: []i64 = alloc_filled(mut inner, 1, 25)
            return a[0] + b[0]
        }
    }
}

fn main() {
    print(read())
    print(read())
    arena full(1073741824) {
        let all: List[u8] = alloc_list(mut full, 1073741824)
        print(all.len)
    }
}
`, "42\n42\n0\n", "", "--sanitize")
}

func TestArenaElementAlignment(t *testing.T) {
	const source = `struct Padded {
    x: u8
    y: i64
}

fn show(values: ref []%s) {
    print(values[0]%s)
}

fn main() {
    arena parent(1) {
        arena frame(%d) {
            let padding: []u8 = alloc_zeroed(mut frame, 1)
            let zero: []%s = alloc_zeroed(mut frame, 1)
            let sample: []%s = alloc_filled(mut frame, 1, %s)
            show(zero)
            show(sample)
        }
    }
}
`
	for _, tc := range []struct {
		typ, field, value, stdout string
		align, size               int
	}{
		{"bool", "", "true", "false\ntrue\n", 1, 1},
		{"i8", "", "-7", "0\n-7\n", 1, 1},
		{"u8", "", "7", "0\n7\n", 1, 1},
		{"i16", "", "-7", "0\n-7\n", 2, 2},
		{"u16", "", "7", "0\n7\n", 2, 2},
		{"i32", "", "-7", "0\n-7\n", 4, 4},
		{"u32", "", "7", "0\n7\n", 4, 4},
		{"i64", "", "-7", "0\n-7\n", 8, 8},
		{"u64", "", "7", "0\n7\n", 8, 8},
		{"f32", "", "1.25", "0\n1.25\n", 4, 4},
		{"f64", "", "1.25", "0\n1.25\n", 8, 8},
		{"[0]i64", ".len", "[]", "0\n0\n", 1, 1},
		{"[2]i16", "[1]", "[6, 7]", "0\n7\n", 2, 4},
		{"Padded", ".y", "Padded{x: 6, y: 7}", "0\n7\n", 8, 16},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			t.Parallel()
			exact := tc.align + 2*tc.size
			program := func(capacity int) string {
				return fmt.Sprintf(source, tc.typ, tc.field, capacity, tc.typ, tc.typ, tc.value)
			}
			runProgram(t, program(exact), tc.stdout, "", "--sanitize")
			runProgram(t, program(exact-1), "", "R0503", "--sanitize")
		})
	}
}

func TestAppendixSamples(t *testing.T) {
	for _, tc := range []struct{ file, stdout string }{
		{"appendix-a-particle-sample.md", "799.200378\n"},
		{"appendix-b-flocking-sample.md", "mean velocity at the start\n-0.0299999993\n0\n" +
			"mean velocity after 100 steps\n-0.0358538516\n0.0204267167\n"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "v0.0.2", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			_, sample, found := strings.Cut(string(data), "\n```text\n")
			source, _, closed := strings.Cut(sample, "\n```")
			if !found || !closed {
				t.Fatal("cannot locate the appendix program")
			}
			runProgram(t, source+"\n", tc.stdout, "", "--sanitize")
		})
	}
}
