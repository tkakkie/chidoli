package main

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type compilerDiagnostics struct {
	io.Writer
	written bool
}

func (w *compilerDiagnostics) Write(b []byte) (int, error) {
	w.written = true
	return w.Writer.Write(b)
}

var inventory = toolchain

// A compiler wrapper can consult arbitrary state. Only cache a driver
// whose search paths, tools and file inputs we can enumerate.
func buildKey(o options, c string, start time.Time) (resultKey, bool) {
	if o.noCache || o.sanitize {
		return resultKey{}, false
	}
	cc, err := exec.LookPath(compilerName())
	if err != nil {
		return resultKey{}, false
	}
	cwd, err := os.Getwd()
	if err != nil {
		return resultKey{}, false
	}
	h := sha256.New()
	fmt.Fprintf(h, "Chidoli v0.0.3/1 %s %s %q %q %q %t %t %t %q",
		runtime.GOOS, runtime.GOARCH, cc, cwd, os.Environ(),
		o.virtualClock, o.record != "", o.replay != "", o.links)
	if !inventory(h, cc, start.Add(-10*time.Second)) {
		return resultKey{}, false
	}
	// The linker creates an executable subject to the process umask.
	// Observe it without changing the process-wide mask.
	probe, err := os.OpenFile(filepath.Join(filepath.Dir(c), "mode"), os.O_CREATE|os.O_EXCL, 0777)
	if err != nil {
		return resultKey{}, false
	}
	mode, err := probe.Stat()
	if probe.Close() != nil || os.Remove(probe.Name()) != nil || err != nil {
		return resultKey{}, false
	}
	fmt.Fprintf(h, " %o ", mode.Mode().Perm())
	f, err := os.Open(c)
	if err != nil {
		return resultKey{}, false
	}
	digest := sha256.New()
	_, err = io.Copy(digest, f)
	if f.Close() != nil || err != nil {
		return resultKey{}, false
	}
	h.Write(digest.Sum(nil))
	seen := map[string]bool{}
	for _, path := range o.links {
		if filepath.Ext(path) != ".c" || !linkInput(h, path, seen) {
			return resultKey{}, false
		}
	}
	return resultKey(h.Sum(nil)), true
}

// Accept only ordinary C with local literal includes and simple defines.
// Reject token pasting, line splicing, trigraphs, implicit file reads and
// volatile predefined macros, including in transitive headers.
var localInclude = regexp.MustCompile(`^#\s*include\s*"([a-zA-Z0-9_.-]+)"\s*$`)
var simpleDefine = regexp.MustCompile(`^#\s*define\s+[a-zA-Z_][a-zA-Z_0-9]*\s+[0-9]+\s*$`)

func linkInput(h hash.Hash, path string, seen map[string]bool) bool {
	if seen[path] {
		return true
	}
	if len(seen) >= 128 {
		return false
	}
	seen[path] = true
	f, st, err := openRegular(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st.Size() > 4<<20 {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, st.Size()+1))
	if err != nil || int64(len(b)) != st.Size() {
		return false
	}
	fmt.Fprintf(h, "%q %x %d ", path, sha256.Sum256(b), changed(st))
	s := string(b)
	if strings.ContainsAny(s, "\\?\r\x00") || strings.Contains(s, "%:") || strings.Contains(s, "__") || strings.Contains(s, "asm") || strings.Contains(s, "_Pragma") || strings.Contains(s, "/*") {
		return false
	}
	for line := range strings.SplitSeq(s, "\n") {
		if !strings.Contains(line, "#") {
			continue
		}
		line = strings.TrimSpace(line)
		if simpleDefine.MatchString(line) {
			continue
		}
		match := localInclude.FindStringSubmatch(line)
		dir, _ := filepath.Split(path)
		if match == nil || !linkInput(h, dir+match[1], seen) {
			return false
		}
	}
	return true
}
