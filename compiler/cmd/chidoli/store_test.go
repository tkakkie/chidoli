package main

import (
	"bytes"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Rule 12.9. Give the test driver a closed set of inputs, independent
// of the host SDK. Each invocation appends one byte to calls.
const fixtureCC = `#!/bin/sh
printf x >> calls
while [ "$1" != -o ]; do shift; done
if [ "$FAIL" = yes ]; then exit 1; fi
if [ "$CHANGE" = yes ]; then printf '\n' >> value.h; fi
if [ "$WARN" = yes ]; then echo warning >&2; fi
printf '#!/bin/sh\nexit %s\n' "$STATUS" > "$2"
chmod 755 "$2"
printf 'p.chi:1:chdu_main\t16\tstatic\n' > "$TMPDIR/program.su"
`

func setupResults(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("CC", testFile(t, dir+"/cc", fixtureCC, 0700))
	for _, name := range []string{"WARN", "FAIL", "CHANGE"} {
		t.Setenv(name, "no")
	}
	t.Setenv("STATUS", "0")
	testFile(t, "p.chi", "fn main() {}\n", 0600)
	testFile(t, "link.c", "#include \"value.h\"\nint value(void) { return VALUE; }\n", 0600)
	testFile(t, "value.h", "#define VALUE 1\n", 0600)
	testFile(t, "ld", "linker", 0600)
	prior := inventory
	t.Cleanup(func() { inventory = prior })
	inventory = func(h hash.Hash, cc string, _ time.Time) bool {
		for _, name := range []string{cc, "ld"} {
			b, err := os.ReadFile(name)
			if err != nil {
				return false
			}
			fmt.Fprintf(h, "%q", b)
		}
		return true
	}
	return dir + "/chidoli"
}

func buildResult(t *testing.T, out string, flags ...string) {
	t.Helper()
	var stderr bytes.Buffer
	args := append([]string{"build", "p.chi", "-o", out, "--emit-c", out + ".c"}, flags...)
	if code := run(args, &stderr); code != 0 || stderr.Len() != 0 {
		t.Errorf("%q exited %d: %s", args, code, &stderr)
	}
}

func resultEntries(t *testing.T, dir string, n int) []string {
	t.Helper()
	paths, err := filepath.Glob(dir + "/result-*")
	if err != nil || len(paths) != n {
		t.Fatalf("entries %v, %v, want %d", paths, err, n)
	}
	return paths
}

func TestResultReuse(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "first")
	path := resultEntries(t, dir, 1)[0]
	buildResult(t, "second")
	requireFileContents(t, "calls", "x")
	buildResult(t, "fresh", "--no-cache")
	requireFileContents(t, "calls", "xx")
	var wg sync.WaitGroup
	for _, out := range []string{"left", "right"} {
		wg.Go(func() { buildResult(t, out) })
	}
	wg.Wait()
	requireFileContents(t, "calls", "xx")
	for _, suffix := range []string{"", ".c"} {
		want, err := os.ReadFile("fresh" + suffix)
		if err != nil || len(want) == 0 {
			t.Fatal("missing fresh output", err)
		}
		for _, out := range []string{"first", "second", "left", "right"} {
			requireFileContents(t, out+suffix, string(want))
		}
	}
	for _, name := range []string{path, "left", "right"} {
		st, err := os.Lstat(name)
		if err != nil || !safeResult(st) {
			t.Fatalf("not independent: %s %v", name, err)
		}
	}
	var stderr bytes.Buffer
	if code := run([]string{"run", "p.chi"}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatal(code, stderr.String())
	}
	requireFileContents(t, "calls", "xx")
	// Damage through an alias, then drop it to test the checksum itself.
	if err := os.Link(path, "alias"); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents[len(contents)-1] ^= 1
	if err := os.WriteFile("alias", contents, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("alias"); err != nil {
		t.Fatal(err)
	}
	buildResult(t, "rebuilt")
	requireFileContents(t, "calls", "xxx")
}

func TestResultDependencies(t *testing.T) {
	setupResults(t)
	flags := []string{"--link", "link.c"}
	calls := ""
	check := func() {
		t.Helper()
		buildResult(t, "out", flags...)
		calls += "xx" // The .c file and the generated program.
		buildResult(t, "out", flags...)
		requireFileContents(t, "calls", calls)
	}
	check()
	testFile(t, "p.chi", "fn main() {\n    print(1)\n}\n", 0600)
	check()
	flags = append(flags, "--virtual-clock")
	check()
	testFile(t, "link.c", "#include \"value.h\"\nint value(void) { return VALUE+1; }\n", 0600)
	check()
	testFile(t, "value.h", "#define VALUE 2\n", 0600)
	check()
	testFile(t, "cc", fixtureCC+"# new driver\n", 0700)
	check()
	testFile(t, "ld", "new linker", 0600)
	check()
	t.Setenv("STATUS", "8")
	check()
	testFile(t, "value.h", "#define VALUE __TIME__\n", 0600)
	for range 2 {
		buildResult(t, "out", flags...)
	}
	requireFileContents(t, "calls", calls+"xxxx")
}

func TestResultNotPublished(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "out", "--no-cache")
	checkAbsent(t, dir)
	for _, flag := range []string{"FAIL", "WARN", "CHANGE"} {
		t.Run(flag, func(t *testing.T) {
			t.Setenv(flag, "yes")
			var stderr bytes.Buffer
			code := run([]string{"build", "p.chi", "--link", "link.c", "-o", "out"}, &stderr)
			if flag == "FAIL" && code != 2 || flag != "FAIL" && code != 0 || flag == "WARN" && stderr.String() != "warning\nwarning\n" {
				t.Fatal(code, stderr.String())
			}
			resultEntries(t, dir, 0)
		})
	}
	t.Setenv("STATUS", "8")
	var stderr bytes.Buffer
	if code := run([]string{"run", "p.chi"}, &stderr); code != 8 {
		t.Fatal(code, stderr.String())
	}
	resultEntries(t, dir, 0)
}

