package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFaultsOf(t *testing.T) {
	const source = `package p

const outside = 1 + 2

func f(a, b int, s []int) bool {
	if a < b || a == 7 {
		g()
	}
	x := a - 1
	x = b
	s[0], s[0] = 1, 1
	return true
}

func (t T) m() { x += 0x10 }
`
	faults, err := faultsOf("p.go", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range faults {
		changed := strings.Split(string(f.apply([]byte(source))), "\n")
		got = append(got, f.Change+": "+strings.TrimSpace(changed[f.Line-1]))
	}
	want := []string{
		"condition never holds: if (a < b || a == 7) && false {",
		"|| to &&: if a < b && a == 7 {",
		"< to <=: if a <= b || a == 7 {",
		"== to !=: if a < b || a != 7 {",
		"7 plus 1: if a < b || a == 8 {",
		"statement left out: ",
		"- to +: x := a + 1",
		"1 plus 1: x := a - 2",
		"statement left out: ",
		"statement left out: ",
		"0 plus 1: s[1], s[0] = 1, 1",
		"0 plus 1 (2): s[0], s[1] = 1, 1",
		"1 plus 1: s[0], s[0] = 2, 1",
		"1 plus 1 (2): s[0], s[0] = 1, 2",
		"true to false: return false",
		"statement left out: func (t T) m() {  }",
		"0x10 plus 1: func (t T) m() { x += 17 }",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestKnownFaults(t *testing.T) {
	a := fault{File: "a.go", Function: "f", Change: "1 plus 1", Text: "return 1"}
	b := fault{File: "a.go", Function: "g", Change: "1 plus 1", Text: "return 1"}
	path := filepath.Join(t.TempDir(), "equal.txt")
	read := func(text string) (knownFaults, error) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return readKnown(path)
	}
	known, err := read("# About the file.\n\n# A reason.\n" + b.key() + "\nold.go | f | 1 plus 1 | x\n")
	if err != nil {
		t.Fatal(err)
	}
	faults, stale := known.remove([]fault{a, b})
	if !reflect.DeepEqual(faults, []fault{a}) || !slices.Equal(stale, []string{"old.go | f | 1 plus 1 | x"}) {
		t.Errorf("faults %v, stale %q", faults, stale)
	}
	for _, text := range []string{b.key(), "# About the file.\n\n" + b.key(), "# A reason.\na.go: f\n"} {
		if _, err := read(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	if _, err := readKnown("equal.txt"); err != nil {
		t.Error(err)
	}
}

func TestShuffle(t *testing.T) {
	order := func(seed uint64) (lines []int) {
		faults := make([]fault, 20)
		for i := range faults {
			faults[i].Line = i
		}
		shuffle(faults, seed)
		for _, f := range faults {
			lines = append(lines, f.Line)
		}
		return lines
	}
	if !slices.Equal(order(1), order(1)) {
		t.Error("the same seed gives another order")
	}
	if slices.Equal(order(1), order(2)) {
		t.Error("another seed gives the same order")
	}
}

// module writes a small module with the layout that the stages expect.
func module(t *testing.T, compilerTest string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module example\n\ngo 1.27\n",
		// No test sees Unseen. Strings have no minus, and main without its
		// statement has an unused import: neither compiles.
		"compiler/c.go": "package compiler\n\nfunc Seen() int { return 1 }\n\nfunc Unseen() int { return 1 }\n\n" +
			"func Built() int { return 1 }\n\nfunc Known() int { return 1 }\n\nfunc Plus(a string) string { return a + a }\n",
		"compiler/c_test.go": compilerTest,
		"compiler/cmd/main.go": "package main\n\nimport \"example/compiler\"\n\n" +
			"func main() { print(compiler.Built()) }\n",
		"interp/i.go": "package interp\n",
		// Like the real tests, this one builds the program itself.
		"tests/t_test.go": "package tests\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc TestBuilt(t *testing.T) {\n" +
			"\tout, err := exec.Command(\"go\", \"run\", \"../compiler/cmd\").CombinedOutput()\n" +
			"\tif err != nil || string(out) != \"1\" {\n\t\tt.Fatal(string(out), err)\n\t}\n}\n",
		"scripts/trials/equal.txt": "# A reason.\ncompiler/c.go | Known | 1 plus 1 | func Known() int { return 1 }\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const seenTest = "package compiler\n\nimport \"testing\"\n\nfunc TestSeen(t *testing.T) {\n\tif Seen() != 1 {\n\t\tt.Fatal()\n\t}\n}\n"

func TestRun(t *testing.T) {
	r, err := run(module(t, seenTest), 1, 5*time.Minute, 0, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, res := range r.Results {
		if res.Noticed != (res.By != "") {
			t.Errorf("%v: noticed %t by %q", res.Fault, res.Noticed, res.By)
		}
		got[res.Fault.Function+" "+res.Fault.Change] = res.By
	}
	want := map[string]string{
		"Seen 1 plus 1":   "./compiler",
		"Unseen 1 plus 1": "",
		"Built 1 plus 1":  "./tests/...",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if r.NoProgram != 2 || r.Places != 5 || len(r.Stale) != 0 || r.CPUSeconds <= 0 {
		t.Errorf("report %+v", r)
	}
	text := r.markdown()
	for _, part := range []string{"2 of 3 noticed (66 %)", "compiler/c.go | Unseen | 1 plus 1 | func Unseen() int { return 1 }\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
	if strings.Contains(text, "| Seen |") {
		t.Errorf("a noticed fault is listed:\n%s", text)
	}
}

func TestRunNeedsPassingTests(t *testing.T) {
	failing := strings.Replace(seenTest, "!= 1", "!= 2", 1)
	if _, err := run(module(t, failing), 1, 5*time.Minute, 0, io.Discard); err == nil || !strings.Contains(err.Error(), "fail without a fault") {
		t.Errorf("error %v", err)
	}
}

func TestRunEndsInTime(t *testing.T) {
	g := &goCommand{ctx: ended(t), root: "."}
	if _, _, err := g.run("version"); err != context.DeadlineExceeded {
		t.Errorf("error %v", err)
	}
}

func ended(t *testing.T) context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	t.Cleanup(cancel)
	return ctx
}
