package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestStoredResultsRejectsOutputs(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("TMPDIR", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	cache := filepath.Join(dir, "chidoli")
	makeResultsTestDir(t, filepath.Join(cache, "nested"))
	// A bad source distinguishes a path error from one after compilation starts.
	source := testFile(t, filepath.Join(dir, "program.chi"), "let x = ;\n", 0600)
	record := testFile(t, filepath.Join(cache, "existing.rec"), "keep this record\n", 0600)
	generated := testFile(t, filepath.Join(cache, "nested", "existing.c"), "keep this C output\n", 0600)
	linkResultsTestPath(t, filepath.Join(cache, "nested"), "into-cache")
	linkResultsTestPath(t, filepath.Join(cache, "missing-target"), "dangling")

	for _, tc := range []struct {
		name, command string
		args          []string
	}{
		{"directory itself", "build", []string{"-o", cache}},
		{"direct child", "build", []string{"-o", filepath.Join(cache, "new"), "--no-cache"}},
		{"symlink and dot components", "build", []string{"-o", "into-cache/.././new"}},
		{"dangling symlink", "build", []string{"-o", "dangling"}},
		{"emit C below directory", "build", []string{"-o", "outside", "--emit-c", filepath.Join(cache, "nested", "out.c")}},
		{"existing C output", "build", []string{"-o", "outside", "--emit-c", generated}},
		{"record directory itself", "run", []string{"--record", cache}},
		{"existing record before build", "run", []string{"--record", record, "--no-cache"}},
		{"missing record", "run", []string{"--record", filepath.Join(cache, "nested", "new.rec")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkStoredResultsError(t, append([]string{tc.command, source}, tc.args...)...)
		})
	}
	t.Run("default executable", func(t *testing.T) {
		t.Chdir(filepath.Join(cache, "nested"))
		checkStoredResultsError(t, "build", source)
		checkAbsent(t, "program")
	})
	t.Run("existing directory alias by case", func(t *testing.T) {
		alias := filepath.Join(dir, "CHIDOLI")
		if _, err := os.Stat(alias); os.IsNotExist(err) {
			t.Skip("test directory is on a case-sensitive file system")
		} else if err != nil {
			t.Fatal(err)
		}
		checkStoredResultsError(t, "build", source, "-o", filepath.Join(alias, "new"))
	})
	t.Run("record preservation after a valid source", func(t *testing.T) {
		valid := testFile(t, filepath.Join(dir, "valid.chi"), "fn main() {}\n", 0600)
		checkStoredResultsError(t, "run", valid, "--record", record)
		requireFileContents(t, record, "keep this record\n")
	})
	for _, path := range []string{"outside", "chidoli/new", "chidoli/missing-target", "chidoli/nested/out.c", "chidoli/nested/new.rec"} {
		checkAbsent(t, path)
	}
	requireFileContents(t, generated, "keep this C output\n")

	// The executable destination would fail reservation. The cache check for
	// the C output must happen before reservation of either output.
	makeResultsTestDir(t, "outside")
	checkStoredResultsError(t, "build", source, "-o", "outside", "--emit-c", "chidoli/out.c")
	checkAbsent(t, "chidoli/out.c")

	makeResultsTestDir(t, "chidoli2")
	linkResultsTestPath(t, filepath.Join(dir, "chidoli2"), "chidoli/outside-link")
	for _, path := range []string{"chidoli2/out", "chidoli/outside-link/out"} {
		checkStoredResultsAllowed(t, source, path)
	}
}

func requireCaseInsensitiveResults(t *testing.T, dir string) {
	t.Helper()
	testFile(t, filepath.Join(dir, "case-probe"), "", 0600)
	if _, err := os.Stat(filepath.Join(dir, "CASE-PROBE")); os.IsNotExist(err) {
		t.Skip("test directory is on a case-sensitive file system")
	} else if err != nil {
		t.Fatal(err)
	}
}

func requireCaseSensitiveResults(t *testing.T, alias string) {
	t.Helper()
	if _, err := os.Stat(alias); err == nil {
		t.Skip("test directory is on a case-insensitive file system")
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// Rule 12.9 distinguishes directory entries by their listed spellings.
func TestDistinctResultsEntries(t *testing.T) {
	dir := t.TempDir()
	testFile(t, filepath.Join(dir, "chidoli"), "", 0600)
	for _, tc := range []struct {
		name, output, results string
	}{
		{"same name", "chidoli", "chidoli"},
		{"only output listed", "chidoli", "CHIDOLI"},
		{"only results listed", "CHIDOLI", "chidoli"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if distinctResultsEntries(dir, tc.output, tc.results) {
				t.Errorf("distinctResultsEntries(%q, %q) = true, want false", tc.output, tc.results)
			}
		})
	}
	t.Run("directory cannot be opened", func(t *testing.T) {
		if distinctResultsEntries(filepath.Join(dir, "missing"), "CHIDOLI", "chidoli") {
			t.Error("distinctResultsEntries returned true for a missing directory")
		}
	})
	t.Run("two different names listed", func(t *testing.T) {
		dir := t.TempDir()
		testFile(t, filepath.Join(dir, "chidoli"), "", 0600)
		testFile(t, filepath.Join(dir, "output"), "", 0600)
		if !distinctResultsEntries(dir, "output", "chidoli") {
			t.Error("distinctResultsEntries returned false with both names listed")
		}
	})
	t.Run("both case spellings listed", func(t *testing.T) {
		dir := t.TempDir()
		testFile(t, filepath.Join(dir, "chidoli"), "", 0600)
		alias := filepath.Join(dir, "CHIDOLI")
		requireCaseSensitiveResults(t, alias)
		testFile(t, alias, "", 0600)
		if !distinctResultsEntries(dir, "CHIDOLI", "chidoli") {
			t.Error("distinctResultsEntries returned false with both spellings listed")
		}
	})
}

// Rule 12.9 allows a sibling output whose spelling is a separate directory entry.
func TestStoredResultsAllowsCaseDistinctHardLink(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	const contents = "keep this file\n"
	cache := testFile(t, filepath.Join(dir, "chidoli"), contents, 0600)
	output := filepath.Join(dir, "CHIDOLI")
	requireCaseSensitiveResults(t, output)
	if err := os.Link(cache, output); errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ENOTSUP) {
		t.Skipf("cannot create a hard link: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	source := testFile(t, filepath.Join(dir, "bad.chi"), "let x = ;\n", 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", source, "--no-cache", "-o", output}, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "error[E1005]") {
		t.Fatalf("exit %d, stderr %q, want the source diagnostic", code, &stderr)
	}
	requireFileContents(t, cache, contents)
	requireFileContents(t, output, contents)
}

// Rule 12.9 refuses the same entry through a case alias of its parent.
func TestStoredResultsRejectsParentCaseAliasWithStatDenyACL(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	good := filepath.Join(dir, "good")
	makeResultsTestDir(t, good)
	t.Setenv("XDG_CACHE_HOME", good)
	source := testFile(t, filepath.Join(dir, "program.chi"), "fn main() {}\n", 0600)
	setTestACL(t, good, "everyone deny readattr,file_inherit,only_inherit")
	probe := testFile(t, filepath.Join(good, "stat-probe"), "", 0600)
	if _, err := os.Stat(probe); err == nil {
		t.Skip("inherited ACL did not deny stat")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "GOOD", "chidoli")
	checkStoredResultsError(t, "run", source, "--no-cache", "--record", output)
	checkAbsent(t, output)
}

// Rule 12.9 compares the output with the resolved stored-results path.
func TestStoredResultsRechecksResolvedCachePath(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	makeResultsTestDir(t, filepath.Join(dir, "good"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "missing")+"/../good")
	source := testFile(t, filepath.Join(dir, "bad.chi"), "let x = ;\n", 0600)
	output := filepath.Join(dir, "good", "CHIDOLI")
	checkStoredResultsError(t, "build", source, "--no-cache", "-o", output)
	checkAbsent(t, output)
	checkAbsent(t, filepath.Join(dir, "missing"))
}

// Rule 12.9 also reserves the directory's name before the directory exists.
func TestStoredResultsRejectsDirectoryAliasByCase(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	source := testFile(t, filepath.Join(dir, "program.chi"), "fn main() {}\n", 0600)
	for _, tt := range []struct {
		name, command, flag string
	}{
		{"executable", "build", "-o"},
		{"C output", "build", "--emit-c"},
		{"record", "run", "--record"},
	} {
		for _, fixture := range []struct {
			name, contents    string
			existing, symlink bool
		}{
			{name: "missing"},
			{name: "existing", contents: "keep this file\n", existing: true},
			{name: "existing empty", existing: true},
			{name: "dangling symlink", symlink: true},
		} {
			t.Run(tt.name+"/"+fixture.name, func(t *testing.T) {
				base := t.TempDir()
				t.Chdir(base)
				t.Setenv("XDG_CACHE_HOME", base)
				path := "CHIDOLI"
				var before os.FileInfo
				if fixture.existing {
					testFile(t, path, fixture.contents, 0600)
					var err error
					before, err = os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				if fixture.symlink {
					linkResultsTestPath(t, path, "alias")
					path = "alias"
				}
				args := []string{tt.command, source, "--no-cache", tt.flag, path}
				if tt.flag == "--emit-c" {
					args = append(args, "-o", "outside")
				}
				checkStoredResultsError(t, args...)
				if tt.flag == "--emit-c" {
					checkAbsent(t, "outside")
				}
				if fixture.existing {
					requireFileContents(t, path, fixture.contents)
					if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
						t.Fatalf("existing file was replaced: %v", err)
					}
				} else {
					checkAbsent(t, "CHIDOLI")
				}
				if fixture.symlink {
					if target, err := os.Readlink(path); err != nil || target != "CHIDOLI" {
						t.Fatalf("symlink target = %q, %v, want CHIDOLI", target, err)
					}
				}
			})
		}
	}
}

func TestStoredResultsAllowsHardLinksOutsideDirectory(t *testing.T) {
	for _, path := range []string{"r", "elsewhere/CHIDOLI"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("XDG_CACHE_HOME", dir)
			source := testFile(t, "program.chi", "fn main() {}\n", 0600)
			testFile(t, "chidoli", "keep this file\n", 0600)
			makeResultsTestDir(t, "elsewhere")
			if err := os.Link("chidoli", path); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			if code := run([]string{"build", source, "--no-cache", "-o", path}, &stderr); code != 0 {
				t.Fatalf("exit %d, stderr %q, want a successful build", code, &stderr)
			}
		})
	}
}

