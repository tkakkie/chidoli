package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Rules 12.9 and 15.7. Move the build start forward instead of sleeping
// until the test files are old enough to stamp.
func TestResultInventory(t *testing.T) {
	for _, change := range []string{"rewrite", "writable", "target", "walk", "absent", "recent", "owner", "xcrun_db", "SDKs"} {
		t.Run(change, func(t *testing.T) {
			dir := setupResults(t)
			tree := t.TempDir()
			sdks := t.TempDir()
			temp := t.TempDir()
			db := testFile(t, filepath.Join(temp, "xcrun_db"), "data", 0600)
			header := testFile(t, filepath.Join(tree, "stdio.h"), "header", 0600)
			target := testFile(t, filepath.Join(temp, "outside.h"), "outside", 0600)
			if err := os.Symlink(target, filepath.Join(tree, "link.h")); err != nil {
				t.Fatal(err)
			}
			roots := toolchainRoots{trees: []string{tree}, absent: []string{"clang.cfg"}}
			roots.addShim(filepath.Join(sdks, "MacOSX.sdk"), temp)
			owner := func(uid uint32) bool { return uid == uint32(os.Geteuid()) }
			inventory = func(h hash.Hash, _ string, cutoff time.Time) bool {
				return toolchain(h, roots, owner, cutoff)
			}
			buildResult(t, "first")
			buildResult(t, "second")
			requireFileContents(t, "calls", "x")
			resultEntries(t, dir, 1)
			switch change {
			case "rewrite":
				testFile(t, header, "HEADER", 0600)
				old := time.Unix(1, 0)
				if err := os.Chtimes(header, old, old); err != nil {
					t.Fatal(err)
				}
			case "writable":
				if err := os.Chmod(db, 0620); err != nil {
					t.Fatal(err)
				}
			case "target":
				testFile(t, target, "new target", 0600)
			case "walk":
				testFile(t, filepath.Join(tree, "new.h"), "new", 0600)
			case "absent":
				testFile(t, "clang.cfg", "config", 0600)
			case "recent":
				future := time.Now().Add(2 * time.Hour)
				if err := os.Chtimes(header, future, future); err != nil {
					t.Fatal(err)
				}
			case "owner":
				owner = func(uint32) bool { return rootOwner(501) }
			case "xcrun_db":
				testFile(t, db, "changed", 0600)
			case "SDKs":
				testFile(t, filepath.Join(sdks, "new.sdk"), "sdk", 0600)
			}
			buildResult(t, "third")
			requireFileContents(t, "calls", "xx")
			switch change {
			case "writable", "absent", "recent", "owner":
				resultEntries(t, dir, 1)
			default:
				resultEntries(t, dir, 2)
			}
		})
	}
}

// Rule 12.9. A target outside the searched tree can appear without changing
// the tree or the link itself.
func TestResultInventoryDanglingSymlink(t *testing.T) {
	dir := setupResults(t)
	tree := t.TempDir()
	target := filepath.Join(t.TempDir(), "missing.h")
	linkResultsTestPath(t, target, filepath.Join(tree, "header.h"))
	roots := toolchainRoots{trees: []string{tree}}
	inventory = func(h hash.Hash, _ string, cutoff time.Time) bool {
		return toolchain(h, roots, func(uid uint32) bool { return uid == uint32(os.Geteuid()) }, cutoff)
	}

	buildResult(t, "first")
	buildResult(t, "second")
	requireFileContents(t, "calls", "xx")
	resultEntries(t, dir, 0)
}

func TestResultRecentStatus(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "clang"), "driver", 0700)
	old := time.Unix(1, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if toolchain(sha256.New(), toolchainRoots{files: []string{path}}, func(uint32) bool { return true }, old.Add(time.Second)) {
		t.Fatal("accepted recent status change")
	}
}

// Rule 12.9. A rewrite also updates ctime, so check each field independently
// of whether the digest changes.
func TestResultInventoryRecord(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "file"), "contents", 0600)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sys().(*syscall.Stat_t)
	want := sha256.New()
	want.Write([]byte(path + "\x00"))
	for _, v := range []uint64{uint64(s.Dev), s.Ino, uint64(st.Size()), uint64(st.ModTime().UnixNano()), uint64(changed(st))} {
		if err := binary.Write(want, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	got := sha256.New()
	if !toolchain(got, toolchainRoots{files: []string{path}}, func(uint32) bool { return true }, time.Now().Add(time.Hour)) || !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Fatal("inventory must record path, device, inode, size, mtime and ctime")
	}
}

// Rule 12.9. Compare the shim's roots with the driver's actual search lists.
func TestResultAppleRoots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple driver")
	}
	const cc = "/usr/bin/clang"
	roots, ok := appleRoots(cc)
	if !ok {
		t.Fatal("missing Apple roots")
	}
	temp, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output()
	if err != nil || roots.database != filepath.Join(strings.TrimSpace(string(temp)), "xcrun_db") {
		t.Errorf("shim database %q, getconf error %v", roots.database, err)
	}
	cmd := exec.Command(cc, "-v", "-Wl,-v", "-x", "c", "-", "-o", filepath.Join(t.TempDir(), "program"))
	cmd.Stdin = strings.NewReader("int main(void) { return 0; }\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, section := range [][2]string{{"#include <...> search starts here:", "End of search list."}, {"Library search paths:", "Framework search paths:"}} {
		_, tail, ok := strings.Cut(string(out), section[0])
		list, _, found := strings.Cut(tail, section[1])
		if !ok || !found || strings.TrimSpace(list) == "" {
			t.Fatalf("missing %s in %s", section[0], out)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(list), "\n") {
			path := strings.TrimSuffix(strings.TrimSpace(line), " (framework directory)")
			if !slices.Contains(roots.files, path) && !slices.ContainsFunc(roots.trees, func(tree string) bool { return path == tree || strings.HasPrefix(path, tree+"/") }) {
				t.Errorf("uncovered directory %s", path)
			}
			if sdk, _, ok := strings.Cut(path, "/MacOSX.sdk/"); ok && !slices.Contains(roots.files, sdk) {
				t.Errorf("missing SDKs directory %s", sdk)
			}
		}
	}
}
