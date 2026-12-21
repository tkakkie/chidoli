package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestFormatCleansReplacementOnInterrupt(t *testing.T) {
	dir := t.TempDir()
	changeReplacementIdentityOnWrite(t, dir)
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0600)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan os.Signal, 1)
	oldWrite := writeFormatReplacement
	t.Cleanup(func() { writeFormatReplacement = oldWrite })
	writeFormatReplacement = func(file *os.File, data []byte) (int, error) {
		n, err := file.Write(data)
		ch <- syscall.SIGHUP
		return n, err
	}
	if code := formatSource(options{source: path}, []byte(unformatted), info, io.Discard, ch); code != 129 {
		t.Errorf("exit %d, want 129", code)
	}
	requireFileContents(t, path, unformatted)
	requireNoFormatReplacement(t, dir)
}

// Rule 16.4 removes the new file after a partial write changes its file number.
func TestFormatCleansReplacementAfterWriteFailure(t *testing.T) {
	dir := t.TempDir()
	changeReplacementIdentityOnWrite(t, dir)
	oldWrite := writeFormatReplacement
	t.Cleanup(func() { writeFormatReplacement = oldWrite })
	writeFormatReplacement = func(file *os.File, data []byte) (int, error) {
		n, err := file.Write(data[:1])
		if err != nil {
			t.Fatal(err)
		}
		return n, syscall.ENOSPC
	}
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0600)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceSource(path, info, []byte("fn main() {}\n"), nil); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("replaceSource returned %v, want ENOSPC", err)
	}
	requireFileContents(t, path, unformatted)
	requireNoFormatReplacement(t, dir)
}

// Rule 16.4 removes inherited ACLs before renaming the replacement.
func TestFormatCleansReplacementWithInheritedDeleteACL(t *testing.T) {
	for _, rights := range []string{"", "read,writeattr", "readsecurity"} {
		name := "deny delete"
		if rights != "" {
			name += " and " + rights
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			const mode = 0640
			path := testFile(t, filepath.Join(dir, "main.chi"), "fn main(){}\n", mode)
			requireInheritedDeleteACL(t, dir)
			if rights != "" {
				setTestACL(t, dir, "everyone deny "+rights+",file_inherit,only_inherit")
			}
			requireFormatWithoutACL(t, path, mode)
		})
	}
}

// Rule 16.4 still cleans up if the ACL blocks reopening and the first clear fails.
func TestFormatCleansReplacementWhenInheritedACLRemovalFails(t *testing.T) {
	dir := t.TempDir()
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0600)
	requireInheritedDeleteACL(t, dir)
	setTestACL(t, dir, "everyone deny read,readsecurity,file_inherit,only_inherit")
	oldClear := clearReplacementACL
	t.Cleanup(func() { clearReplacementACL = oldClear })
	clearReplacementACL = func(_ *os.File) error { return syscall.EPERM }
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "cannot clear replacement access control list") {
		t.Fatalf("fmt exited %d with %q, want ACL removal error", code, &stderr)
	}
	requireFileContents(t, path, unformatted)
	requireNoFormatReplacement(t, dir)
}

func requireFormatWithoutACL(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 0 {
		t.Fatalf("fmt exited %d with %q, want exit 0", code, &stderr)
	}
	requireFileContents(t, path, "fn main() {}\n")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil {
		t.Fatal(err)
	} else if info.Mode() != mode {
		t.Errorf("replacement mode = %v, want %v", info.Mode(), mode)
	}
	if hasACL, err := hasExtendedACL(file); err != nil || hasACL {
		t.Errorf("replacement extended ACL = %v, %v, want false, nil", hasACL, err)
	}
	requireNoFormatReplacement(t, filepath.Dir(path))
}

func requireNoFormatReplacement(t *testing.T, dir string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, ".chidoli-fmt-*"))
	if err != nil || len(files) != 0 {
		t.Errorf("formatter temporary files left behind: %v, %v", files, err)
	}
}

