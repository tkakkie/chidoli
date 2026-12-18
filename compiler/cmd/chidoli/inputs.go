package main

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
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

var inventory = appleToolchain

// Pin the image before reading the source. A concurrent install can replace
// the path while this process is still generating C.
var processStart = time.Now()
var runningCompiler = func() *os.File {
	path, err := os.Executable()
	if err != nil {
		return nil
	}
	f, _, _ := openRegular(path)
	return f
}()

type buildTools struct {
	cc         string
	executable *os.File
	target     string
}

type buildInputs struct {
	key resultKey
	// Path components detect changes during this build. Directory metadata
	// can also change between builds without affecting any input contents.
	paths [sha256.Size]byte
}

func (tools buildTools) buildKey(o options, c string, start time.Time) (buildInputs, bool) {
	if o.noCache || o.sanitize || tools.executable == nil {
		return buildInputs{}, false
	}
	cc := tools.cc
	cwd, err := os.Getwd()
	if err != nil {
		return buildInputs{}, false
	}
	h := sha256.New()
	fmt.Fprintf(h, "Chidoli v0.0.3/2 %s %q %q %q %t %t %t %q",
		tools.target, cc, cwd, os.Environ(),
		o.virtualClock, o.record != "", o.replay != "", o.links)
	cutoff := start.Add(-10 * time.Second)
	f := tools.executable
	st, err := f.Stat()
	if err != nil {
		return buildInputs{}, false
	}
	ctime := changed(st)
	if !st.ModTime().Before(cutoff) || ctime >= cutoff.UnixNano() {
		return buildInputs{}, false
	}
	h.Write(fileStamp(nil, f.Name(), st, ctime))
	if !inventory(h, cc, cutoff) {
		return buildInputs{}, false
	}
	// The linker creates an executable subject to the process umask.
	// Observe it without changing the process-wide mask.
	probe, err := os.OpenFile(filepath.Join(filepath.Dir(c), "mode"), os.O_CREATE|os.O_EXCL, 0777)
	if err != nil {
		return buildInputs{}, false
	}
	mode, err := probe.Stat()
	if probe.Close() != nil || os.Remove(probe.Name()) != nil || err != nil {
		return buildInputs{}, false
	}
	fmt.Fprintf(h, " %o ", mode.Mode().Perm())
	source, _, err := openRegular(c)
	if err != nil {
		return buildInputs{}, false
	}
	defer source.Close()
	// Concurrent builds share the descriptor, never its seek position.
	for _, input := range []io.Reader{io.NewSectionReader(f, 0, st.Size()), source} {
		digest := sha256.New()
		if _, err := io.Copy(digest, input); err != nil {
			return buildInputs{}, false
		}
		h.Write(digest.Sum(nil))
	}
	seen := map[string]bool{}
	paths := sha256.New()
	for _, path := range o.links {
		if filepath.Ext(path) != ".c" || !linkInput(h, paths, path, seen) {
			return buildInputs{}, false
		}
	}
	current, err := os.Stat(f.Name())
	if err != nil || !os.SameFile(st, current) || current.Size() != st.Size() ||
		!current.ModTime().Equal(st.ModTime()) || changed(current) != ctime {
		return buildInputs{}, false
	}
	return buildInputs{key: resultKey(h.Sum(nil)), paths: [sha256.Size]byte(paths.Sum(nil))}, true
}

// Accept only ordinary C with local literal includes and simple defines.
// Reject token pasting, line splicing, trigraphs, implicit file reads and
// volatile predefined macros, including in transitive headers.
var localInclude = regexp.MustCompile(`^#\s*include\s*"([a-zA-Z0-9_.-]+)"\s*$`)
var simpleDefine = regexp.MustCompile(`^#\s*define\s+[a-zA-Z_][a-zA-Z_0-9]*\s+[0-9]+\s*$`)

func linkInput(h, paths hash.Hash, path string, seen map[string]bool) bool {
	if seen[path] {
		return true
	}
	if len(seen) >= 128 {
		return false
	}
	seen[path] = true
	_, err := resolvePathComponents(path, false, func(name string, info os.FileInfo) {
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			paths.Write(fileStamp(nil, name, info, changed(info)))
		}
	})
	if err != nil {
		return false
	}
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
		if match == nil || !linkInput(h, paths, dir+match[1], seen) {
			return false
		}
	}
	return true
}
