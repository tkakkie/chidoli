package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// Rule 12.9. Give the test driver a closed set of inputs, independent
// of the host SDK. Each invocation appends one byte to calls.
const fixtureCC = `#!/bin/sh
printf x >> calls
while [ "$1" != -o ]; do shift; done
if [ "$FAIL" = yes ]; then exit 1; fi
if [ "$CHANGE" = yes ]; then printf '\n' >> value.h; fi
if [ "$2" = "$TMPDIR/link/0.o" ]; then
    set -e
    case "$RESTORE_HEADER" in
    symlink)
        mv value.h saved-link
        ln -s other.h value.h
        cat value.h > used-header
        mv -f saved-link value.h
        ;;
    contents)
        printf '#define VALUE 2\n' > value.h
        cat value.h > used-header
        printf '#define VALUE 1\n' > value.h
        ;;
    esac
fi
if [ "$WARN" = yes ]; then echo warning >&2; fi
{
    printf '#!/bin/sh\n'
    if [ "$CREATE_RUNTIME_FILE" = yes ]; then
        printf '%s\n' 'echo ran > runtime-file || exit 1'
    fi
    printf 'exit %s\n' "$STATUS"
} > "$2"
chmod 755 "$2"
printf 'p.chi:1:chdu_main\t16\tstatic\n' > "$TMPDIR/program.su"
`

