package main

import (
	"crypto/sha256"
	"hash"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Rules 12.9 and 15.7. Move the build start forward instead of sleeping
// until the test files are old enough to stamp.
func TestResultInventory(t *testing.T) {
	for _, change := range []string{"walk", "absent", "recent", "owner", "xcrun_db", "SDKs"} {
		t.Run(change, func(t *testing.T) {
			dir := setupResults(t)
			tree := t.TempDir()
			sdks := t.TempDir()
			temp := t.TempDir()
			db := testFile(t, filepath.Join(temp, "xcrun_db"), "data", 0600)
			header := testFile(t, filepath.Join(tree, "stdio.h"), "header", 0600)
			roots := toolchainRoots{trees: []string{tree}, absent: []string{"clang.cfg"}}
			roots.addShim(filepath.Join(sdks, "MacOSX.sdk"), temp)
			owner := func(uid uint32) bool { return uid == uint32(os.Geteuid()) }
			inventory = func(h hash.Hash, _ string, cutoff time.Time) bool {
				return toolchain(h, roots, owner, cutoff.Add(time.Hour))
			}
			buildResult(t, "first")
			buildResult(t, "second")
			requireFileContents(t, "calls", "x")
			resultEntries(t, dir, 1)
			switch change {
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
			case "absent", "recent", "owner":
				resultEntries(t, dir, 1)
			default:
				resultEntries(t, dir, 2)
			}
		})
	}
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
