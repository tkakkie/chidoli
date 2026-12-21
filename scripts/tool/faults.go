package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// faults puts small faults into Go files, one at a time and only in copies
// of the repository, runs the tests meant for them and says which faults no
// test notices ("Tests that can fail" in docs/review-tiers.md). It runs
// what the repository holds, so for an agent's worktree it is run through
// scripts/isolate.sh check.
//
// Each fault ends in one of four ways:
//
//	noticed    a test fails; its first message is printed, since only a
//	           reader can say whether it fails for the reason meant
//	unnoticed  every test passes
//	not built  the changed package does not compile
//	unclear    the time limit, a crash, or an end without a failed test
//
// The tests must pass in a copy without a fault first. Each fault gets a
// fresh copy, so nothing that a test leaves in one reaches the next. What a
// test starts is stopped with it, if it stays in its process group; a run
// that is itself killed (SIGKILL) needs scripts/tool supervise around it.
// The faults: the condition of an if turned round; one side of && or || left
// out; < and <=, > and >= swapped; a call, an assignment (not :=), ++, --, a
// send, a go or a defer left out as a whole statement; the error of a return
// replaced by nil.
type fault struct {
	file        string // from the root of the repository, with slashes
	line        int
	from, to    int // the bytes replaced
	kind        string
	old, text   string
	end, detail string
}

const (
	noticed   = "noticed"
	unnoticed = "unnoticed"
	notBuilt  = "not built"
	unclear   = "unclear"
)

const faultsUsage = "usage: faults [-run <regexp>] [-seconds <n>] [-jobs <n>] [-list] <package directory> <file.go>[:<line>[-<line>],...] ..."

func faults(args []string, out io.Writer) (int, error) {
	f := flag.NewFlagSet("faults", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	match := f.String("run", ".", "")
	seconds := f.Int("seconds", 60, "")
	jobs := f.Int("jobs", max(1, runtime.NumCPU()/2), "")
	list := f.Bool("list", false, "")
	if f.Parse(args) != nil || f.NArg() < 2 || *seconds < 1 || *jobs < 1 {
		return 2, errors.New(faultsUsage)
	}
	if _, err := regexp.Compile(*match); err != nil {
		return 2, err
	}
	if strings.Contains(*match, "/") {
		return 2, errors.New("-run selects whole tests; a pattern with a slash, for subtests, is refused")
	}
	pkg := filepath.Clean(f.Arg(0))
	if !filepath.IsLocal(pkg) {
		return 2, fmt.Errorf("%s is not inside this directory", pkg)
	}
	if err := noLink(pkg); err != nil {
		return 2, err
	}
	var all []fault
	seen := map[string]bool{}
	for _, a := range f.Args()[1:] {
		name, lines, err := lineRanges(a)
		if err != nil {
			return 2, err
		}
		if seen[name] {
			return 2, fmt.Errorf("%s is given twice", name)
		}
		seen[name] = true
		if err := noLink(name); err != nil {
			return 2, err
		}
		src, err := os.ReadFile(name)
		if err != nil {
			return 2, err
		}
		found, err := findFaults(name, src, lines)
		if err != nil {
			return 2, err
		}
		all = append(all, found...)
	}
	if len(all) == 0 {
		return 1, errors.New("no place for a fault in those lines")
	}
	if *list {
		for _, x := range all {
			fmt.Fprintln(out, x)
		}
		return 0, nil
	}
	start := time.Now()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := tryFaults(ctx, all, pkg, *match, time.Duration(*seconds)*time.Second, min(*jobs, len(all))); err != nil {
		return 1, err
	}
	ends := map[string]int{}
	for _, x := range all {
		ends[x.end]++
		fmt.Fprintf(out, "%-9s %s\n", x.end, x)
		if x.detail != "" {
			fmt.Fprintf(out, "          %s\n", x.detail)
		}
	}
	fmt.Fprintf(out, "%d faults: %d noticed, %d unnoticed, %d not built, %d unclear; %d s\n", len(all),
		ends[noticed], ends[unnoticed], ends[notBuilt], ends[unclear], int(time.Since(start).Seconds()))
	return 0, nil
}

// noLink refuses a path that a link is part of: its copy could lead out.
func noLink(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err == nil && real != filepath.Clean(path) {
		err = fmt.Errorf("%s is reached through a link", path)
	}
	return err
}

func (x fault) String() string {
	text := oneLine(x.text)
	if text == "" {
		text = "nothing"
	}
	return fmt.Sprintf("%s:%d: %s: %s -> %s", x.file, x.line, x.kind, oneLine(x.old), text)
}

func oneLine(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 100 {
		return string(r[:97]) + "..."
	}
	return string(r)
}

// lineRanges reads <file.go>[:<line>[-<line>],...]. No lines means all.
func lineRanges(arg string) (string, [][2]int, error) {
	name, list, some := strings.Cut(arg, ":")
	bad := fmt.Errorf("%q is not <file.go>[:<line>[-<line>],...] inside this directory", arg)
	if !filepath.IsLocal(name) || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
		return "", nil, bad
	}
	var ranges [][2]int
	for _, part := range strings.Split(list, ",") {
		if !some {
			break
		}
		a, b, two := strings.Cut(part, "-")
		if !two {
			b = a
		}
		from, err1 := strconv.Atoi(a)
		to, err2 := strconv.Atoi(b)
		if err1 != nil || err2 != nil || from < 1 || to < from {
			return "", nil, bad
		}
		ranges = append(ranges, [2]int{from, to})
	}
	return filepath.ToSlash(filepath.Clean(name)), ranges, nil
}

