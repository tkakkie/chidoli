package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
}

// files lists the source files of the packages that are built on this system,
// without tests.
func (g *goCommand) files(packages []string) ([]string, error) {
	const format = `{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}`
	stdout, stderr, err := g.run(append([]string{"list", "-f", format}, packages...)...)
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, stderr)
	}
	var files []string
	for _, path := range strings.Fields(string(stdout)) {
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
	_, stderr, err := g.run("build", "./...")
	var exit *exec.ExitError
	// The go command puts the errors of a package below a line "# package".
	if errors.As(err, &exit) && exit.ExitCode() == 1 && (bytes.HasPrefix(stderr, []byte("# ")) || bytes.Contains(stderr, []byte("\n# "))) {
		return notBuilt, tail(stderr), nil
	}
	if err != nil {
		return passed, "", fmt.Errorf("go build: %w: %s", err, tail(stderr))
	}
	return passed, "", nil
}

// test runs the tests of the packages and names the first one that failed.
func (g *goCommand) test(packages []string) (outcome, string, error) {
	// The go command does not know that some tests build the compiler, so a
	// stored result would say nothing (-count=1). A fault can make a loop
	// endless; no package needs ten minutes without one.
	stdout, stderr, err := g.run(append([]string{"test", "-json", "-count=1", "-vet=off", "-failfast", "-timeout=10m"}, packages...)...)
	if err == nil {
		return passed, "", nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return passed, "", fmt.Errorf("go test: %w: %s", err, tail(stderr))
	}
	first, broken, output := "", "", []byte(nil)
	lines := bufio.NewScanner(bytes.NewReader(stdout))
	lines.Buffer(nil, len(stdout)+1)
	for lines.Scan() {
		var event struct{ Action, Package, Test, ImportPath, FailedBuild, Output string }
		if json.Unmarshal(lines.Bytes(), &event) != nil {
			continue
		}
		switch {
		case event.Action == "build-fail":
			broken = event.ImportPath
		case event.Action == "output" || event.Action == "build-output":
			output = append(output, event.Output...)
		case event.Action == "fail" && event.FailedBuild == "" && first == "":
			first = strings.TrimSpace(event.Package + " " + event.Test)
		}
	}
	switch {
	// A package can fail before another one turns out not to compile.
	case broken != "":
		return notBuilt, broken + "\n" + tail(output), nil
	case first == "":
		return passed, "", fmt.Errorf("go test failed, but no test: %w: %s", err, tail(append(output, stderr...)))
	case g.overlay == "":
		return failed, first + "\n" + tail(output), nil
	}
	return failed, first, nil
}

func tail(output []byte) string {
	const most = 4000
	return string(output[max(0, len(output)-most):])
}

// marker is in the environment of every process that a command starts.
const marker = "CHIDOLI_TRIALS_PID"

// run returns an *exec.ExitError if the command ended with a failure, and the
// error of the context if the time is over.
func (g *goCommand) run(args ...string) (stdout, stderr []byte, err error) {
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
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	if s := cmd.ProcessState; s != nil {
		g.cpu += s.UserTime() + s.SystemTime()
	}
	if err != nil {
		killMarked(mark)
	}
	if g.ctx.Err() != nil {
		err = g.ctx.Err()
	}
	return out.Bytes(), errOut.Bytes(), err
}

// killMarked ends what a failed or stopped command left running. The tests
// start programs in process groups of their own, so the group of the go
// command is not enough. It looks in /proc and does nothing without it.
func killMarked(mark string) {
	for range 100 {
		found := false
		environments, _ := filepath.Glob("/proc/[0-9]*/environ")
		for _, path := range environments {
			environment, err := os.ReadFile(path)
			if err != nil || !slices.Contains(strings.Split(string(environment), "\x00"), mark) {
				continue
			}
			var pid int
			if _, err := fmt.Sscanf(path, "/proc/%d/", &pid); err == nil && pid != os.Getpid() {
				// Again and again, since it may start another one meanwhile.
				found = syscall.Kill(pid, syscall.SIGKILL) == nil || found
			}
		}
		if !found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
