// Package fuzzseed supplies conformance inputs to compiler fuzz tests.
package fuzzseed

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

var versionDir = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// Add loads each distinct input from the version directories and their modules.
func Add(f *testing.F, root string, extensions ...string) {
	f.Helper()
	seeds, err := collect(root, extensions)
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
}

func collect(root string, extensions []string) ([][]byte, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var seeds [][]byte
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
		key := string(source)
		if !seen[key] {
			seen[key] = true
			seeds = append(seeds, source)
		}
		return nil
	}
	found := false
	for _, entry := range entries {
		if !entry.IsDir() || !versionDir.MatchString(entry.Name()) {
			continue
		}
		found = true
		if err := filepath.WalkDir(filepath.Join(root, entry.Name()), visit); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, fmt.Errorf("no version directories under %q", root)
	}
	return seeds, nil
}