// findFaults lists the faults that start in the given lines, in their order.
func findFaults(name string, src []byte, lines [][2]int) ([]fault, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var all []fault
	at := func(p token.Pos) int { return fset.PositionFor(p, false).Offset }
	text := func(n ast.Node) string { return string(src[at(n.Pos()):at(n.End())]) }
	add := func(from, to token.Pos, kind, with string) {
		line := fset.PositionFor(from, false).Line
		in := len(lines) == 0
		for _, r := range lines {
			in = in || r[0] <= line && line <= r[1]
		}
		if in {
			all = append(all, fault{file: name, line: line, from: at(from), to: at(to), kind: kind, old: string(src[at(from):at(to)]), text: with})
		}
	}
	condition := func(e ast.Expr) {
		if e != nil {
			add(e.Pos(), e.End(), "condition turned round", "!("+text(e)+")")
		}
	}
	leaveOut := func(list []ast.Stmt) {
		for _, s := range list {
			switch s := s.(type) {
			case *ast.ExprStmt, *ast.IncDecStmt, *ast.DeferStmt, *ast.SendStmt, *ast.GoStmt:
				add(s.Pos(), s.End(), "statement left out", "")
			case *ast.AssignStmt:
				if s.Tok != token.DEFINE {
					add(s.Pos(), s.End(), "statement left out", "")
				}
			}
		}
	}
	// The functions around a node, to know what a return statement returns.
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.IfStmt:
			condition(n.Cond)
		// The condition of a for is not turned round: it would run never or
		// for ever. Its limits are moved.
		case *ast.BlockStmt:
			leaveOut(n.List)
		case *ast.CaseClause:
			leaveOut(n.Body)
		case *ast.CommClause:
			leaveOut(n.Body)
		case *ast.BinaryExpr:
			if with, ok := map[token.Token]string{token.LSS: "<=", token.LEQ: "<", token.GTR: ">=", token.GEQ: ">"}[n.Op]; ok {
				add(n.OpPos, n.OpPos+token.Pos(len(n.Op.String())), "limit moved by one", with)
			}
			if n.Op == token.LAND || n.Op == token.LOR {
				add(n.X.Pos(), n.Y.Pos(), "part of a condition left out", "")
				add(n.X.End(), n.Y.End(), "part of a condition left out", "")
			}
		case *ast.ReturnStmt:
			// Not a call that does something else too, which would be left out
			// with its error.
			if k := len(n.Results); k > 0 && returnsError(stack) && text(n.Results[k-1]) != "nil" && onlyError(n.Results[k-1]) {
				add(n.Results[k-1].Pos(), n.Results[k-1].End(), "error left out", "nil")
			}
		}
		return true
	})
	sort.SliceStable(all, func(i, j int) bool { return all[i].from < all[j].from })
	return all, nil
}