func TestUnsafeResults(t *testing.T) {
	for _, tc := range []string{"directory link", "directory mode", "file link", "file mode", "hard link"} {
		t.Run(tc, func(t *testing.T) {
			dir := setupResults(t)
			buildResult(t, "out")
			st, err := os.Stat(dir)
			if err != nil || st.Mode().Perm() != 0700 {
				t.Fatal(st, err)
			}
			st.Sys().(*syscall.Stat_t).Uid++
			if private(st) {
				t.Fatal("accepted another owner")
			}
			path := resultEntries(t, dir, 1)[0]
			if strings.HasPrefix(tc, "directory") {
				path = dir
			}
			switch tc {
			case "directory link", "file link":
				if err := os.Rename(path, path+".real"); err != nil {
					t.Fatal(err)
				}
				linkResultsTestPath(t, filepath.Base(path)+".real", path)
			case "directory mode", "file mode":
				if err := os.Chmod(path, 0777); err != nil {
					t.Fatal(err)
				}
			case "hard link":
				if err := os.Link(path, "alias"); err != nil {
					t.Fatal(err)
				}
			}
			buildResult(t, "out")
			requireFileContents(t, "calls", "xx")
		})
	}
}

func TestResultLimit(t *testing.T) {
	dir := setupResults(t)
	old, recent, next := resultKey{1}, resultKey{2}, resultKey{3}
	exe := testFile(t, "image", "binary", 0700)
	old.publish(old.capture(exe))
	recent.publish(recent.capture(exe))
	for i, k := range []resultKey{old, recent} {
		stamp := time.Unix(int64(i+1), 0)
		if err := os.Chtimes(dir+"/"+k.name(), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if !old.load("hit") {
		t.Fatal("expected hit")
	}
	withResults(func(root *os.Root) {
		if !makeRoom(root, next.name(), 1<<30-39, resultLimit) {
			t.Fatal("could not make room")
		}
	})
	paths := resultEntries(t, dir, 1)
	if filepath.Base(paths[0]) != old.name() {
		t.Fatal("most recently used entry evicted")
	}
}