func TestStoredResultsRejectsHardLinkedDirectoryAliasByCase(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	source := testFile(t, "program.chi", "fn main() {}\n", 0600)
	const contents = "keep this file\n"
	testFile(t, "chidoli", contents, 0600)
	if err := os.Link("chidoli", "other"); err != nil {
		t.Fatal(err)
	}
	checkStoredResultsError(t, "build", source, "--no-cache", "-o", "CHIDOLI")
	checkStoredResultsError(t, "run", source, "--no-cache", "--record", "CHIDOLI")
	requireFileContents(t, "chidoli", contents)
	requireFileContents(t, "other", contents)
}

func TestStoredResultsDetectsDirectoryCreatedBetweenChecks(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	path := filepath.Join(dir, "CHIDOLI", "out")
	results := findResultsDirectory()
	if err := results.checkOutput(path, ""); err != nil {
		t.Fatal(err)
	}
	makeResultsTestDir(t, filepath.Join(dir, "chidoli"))
	testFile(t, path, "", 0600)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := results.checkOpenedOutput(path, "", info); err == nil ||
		!strings.Contains(err.Error(), "is in the stored-results directory") {
		t.Fatalf("got %v, want a stored-results error", err)
	}
}

// Rule 12.9 permits output when the stored-results path is inaccessible.
func TestStoredResultsIgnoresDirectoryStatError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory search permissions to be enforced")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	makeResultsTestDir(t, locked)
	makeResultsTestDir(t, filepath.Join(dir, "good"))
	t.Setenv("XDG_CACHE_HOME", locked+"/../good")
	results := findResultsDirectory()
	path := testFile(t, filepath.Join(dir, "out"), "", 0600)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(locked, 0700); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(locked, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(results.configured); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("stat returned %v, want a permission error", err)
	}
	if err := results.checkOpenedOutput(path, "", info); err != nil {
		t.Fatalf("got %v, want output allowed", err)
	}
	t.Run("case-sensitive sibling", func(t *testing.T) {
		good := filepath.Dir(results.path)
		testFile(t, filepath.Join(good, "case-probe"), "", 0600)
		if _, err := os.Stat(filepath.Join(good, "CASE-PROBE")); err == nil {
			t.Skip("test directory is on a case-insensitive file system")
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		source := testFile(t, filepath.Join(dir, "program.chi"), "fn main() {}\n", 0600)
		output := filepath.Join(good, "CHIDOLI")
		var stderr bytes.Buffer
		if code := run([]string{"build", source, "--no-cache", "-o", output}, &stderr); code != 0 {
			t.Fatalf("exit %d, stderr %q, want a successful build", code, &stderr)
		}
		checkAbsent(t, results.path)
	})
}