// signature returns the results of the innermost function on the stack.
func signature(stack []ast.Node) []*ast.Field {
	for i := len(stack) - 1; i >= 0; i-- {
		var t *ast.FuncType
		switch f := stack[i].(type) {
		case *ast.FuncDecl:
			t = f.Type
		case *ast.FuncLit:
			t = f.Type
		default:
			continue
		}
		if t.Results == nil {
			return nil
		}
		return t.Results.List
	}
	return nil
}

func returnsError(stack []ast.Node) bool {
	list := signature(stack)
	if len(list) == 0 {
		return false
	}
	t, ok := list[len(list)-1].Type.(*ast.Ident)
	return ok && t.Name == "error"
}

// onlyError reports whether leaving e out leaves out nothing but the error:
// it is made of names, fields, constants, errors.New and fmt.Errorf.
func onlyError(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return onlyError(e.X)
	case *ast.SelectorExpr:
		return onlyError(e.X)
	case *ast.BinaryExpr:
		return onlyError(e.X) && onlyError(e.Y)
	case *ast.CallExpr:
		f, ok := e.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		from, ok := f.X.(*ast.Ident)
		if !ok || !(from.Name == "errors" && f.Sel.Name == "New" || from.Name == "fmt" && f.Sel.Name == "Errorf") {
			return false
		}
		for _, a := range e.Args {
			if !onlyError(a) {
				return false
			}
		}
		return true
	}
	return false
}

// tryFaults sets the end of each fault.
func tryFaults(ctx context.Context, all []fault, pkg, match string, limit time.Duration, jobs int) error {
	dir, err := os.MkdirTemp("", "chidoli-faults")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	c := faultCopy{ctx: ctx, pkg: pkg, match: match, limit: limit}
	if end, detail := c.try(filepath.Join(dir, "none"), nil); end != unnoticed {
		return fmt.Errorf("without a fault: %s: %s", end, detail)
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				all[i].end, all[i].detail = c.try(filepath.Join(dir, strconv.Itoa(i)), &all[i])
			}
		}()
	}
	for i := range all {
		next <- i
	}
	close(next)
	wg.Wait()
	return ctx.Err()
}

// copyRepository copies the files that git tracks or would add. It writes
// through root, which no link in the copy leads out of, and refuses a link
// that does, since a test could write through it.
func copyRepository(root *os.Root) error {
	list, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return fmt.Errorf("git ls-files: %w", err)
	}
	for _, name := range strings.Split(strings.TrimSuffix(string(list), "\x00"), "\x00") {
		// Tracked, but deleted in the worktree, or in a directory that a
		// link has replaced there.
		dir, err := filepath.EvalSymlinks(filepath.Dir(name))
		if errors.Is(err, os.ErrNotExist) || err == nil && dir != filepath.Dir(name) {
			continue
		}
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(name)
			if err == nil && !filepath.IsLocal(filepath.Join(filepath.Dir(name), link)) || filepath.IsAbs(link) {
				err = fmt.Errorf("%s links to %s, outside the repository", name, link)
			}
			if err == nil {
				err = root.Symlink(link, name)
			}
			if err != nil {
				return err
			}
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if err := root.WriteFile(name, data, info.Mode().Perm()|0o600); err != nil {
			return err
		}
	}
	return nil
}

type faultCopy struct {
	ctx        context.Context
	pkg, match string
	limit      time.Duration
}

// try makes a copy at path with the fault x, if any, runs the tests there
// and removes the copy.
func (c faultCopy) try(path string, x *fault) (end, detail string) {
	defer os.RemoveAll(path)
	if c.ctx.Err() != nil {
		return unclear, "stopped"
	}
	err := os.Mkdir(path, 0o700)
	if err == nil {
		err = c.prepare(path, x)
	}
	if err != nil {
		return unclear, err.Error()
	}
	return c.test(path, x == nil)
}

