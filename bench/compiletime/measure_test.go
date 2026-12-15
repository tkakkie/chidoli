package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTouchNextUniqueAcrossCalls(t *testing.T) {
	orig := []byte("package dummy\n")
	touchFile := filepath.Join(t.TempDir(), "dummy.go")
	if err := os.WriteFile(touchFile, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	g := &goBuildCopy{
		touchFile: touchFile,
		origBytes: orig,
	}

	seen := map[string]int{}
	// Simulate two measureWarm calls with 1 warm-up + 1 timed run each.
	for call := 1; call <= 2; call++ {
		for step := 1; step <= 2; step++ {
			if err := g.touchNext(); err != nil {
				t.Fatalf("call %d step %d: touchNext: %v", call, step, err)
			}
			got, err := os.ReadFile(touchFile)
			if err != nil {
				t.Fatalf("call %d step %d: read touched file: %v", call, step, err)
			}
			if !bytes.HasPrefix(got, orig) {
				t.Fatalf("call %d step %d: touched file lost original prefix: %q", call, step, got)
			}
			key := string(got)
			if prev, dup := seen[key]; dup {
				t.Fatalf("call %d step %d: duplicate touched content (already seen at step #%d): %q", call, step, prev, key)
			}
			seen[key] = len(seen) + 1
		}
	}
}
