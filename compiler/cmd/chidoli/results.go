package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

type resultsDirectory struct {
	// Keep the original spelling for creation and for rejecting a symlink
	// at the final component. The resolved path is for output comparisons.
	configured string
	path       string
	info       os.FileInfo
}

func findResultsDirectory() resultsDirectory {
	base := os.Getenv("XDG_CACHE_HOME")
	if !filepath.IsAbs(base) {
		home := os.Getenv("HOME")
		if home == "" {
			return resultsDirectory{}
		}
		switch runtime.GOOS {
		case "darwin":
			base = home + "/Library/Caches"
		case "linux":
			base = home + "/.cache"
		default:
			return resultsDirectory{}
		}
	}
	// Preserve the order of symlink lookup and '..' in the environment path.
	configured := base + "/chidoli"
	path, err := resolvePathComponents(configured, true)
	if err != nil {
		return resultsDirectory{}
	}
	info, _ := os.Stat(path)
	return resultsDirectory{path: path, info: info, configured: configured}
}

func (d resultsDirectory) open(create bool) (*os.Root, os.FileInfo) {
	if d.path == "" {
		return nil, nil
	}
	if create {
		if os.MkdirAll(strings.TrimSuffix(d.configured, "/chidoli"), 0700) != nil {
			return nil, nil
		}
		if err := os.Mkdir(d.configured, 0700); err != nil && !os.IsExist(err) {
			return nil, nil
		}
	}
	info, err := os.Lstat(d.configured)
	if err != nil || !info.IsDir() || !private(info) {
		return nil, nil
	}
	root, err := os.OpenRoot(d.configured)
	if err != nil {
		return nil, nil
	}
	return root, info
}

func (d resultsDirectory) checkOutput(path, resolved string) error {
	if d.path == "" {
		return nil
	}
	if resolved == "" {
		// The comparison also covers outputs whose parent does not exist yet.
		var err error
		resolved, err = resolvePathComponents(path, true)
		if err != nil {
			return nil // The caller's ordinary path checks report the error.
		}
	}
	for ancestor := resolved; ; ancestor = filepath.Dir(ancestor) {
		if ancestor == d.path || d.sameDirectory(ancestor) {
			return resultsOutputConflict(path)
		}
		if filepath.Dir(ancestor) == ancestor {
			return nil
		}
	}
}

func (d resultsDirectory) checkOpenedOutput(path, resolved string, output os.FileInfo) error {
	if d.path == "" {
		return nil
	}
	// Creating an output can make the results path resolve to it, for
	// example through a case alias on a case-insensitive file system.
	info, err := os.Stat(d.path)
	if errors.Is(err, os.ErrNotExist) {
		// A missing name rules out a case alias on a case-sensitive file system.
		return nil
	}
	if err != nil || os.SameFile(info, output) {
		// Without another hard link, both paths name the one place of the file.
		if err == nil && output.Sys().(*syscall.Stat_t).Nlink == 1 {
			return resultsOutputConflict(path)
		}
		if resolved == "" {
			resolved, _ = resolvePath(path)
		}
		outputName, resultsName := filepath.Base(resolved), filepath.Base(d.path)
		if resolved != "" && strings.EqualFold(outputName, resultsName) {
			dir := filepath.Dir(d.path)
			parent, parentErr := os.Stat(filepath.Dir(resolved))
			resultsParent, resultsErr := os.Stat(dir)
			if parentErr == nil && resultsErr == nil && os.SameFile(parent, resultsParent) &&
				!distinctResultsEntries(dir, outputName, resultsName) {
				return resultsOutputConflict(path)
			}
		}
	}
	if err != nil {
		// A failed stat can hide an alias but does not by itself prevent output.
		return nil
	}
	d.info = info
	return d.checkOutput(path, resolved)
}

// Reading names does not require permission to stat either entry. Both
// spellings can appear in the same directory only if they are distinct entries.
func distinctResultsEntries(dir, outputName, resultsName string) bool {
	if outputName == resultsName {
		return false
	}
	parent, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer parent.Close()
	var output, results bool
	for err == nil {
		var names []string
		names, err = parent.Readdirnames(128)
		for _, name := range names {
			output = output || name == outputName
			results = results || name == resultsName
			if output && results {
				return true
			}
		}
	}
	return false
}

func resultsOutputConflict(path string) error {
	return fmt.Errorf("output path %q is in the stored-results directory", path)
}

func (d resultsDirectory) sameDirectory(path string) bool {
	if d.info == nil || !d.info.IsDir() {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && os.SameFile(d.info, info)
}
