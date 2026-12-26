package compiler_test

import (
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestREADMEFileIndex(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(strings.TrimSuffix(string(readme), "\n"), "\n") + 1; lines >= 80 {
		t.Errorf("README.md has %d lines, want fewer than 80", lines)
	}
	fileRef := regexp.MustCompile(`\b(?:check|cgen)/[\w.-]+\.go\b`)
	listed := make(map[string]bool)
	for _, name := range fileRef.FindAllString(string(readme), -1) {
		listed[name] = true
	}
	for _, dir := range []string{"check", "cgen"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file := path.Join(dir, name)
			if !listed[file] {
				t.Errorf("README.md is missing %s", file)
			}
			delete(listed, file)
		}
	}
	for _, file := range slices.Sorted(maps.Keys(listed)) {
		t.Errorf("README.md lists %s, which is absent from the compiler source index", file)
	}
}
