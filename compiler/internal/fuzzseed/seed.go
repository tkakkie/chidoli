// Package fuzzseed supplies conformance inputs to compiler fuzz tests.
package fuzzseed

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Add walks module directories too and adds each distinct input once.
func Add(f *testing.F, root string, extensions ...string) {
	f.Helper()
	seen := make(map[string]bool)
	visit := func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !slices.Contains(extensions, filepath.Ext(path)) {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !seen[string(source)] {
			seen[string(source)] = true
			f.Add(source)
		}
		return nil
	}
	for _, version := range []string{"v0.0.5", "v0.0.6"} {
		if err := filepath.WalkDir(filepath.Join(root, version), visit); err != nil {
			f.Fatal(err)
		}
	}
}
