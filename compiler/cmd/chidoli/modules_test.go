package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
)

func writeModules(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(dir, name+".chi"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir + "/main.chi"
}

func TestModuleLoadingOrderAndIdentity(t *testing.T) {
	source := "import a\nimport b\n\nfn main() {}\n"
	path := writeModules(t, map[string]string{
		"a": "import c\n\nstruct Row {\n    x: i32\n}\n",
		"b": "import c\n\nstruct Row {\n    x: i32\n}\n",
		"c": "let n = 1\n",
	})
	p, diagnostic, err := loadProgram(path, []byte(source), nil)
	if err != nil || diagnostic != nil {
		t.Fatalf("loading: %v, %v", diagnostic, err)
	}
	var names []string
	for _, m := range p.tree.Modules {
		names = append(names, m.Name)
	}
	if got := strings.Join(names, ","); got != ",a,b,c" {
		t.Fatalf("module order: %s", got)
	}
	if _, diagnostic := check.AnalyzeForTranslation(p.tree); diagnostic != nil {
		t.Fatal(diagnostic.Format(path))
	}
}

func TestModuleLoadErrors(t *testing.T) {
	for _, tc := range []struct {
		name, source   string
		files          map[string]string
		code, location string
	}{
		{"phase order", "import lost\nimport a\nimport b\nfn main() {}\n", map[string]string{
			"a": "import c\n", "b": "let 1\n", "c": ";\n",
		}, "E2001", "/b.chi:1:5"},
		{"case sensitive", "import a\nfn main() {}\n", map[string]string{"A": ""}, "E3008", "/main.chi:1:8"},
		{"cycle", "import a\nimport b\nfn main() {}\n", map[string]string{
			"a": "import b\n", "b": "import a\n",
		}, "E3009", "/a.chi:1:8"},
		{"program bytes", "import a\nfn main() {}\n", map[string]string{
			"a": "//" + strings.Repeat("x", 4<<20-2),
		}, "E9001", "/a.chi:1:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeModules(t, tc.files)
			p, diagnostic, err := loadProgram(path, []byte(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			if diagnostic == nil {
				_, diagnostic = check.AnalyzeForTranslation(p.tree)
			}
			if diagnostic == nil || diagnostic.Code != tc.code || !strings.Contains(diagnostic.Format(path), tc.location) {
				t.Fatalf("wanted %s at %s, got %+v", tc.code, tc.location, diagnostic)
			}
		})
	}
}

func TestModuleNameLimitIncludesAbsentFiles(t *testing.T) {
	var source strings.Builder
	for i := 1; i <= maxModules; i++ {
		fmt.Fprintf(&source, "import m%d\n", i)
	}
	source.WriteString("let 1\n")
	path := writeModules(t, nil)
	_, diagnostic, err := loadProgram(path, []byte(source.String()), nil)
	if err != nil || diagnostic == nil || diagnostic.Code != "E9001" ||
		diagnostic.Line != maxModules || diagnostic.Column != 8 {
		t.Fatalf("limit: %+v, %v", diagnostic, err)
	}
}

func TestModuleDeepChain(t *testing.T) {
	const main = "import m1\nfn main() {}\n"
	files := make(map[string]string)
	for i := 1; i < maxModules-1; i++ {
		files[fmt.Sprintf("m%d", i)] = fmt.Sprintf("import m%d\n", i+1)
	}
	last := fmt.Sprintf("m%d", maxModules-1)
	files[last] = ""
	path := writeModules(t, files)
	p, diagnostic, err := loadProgram(path, []byte(main), nil)
	if err != nil || diagnostic != nil || len(p.files) != maxModules {
		t.Fatalf("deep chain: %d files, %v, %v", len(p.files), diagnostic, err)
	}
	if _, diagnostic := check.AnalyzeForTranslation(p.tree); diagnostic != nil {
		t.Fatal(diagnostic.Format(path))
	}
	lastPath := filepath.Join(filepath.Dir(path), last+".chi")
	if err := os.WriteFile(lastPath, []byte(fmt.Sprintf("import m%d\n", maxModules)), 0600); err != nil {
		t.Fatal(err)
	}
	_, diagnostic, err = loadProgram(path, []byte(main), nil)
	if err != nil || diagnostic == nil || diagnostic.Code != "E9001" ||
		!strings.HasPrefix(diagnostic.Format(path), "error[E9001] "+lastPath+":1:8:") {
		t.Fatalf("longer chain: %+v, %v", diagnostic, err)
	}
}

func TestModuleFileKinds(t *testing.T) {
	const source = "import a\nimport b\nfn main() {}\n"
	t.Run("directory", func(t *testing.T) {
		path := writeModules(t, nil)
		if err := os.Mkdir(filepath.Join(filepath.Dir(path), "a.chi"), 0700); err != nil {
			t.Fatal(err)
		}
		if _, diagnostic, err := loadProgram(path, []byte(source), nil); diagnostic != nil ||
			err == nil || !strings.Contains(err.Error(), "expected a regular file") {
			t.Fatalf("directory: %v, %v", diagnostic, err)
		}
	})
	t.Run("links", func(t *testing.T) {
		path := writeModules(t, map[string]string{"a": "pub let value = 1\n"})
		if err := os.Symlink("a.chi", filepath.Join(filepath.Dir(path), "b.chi")); err != nil {
			if errors.Is(err, os.ErrPermission) {
				t.Skip("symlink creation is unavailable")
			}
			t.Fatal(err)
		}
		p, diagnostic, err := loadProgram(path, []byte(source), nil)
		if err != nil || diagnostic != nil || len(p.files) != 3 || len(p.tree.Decls) != 5 {
			t.Fatalf("two names for one file: %v, %v, %+v", diagnostic, err, p.files)
		}
		if _, diagnostic := check.AnalyzeForTranslation(p.tree); diagnostic != nil {
			t.Fatal(diagnostic.Format(path))
		}
	})
}

func TestModuleImportNamedMain(t *testing.T) {
	const source = "import a\n\nfn main() {\n    a.run()\n}\n"
	dir := filepath.Dir(writeModules(t, map[string]string{
		"a":    "import main\n\npub fn run() {\n    print(main.value)\n}\n",
		"main": "pub let value = 3\n",
	}))
	path := filepath.Join(dir, "app.chi")
	p, diagnostic, err := loadProgram(path, []byte(source), nil)
	if err != nil || diagnostic != nil {
		t.Fatalf("import named main: %v, %v", diagnostic, err)
	}
	if _, diagnostic := check.AnalyzeForTranslation(p.tree); diagnostic != nil {
		t.Fatal(diagnostic.Format(path))
	}
}

func TestModuleScopeAndErrorOrder(t *testing.T) {
	const source = `import a
import b

fn main() {
    let x = a.make(1)
    b.take(x)
}
`
	path := writeModules(t, map[string]string{
		"a": "pub struct Box {\n    n: i64\n}\npub fn make(n: i64) -> Box {\n    return Box{n: n}\n}\n",
		"b": "pub struct Box {\n    n: i64\n}\npub fn take(x: Box) {}\n",
	})
	var stderr, stdout bytes.Buffer
	if code := checkSource(options{source: path}, []byte(source), &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "error[E4001] "+path+":6:12:") || stdout.Len() != 0 {
		t.Fatalf("nominal types: exit %d, %q, %q", code, &stdout, &stderr)
	}

	const bad = `import ghost
import a

fn main() {
    let value: ghost.Box = ghost.make(true)
    print(value)
}
`
	a := filepath.Join(filepath.Dir(path), "a.chi")
	if err := os.WriteFile(a, []byte("struct Hidden {\n    n: i64\n}\npub fn take(x: ref []Hidden) {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	dir := filepath.Dir(path)
	lines := []string{
		"error[E3008] " + path + ":1:8: no file for import ghost",
		"help: " + filepath.Join(dir, "ghost.chi"),
		"error[E3011] " + a + ":4:20: private type in a public declaration",
		"help: Write `pub` before the declaration of the type, or leave it out here.",
		"",
	}
	if code := checkSource(options{source: path}, []byte(bad), &stdout, &stderr); code != 1 ||
		stderr.String() != strings.Join(lines, "\n") || stdout.Len() != 0 {
		t.Fatalf("scope and anchors: exit %d, %q, %q", code, &stdout, &stderr)
	}
}

func TestModuleListAndOutputPaths(t *testing.T) {
	const source = "import a\n\nfn main() {}\n"
	const imported = `pub struct Cell {
    x: i64
}

fn work() {
    let a: [2]i64 = zeroed()
    let b = copy(a)
    let rows: soa [2]Cell = zeroed()
}
`
	main := writeModules(t, map[string]string{"main": source, "a": imported})
	module := filepath.Join(filepath.Dir(main), "a.chi")
	var stderr, stdout bytes.Buffer
	if code := checkSource(options{source: main, layout: true}, []byte(source), &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), module+":7:13: copy of 16 bytes\n") ||
		!strings.Contains(stdout.String(), module+":8:15: soa [2]a.Cell:") {
		t.Fatalf("check: exit %d, %q, %q", code, &stdout, &stderr)
	}
	if err := os.WriteFile(main, []byte(source+"\nlet bad: Missing = 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"build", main, "-o", module},
		{"build", main, "-o", filepath.Join(filepath.Dir(main), "out"), "--emit-c", module},
		{"run", main, "--record", module},
	} {
		stderr.Reset()
		if code := run(args, &stderr); code != 2 || !strings.Contains(stderr.String(), "distinct") {
			t.Fatalf("%v: exit %d, %s", args, code, &stderr)
		}
		if got, err := os.ReadFile(module); err != nil || string(got) != imported {
			t.Fatalf("module changed: %q, %v", got, err)
		}
	}
	lost := writeModules(t, map[string]string{"main": "import absent\nfn main() {}\n"})
	stderr.Reset()
	if code := run([]string{"fmt", lost}, &stderr); code != 0 {
		t.Fatalf("format with no imported file: exit %d, %s", code, &stderr)
	}
	if got, err := os.ReadFile(lost); err != nil || string(got) != "import absent\n\nfn main() {}\n" {
		t.Fatalf("formatted: %q, %v", got, err)
	}
}

func TestModuleCNamesStopsAndReplay(t *testing.T) {
	const source = `import a
import b

fn main() {
    print(a.identity(a.value))
    print(b.identity(b.value))
    a.stop_here()
}
`
	const a = `pub let value = 3
pub extern "abs" fn absolute(x: i32) -> i32
pub fn identity[T](x: T) -> T {
    return copy(x)
}
pub fn stop_here() {
    print(absolute(-4))
    assert(false)
}
`
	const b = `pub let value = 5
extern "abs" fn absolute(n: i32) -> i32
pub fn identity[T](x: T) -> T {
    return copy(x)
}
`
	path := writeModules(t, map[string]string{"main": source, "a": a, "b": b})
	var c bytes.Buffer
	_, diagnostic, err := sourceToC(options{source: path}, []byte(source), func() (io.Writer, error) { return &c, nil })
	if err != nil || diagnostic != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	for _, name := range []string{"chdu_a__value", "chdu_b__value", "chdu_a__identity", "chdu_b__identity"} {
		if !strings.Contains(c.String(), name) {
			t.Errorf("C missing %s", name)
		}
	}
	if strings.Count(c.String(), "extern int32_t chdx_abs(") != 1 {
		t.Fatal("C must declare the external symbol once")
	}
	bin := testCLI(t)
	record := filepath.Join(filepath.Dir(path), "run.rec")
	module := filepath.Join(filepath.Dir(path), "a.chi")
	for _, mode := range []string{"--record", "--replay"} {
		cmd := testCommand(t, bin, "run", path, mode, record, "--no-cache")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 101 ||
			stdout.String() != "3\n5\n4\n" || !strings.HasPrefix(stderr.String(), "stop[R0301] "+module+":8:5:") {
			t.Fatalf("%s: %v, stdout %q, stderr %q", mode, err, &stdout, &stderr)
		}
	}
	raw, err := os.ReadFile(record)
	sums := fmt.Sprintf("%x\n%x a\n%x b\n", sha256.Sum256([]byte(source)), sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b)))
	want := fmt.Sprintf("chidoli-record v0.0.6\nprogram %x\ncall abs -4 = 4\n", sha256.Sum256([]byte(sums)))
	if err != nil || string(raw) != want {
		t.Fatalf("record: %q, %v, want %q", raw, err, want)
	}
	changed := strings.Replace(a, "absolute(-4)", "absolute(-9)", 1)
	if err := os.WriteFile(module, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := testCommand(t, bin, "run", path, "--replay", record, "--no-cache")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	checkExit(t, cmd.Run(), 101)
	if stdout.String() != "3\n5\n" || stderr.String() != "stop[R0601] "+module+":7:11: program is not the one that was recorded\n" {
		t.Fatalf("replay of edited module: stdout %q, stderr %q", &stdout, &stderr)
	}
}
