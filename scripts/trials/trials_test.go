package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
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

// A change anywhere in a function makes its faults others, one outside does not.
func TestKeys(t *testing.T) {
	keys := func(source string) (keys []string) {
		faults, err := faultsOf("p.go", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range faults {
			keys = append(keys, f.key())
		}
		return keys
	}
	const source = "package p\n\nfunc f(a int) bool {\n\treturn a > 1 ||\n\t\ta < -1\n}\n"
	before := keys(source)
	if after := keys(strings.Replace(source, "\n\nfunc", "\n\nvar x = 1\n\nfunc", 1)); !slices.Equal(before, after) {
		t.Errorf("before %q, after %q", before, after)
	}
	for i, key := range keys(strings.Replace(source, "< -1", "< -2", 1)) {
		if slices.Contains(before, key) {
			t.Errorf("fault %d is still %q", i, key)
		}
	}
	if slices.Sort(before); len(slices.Compact(before)) != 5 {
		t.Errorf("keys %q", before)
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

// passing is a test of ./tests that notices nothing.
const passing = "package tests\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n"

// module writes a small module with the layout that the stages expect.
func module(t *testing.T, change map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "a checkout")
	files := map[string]string{
		"go.mod": "module example\n\ngo 1.27\n",
		// No test sees Unseen. Strings have no minus, and main without its
		// statement has an unused import: neither compiles.
		"compiler/c.go": "package compiler\n\nfunc Seen() int { return 1 }\n\nfunc Unseen() int { return 1 }\n\n" +
			"func Built() int { return 1 }\n\nfunc Known() int { return 1 }\n\nfunc Sibling() int { return 1 }\n\n" +
			"func Plus() string { return \"too many open files\" + \"a\" }\n",
		"compiler/c_test.go":       "package compiler\n\nimport \"testing\"\n\nfunc TestSeen(t *testing.T) {\n\tif Seen() != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
		"compiler/c_other.go":      "//go:build never\n\npackage compiler\n\nfunc Never() int { return 1 }\n",
		"compiler/cmd/main.go":     "package main\n\nimport \"example/compiler\"\n\nfunc main() { print(compiler.Built()) }\n",
		"compiler/sib/s.go":        "package sib\n",
		"compiler/sib/s_test.go":   "package sib\n\nimport (\n\t\"example/compiler\"\n\t\"testing\"\n)\n\nfunc TestSibling(t *testing.T) {\n\tif compiler.Sibling() != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
		"interp/i.go":              "package interp\n\nfunc Typed() any { return [1]int{} }\n",
		"interp/i_test.go":         "package interp\n\nimport \"testing\"\n\nfunc TestTyped(t *testing.T) { _ = Typed().([1]int) }\n",
		"tests/t.go":               "package tests\n",
		"scripts/trials/equal.txt": "",
		// Like the real tests, this one builds the program itself.
		"tests/t_test.go": "package tests\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc TestBuilt(t *testing.T) {\n" +
			"\tout, err := exec.Command(\"go\", \"run\", \"../compiler/cmd\").CombinedOutput()\n" +
			"\tif err != nil || string(out) != \"1\" {\n\t\tt.Fatal(string(out), err)\n\t}\n}\n",
	}
	known, err := faultsOf("compiler/c.go", []byte(files["compiler/c.go"]))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range known {
		if strings.HasPrefix(f.Function, "Known@") {
			files["scripts/trials/equal.txt"] += "# A reason.\n" + f.key() + "\n"
		}
	}
	for name, text := range change {
		files[name] = text
	}
	for name, text := range files {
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

func trial(root string, o options) (r *report, saved int) {
	if o.limit == 0 {
		o.limit = 5 * time.Minute
	}
	o.log, o.save = io.Discard, func(*report) error { saved++; return nil }
	return run(root, o), saved
}

func TestRun(t *testing.T) {
	// Inherited flags must not hide a failure.
	t.Setenv("GOFLAGS", "-run=TestOther")
	root := module(t, nil)
	// Neither must a workspace around the checkout change what is tried.
	for name, text := range map[string]string{"../go.work": "go 1.27\n\nuse (\n\t\"./a checkout\"\n\t./other\n)\n", "../other/go.mod": "module other\n\ngo 1.27\n"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, saved := trial(root, options{seed: 1})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	got := make(map[string]string)
	for _, res := range r.Results {
		if res.Noticed != (res.By != "") {
			t.Errorf("%v: noticed %t by %q", res.Fault, res.Noticed, res.By)
		}
		name, _, _ := strings.Cut(res.Fault.Function, "@")
		got[name] = res.By
	}
	want := map[string]string{
		"Seen":    "example/compiler TestSeen",
		"Unseen":  "",
		"Built":   "example/tests TestBuilt",
		"Sibling": "example/compiler/sib TestSibling",
		"Typed":   "example/interp TestTyped",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if r.NoProgram != 2 || r.Places != 7 || len(r.Stale) != 0 || r.CPUSeconds <= 0 || r.Seconds <= 0 || saved != 8 {
		t.Errorf("%d saved, report %+v", saved, r)
	}
	text := r.markdown()
	for _, part := range []string{"4 of 5 noticed (80 %)", "compiler/c.go | Unseen@", "# line 5\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
	if strings.Contains(text, "| Seen@") || strings.Contains(text, "failed") {
		t.Errorf("wrong report:\n%s", text)
	}
}

func TestRunCountAndSeed(t *testing.T) {
	quiet := map[string]string{"tests/t_test.go": passing, "compiler/sib/s_test.go": "package sib\n"}
	root := module(t, quiet)
	first := make(map[string]bool)
	for seed := range uint64(6) {
		r, _ := trial(root, options{seed: seed, count: 1})
		if r.Error != "" || len(r.Results) != 1 || r.Seed != seed {
			t.Fatalf("seed %d: report %+v", seed, r)
		}
		first[r.Results[0].Fault.key()] = true
	}
	if len(first) < 2 {
		t.Error("every seed tries the same fault first")
	}
}

func TestRunErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		change map[string]string
		want   string
	}{
		"a failing test":          {map[string]string{"interp/i_test.go": "package interp\n\nimport \"testing\"\n\nfunc TestNo(t *testing.T) { t.Fatal(\"why\") }\n"}, "why"},
		"a broken test":           {map[string]string{"interp/i_test.go": "package interp\n\nvar x int = nil\n"}, "tests without a fault"},
		"a broken build":          {map[string]string{"tests/t.go": "package tests\n\nvar x int = nil\n"}, "build without a fault"},
		"no module":               {map[string]string{"go.mod": "what\n"}, "go list"},
		"no test":                 {map[string]string{"interp/i_test.go": "//go:build never\n\npackage interp\n"}, "no test of interp"},
		"no test of the compiler": {map[string]string{"compiler/c_test.go": "package compiler\n", "compiler/sib/s_test.go": "package sib\n"}, "no test of compiler"},
		"only a test of another directory with the name": {map[string]string{"interp/i_test.go": "package interp\n", "compiler/interp/i_test.go": strings.Replace(passing, "tests", "interp", 1)}, "no test of interp"},
		"only a skipped test":                            {map[string]string{"tests/t_test.go": "package tests\n\nimport \"testing\"\n\nfunc TestSkipped(t *testing.T) { t.Skip() }\n"}, "no test of tests"},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := trial(module(t, tc.change), options{seed: 1})
			if !strings.Contains(r.Error, tc.want) || len(r.Results) != 0 || r.Seconds <= 0 {
				t.Errorf("no %q in %+v", tc.want, r)
			}
			if text := r.markdown(); !strings.Contains(text, "The run failed") || !strings.Contains(text, tc.want) {
				t.Errorf("wrong report:\n%s", text)
			}
		})
	}
}

// A run whose time is over before the first fault was tried says nothing.
func TestNothingTried(t *testing.T) {
	root := module(t, nil)
	all, err := findFaults(root, []string{"compiler/c.go", "interp/i.go"})
	if err != nil {
		t.Fatal(err)
	}
	// Only two faults that do not compile are left, one here and one in main.
	known := ""
	for _, f := range all {
		if !strings.HasPrefix(f.Function, "Plus@") {
			known += "# A reason.\n" + f.key() + "\n"
		}
	}
	if err := os.WriteFile(filepath.Join(root, "scripts/trials/equal.txt"), []byte(known), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, _ := trial(root, options{seed: 1}); !strings.Contains(r.Error, "no fault was tried") || r.NoProgram != 2 {
		t.Errorf("report %+v", r)
	}
	g := &goCommand{ctx: context.Background(), root: root}
	r := &report{}
	save := func(*report) error {
		// After the first of the two, every command finds the time over.
		over, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
		cancel()
		g.ctx = over
		return nil
	}
	err = try(r, g, options{seed: 1, save: save, log: io.Discard}, func() {})
	if err == nil || !strings.Contains(err.Error(), "no fault was tried") || r.NoProgram != 1 {
		t.Errorf("error %v, report %+v", err, r)
	}
}

// The output of a test is read while it runs, and only its end is kept.
func TestEvents(t *testing.T) {
	crash := "no event\n" +
		`{"Action":"output","Package":"p","Output":"pan"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"a line that never ends "}` + "\n" +
		`{"Action":"output","Package":"p","Output":"ic: over\n"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"panic: in its middle\n"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"SIG` + strings.Repeat("A", 80) + `"}` + "\n" +
		`{"Action":"output","Package":"q","Output":": ordinary\n"}` + "\n" +
		`{"Action":"fail","Package":"q"}` + "\n" +
		`{"Action":"fail","Package":"p"}` + "\n"
	again := strings.Repeat(`{"Action":"output","Package":"p","Test":"TestA","Output":"again and again\n"}`+"\n", 100_000)
	for size, stream := range map[int]string{7: crash, 1000: again + crash} {
		e := newEvents()
		for part := range slices.Chunk([]byte(stream), size) {
			if written, err := e.Write(part); written != len(part) || err != nil {
				t.Fatal(written, err)
			}
		}
		if e.first != "p" || !strings.HasSuffix(string(e.output), ": ordinary\n") || len(e.output) > 17*most || cap(e.output) > 40*most {
			t.Errorf("parts of %d: first %q, %d bytes of %d kept", size, e.first, len(e.output), cap(e.output))
		}
	}
}

// A tool that fails is told apart from source that does not compile.
func TestBuildFailures(t *testing.T) {
	const located = "# example/compiler\ncompiler/c.go:3:5: undefined: x\n"
	const tool = "# example/interp\n/usr/lib/go/pkg/tool/linux_amd64/link: input/output error\n"
	for text, want := range map[string]bool{
		located: true,
		"# example/compiler\n./a checkout/c.go:3: undefined: x\n":                true,
		"# example/compiler\noriginal.chi:22: \"too many open files\" - \"a\"\n": true,
		"compiler/c.go:3:5: package x is not in std\n":                           true,
		"# example/compiler\nopen /tmp/b001/x.a: too many open files\n":          false,
		tool:           false,
		located + tool: false,
		tool + located: false,
		"":             false,
		"# example/compiler\ncompiler/c.go:2:8: could not import fmt (open /missing/archive.a: no such file or directory)\n": false,
	} {
		if got := onlyInSource(text); got != want {
			t.Errorf("%q: %t", text, got)
		}
	}
	// Without its C compiler, the go command fails and names no line.
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("CC", filepath.Join(t.TempDir(), "none"))
	const c = "package interp\n\nimport \"C\"\n"
	g := &goCommand{ctx: context.Background(), root: module(t, map[string]string{"interp/c.go": c})}
	if outcome, detail, err := g.build(); err == nil {
		t.Errorf("build: %v, %q", outcome, detail)
	}
	// A package beside it that does not compile must not hide that.
	const wrong = "package compiler\n\nvar x int = nil\n"
	for _, change := range []map[string]string{{"interp/c.go": c}, {"interp/c.go": c, "compiler/c_test.go": wrong}} {
		g.root = module(t, change)
		if outcome, detail, err := g.test(packages); err == nil {
			t.Errorf("test: %v, %q", outcome, detail)
		}
	}
}

// What was tried before the time is over stays in the report.
func TestTimeOver(t *testing.T) {
	g := &goCommand{root: module(t, nil)}
	var cancel context.CancelFunc
	g.ctx, cancel = context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r := &report{}
	save := func(r *report) error {
		if len(r.Results) == 2 {
			// From here on every command finds the time over.
			g.ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
		}
		return nil
	}
	if err := try(r, g, options{seed: 1, save: save, log: io.Discard}, func() {}); err != nil || len(r.Results) != 2 {
		t.Errorf("error %v, report %+v", err, r)
	}
	path := filepath.Join(t.TempDir(), "r.json")
	if err := r.write(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var read report
	if err := json.Unmarshal(data, &read); err != nil || len(read.Results) != 2 || read.Results[0].Fault.key() != r.Results[0].Fault.key() {
		t.Errorf("error %v, read %+v", err, read)
	}
}

// What a test starts in a process group of its own ends too, whether the time
// is over, the test fails or it passes.
func TestLeftOver(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("looks in /proc")
	}
	for name, end := range map[string]string{"time over": "time.Sleep(time.Minute)", "failure": "t.Fatal()", "success": ""} {
		t.Run(name, func(t *testing.T) {
			pid := filepath.Join(t.TempDir(), "pid")
			root := module(t, map[string]string{"interp/i_test.go": "package interp\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"strconv\"\n\t\"syscall\"\n\t\"testing\"\n\t\"time\"\n)\n\n" +
				"var _ = time.Minute\n\nfunc TestStart(t *testing.T) {\n\tc := exec.Command(\"sleep\", \"300\")\n\tc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}\n" +
				"\tif err := c.Start(); err != nil {\n\t\tt.Fatal(err)\n\t}\n" +
				"\t_ = os.WriteFile(" + strconv.Quote(pid) + ", []byte(strconv.Itoa(c.Process.Pid)), 0o600)\n\t" + end + "\n}\n"})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan int, 1)
			go func() {
				for range 6000 {
					data, _ := os.ReadFile(pid)
					if n, err := strconv.Atoi(string(data)); err == nil {
						started <- n
						if name == "time over" {
							cancel()
						}
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				started <- 0
				cancel()
			}()
			g := &goCommand{ctx: ctx, root: root}
			outcome, _, err := g.test([]string{"./interp/..."})
			if name == "time over" && err == nil || name == "failure" && (err != nil || outcome != failed) || name == "success" && (err != nil || outcome != passed) {
				t.Errorf("outcome %v, error %v", outcome, err)
			}
			n := <-started
			if n == 0 {
				t.Fatal("the test started nothing")
			}
			for range 200 {
				state, err := os.ReadFile("/proc/" + strconv.Itoa(n) + "/stat")
				if err != nil || strings.Contains(string(state), ") Z ") {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Error("the process is still running")
		})
	}
}

// Only a failed test or a crash of the test program notices a fault.
func TestOutcomes(t *testing.T) {
	const head = "package interp\n\nimport (\n\t\"os\"\n\t\"syscall\"\n\t\"testing\"\n)\n\nvar _, _ = os.Exit, syscall.Kill\n\n"
	for name, tc := range map[string]struct {
		test string
		want outcome
		err  string
	}{
		"passes":         {"func TestA(t *testing.T) {}\n", passed, ""},
		"fails":          {"func TestA(t *testing.T) { t.Fatal() }\n", failed, ""},
		"panics":         {"func TestA(t *testing.T) { panic(1) }\n", failed, ""},
		"panics outside": {"func init() { panic(1) }\n\nfunc TestA(t *testing.T) {}\n", failed, ""},
		"is no program":  {"func TestA(t *testing.T) { nothing() }\n", notBuilt, ""},
		"is ended":       {"func TestMain(m *testing.M) { _ = syscall.Kill(os.Getpid(), syscall.SIGKILL) }\n\nfunc TestA(t *testing.T) {}\n", passed, "no test"},
	} {
		t.Run(name, func(t *testing.T) {
			root := module(t, map[string]string{"interp/i_test.go": head + tc.test})
			g := &goCommand{ctx: context.Background(), root: root}
			if outcome, detail, err := g.build(); outcome != passed || err != nil {
				t.Fatalf("build: %v, %q, %v", outcome, detail, err)
			}
			got, detail, err := g.test([]string{"./interp/..."})
			if got != tc.want || (err != nil) != (tc.err != "") || err != nil && !strings.Contains(err.Error(), tc.err) {
				t.Errorf("outcome %v, %q, error %v", got, detail, err)
			}
		})
	}
}

// The report before survives a write that fails, and the run says so.
func TestSaveFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "r.json")
	if err := (&report{Seed: 1}).write(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".new", 0o700); err != nil {
		t.Fatal(err)
	}
	r := run(module(t, map[string]string{"tests/t_test.go": passing}), options{seed: 1, limit: 5 * time.Minute, log: io.Discard, save: func(r *report) error { return r.write(path) }})
	if r.Error == "" || len(r.Results)+r.NoProgram != 1 {
		t.Errorf("report %+v", r)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"seed": 1`) {
		t.Errorf("error %v, the report before is now %q", err, data)
	}
}