// Rule 12.9 permits an output that makes the configured directory unreachable.
func TestStoredResultsAllowsExecutableAtMissingCacheBase(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "cache")
	t.Setenv("XDG_CACHE_HOME", base)
	source := testFile(t, filepath.Join(dir, "program.chi"), "fn main() {}\n", 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", source, "-o", base}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q, want a successful build", code, &stderr)
	}
	if info, err := os.Stat(base); err != nil || !info.Mode().IsRegular() || info.Mode()&0100 == 0 {
		t.Fatalf("output = %v, %v, want a regular executable", info, err)
	}
}

// Rules 12.9 and 18.1 refuse a record that aliases the stored-results directory.
func TestStoredResultsRejectsNewRecordAliasWithInheritedStatDenyACL(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	source := testFile(t, filepath.Join(dir, "program.chi"), "fn main() {}\n", 0600)
	setTestACL(t, dir, "everyone deny readattr,file_inherit,only_inherit")
	probe := testFile(t, filepath.Join(dir, "stat-probe"), "", 0600)
	if _, err := os.Stat(probe); !errors.Is(err, os.ErrPermission) {
		t.Skipf("inherited ACL did not deny stat: %v", err)
	}
	path := filepath.Join(dir, "CHIDOLI")
	checkStoredResultsError(t, "run", source, "--no-cache", "--record", path)
	checkAbsent(t, path)
}