func setupResults(t *testing.T) string {
	t.Helper()
	// The test executable has just been linked. Age all fixture inputs together.
	start := processStart
	processStart = time.Now().Add(time.Hour)
	t.Cleanup(func() { processStart = start })
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("CC", testFile(t, dir+"/cc", fixtureCC, 0700))
	for _, name := range []string{"WARN", "FAIL", "CHANGE", "RESTORE_HEADER", "CREATE_RUNTIME_FILE"} {
		t.Setenv(name, "no")
	}
	t.Setenv("STATUS", "0")
	testFile(t, "p.chi", "fn main() {}\n", 0600)
	testFile(t, "link.c", "#include \"value.h\"\nint value(void) { return VALUE; }\n", 0600)
	testFile(t, "value.h", "#define VALUE 1\n", 0600)
	testFile(t, "ld", "linker", 0600)
	testFile(t, "calls", "", 0600)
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

// Rule 12.9. A header changed during a hit must force a rebuild and prevent
// that build from publishing a result.
func TestResultRechecksInputsAfterLoad(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "first", "--link", "link.c")
	entry := resultEntries(t, dir, 1)[0]
	requireFileContents(t, "calls", "xx")

	loader := loadStoredResult
	t.Cleanup(func() { loadStoredResult = loader })
	loaded := false
	loadStoredResult = func(key resultKey, exe string, signals interrupts) bool {
		loaded = loader(key, exe, signals)
		if loaded {
			testFile(t, "value.h", "#define VALUE 2\n", 0600)
		}
		return loaded
	}
	buildResult(t, "second", "--link", "link.c")
	if !loaded {
		t.Fatal("expected a stored result to load before changing the header")
	}
	requireFileContents(t, "calls", "xxxx")
	if got := resultEntries(t, dir, 1)[0]; got != entry {
		t.Fatalf("stored %q after the header changed, want only %q", got, entry)
	}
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

// 12.9. The driver can see a different header even if its original bytes
// and file identity are back in place by the time the build finishes.
func TestResultRestoredHeader(t *testing.T) {
	for _, tc := range []struct{ command, change string }{
		{"build", "symlink"},
		{"build", "contents"},
		{"run", "symlink"},
	} {
		t.Run(tc.command+"/"+tc.change, func(t *testing.T) {
			dir := setupResults(t)
			const original = "#define VALUE 1\n"
			const other = "#define VALUE 2\n"
			// The header's status time covers contents changes. Only the
			// symlink case needs path stamps.
			if tc.change == "symlink" {
				if err := os.Rename("value.h", "original.h"); err != nil {
					t.Fatal(err)
				}
				linkResultsTestPath(t, "original.h", "value.h")
				testFile(t, "other.h", other, 0600)
			}
			testFile(t, "used-header", "", 0600)
			t.Setenv("RESTORE_HEADER", tc.change)
			if tc.command == "build" {
				buildResult(t, "out", "--link", "link.c")
			} else {
				var stderr bytes.Buffer
				if code := run([]string{"run", "p.chi", "--link", "link.c"}, &stderr); code != 0 || stderr.Len() != 0 {
					t.Fatal(code, stderr.String())
				}
			}
			requireFileContents(t, "used-header", other)
			requireFileContents(t, "value.h", original)
			resultEntries(t, dir, 0)
		})
	}
}

// 12.9. A directory change during execution does not affect the compiled result.
func TestResultRunCreatesFile(t *testing.T) {
	dir := setupResults(t)
	t.Setenv("CREATE_RUNTIME_FILE", "yes")

	var stderr bytes.Buffer
	if code := run([]string{"run", "p.chi", "--link", "link.c"}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatal(code, stderr.String())
	}
	requireFileContents(t, "runtime-file", "ran\n")
	resultEntries(t, dir, 1)
}

// 12.9. The inventory accepts 128 files, including the --link input.
func TestResultLinkInputLimit(t *testing.T) {
	setupResults(t)
	for i := range 127 {
		name := fmt.Sprintf("header%d.h", i)
		testFile(t, name, fmt.Sprintf("#include \"header%d.h\"\n", i+1), 0600)
	}
	testFile(t, "link.c", "#include \"header0.h\"\n", 0600)
	testFile(t, "header126.h", "#define VALUE 1\n", 0600)
	if !linkInput(sha256.New(), sha256.New(), "link.c", map[string]bool{}) {
		t.Fatal("128 input files rejected")
	}
	testFile(t, "header126.h", "#include \"header127.h\"\n", 0600)
	testFile(t, "header127.h", "#define VALUE 1\n", 0600)
	if linkInput(sha256.New(), sha256.New(), "link.c", map[string]bool{}) {
		t.Fatal("129 input files accepted")
	}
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
	old.publish(old.capture(exe), nil)
	recent.publish(recent.capture(exe), nil)
	for i, k := range []resultKey{old, recent} {
		stamp := time.Unix(int64(i+1), 0)
		if err := os.Chtimes(dir+"/"+k.name(), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if !old.load("hit", nil) {
		t.Fatal("expected hit")
	}
	interrupts(nil).withResults(true, func(root *os.Root) {
		if !makeRoom(root, next.name(), 1<<30-39, resultLimit) {
			t.Fatal("could not make room")
		}
	})
	paths := resultEntries(t, dir, 1)
	if filepath.Base(paths[0]) != old.name() {
		t.Fatal("most recently used entry evicted")
	}
}

func TestResultCacheIsolation(t *testing.T) {
	if !strings.HasPrefix(filepath.Base(os.Getenv("XDG_CACHE_HOME")), "chidoli-test-cache-") {
		t.Fatal("tests inherited the caller's cache")
	}
}

func TestResultDriverLookup(t *testing.T) {
	setupResults(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	first := t.TempDir()
	t.Setenv("CC", "cc")
	t.Setenv("PATH", first+":"+dir+":"+os.Getenv("PATH"))
	original := inventory
	inventory = func(h hash.Hash, cc string, cutoff time.Time) bool {
		testFile(t, first+"/cc", "#!/bin/sh\nexit 42\n", 0700)
		return original(h, cc, cutoff)
	}
	buildResult(t, "out")
	requireFileContents(t, "calls", "x")
}

func TestResultHeldLock(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "first")
	lock, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buildResult(t, "second")
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		lock.Close()
		<-done
		t.Fatal("blocked on held lock")
	}
	requireFileContents(t, "calls", "xx")
	synctest.Test(t, func(t *testing.T) {
		ch := make(chan os.Signal, 1)
		exit := make(chan int, 1)
		var stderr bytes.Buffer
		go func() {
			exit <- compileSource(options{command: "run", source: "p.chi"}, []byte("fn main() {}\n"), nil, &stderr, ch)
		}()
		synctest.Wait() // The build is sleeping between lock attempts.
		ch <- syscall.SIGTERM
		start := time.Now()
		if code := <-exit; code != 143 || stderr.Len() != 0 || time.Since(start) > 2*time.Millisecond {
			t.Fatal(code, stderr.String(), time.Since(start))
		}
	})
	requireFileContents(t, "calls", "xx")
}

func TestResultUnsafeSpace(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "out")
	path := resultEntries(t, dir, 1)[0]
	if err := os.Link(path, "alias"); err != nil {
		t.Fatal(err)
	}
	buildResult(t, "other", "--virtual-clock")
	resultEntries(t, dir, 2)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	interrupts(nil).withResults(true, func(root *os.Root) {
		if makeRoom(root, resultKey{1}.name(), resultLimit-st.Size()+1, resultLimit) {
			t.Fatal("ignored hard link size")
		}
		if !makeRoom(root, resultKey{1}.name(), resultLimit-st.Size(), resultLimit) {
			t.Fatal("cannot use remaining space")
		}
	})
	resultEntries(t, dir, 1)
}

func TestResultACL(t *testing.T) {
	for _, kind := range []string{"directory", "entry"} {
		t.Run(kind, func(t *testing.T) {
			dir := setupResults(t)
			k := resultKey{1}
			k.publish(k.capture(testFile(t, "image", "binary", 0700)), nil)
			if !k.load("before", nil) {
				t.Fatal("expected hit")
			}
			path := dir
			if kind == "entry" {
				path += "/" + k.name()
			}
			setTestACL(t, path, "everyone allow write")
			if k.load("after", nil) {
				t.Fatal("used result with ACL")
			}
		})
	}
}

func TestResultKey(t *testing.T) {
	setupResults(t)
	c, err := filepath.Abs(testFile(t, "program.c", "int main(void) {}", 0600))
	if err != nil {
		t.Fatal(err)
	}
	tools := buildTools{os.Getenv("CC"), openTestCompiler(t, testFile(t, "compiler", "old", 0700)), "darwin/arm64"}
	start := processStart
	key := func(tools buildTools, o options) resultKey {
		t.Helper()
		k, ok := tools.buildKey(o, c, start)
		if !ok {
			t.Fatal("unexpectedly ineligible")
		}
		return k.key
	}
	old := syscall.Umask(0022)
	defer syscall.Umask(old)
	base := key(tools, options{})
	if base != key(tools, options{}) {
		t.Fatal("unstable key")
	}
	record, replay := key(tools, options{record: "trace"}), key(tools, options{replay: "trace"})
	if record == base || replay == base || record == replay {
		t.Error("record/replay collision")
	}
	other := tools
	other.target = "darwin/amd64"
	if key(other, options{}) == base {
		t.Error("target ignored")
	}
	syscall.Umask(0077)
	if key(tools, options{}) == base {
		t.Error("umask ignored")
	}
	syscall.Umask(0022)
	t.Run("cwd", func(t *testing.T) {
		pwd := os.Getenv("PWD")
		dir := t.TempDir()
		for _, name := range []string{"ld", "compiler"} {
			if err := os.Link(name, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		t.Chdir(dir)
		t.Setenv("PWD", pwd)
		if key(tools, options{}) == base {
			t.Error("cwd ignored")
		}
	})
	testFile(t, "compiler", "new", 0700)
	if key(tools, options{}) == base {
		t.Error("compiler contents ignored")
	}
	tools.executable = nil
	if _, ok := tools.buildKey(options{}, c, start); ok {
		t.Error("missing compiler accepted")
	}
}

func TestMain(m *testing.M) {
	// Signal helpers inherit the test cache and can die without running defers.
	if os.Getenv("CHIDOLI_SIGNAL_HELPER") != "" {
		m.Run()
		return
	}
	dir, err := os.MkdirTemp("", "chidoli-test-cache-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	base, err := filepath.Abs(dir)
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_CACHE_HOME", base); err != nil {
		panic(err)
	}
	m.Run()
}

func TestResultDelayedLock(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "first")
	lock, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			time.Sleep(100 * time.Millisecond)
			if err := lock.Close(); err != nil {
				t.Error(err)
			}
		}()
		start := time.Now()
		var acquired bool
		interrupts(nil).withResults(true, func(*os.Root) { acquired = true })
		if !acquired {
			t.Error("gave up before lock release", time.Since(start))
		}
		<-done
	})
}

