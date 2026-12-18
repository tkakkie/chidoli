package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

type resultsDirectory struct {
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
	path, err := resolvePathComponents(base+"/chidoli", true, nil)
	if err != nil {
		return resultsDirectory{}
	}
	info, _ := os.Stat(path)
	return resultsDirectory{path: path, info: info, configured: base + "/chidoli"}
}

func (d resultsDirectory) checkOutput(path, resolved string) error {
	if d.path == "" {
		return nil
	}
	if resolved == "" {
		// The comparison also covers outputs whose parent does not exist yet.
		var err error
		resolved, err = resolvePathComponents(path, true, nil)
		if err != nil {
			return nil // The caller's ordinary path checks report the error.
		}
	}
	for ancestor := resolved; ; ancestor = filepath.Dir(ancestor) {
		if ancestor == d.path || d.sameDirectory(ancestor) {
			return fmt.Errorf("output path %q is in the stored-results directory", path)
		}
		if filepath.Dir(ancestor) == ancestor {
			return nil
		}
	}
}

func (d resultsDirectory) sameDirectory(path string) bool {
	if d.info == nil || !d.info.IsDir() {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && os.SameFile(d.info, info)
}
