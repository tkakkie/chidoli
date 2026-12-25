package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type outcome int

const (
	passed   outcome = iota
	failed           // a test failed
	notBuilt         // the code or a test does not compile
)

// goCommand runs the go command with the current overlay. Tests that build the
// compiler themselves get the overlay too, through GOFLAGS.
type goCommand struct {
	ctx     context.Context
	root    string
	overlay string
	cpu     time.Duration
	ran     []string // packages with a test that passed without a fault
}

// files lists the source files of the packages that are built on this system,
// without tests.
func (g *goCommand) files(packages []string) ([]string, error) {
	const format = `{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}`
	var stdout bytes.Buffer
	stderr, err := g.run(&stdout, append([]string{"list", "-f", format}, packages...)...)
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, stderr)
	}
	var files []string
	for path := range strings.Lines(stdout.String()) {
		path = strings.TrimSuffix(path, "\n")
		if path == "" {
			continue
		}
		name, err := filepath.Rel(g.root, path)
		if err != nil {
			return nil, err
		}
		files = append(files, filepath.ToSlash(name))
	}
	slices.Sort(files)
	return files, nil
}

func (g *goCommand) build() (outcome, string, error) {
	stderr, err := g.run(io.Discard, "build", "./...")
	var exit *exec.ExitError
	if err != nil && killed.Match(stderr) {
		return passed, "", fmt.Errorf("go build: %w: %s", err, tail(stderr))
	}
	// Any other failure than an error in the source says nothing about the fault.
	if errors.As(err, &exit) && exit.ExitCode() == 1 && inSource.Match(stderr) {
		return notBuilt, tail(stderr), nil
	}
	if err != nil {
		return passed, "", fmt.Errorf("go build: %w: %s", err, tail(stderr))
	}
	return passed, "", nil
}

// crashed matches what a test program prints if it ends itself outside of a
// test: a panic, also that of the time limit, or an error of the Go runtime.
var crashed = regexp.MustCompile(`(?m)^(panic: |fatal error: |SIG[A-Z]+: )`)

// killed matches the message of the go command about a compiler or linker
// that the system ended. The fault did not cause that.
var killed = regexp.MustCompile(`signal: killed|resource temporarily unavailable|cannot allocate memory|no space left on device|too many open files`)

// inSource matches an error of the compiler at a place in a file.
var inSource = regexp.MustCompile(`(?m)^.+\.go:\d+(:\d+)?: `)

// events reads the output of go test -json while the tests run. Of the text it
// keeps only the end: a fault can make a test print without end.
type events struct {
	line     []byte          // the start of an event that is not complete yet
	output   []byte          // the end of what the tests and the compiler printed
	crashed  map[string]bool // packages whose program ended itself
	ran      map[string]bool // packages with a test that ran and passed
	first    string          // the first test or package that failed
	broken   string          // a package that does not compile
	inSource bool            // the compiler named a place in the source
	killed   bool            // the system ended the compiler or the linker
}

func (e *events) Write(data []byte) (int, error) {
	for rest := data; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		e.line, rest = append(e.line, part...), after
		if whole {
			e.read(e.line)
			e.line = e.line[:0]
		}
	}
	return len(data), nil
}

func (e *events) read(line []byte) {
	var event struct{ Action, Package, Test, ImportPath, FailedBuild, Output string }
	if json.Unmarshal(line, &event) != nil {
		return
	}
	switch event.Action {
	case "build-fail":
		e.broken = event.ImportPath
	case "build-output":
		e.inSource = e.inSource || inSource.MatchString(event.Output)
		e.killed = e.killed || killed.MatchString(event.Output)
		e.output = keepEnd(e.output, event.Output)
	case "output":
		if crashed.MatchString(event.Output) {
			e.crashed[event.Package] = true
		}
		e.output = keepEnd(e.output, event.Output)
	case "pass":
		if event.Test != "" {
			e.ran[event.Package] = true
		}
	case "fail":
		// A package can also fail because the system ended its program or
		// could not start it. That says nothing about the fault.
		if event.FailedBuild == "" && e.first == "" && (event.Test != "" || e.crashed[event.Package]) {
			e.first = strings.TrimSpace(event.Package + " " + event.Test)
		}
	}
}

