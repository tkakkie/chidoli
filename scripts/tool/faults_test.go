package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const faultySource = `package p

import "errors"

type t struct{ n int }

func limit(n int) (bool, error) {
	if n < 0 || n > 9 {
		return false, errors.New("out of range")
	}
	x := 0
	x = 1
	x++
	defer func() {}()
	for i := 0; i <= n; i++ {
		println(i)
	}
	switch n {
	case 1:
		x += 2
	}
	select {
	default:
		x--
	}
	return n >= 5 && x == 1, nil
}

func one() error { return errors.New("one") }

func pass() (int, error) { return two() }

func two() (int, error) { return 2, one() }

func named() (a, b int, err error) {
	f := func() int { return limitless() }
	return f(), 1, err
}

func limitless() int { return 1 }

func own() *t { return &t{} }

func from(c chan error, m t) error {
	if m.n == 1 {
		return <-c
	}
	if m.n == 2 {
		return errors.New(c.String())
	}
	return m.New("x")
}

func wrap(m t) (int, error) { return 0, fmt.Errorf("x%d"+"y", m.n) }
`

func TestFindFaults(t *testing.T) {
	all, err := findFaults("p.go", []byte(faultySource), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range all {
		if string(faultySource[x.from:x.to]) != x.old {
			t.Errorf("%s: %q is not at its place", x, x.old)
		}
		got = append(got, strings.TrimPrefix(x.String(), "p.go:"))
	}
	want := []string{
		"8: condition turned round: n < 0 || n > 9 -> !(n < 0 || n > 9)",
		"8: part of a condition left out: n < 0 || -> nothing",
		"8: limit moved by one: < -> <=",
		"8: part of a condition left out: || n > 9 -> nothing",
		"8: limit moved by one: > -> >=",
		`9: error left out: errors.New("out of range") -> nil`,
		"12: statement left out: x = 1 -> nothing",
		"13: statement left out: x++ -> nothing",
		"14: statement left out: defer func() {}() -> nothing",
		"15: limit moved by one: <= -> <",
		"16: statement left out: println(i) -> nothing",
		"20: statement left out: x += 2 -> nothing",
		"24: statement left out: x-- -> nothing",
		"26: part of a condition left out: n >= 5 && -> nothing",
		"26: limit moved by one: >= -> >",
		"26: part of a condition left out: && x == 1 -> nothing",
		`29: error left out: errors.New("one") -> nil`,
		"37: error left out: err -> nil",
		"45: condition turned round: m.n == 1 -> !(m.n == 1)",
		"48: condition turned round: m.n == 2 -> !(m.n == 2)",
		`54: error left out: fmt.Errorf("x%d"+"y", m.n) -> nil`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	some, err := findFaults("p.go", []byte(faultySource), [][2]int{{12, 13}, {29, 29}})
	if err != nil || len(some) != 3 || some[0].line != 12 || some[1].line != 13 || some[2].line != 29 {
		t.Errorf("in some lines: %v, %v", some, err)
	}
	moved, err := findFaults("p.go", []byte("package p\n\n//line other.go:100\nfunc f() { g() }\n"), [][2]int{{4, 4}})
	if err != nil || len(moved) != 1 || moved[0].line != 4 {
		t.Errorf("after a line directive: %v, %v", moved, err)
	}
	if _, err := findFaults("p.go", []byte("package"), nil); err == nil {
		t.Error("a file that cannot be read as Go has no error")
	}
}

func TestLineRanges(t *testing.T) {
	for _, c := range []struct {
		arg, name string
		lines     [][2]int
	}{
		{"a/b.go", "a/b.go", nil},
		{"./b.go:3", "b.go", [][2]int{{3, 3}}},
		{"b.go:3-5,9", "b.go", [][2]int{{3, 5}, {9, 9}}},
	} {
		name, lines, err := lineRanges(c.arg)
		if err != nil || name != c.name || !slices.Equal(lines, c.lines) {
			t.Errorf("%q: %q, %v, %v", c.arg, name, lines, err)
		}
	}
	for _, arg := range []string{"", "b", "b_test.go", "../b.go", "/b.go", "b.go:", "b.go:0", "b.go:5-3", "b.go:x", "b.go:1,", "b.go:-1"} {
		if name, lines, err := lineRanges(arg); err == nil {
			t.Errorf("%q: %q, %v", arg, name, lines)
		}
	}
}

// faultyRepository makes a repository with a package p, goes there and
// returns its directory.
func faultyRepository(t *testing.T, source, test string) string {
	dir := t.TempDir()
	t.Chdir(dir)
	for name, text := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "p/p.go": source, "p/p_test.go": test,
		"p/data": "here", ".gitignore": "secret\n", "secret": "x",
	} {
		os.MkdirAll(filepath.Dir(name), 0o755)
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("data", "p/link"); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

const (
	tried = `package p

var log []string

func check(n int) string {
	if n > 3 {
		return "big"
	}
	log = append(log, "small")
	return "small"
}

func spin(n int) {
	for i := 0; i < n; {
		i++
	}
}

func crash(s []int) int {
	if len(s) == 0 {
		return 0
	}
	return s[0]
}
`
	triedTest = `package p

import (
	"os"
	"testing"
)

func TestData(t *testing.T) {
	if _, err := os.Stat("data"); err != nil {
		t.Error(err)
	}
	if to, err := os.Readlink("link"); err != nil || to != "data" {
		t.Error(to, err)
	}
	if _, err := os.Stat("../secret"); err == nil {
		t.Error("an ignored file is copied")
	}
}

func TestCheck(t *testing.T) {
	if got := check(4); got != "big" {
		t.Errorf("check(4) = %q", got)
	}
	if got := check(3); got != "small" {
		t.Errorf("check(3) = %q", got)
	}
}

func TestSpin(t *testing.T)  { spin(2) }
func TestCrash(t *testing.T) { crash(nil) }
`
)

func runFaults(t *testing.T, args ...string) (int, string, error) {
	t.Helper()
	var out strings.Builder
	status, err := faults(args, &out)
	return status, out.String(), err
}

func TestFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a package for each fault")
	}
	dir := faultyRepository(t, tried, triedTest)
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	status, out, err := runFaults(t, "-seconds", "3", "-jobs", "3", "p", "p/p.go")
	if status != 0 || err != nil {
		t.Fatalf("%d, %v\n%s", status, err, out)
	}
	for _, want := range []string{
		"noticed   p/p.go:6: condition turned round: n > 3 -> !(n > 3)\n          TestCheck: p_test.go:22: check(4) = \"small\"\n",
		"noticed   p/p.go:6: limit moved by one: > -> >=\n          TestCheck: p_test.go:25: check(3) = \"big\"\n",
		"unnoticed p/p.go:9: statement left out: log = append(log, \"small\") -> nothing\n",
		"unnoticed p/p.go:14: limit moved by one: < -> <=\n",
		"unclear   p/p.go:15: statement left out: i++ -> nothing\n          the tests reached the time limit\n",
		"unclear   p/p.go:20: condition turned round: len(s) == 0 -> !(len(s) == 0)\n          crash: panic: runtime error: index out of range [0] with length 0",
		"6 faults: 2 noticed, 2 unnoticed, 0 not built, 2 unclear; ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if src, err := os.ReadFile(filepath.Join(dir, "p/p.go")); err != nil || string(src) != tried {
		t.Errorf("the file is changed: %v", err)
	}
	if left, err := os.ReadDir(scratch); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
	// Only the tests that match count, and only the lines given.
	status, out, err = runFaults(t, "-run", "TestData", "p", "p/p.go:6")
	if status != 0 || err != nil || !strings.Contains(out, "2 faults: 0 noticed, 2 unnoticed, 0 not built, 0 unclear") {
		t.Errorf("other tests: %d, %v\n%s", status, err, out)
	}
	status, out, err = runFaults(t, "-list", "p", "p/p.go:9")
	if status != 0 || err != nil || out != "p/p.go:9: statement left out: log = append(log, \"small\") -> nothing\n" {
		t.Errorf("-list: %d, %v\n%s", status, err, out)
	}
}

func TestFaultsNotBuilt(t *testing.T) {
	faultyRepository(t, "package p\n\nimport \"os\"\n\nfunc f() { os.Getpid() }\n", "package p\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { f() }\n")
	status, out, err := runFaults(t, "p", "p/p.go")
	if status != 0 || err != nil || !strings.Contains(out, "not built p/p.go:5: statement left out: os.Getpid() -> nothing\n          ./p.go:3:8: \"os\" imported and not used\n1 faults: 0 noticed, 0 unnoticed, 1 not built, 0 unclear; ") {
		t.Errorf("%d, %v\n%s", status, err, out)
	}
}

func TestFaultsRefused(t *testing.T) {
	const good = "package p\n\nfunc f(n int) bool { return n > 1 }\n"
	const header = "package p\n\nimport \"testing\"\n\n"
	for _, c := range []struct {
		name, source, test string
		args               []string
		status             int
		reason             string
	}{
		{"tests that fail already", good, header + "func TestF(t *testing.T) { t.Error(\"no\") }\n", []string{"p", "p/p.go"}, 1, "without a fault: noticed: TestF"},
		{"a package that does not build", good, header + "func TestF(t *testing.T) { g() }\n", []string{"p", "p/p.go"}, 1, "without a fault: not built: ./p_test.go:5:28: undefined: g"},
		{"no test that matches", good, header + "func TestF(t *testing.T) { f(1) }\n", []string{"-run", "Other", "p", "p/p.go"}, 1, "without a fault: unclear: no test that matches ran and passed"},
		{"only a skipped test", good, header + "func TestF(t *testing.T) { t.Skip() }\n", []string{"p", "p/p.go"}, 1, "without a fault: unclear: no test that matches ran and passed"},
		{"a skipped test that prints a pass", good, header + "func TestF(t *testing.T) { println(\"--- PASS: TestF\"); t.Skip() }\n", []string{"p", "p/p.go"}, 1, "without a fault: unclear: no test that matches ran and passed"},
		{"a pattern for subtests", good, header, []string{"-run", "Test[A/B]", "p", "p/p.go"}, 2, "with a slash"},
		{"no place", good, header, []string{"p", "p/p.go:1"}, 1, "no place for a fault"},
		{"a file given twice", good, header, []string{"p", "p/p.go:1", "./p/p.go:3"}, 2, "given twice"},
		{"no such file", good, header, []string{"p", "p/q.go"}, 2, "no such file"},
		{"a package outside", good, header, []string{"../p", "p/p.go"}, 2, "not inside"},
		{"a wrong pattern", good, header, []string{"-run", "(", "p", "p/p.go"}, 2, "missing closing"},
		{"no file", good, header, []string{"p"}, 2, "usage"},
		{"no time", good, header, []string{"-seconds", "0", "p", "p/p.go"}, 2, "usage"},
		{"no jobs", good, header, []string{"-jobs", "0", "p", "p/p.go"}, 2, "usage"},
		{"a file that is not Go", "package", header, []string{"p", "p/p.go"}, 2, "expected"},
		{"an unknown flag", good, header, []string{"-x", "p", "p/p.go"}, 2, "usage"},
	} {
		t.Run(c.name, func(t *testing.T) {
			faultyRepository(t, c.source, c.test)
			status, out, err := runFaults(t, c.args...)
			if status != c.status || err == nil || !strings.Contains(err.Error(), c.reason) || out != "" {
				t.Errorf("%d, %v, want %d and %q\n%s", status, err, c.status, c.reason, out)
			}
		})
	}
}

// What a command started ends with it: at the limit, at the end of the
// context, and when the command ends by itself.
func TestRunLimitedEndsChildren(t *testing.T) {
	const child = "while :; do echo x >> beat; sleep 0.1; done"
	for _, c := range []struct {
		name, command string
		limit         time.Duration
		cancel        bool
		want          error
	}{
		{"limit", "(" + child + ") & wait", time.Second, false, context.DeadlineExceeded},
		{"context", "(" + child + ") & wait", time.Hour, true, context.Canceled},
		{"own end", "(" + child + ") >/dev/null 2>&1 & until [ -s beat ]; do sleep 0.1; done", time.Hour, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.cancel {
				time.AfterFunc(time.Second, cancel)
			}
			if _, err := runLimited(ctx, dir, c.limit, "sh", "-c", c.command); !errors.Is(err, c.want) {
				t.Errorf("%v, want %v", err, c.want)
			}
			size := func() int64 {
				info, err := os.Stat(filepath.Join(dir, "beat"))
				if err != nil {
					t.Fatal(err)
				}
				return info.Size()
			}
			time.Sleep(200 * time.Millisecond)
			before := size()
			time.Sleep(time.Second)
			if after := size(); before == 0 || after != before {
				t.Errorf("the child still writes: %d, then %d bytes", before, after)
			}
		})
	}
}