func (c faultCopy) prepare(path string, x *fault) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := copyRepository(root); err != nil || x == nil {
		return err
	}
	src, err := root.ReadFile(x.file)
	if err != nil {
		return err
	}
	if string(src[min(x.from, len(src)):min(x.to, len(src))]) != x.old {
		return errors.New("the file changed meanwhile")
	}
	return root.WriteFile(x.file, []byte(string(src[:x.from])+x.text+string(src[x.to:])), 0o600)
}

var (
	failedTest  = regexp.MustCompile(`^\x16?\s*--- FAIL: (\S+)`)
	passedTest  = regexp.MustCompile(`(?m)^\x16--- PASS: `) // so marked by -test.v=test2json
	failMessage = regexp.MustCompile(`^\s+\S+_test\.go:\d+: `)
	crash       = regexp.MustCompile(`(?m)^(?:panic|fatal error): .*`)
)

// firstFailure returns the first failed test without failed subtests, with
// its first message. A test comes before its subtests and may have messages
// of its own, which are used only if that one has none.
func firstFailure(output string) string {
	var names, messages []string
	for _, line := range strings.Split(output, "\n") {
		if m := failedTest.FindStringSubmatch(line); m != nil {
			names, messages = append(names, m[1]), append(messages, "")
		} else if n := len(names); n > 0 && messages[n-1] == "" && failMessage.MatchString(line) {
			messages[n-1] = ": " + strings.TrimSpace(line)
		}
	}
	for i := range names {
		if (i+1 == len(names) || !strings.HasPrefix(names[i+1], names[i]+"/")) && messages[i] != "" {
			return oneLine(names[i] + messages[i])
		}
	}
	for i := range names {
		if messages[i] != "" {
			return oneLine(names[i] + messages[i])
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}

// test builds the tests of the package in the copy and runs those that
// match. The first run, without a fault, also sees that one of them passes:
// a test that is skipped shows nothing.
func (c faultCopy) test(path string, first bool) (end, detail string) {
	dir := filepath.Join(path, c.pkg)
	program := filepath.Join(path, "faults.test")
	// Not limited like the tests: a slow build says nothing about the fault.
	output, err := runLimited(c.ctx, dir, 10*time.Minute, "go", "test", "-c", "-vet=off", "-o", program, ".")
	var exit *exec.ExitError
	if err != nil {
		if !errors.As(err, &exit) {
			return unclear, "the build: " + err.Error()
		}
		for _, line := range strings.Split(output, "\n") {
			if line != "" && !strings.HasPrefix(line, "#") {
				return notBuilt, oneLine(line)
			}
		}
		return notBuilt, err.Error()
	}
	if _, err := os.Stat(program); err != nil {
		return unclear, "the package has no tests"
	}
	args := []string{"-test.run", c.match, "-test.count=1", "-test.timeout=0", "-test.failfast"}
	if first {
		args = append(args, "-test.v=test2json")
	}
	output, err = runLimited(c.ctx, dir, c.limit, program, args...)
	switch {
	case err == nil && first && !passedTest.MatchString(output):
		return unclear, "no test that matches ran and passed"
	case err == nil:
		return unnoticed, ""
	case errors.Is(err, context.DeadlineExceeded):
		return unclear, "the tests reached the time limit"
	case !errors.As(err, &exit):
		return unclear, err.Error()
	case exit.ExitCode() == 1 && firstFailure(output) != "":
		return noticed, firstFailure(output)
	case exit.ExitCode() == 2 && crash.MatchString(output):
		return unclear, "crash: " + oneLine(crash.FindString(output))
	default:
		return unclear, "no failed test: " + err.Error()
	}
}

// runLimited runs a command, at most until the limit or the end of ctx, and
// then stops whatever is left in its process group.
func runLimited(ctx context.Context, dir string, limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if cmd.Process != nil {
		// Also after an ordinary end; no such group is no error here.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	return output.String(), err
}