// test runs the tests of the packages and names the first one that failed.
func (g *goCommand) test(packages []string) (outcome, string, error) {
	// The go command does not know that some tests build the compiler, so a
	// stored result would say nothing (-count=1). A fault can make a loop
	// endless; no package needs ten minutes without one.
	e := &events{crashed: make(map[string]bool), ran: make(map[string]bool)}
	stderr, err := g.run(e, append([]string{"test", "-json", "-count=1", "-vet=off", "-failfast", "-timeout=10m"}, packages...)...)
	if g.overlay == "" {
		for name := range e.ran {
			g.ran = append(g.ran, name)
		}
	}
	if err == nil {
		return passed, "", nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return passed, "", fmt.Errorf("go test: %w: %s", err, tail(stderr))
	}
	switch {
	case e.broken != "" && (e.killed || !e.inSource):
		return passed, "", fmt.Errorf("go test: %s", tail(e.output))
	// A package can fail before another one turns out not to compile.
	case e.broken != "":
		return notBuilt, e.broken + "\n" + tail(e.output), nil
	case e.first == "":
		return passed, "", fmt.Errorf("go test failed, but no test: %w: %s", err, tail(append(e.output, stderr...)))
	case g.overlay == "":
		return failed, e.first + "\n" + tail(e.output), nil
	}
	return failed, e.first, nil
}

// untested names the first directory without a package in which a test passed
// without a fault. Its tests could notice nothing.
func (g *goCommand) untested(directories []string) string {
	for _, directory := range directories {
		found := slices.ContainsFunc(g.ran, func(name string) bool {
			return strings.Contains(name+"/", "/"+directory+"/")
		})
		if !found {
			return directory
		}
	}
	return ""
}

// most is how many bytes of an output are shown.
const most = 4000

// keepEnd adds text, and drops from the start what is not needed any more.
func keepEnd(output []byte, text string) []byte {
	output = append(output, text...)
	if len(output) > 16*most {
		output = append([]byte(nil), output[len(output)-most:]...)
	}
	return output
}

func tail(output []byte) string {
	return string(output[max(0, len(output)-most):])
}

// marker is in the environment of every process that a command starts.
const marker = "CHIDOLI_TRIALS_PID"

// run writes the output of the command to stdout. It returns an *exec.ExitError if the command ended with a failure, and the
// error of the context if the time is over.
func (g *goCommand) run(stdout io.Writer, args ...string) (stderr []byte, err error) {
	cmd := exec.CommandContext(g.ctx, "go", args...)
	cmd.Dir = g.root
	// With and without a fault the settings are the same: an inherited flag
	// such as -run would hide failures.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "GOFLAGS=") || strings.HasPrefix(v, "GOENV=")
	})
	flags := ""
	if g.overlay != "" {
		flags = "-overlay=" + g.overlay
	}
	mark := fmt.Sprintf("%s=%d", marker, os.Getpid())
	cmd.Env = append(cmd.Env, "GOENV=off", "GOFLAGS="+flags, mark)
	var errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &errOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	if s := cmd.ProcessState; s != nil {
		g.cpu += s.UserTime() + s.SystemTime()
	}
	killMarked(mark)
	if g.ctx.Err() != nil {
		err = g.ctx.Err()
	}
	return errOut.Bytes(), err
}

// killMarked ends what a command left running, also one that passed. The tests
// start programs in process groups of their own, so the group of the go
// command is not enough.
func killMarked(mark string) {
	for range 100 {
		found := false
		for _, pid := range marked(mark) {
			// Again and again, since it may start another one meanwhile.
			found = syscall.Kill(pid, syscall.SIGKILL) == nil || found
		}
		if !found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// marked lists the other processes with the mark in their environment. It
// looks in /proc, so main refuses to run on other systems.
func marked(mark string) []int {
	var pids []int
	environments, _ := filepath.Glob("/proc/[0-9]*/environ")
	for _, path := range environments {
		environment, err := os.ReadFile(path)
		if err != nil || !slices.Contains(strings.Split(string(environment), "\x00"), mark) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path))); err == nil && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}
