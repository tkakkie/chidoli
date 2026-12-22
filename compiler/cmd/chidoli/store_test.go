package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
if [ "$CHANGE" = yes ]; then printf '\n' >> ld; fi
if [ "$WARN" = yes ]; then echo warning >&2; fi
{
    printf '#!/bin/sh\n'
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
	for _, name := range []string{"WARN", "FAIL", "CHANGE"} {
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
	inventory = fixtureInventory
	return dir + "/chidoli"
}

func fixtureInventory(h hash.Hash, cc string, _ time.Time) bool {
	for _, name := range []string{cc, "ld"} {
		b, err := os.ReadFile(name)
		if err != nil {
			return false
		}
		fmt.Fprintf(h, "%q", b)
	}
	return true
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
		t.Fatalf("found %d results, want %d (glob error: %v)", len(paths), n, err)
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
	stored, err := os.Lstat(path)
	if err != nil || !safeResult(stored) {
		t.Fatalf("unsafe stored result %s: %v", path, err)
	}
	// Output permissions follow the caller's umask. Check that each
	// output has its own file without applying the cache's mode rule.
	for _, name := range []string{"left", "right"} {
		st, err := os.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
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

// Rule 12.9. Start fresh processes so each pins its executable at startup.
func TestResultInvocation(t *testing.T) {
	const helper = "CHIDOLI_RESULT_INVOCATION_HELPER"
	if cache := os.Getenv(helper); cache != "" {
		// Age the fixture without waiting for the real cache cutoff.
		processStart = processStart.Add(time.Hour)
		inventory = fixtureInventory
		t.Setenv("XDG_CACHE_HOME", cache)
		buildResult(t, "out")
		return
	}

	dir := setupResults(t)
	testFile(t, os.Getenv("CC"), fixtureCC+"printf '%s\\n' \"$SDKROOT\" >> sdks\n", 0700)
	t.Setenv(helper, filepath.Dir(dir))
	t.Setenv("SDKROOT", "first-sdk")
	t.Setenv("SHLVL", "1")
	t.Setenv("OLDPWD", "/first-directory")
	t.Setenv("_", "/first-command")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	exe = testFile(t, "compiler", string(image), 0700)
	alias := "other-compiler"
	if err := os.Link(exe, alias); err != nil {
		t.Fatal(err)
	}
	build := func(path string, n int, calls string) {
		t.Helper()
		if out, err := exec.Command("./"+path, "-test.run=^TestResultInvocation$").CombinedOutput(); err != nil {
			t.Fatalf("build through %q: %v\n%s", path, err, out)
		}
		resultEntries(t, dir, n)
		requireFileContents(t, "calls", calls)
	}
	build(exe, 1, "x")
	build(alias, 1, "x")
	t.Setenv("SHLVL", "2")
	build(alias, 1, "x")
	t.Setenv("OLDPWD", "/other-directory")
	build(alias, 1, "x")
	t.Setenv("SDKROOT", "other-sdk")
	build(alias, 2, "xx")
	t.Setenv("_", "/other-command")
	build(alias, 3, "xxx")
	requireFileContents(t, "sdks", "first-sdk\nother-sdk\nother-sdk\n")
}

// Rule 12.9 permits compiling both the link input and the generated C on every invocation.
func TestLinkedBuildAndRunSkipStoredResults(t *testing.T) {
	for _, command := range []string{"build", "run", "replay"} {
		t.Run(command, func(t *testing.T) {
			dir := setupResults(t)
			args := []string{command, "p.chi", "--link", "link.c"}
			wantCalls := "xxxx"
			if command == "replay" {
				testFile(t, "trace", header("fn main() {}\n"), 0600)
				args[0] = "run"
				args = append(args, "--replay", "trace")
				wantCalls = "xx" // Replay compiles only the generated C.
			}
			for range 2 {
				var stderr bytes.Buffer
				if code := run(args, &stderr); code != 0 || stderr.Len() != 0 {
					t.Fatalf("%q exited %d: %s", args, code, &stderr)
				}
			}
			requireFileContents(t, "calls", wantCalls)
			checkAbsent(t, dir)
		})
	}
}

// Rule 12.9. An otherwise usable entry from the old link-key scheme is ignored.
func TestLinkedBuildIgnoresLegacyResult(t *testing.T) {
	dir := setupResults(t)
	mask := syscall.Umask(0022)
	defer syscall.Umask(mask)
	key := legacyLinkedResultKey(t)
	image := key.capture(testFile(t, "legacy", "#!/bin/sh\nexit 19\n", 0700))
	key.publish(image, nil)
	entry := resultEntries(t, dir, 1)[0]
	if filepath.Base(entry) != key.name() {
		t.Fatalf("entry %q, want %q", entry, key.name())
	}
	stat := func(path string) syscall.Stat_t {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return *info.Sys().(*syscall.Stat_t)
	}
	before := make(map[string]syscall.Stat_t)
	for _, path := range []string{dir, entry} {
		stamp := time.Unix(1, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		before[path] = stat(path)
	}
	t.Run("linked", func(t *testing.T) {
		loader := loadStoredResult
		t.Cleanup(func() { loadStoredResult = loader })
		loadStoredResult = func(key resultKey, exe string, signals interrupts) bool {
			t.Error("linked build attempted a stored-result lookup")
			return loader(key, exe, signals)
		}
		buildResult(t, "linked", "--link", "link.c")
		requireFileContents(t, "calls", "xx")
		for path, want := range before {
			if got := stat(path); got != want {
				t.Errorf("metadata changed for %s", path)
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != key.name() {
			t.Errorf("directory contents changed: %v, %v", entries, err)
		}
		requireFileContents(t, entry, string(image))
	})
	t.Run("unlinked", func(t *testing.T) {
		testFile(t, "calls", "", 0600)
		buildResult(t, "first")
		resultEntries(t, dir, 2)
		buildResult(t, "second")
		requireFileContents(t, "calls", "x")
	})
}

// Reproduce the old digest for this fixture, including link.c and its one
// header. The path stamps were used only for rechecks, outside the digest.
func legacyLinkedResultKey(t *testing.T) resultKey {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cc := os.Getenv("CC")
	h := sha256.New()
	fmt.Fprintf(h, "Chidoli v0.0.4/1 %s %q %q %q false false false [\"link.c\"]",
		runtime.GOOS+"/"+runtime.GOARCH, cc, cwd, os.Environ())
	st, err := runningCompiler.Stat()
	if err != nil {
		t.Fatal(err)
	}
	h.Write(fileStamp(nil, runningCompiler.Name(), st, changed(st)))
	if !inventory(h, cc, processStart.Add(-10*time.Second)) {
		t.Fatal("fixture inventory failed")
	}
	fmt.Fprint(h, " 755 ")
	binary := sha256.New()
	if _, err := io.Copy(binary, io.NewSectionReader(runningCompiler, 0, st.Size())); err != nil {
		t.Fatal(err)
	}
	h.Write(binary.Sum(nil))
	var c bytes.Buffer
	if _, diag, err := sourceToC(options{command: "build", source: "p.chi", links: []string{"link.c"}},
		[]byte("fn main() {}\n"), func() (io.Writer, error) { return &c, nil }); diag != nil || err != nil {
		t.Fatal(diag, err)
	}
	digest := sha256.Sum256(c.Bytes())
	h.Write(digest[:])
	for _, path := range []string{"link.c", "value.h"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%q %x %d ", path, sha256.Sum256(data), changed(info))
	}
	return resultKey(h.Sum(nil))
}

// Rule 12.9. An input changed during a hit forces a rebuild and prevents publication.
func TestResultRechecksInputsAfterLoad(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "first")
	entry := resultEntries(t, dir, 1)[0]

	loader := loadStoredResult
	t.Cleanup(func() { loadStoredResult = loader })
	loaded := false
	loadStoredResult = func(key resultKey, exe string, signals interrupts) bool {
		loaded = loader(key, exe, signals)
		if loaded {
			testFile(t, "ld", "new linker", 0600)
		}
		return loaded
	}
	buildResult(t, "second")
	if !loaded {
		t.Fatal("expected a stored result to load before changing the linker")
	}
	requireFileContents(t, "calls", "xx")
	if got := resultEntries(t, dir, 1)[0]; got != entry {
		t.Fatalf("stored %q after the linker changed, want only %q", got, entry)
	}
}

func TestResultDependencies(t *testing.T) {
	setupResults(t)
	var flags []string
	calls := ""
	check := func() {
		t.Helper()
		buildResult(t, "out", flags...)
		calls += "x"
		buildResult(t, "out", flags...)
		requireFileContents(t, "calls", calls)
	}
	check()
	testFile(t, "p.chi", "fn main() {\n    print(1)\n}\n", 0600)
	check()
	flags = append(flags, "--virtual-clock")
	check()
	testFile(t, "cc", fixtureCC+"# new driver\n", 0700)
	check()
	testFile(t, "ld", "new linker", 0600)
	check()
	t.Setenv("STATUS", "8")
	check()
}

func TestResultNotPublished(t *testing.T) {
	dir := setupResults(t)
	buildResult(t, "out", "--no-cache")
	checkAbsent(t, dir)
	for _, flag := range []string{"FAIL", "WARN", "CHANGE"} {
		t.Run(flag, func(t *testing.T) {
			t.Setenv(flag, "yes")
			var stderr bytes.Buffer
			code := run([]string{"build", "p.chi", "-o", "out"}, &stderr)
			if flag == "FAIL" && code != 2 || flag != "FAIL" && code != 0 || flag == "WARN" && stderr.String() != "warning\n" {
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
		if !makeRoom(root, next.name(), 1<<30-39) {
			t.Fatal("could not make room")
		}
	})
	paths := resultEntries(t, dir, 1)
	if filepath.Base(paths[0]) != old.name() {
		t.Fatal("most recently used entry evicted")
	}
}

func TestResultCountLimit(t *testing.T) {
	dir := setupResults(t)
	paths := seedResultLimit(t, dir, 2000)
	next := resultKey{}
	image := next.capture(testFile(t, "next", "new binary", 0700))
	next.publish(image, nil)

	resultEntries(t, dir, 2000)
	checkAbsent(t, paths[0])
	if _, err := os.Stat(paths[1]); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, filepath.Join(dir, next.name()), string(image))
}

func TestResultCountLimitLegacy(t *testing.T) {
	dir := setupResults(t)
	paths := seedResultLimit(t, dir, 2100)
	unsafe := filepath.Join(dir, (resultKey{0xff}).name())
	if err := os.Symlink("missing", unsafe); err != nil {
		t.Fatal(err)
	}
	next := resultKey{}
	image := next.capture(testFile(t, "next", "new binary", 0700))
	next.publish(image, nil)

	resultEntries(t, dir, 2001) // 2,000 safe results and the symlink.
	for _, path := range paths[:101] {
		checkAbsent(t, path)
	}
	if _, err := os.Stat(paths[101]); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(unsafe); err != nil || target != "missing" {
		t.Fatalf("unsafe entry changed: %q, %v", target, err)
	}
	requireFileContents(t, filepath.Join(dir, next.name()), string(image))
}

func TestResultCountLimitReplace(t *testing.T) {
	dir := setupResults(t)
	paths := seedResultLimit(t, dir, 1999)
	key := resultKey{}
	path := filepath.Join(dir, key.name())
	key.publish(key.capture(testFile(t, "first", "old binary", 0700)), nil)
	setResultTime(t, path, 2000)
	image := key.capture(testFile(t, "next", "new binary", 0700))
	key.publish(image, nil)

	resultEntries(t, dir, 2000)
	if _, err := os.Stat(paths[0]); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, path, string(image))
}

func TestResultCountAndSizeLimits(t *testing.T) {
	dir := setupResults(t)
	paths := seedResultLimit(t, dir, 2000)
	info, err := os.Stat(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	// Fill the byte budget with a sparse second-oldest entry. Replacing
	// the oldest entry with a larger one still leaves too many bytes.
	if err := os.Truncate(paths[1], resultLimit-int64(len(paths)-1)*info.Size()); err != nil {
		t.Fatal(err)
	}
	setResultTime(t, paths[1], 2)
	next := resultKey{}
	image := next.capture(testFile(t, "next", "new binary", 0700))
	next.publish(image, nil)

	resultEntries(t, dir, 1999)
	checkAbsent(t, paths[0])
	checkAbsent(t, paths[1])
	if _, err := os.Stat(paths[2]); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, filepath.Join(dir, next.name()), string(image))
}

func seedResultLimit(t *testing.T, dir string, count int) []string {
	t.Helper()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := testFile(t, "image", "binary", 0700)
	paths := make([]string, count)
	for i := range paths {
		var key resultKey
		// Name order is the reverse of last-use order.
		binary.BigEndian.PutUint64(key[:8], uint64(count-i))
		path := filepath.Join(dir, key.name())
		paths[i] = testFile(t, path, string(key.capture(exe)), 0600)
		setResultTime(t, path, i+1)
	}
	return paths
}

func setResultTime(t *testing.T, path string, seconds int) {
	t.Helper()
	stamp := time.Unix(int64(seconds), 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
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
		if makeRoom(root, resultKey{1}.name(), resultLimit-st.Size()+1) {
			t.Fatal("ignored hard link size")
		}
		if !makeRoom(root, resultKey{1}.name(), resultLimit-st.Size()) {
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

// Rule 12.9. Keep the generated C fixed to check the key inputs independently.
func TestResultKey(t *testing.T) {
	setupResults(t)
	const cSource = "int main(void) {}"
	const compilerImage = "old"
	c, err := filepath.Abs(testFile(t, "program.c", cSource, 0600))
	if err != nil {
		t.Fatal(err)
	}
	tools := buildTools{os.Getenv("CC"), openTestCompiler(t, testFile(t, "compiler", compilerImage, 0700)), "darwin/arm64"}
	start := processStart
	key := func(tools buildTools, o options) resultKey {
		t.Helper()
		k, ok := tools.buildKey(o, c, start)
		if !ok {
			t.Fatal("unexpectedly ineligible")
		}
		return k
	}
	old := syscall.Umask(0022)
	defer syscall.Umask(old)
	base := key(tools, options{})
	if base != key(tools, options{}) {
		t.Fatal("unstable key")
	}
	t.Run("links", func(t *testing.T) {
		if key(tools, options{links: []string{}}) != base {
			t.Error("empty link slice changed the key")
		}
		if _, ok := tools.buildKey(options{links: []string{"link.c"}}, c, start); ok {
			t.Fatal("build with link input was eligible for a stored result")
		}
	})
	t.Run("virtual clock", func(t *testing.T) {
		if key(tools, options{virtualClock: true}) == base {
			t.Error("virtual clock ignored")
		}
	})
	expectedKey := func(t *testing.T, image string) resultKey {
		t.Helper()
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		st, err := tools.executable.Stat()
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		fmt.Fprintf(h, "Chidoli v0.0.5/2 %s %q %q %q false false false []",
			tools.target, tools.cc, cwd, buildEnvironment())
		h.Write(fileStamp(nil, "", st, changed(st)))
		if !inventory(h, tools.cc, start.Add(-10*time.Second)) {
			t.Fatal("fixture inventory failed")
		}
		binary, source := sha256.Sum256([]byte(image)), sha256.Sum256([]byte(cSource))
		fmt.Fprint(h, " 755 ")
		h.Write(binary[:])
		h.Write(source[:])
		return resultKey(h.Sum(nil))
	}
	t.Run("unlinked key format", func(t *testing.T) {
		if want := expectedKey(t, compilerImage); base != want {
			t.Errorf("unlinked key = %x, want %x", base, want)
		}
	})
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
	t.Run("compiler stamp", func(t *testing.T) {
		path := tools.executable.Name()
		before := key(tools, options{})
		stamp := time.Unix(1, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		requireFileContents(t, path, compilerImage)
		if key(tools, options{}) == before {
			t.Error("compiler stamp ignored")
		}
	})
	t.Run("compiler digest", func(t *testing.T) {
		const newImage = "new"
		testFile(t, tools.executable.Name(), newImage, 0700)
		got := key(tools, options{})
		// A rewrite also changes the stamp. Use the post-rewrite stamp
		// in both reference keys so that only the image digest varies.
		if want := expectedKey(t, newImage); got != want {
			t.Errorf("rewritten compiler key = %x, want %x", got, want)
		}
		if got == expectedKey(t, compilerImage) {
			t.Error("compiler digest ignored")
		}
	})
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