func TestResultLateSignal(t *testing.T) {
	dir := setupResults(t)
	ch := make(chan os.Signal, 1)
	check := inventory
	calls := 0
	inventory = func(h hash.Hash, cc string, cutoff time.Time) bool {
		calls++
		if calls == 2 {
			ch <- syscall.SIGTERM
		}
		return check(h, cc, cutoff)
	}
	var stderr bytes.Buffer
	code := compileSource(options{command: "run", source: "p.chi"}, []byte("fn main() {}\n"), nil, &stderr, ch)
	if calls != 2 || code != 0 || stderr.Len() != 0 {
		t.Fatalf("checks %d, run exited %d: %s", calls, code, &stderr)
	}
	resultEntries(t, dir, 0)
}

func TestResultCompilerReplacement(t *testing.T) {
	setupResults(t)
	c := testFile(t, "program.c", "int main(void) {}", 0600)
	path := testFile(t, "compiler", "old", 0700)
	tools := buildTools{os.Getenv("CC"), openTestCompiler(t, path), "darwin/arm64"}
	if _, ok := tools.buildKey(options{}, c, time.Now()); ok {
		t.Error("accepted newly installed compiler")
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, ok := tools.buildKey(options{}, c, time.Now()); ok {
		t.Error("accepted recent compiler status change")
	}
	start := time.Now().Add(time.Hour)
	if _, ok := tools.buildKey(options{}, c, start); !ok {
		t.Fatal("stable compiler rejected")
	}
	future := start.Add(time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if _, ok := tools.buildKey(options{}, c, start); ok {
		t.Error("accepted recent compiler mtime")
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(testFile(t, "next", "new", 0700), path); err != nil {
		t.Fatal(err)
	}
	if _, ok := tools.buildKey(options{}, c, start); ok {
		t.Error("accepted replacement at compiler path")
	}
}

func openTestCompiler(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