// Rule 16.4 verifies the inherited ACL is gone before writing the replacement.
func TestFormatChecksReplacementACL(t *testing.T) {
	for _, tc := range []struct {
		name             string
		probes, removals int
		want             string
	}{
		{"no ACL", 1, 0, ""},
		{"probe fails", 1, 0, syscall.EIO.Error()},
		{"removal fails", 1, 1, "cannot clear replacement access control list"},
		{"ACL cleared", 2, 1, ""},
		{"ACL remains", 2, 1, "replacement still has an extended access control list"},
		{"verification fails", 2, 1, syscall.EIO.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			const unformatted = "fn main(){}\n"
			path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0640)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			var probes, removals int
			oldProbe, oldClear := probeReplacementACL, clearReplacementACL
			t.Cleanup(func() { probeReplacementACL, clearReplacementACL = oldProbe, oldClear })
			probeReplacementACL = func(file *os.File) (bool, error) {
				probes++
				requireFileContents(t, file.Name(), "")
				if tc.name == "probe fails" || (tc.name == "verification fails" && probes == 2) {
					return false, syscall.EIO
				}
				return tc.name != "no ACL" && (tc.name != "ACL cleared" || probes == 1), nil
			}
			clearReplacementACL = func(file *os.File) error {
				removals++
				requireFileContents(t, file.Name(), "")
				if tc.name == "removal fails" {
					return syscall.EPERM
				}
				return nil
			}
			if tc.want == "" {
				requireFormatWithoutACL(t, path, 0640)
			} else {
				var stderr strings.Builder
				if code := run([]string{"fmt", path}, &stderr); code != 2 || !strings.Contains(stderr.String(), tc.want) {
					t.Fatalf("fmt exited %d with %q, want exit 2 with %q", code, &stderr, tc.want)
				}
				requireFileContents(t, path, unformatted)
				if after, err := os.Stat(path); err != nil || !sameSource(before, after) {
					t.Errorf("formatter changed the source: %v", err)
				}
				requireNoFormatReplacement(t, dir)
			}
			if probes != tc.probes || removals != tc.removals {
				t.Errorf("ACL probes = %d, removals = %d, want %d and %d", probes, removals, tc.probes, tc.removals)
			}
		})
	}
}

// Rule 16.4 cleans up when the directory permits unlink but refuses rename.
func TestFormatCleansReplacementOnFailedRename(t *testing.T) {
	dir := t.TempDir()
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0600)
	oldProbe := probeReplacementACL
	t.Cleanup(func() { probeReplacementACL = oldProbe })
	probeReplacementACL = func(file *os.File) (bool, error) {
		setTestACL(t, dir, "everyone deny add_file")
		return oldProbe(file)
	}
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 2 || !strings.Contains(stderr.String(), "rename ") {
		t.Fatalf("fmt exited %d with %q, want rename error", code, &stderr)
	}
	requireFileContents(t, path, unformatted)
	requireNoFormatReplacement(t, dir)
}

// Rule 16.4 counts ACL entries even if they grant the same permissions.
func TestFormatPreservesSourceACL(t *testing.T) {
	dir := t.TempDir()
	const unformatted = "fn main(){}\n"
	const canonical = "fn main() {}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0644)
	setTestACL(t, path, "everyone allow read")
	link := filepath.Join(dir, "link.chi")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	if code := run([]string{"fmt", link}, &stderr); code != 2 || !strings.Contains(stderr.String(), "access control list") {
		t.Fatalf("fmt exited %d: %s", code, &stderr)
	}
	requireFileContents(t, path, unformatted)
	if code := run([]string{"fmt", "--check", link}, io.Discard); code != 1 {
		t.Fatalf("fmt --check exited %d, want 1", code)
	}
	testFile(t, path, canonical, 0644)
	if code := run([]string{"fmt", link}, io.Discard); code != 0 {
		t.Fatalf("fmt on canonical source exited %d", code)
	}
	target, err := os.Readlink(link)
	if err != nil || target != path {
		t.Fatalf("formatter changed symbolic link: %q, %v", target, err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if hasACL, err := hasExtendedACL(file); err != nil || !hasACL {
		t.Fatalf("source ACL was lost: %v, %v", hasACL, err)
	}
}

// Rule 16.4 reports failure to remove a formatter staging file.
func TestFormatReportsFailedRemoval(t *testing.T) {
	dir := t.TempDir()
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "main.chi"), unformatted, 0600)
	setTestACL(t, dir, "everyone deny delete_child")
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "rename ") || !strings.Contains(stderr.String(), "remove ") {
		t.Fatalf("exit %d and stderr %q, want rename and removal errors", code, &stderr)
	}
	requireFileContents(t, path, unformatted)
}

