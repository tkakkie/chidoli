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
// The tests must pass in a copy without a fault first.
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
	pkg := filepath.Clean(f.Arg(0))
	if !filepath.IsLocal(pkg) {
		return 2, fmt.Errorf("%s is not inside this directory", pkg)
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
	if err := tryFaults(all, pkg, *match, time.Duration(*seconds)*time.Second, min(*jobs, len(all))); err != nil {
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
	at := func(p token.Pos) int { return fset.Position(p).Offset }
	text := func(n ast.Node) string { return string(src[at(n.Pos()):at(n.End())]) }
	add := func(from, to token.Pos, kind, with string) {
		line := fset.Position(from).Line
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
			if k := len(n.Results); k > 0 && returnsError(stack) && text(n.Results[k-1]) != "nil" {
				// A call that gives all the results cannot be split.
				if _, call := n.Results[0].(*ast.CallExpr); !call || k > 1 || results(stack) == 1 {
					add(n.Results[k-1].Pos(), n.Results[k-1].End(), "error left out", "nil")
				}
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

func results(stack []ast.Node) int {
	n := 0
	for _, f := range signature(stack) {
		n += max(1, len(f.Names))
	}
	return n
}

// tryFaults sets the end of each fault. Each of the jobs works in a copy.
func tryFaults(all []fault, pkg, match string, limit time.Duration, jobs int) error {
	dir, err := os.MkdirTemp("", "chidoli-faults")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	next := make(chan *fault)
	failed := make(chan error, jobs)
	var wg sync.WaitGroup
	for j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := faultCopy{root: filepath.Join(dir, strconv.Itoa(j)), pkg: pkg, match: match, limit: limit}
			err := copyRepository(c.root)
			if err == nil && j == 0 {
				if end, detail := c.test(); end != unnoticed {
					err = fmt.Errorf("without a fault: %s: %s", end, detail)
				}
			}
			failed <- err
			if err != nil {
				return
			}
			for x := range next {
				if err := c.try(x); err != nil {
					x.end, x.detail = unclear, err.Error()
				}
			}
		}()
	}
	for range jobs {
		err = errors.Join(err, <-failed)
	}
	if err == nil {
		for i := range all {
			next <- &all[i]
		}
	}
	close(next)
	wg.Wait()
	return err
}

// copyRepository copies the files that git tracks or would add.
func copyRepository(to string) error {
	list, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return fmt.Errorf("git ls-files: %w", err)
	}
	for _, name := range strings.Split(strings.TrimSuffix(string(list), "\x00"), "\x00") {
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue // deleted in the worktree
		}
		if err != nil {
			return err
		}
		target := filepath.Join(to, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(name)
			if err == nil {
				err = os.Symlink(link, target)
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
		if err := os.WriteFile(target, data, info.Mode().Perm()|0o600); err != nil {
			return err
		}
	}
	return nil
}

type faultCopy struct {
	root, pkg, match string
	limit            time.Duration
}

func (c faultCopy) try(x *fault) error {
	path := filepath.Join(c.root, filepath.FromSlash(x.file))
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	changed := string(src[:x.from]) + x.text + string(src[x.to:])
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		return err
	}
	x.end, x.detail = c.test()
	return os.WriteFile(path, src, 0o600)
}

var failedTest = regexp.MustCompile(`(?m)^\s*--- FAIL: (\S+)`)
var crash = regexp.MustCompile(`(?m)^(?:panic|fatal error): .*`)
var failMessage = regexp.MustCompile(`(?m)^\s+\S+_test\.go:\d+: .*`)

// test builds the tests of the package and runs those that match.
func (c faultCopy) test() (end, detail string) {
	dir := filepath.Join(c.root, c.pkg)
	program := filepath.Join(c.root, "faults.test")
	os.Remove(program)
	// Not limited like the tests: a slow build says nothing about the fault.
	output, err := runLimited(dir, 10*time.Minute, "go", "test", "-c", "-vet=off", "-o", program, ".")
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return unclear, "the build reached the time limit"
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
	output, err = runLimited(dir, c.limit, program, "-test.run", c.match, "-test.count=1", "-test.timeout=0", "-test.failfast")
	switch test := failedTest.FindStringSubmatch(output); {
	case errors.Is(err, context.DeadlineExceeded):
		return unclear, "the tests reached the time limit"
	case strings.Contains(output, "no tests to run"):
		return unclear, "no test matches"
	case err == nil:
		return unnoticed, ""
	case crash.MatchString(output):
		return unclear, "crash: " + oneLine(crash.FindString(output))
	case test == nil:
		return unclear, "no failed test: " + err.Error()
	default:
		return noticed, oneLine(test[1] + ": " + failMessage.FindString(output))
	}
}

// runLimited runs a command and stops it, with what it started in its
// process group, at the limit.
func runLimited(dir string, limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	return output.String(), err
}