// Nothing is written outside the copies, whatever links the worktree has,
// and a copy has what git tracks, also if it is ignored.
func TestCopyRepository(t *testing.T) {
	dir := faultyRepository(t, "package p\n", "package p\n")
	outside := t.TempDir()
	must := func(errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(outside, "file"), []byte("outside"), 0o644),
		os.MkdirAll("gone", 0o755), os.WriteFile("gone/file", []byte("tracked"), 0o644),
		os.WriteFile("kept", []byte("deleted"), 0o644))
	if out, err := exec.Command("git", "add", "-f", ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	must(os.Remove("kept"), os.RemoveAll("gone"), os.Symlink("p", "gone"), os.Symlink("p.go", "p/link.go"),
		os.WriteFile("p/file", []byte("other"), 0o644))
	copyTo := func() (string, error) {
		to := t.TempDir()
		root, err := os.OpenRoot(to)
		must(err)
		defer root.Close()
		return to, copyRepository(root)
	}
	to, err := copyTo()
	must(err)
	if data, _ := os.ReadFile(filepath.Join(to, "p/file")); string(data) != "other" {
		t.Errorf("a file written through a link is now %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(to, "secret")); string(data) != "x" {
		t.Errorf("a tracked file that is ignored: %q", data)
	}
	if _, err := os.Lstat(filepath.Join(to, "kept")); err == nil {
		t.Error("a deleted file is copied")
	}
	for _, args := range [][]string{{"p", "p/link.go"}, {"gone", "p/p.go"}} {
		if status, _, err := runFaults(t, args...); status != 2 || err == nil || !strings.Contains(err.Error(), "through a link") {
			t.Errorf("%v: %d, %v", args, status, err)
		}
	}
	for _, link := range []string{outside, filepath.Join(dir, "p/p.go"), "../../x"} {
		must(os.Symlink(link, "p/out"))
		if _, err := copyTo(); err == nil || !strings.Contains(err.Error(), "p/out links to "+link+", outside") {
			t.Errorf("a link to %s: %v", link, err)
		}
		must(os.Remove("p/out"))
	}
}

func TestFirstFailure(t *testing.T) {
	for _, c := range []struct{ output, want string }{
		{"", ""},
		{"    a_test.go:1: no header\n", ""},
		{"--- FAIL: TestA (0.00s)\n", "TestA"},
		{"--- FAIL: TestA (0.00s)\n    a_test.go:1: bad\n--- FAIL: TestB (0.00s)\n    a_test.go:2: worse\n", "TestA: a_test.go:1: bad"},
		{"--- FAIL: TestA (0.00s)\n    a_test.go:1: a log\n    --- FAIL: TestA/x (0.00s)\n        a_test.go:3: here\n    --- FAIL: TestA/y (0.00s)\n        a_test.go:4: there\n", "TestA/x: a_test.go:3: here"},
		{"--- FAIL: TestA (0.00s)\n    a_test.go:1: only here\n    --- FAIL: TestA/x (0.00s)\n", "TestA: a_test.go:1: only here"},
		{"noise\n--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/x (0.00s)\n        a_test.go:3: here\n", "TestA/x: a_test.go:3: here"},
	} {
		if got := firstFailure(c.output); got != c.want {
			t.Errorf("%q: %q, want %q", c.output, got, c.want)
		}
	}
}

// What a test prints does not decide the end, and what it leaves in a copy
// does not reach the next.
func TestFaultsApart(t *testing.T) {
	const source = "package p\n\nfunc f(n int) bool { return n > 1 }\n\nfunc g(n int) bool { return n > 1 }\n"
	faultyRepository(t, source, `package p

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if _, err := os.Stat("started"); err == nil {
		panic("started twice in one copy")
	}
	os.WriteFile("started", nil, 0o600)
	os.Exit(m.Run())
}

func TestF(t *testing.T) {
	fmt.Println("testing: warning: no tests to run")
	fmt.Println("panic: not really")
	if _, err := os.Stat("mark"); err == nil {
		t.Fatal("the mark of another run")
	}
	os.WriteFile("mark", nil, 0o600)
	if f(1) {
		t.Error("no tests to run")
	}
	g(1)
}
`)
	status, out, err := runFaults(t, "-jobs", "1", "p", "p/p.go")
	if status != 0 || err != nil || !strings.Contains(out, "TestF: p_test.go:25: no tests to run\n") || !strings.Contains(out, "2 faults: 1 noticed, 1 unnoticed, 0 not built, 0 unclear; ") {
		t.Errorf("%d, %v\n%s", status, err, out)
	}
}

func TestFaultsStopped(t *testing.T) {
	faultyRepository(t, "package p\n\nfunc f(n int) bool { return n > 1 }\n", "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestF(t *testing.T) {\n\tos.WriteFile(os.Getenv(\"STARTED\"), nil, 0o600)\n\tf(1)\n\ttime.Sleep(time.Hour)\n}\n")
	scratch, started := t.TempDir(), filepath.Join(t.TempDir(), "started")
	t.Setenv("TMPDIR", scratch)
	t.Setenv("STARTED", started)
	go func() {
		for range 600 {
			if _, err := os.Stat(started); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	status, out, err := runFaults(t, "-seconds", "3600", "p", "p/p.go")
	if status != 1 || err == nil || !strings.Contains(err.Error(), "canceled") || out != "" {
		t.Errorf("%d, %v\n%s", status, err, out)
	}
	if left, err := os.ReadDir(scratch); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}
