package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Rule 11.8. Ask the C compiler to emit unused helpers too, so adding a
// helper in an exercised runtime section tests symbol discovery immediately.
func TestStackRuntimeSymbols(t *testing.T) {
	const source = `resource File

extern "peek" fn peek(file: ref File) -> i64

fn containers(p: ref Pool[i64], a: ref Pool[[2]i64], m: ref Map[i64, i64]) {}

fn main() {}
`
	dir := t.TempDir()
	cc := compilerName()
	family, _, err := interrupts(nil).cCompilerFamily(cc, dir)
	if err != nil {
		t.Fatal(err)
	}
	force := "-femit-all-decls"
	if family == gccCompiler {
		force = "-fkeep-static-functions"
	}
	for _, mode := range []string{"ordinary", "record", "replay"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "program.c")
			opts := options{source: "symbols.chi"}
			if mode == "record" {
				opts.record = "trace"
			} else if mode == "replay" {
				opts.replay = "trace"
			}
			tree, diagnostic, err := (&programLoader{hashRecord: true}).loadProgram(opts.source, []byte(source), nil)
			if diagnostic != nil || err != nil {
				t.Fatalf("load: %v, %v", diagnostic, err)
			}
			var c bytes.Buffer
			frames, diagnostic, err := translateSource(opts, tree, func() (io.Writer, error) { return &c, nil })
			if diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			testFile(t, path, c.String(), 0600)
			args := append(cCompilerFlags(false, family, runtime.GOARCH),
				"-O0", force, "-c", path, "-o", filepath.Join(dir, "program.o"))
			if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("compile: %v: %s", err, out)
			}
			data, err := os.ReadFile(filepath.Join(dir, "program.su"))
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for line := range strings.Lines(string(data)) {
				// SDK inline definitions can also be emitted by the test flag.
				if !strings.HasPrefix(line, path+":") && !strings.HasPrefix(line, "<chidoli runtime>:") &&
					!strings.HasPrefix(line, opts.source+":") {
					continue
				}
				field, _, _ := strings.Cut(line, "\t")
				symbol := field[strings.LastIndexByte(field, ':')+1:]
				if frames.Runtime[symbol] {
					seen++
				} else if _, ok := frames.Costs[symbol]; !ok {
					t.Errorf("unregistered runtime symbol in %q", line)
				}
			}
			if seen < 10 {
				t.Fatalf("only %d runtime reports exercised", seen)
			}
		})
	}
}