func TestStoredResultsRejectsExistingRecordAliasBeforeSourceError(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	source := testFile(t, "bad.chi", "let x = ;\n", 0600)
	testFile(t, "CHIDOLI", "keep this file\n", 0600)
	checkStoredResultsError(t, "run", source, "--record", "CHIDOLI")
	requireFileContents(t, "CHIDOLI", "keep this file\n")
}

func TestStoredResultsRemovesRefusedRecordWithInheritedDeleteACL(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	source := testFile(t, "program.chi", "fn main() {}\n", 0600)
	requireInheritedDeleteACL(t, dir)
	checkStoredResultsError(t, "run", source, "--no-cache", "--record", "CHIDOLI")
	checkAbsent(t, "CHIDOLI")
}

func TestStoredResultsAllowsSource(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("TMPDIR", dir)
	cache := filepath.Join(dir, "chidoli")
	makeResultsTestDir(t, cache)
	source := testFile(t, filepath.Join(cache, "program.chi"), "let x = ;\n", 0600)
	checkStoredResultsAllowed(t, source, filepath.Join(dir, "program"))
}

// The C compiler runs between the two checks and may change the path (12.9, 18.1).
func TestStoredResultsRechecksRecord(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	makeResultsTestDir(t, "chidoli")
	makeResultsTestDir(t, "outside")
	linkResultsTestPath(t, "outside", "link")
	opts := options{source: testFile(t, "program.chi", "fn main() {}\n", 0600), record: "link/x.rec"}
	if _, err := opts.prepareRecord(false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("link"); err != nil {
		t.Fatal(err)
	}
	linkResultsTestPath(t, "chidoli", "link")
	record, err := opts.prepareRecord(true)
	if record != nil {
		defer record.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "is in the stored-results directory") {
		t.Fatalf("got %v, want a stored-results error", err)
	}
	checkAbsent(t, "chidoli/x.rec")
}

// A file can appear at the directory's place while the C compiler runs.
func TestStoredResultsRechecksExistingRecordAlias(t *testing.T) {
	dir := t.TempDir()
	requireCaseInsensitiveResults(t, dir)
	for _, contents := range []string{"keep this file\n", ""} {
		base := t.TempDir()
		t.Chdir(base)
		t.Setenv("XDG_CACHE_HOME", base)
		opts := options{source: testFile(t, "program.chi", "fn main() {}\n", 0600), record: "CHIDOLI"}
		if _, err := opts.prepareRecord(false); err != nil {
			t.Fatal(err)
		}
		testFile(t, "CHIDOLI", contents, 0600)
		record, err := opts.prepareRecord(true)
		if record != nil {
			record.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "is in the stored-results directory") {
			t.Fatalf("contents %q: got %v, want a stored-results error", contents, err)
		}
		if got, err := os.ReadFile("CHIDOLI"); err != nil || string(got) != contents {
			t.Fatalf("contents %q: the file now holds %q (%v)", contents, got, err)
		}
	}
}

// The directory's name can be another spelling only to the file system.
func TestStoredResultsRejectsDirectoryAliasByUnicodeForm(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	t.Setenv("XDG_CACHE_HOME", base)
	const composed, decomposed = "caf\u00e9", "cafe\u0301"
	testFile(t, composed, "", 0600)
	if _, err := os.Stat(decomposed); err != nil {
		t.Skip("test directory is on a file system that tells Unicode forms apart")
	}
	if err := os.Remove(composed); err != nil {
		t.Fatal(err)
	}
	linkResultsTestPath(t, composed, "chidoli")
	source := testFile(t, "program.chi", "fn main() {}\n", 0600)
	checkStoredResultsError(t, "build", source, "--no-cache", "-o", decomposed)
	checkStoredResultsError(t, "run", source, "--no-cache", "--record", decomposed)
	checkAbsent(t, composed)
}

func TestStoredResultsDirectorySelection(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("TMPDIR", dir)
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	source := testFile(t, filepath.Join(dir, "program.chi"), "let x = ;\n", 0600)
	cacheBase := filepath.Join(home, ".cache")
	if runtime.GOOS == "darwin" {
		cacheBase = filepath.Join(home, "Library", "Caches")
	}
	cache := filepath.Join(cacheBase, "chidoli")
	makeResultsTestDir(t, "relative")
	t.Run("absolute XDG with missing directory", func(t *testing.T) {
		t.Setenv("XDG_CACHE_HOME", dir)
		checkStoredResultsError(t, "build", source, "-o", "chidoli")
		checkStoredResultsError(t, "build", source, "-o", "chidoli/new")
		checkStoredResultsError(t, "run", source, "--record", "chidoli/deeper/new.rec")
		checkAbsent(t, "chidoli")
		makeResultsTestDir(t, cacheBase)
		checkStoredResultsAllowed(t, source, cache)
	})
	t.Run("absolute XDG with missing parent", func(t *testing.T) {
		missingBase := filepath.Join(dir, "missing-cache-base")
		t.Setenv("XDG_CACHE_HOME", missingBase)
		checkStoredResultsError(t, "run", source, "--record", filepath.Join(missingBase, "chidoli", "x.rec"))
		checkAbsent(t, missingBase)
	})
	t.Run("relative XDG uses HOME", func(t *testing.T) {
		t.Setenv("XDG_CACHE_HOME", "relative")
		checkStoredResultsError(t, "build", source, "-o", filepath.Join(cache, "deeper", "new"))
		checkStoredResultsAllowed(t, source, "relative/chidoli")
		checkAbsent(t, cache)
	})
	t.Run("unset XDG uses HOME", func(t *testing.T) {
		t.Setenv("XDG_CACHE_HOME", "")
		if err := os.Unsetenv("XDG_CACHE_HOME"); err != nil {
			t.Fatal(err)
		}
		checkStoredResultsError(t, "run", source, "--record", filepath.Join(cache, "new.rec"))
		checkAbsent(t, cache)
	})
	t.Run("no cache base", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("XDG_CACHE_HOME", "relative")
		checkStoredResultsAllowed(t, source, "chidoli")
		checkStoredResultsAllowed(t, source, "relative/chidoli")
	})
	t.Run("resolve the configured path before comparing", func(t *testing.T) {
		makeResultsTestDir(t, "real/base/nested")
		linkResultsTestPath(t, "real/base/nested", "jump")
		linkResultsTestPath(t, "../../missing", "real/base/chidoli")
		t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "jump")+"/../.")
		checkStoredResultsError(t, "build", source, "-o", "missing/deeper/new")
		checkStoredResultsAllowed(t, source, "chidoli")
		checkAbsent(t, "missing")
	})
}

func makeResultsTestDir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
}

func linkResultsTestPath(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func checkStoredResultsError(t *testing.T, args ...string) {
	t.Helper()
	var stderr bytes.Buffer
	if code := run(args, &stderr); code != 2 || !strings.Contains(stderr.String(), "is in the stored-results directory") {
		t.Fatalf("%q: exit %d, stderr %q, want a stored-results usage error", args, code, stderr.String())
	}
}

func checkStoredResultsAllowed(t *testing.T, source, path string) {
	t.Helper()
	var stderr bytes.Buffer
	if code := run([]string{"build", source, "-o", path}, &stderr); code != 1 || !strings.Contains(stderr.String(), "error[E1005]") {
		t.Fatalf("%q: exit %d, stderr %q, want the source diagnostic", path, code, stderr.String())
	}
	checkAbsent(t, path)
}
