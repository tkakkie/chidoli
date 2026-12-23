package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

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

func buildEnvironment() []string {
	// Rule 12.9. The Apple tools admitted by the inventory do not read
	// these shell bookkeeping variables. Keep all other entries in order.
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "SHLVL", "OLDPWD":
			return true
		default:
			return false
		}
	})
}

func (tools buildTools) buildKey(o options, c string, start time.Time) (resultKey, bool) {
	if o.noCache || o.sanitize || len(o.links) != 0 || tools.executable == nil {
		return resultKey{}, false
	}
	cc := tools.cc
	cwd, err := os.Getwd()
	if err != nil {
		return resultKey{}, false
	}
	h := sha256.New()
	fmt.Fprintf(h, "Chidoli "+cgen.Version+"/2 %s %q %q %q %t %t %t []",
		tools.target, cc, cwd, buildEnvironment(),
		o.virtualClock, o.record != "", o.replay != "")
	for _, source := range o.sources {
		current, err := os.Stat(source.path)
		if err != nil || source.info == nil || !sameSource(current, source.info) {
			return resultKey{}, false
		}
		fmt.Fprintf(h, " %q %x", source.path, source.sum)
	}
	cutoff := start.Add(-10 * time.Second)
	f := tools.executable
	st, err := f.Stat()
	if err != nil {
		return resultKey{}, false
	}
	ctime := changed(st)
	if !st.ModTime().Before(cutoff) || ctime >= cutoff.UnixNano() {
		return resultKey{}, false
	}
	// Identify this compiler by its file stamp and contents, regardless
	// of the path used to start it. The path is still checked below.
	h.Write(fileStamp(nil, "", st, ctime))
	if !inventory(h, cc, cutoff) {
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
	source, _, err := openRegular(c)
	if err != nil {
		return resultKey{}, false
	}
	defer source.Close()
	// Concurrent builds share the descriptor, never its seek position.
	for _, input := range []io.Reader{io.NewSectionReader(f, 0, st.Size()), source} {
		digest := sha256.New()
		if _, err := io.Copy(digest, input); err != nil {
			return resultKey{}, false
		}
		h.Write(digest.Sum(nil))
	}
	current, err := os.Stat(f.Name())
	if err != nil || !os.SameFile(st, current) || current.Size() != st.Size() ||
		!current.ModTime().Equal(st.ModTime()) || changed(current) != ctime {
		return resultKey{}, false
	}
	return resultKey(h.Sum(nil)), true
}