// Rule 16.4 preserves ownership and all permission bits on replacement.
func TestFormatPreservesSourceMetadata(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "f.chi"), "fn main(){}\n", 0600)
	const mode = 0751 | os.ModeSetgid | os.ModeSticky
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 0 {
		t.Fatalf("fmt exited %d: %s", code, &stderr)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	oldStat, newStat := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
	if after.Mode() != before.Mode() || newStat.Uid != oldStat.Uid || newStat.Gid != oldStat.Gid {
		t.Errorf("replacement mode and owner = %v, %d:%d, want %v, %d:%d",
			after.Mode(), newStat.Uid, newStat.Gid, before.Mode(), oldStat.Uid, oldStat.Gid)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "fn main() {}\n" {
		t.Errorf("formatted source = %q, %v", data, err)
	}
}

func TestFormatRejectsStaleSource(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "f.chi"), "fn main(){}\n", 0600)
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	const edited = "// changed since it was read\nfn main(){}\n"
	testFile(t, path, edited, 0600)
	if err := replaceSource(path, original, []byte("fn main() {}\n"), nil); err == nil ||
		!strings.Contains(err.Error(), "source changed during formatting") {
		t.Errorf("replaceSource returned %v, want a stale source error", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != edited {
		t.Errorf("edited source was overwritten: %q, %v", data, err)
	}
}

type replacementInfo struct {
	os.FileInfo
	stat syscall.Stat_t
	mode os.FileMode
}

func (info replacementInfo) Sys() any          { return &info.stat }
func (info replacementInfo) Mode() os.FileMode { return info.mode }

// Simulate a metadata operation that returns success but silently drops a
// requested change, even on file systems that cannot set those bits.
type metadataFile struct {
	*os.File
	uid, gid int
	drop     string
	mode     os.FileMode
}

func (file *metadataFile) Stat() (os.FileInfo, error) {
	info, err := file.File.Stat()
	if err != nil {
		return nil, err
	}
	stat := *info.Sys().(*syscall.Stat_t)
	stat.Uid, stat.Gid = uint32(file.uid), uint32(file.gid)
	return replacementInfo{info, stat, file.mode}, nil
}

func (file *metadataFile) Chown(uid, gid int) error {
	if file.drop != "owner" {
		file.uid = uid
	}
	if file.drop != "group" {
		file.gid = gid
	}
	return nil
}

func (file *metadataFile) Chmod(mode os.FileMode) error {
	if file.drop == "mode" {
		mode &^= os.ModeSetgid | os.ModeSticky
	}
	file.mode = mode
	return nil
}

func TestFormatVerifiesReplacementMetadata(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "original"), "old", 0600)
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := *original.Sys().(*syscall.Stat_t)
	const mode = 0640 | os.ModeSetgid | os.ModeSticky
	want := replacementInfo{original, stat, mode}
	for _, drop := range []string{"none", "mode", "owner", "group"} {
		t.Run(drop, func(t *testing.T) {
			replacement, err := os.CreateTemp(t.TempDir(), "new")
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Close()
			file := &metadataFile{File: replacement, uid: int(stat.Uid) + 1, gid: int(stat.Gid) + 1, drop: drop}
			err = preserveReplacementMetadata(file, want)
			if drop == "none" {
				if err != nil || file.mode != mode || file.uid != int(stat.Uid) || file.gid != int(stat.Gid) {
					t.Fatalf("replacement mode and owner = %v, %d:%d, error %v, want %v, %d:%d",
						file.mode, file.uid, file.gid, err, os.FileMode(mode), stat.Uid, stat.Gid)
				}
			} else if err == nil || err.Error() != "could not preserve source permissions and ownership" {
				t.Fatalf("preserveReplacementMetadata returned %v after losing %s", err, drop)
			}
		})
	}
}
