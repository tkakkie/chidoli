// Command trials puts one small fault at a time into the compiler or the
// interpreter and looks whether a test notices it. It changes no file: the go
// command reads the changed source through -overlay.
//
//	go run ./scripts/trials -seed 1 -time 40m [-count n] [-json file]
//
// The report, in Markdown, goes to standard output. A fault that no test
// notices is no error: somebody first checks by hand whether it changes the
// meaning at all and whether a rule covers it. One that changes nothing goes
// into equal.txt. The program fails only if the tests fail without a fault or
// if it cannot do its work.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// directories hold the code that gets the faults.
var directories = []string{"compiler", "interp"}

// stages are the tests, quick ones first. The package with the fault comes
// before them.
var stages = [][]string{{"./compiler/...", "./interp/..."}, {"./tests/..."}}

type result struct {
	Fault   fault   `json:"fault"`
	Noticed bool    `json:"noticed"`
	By      string  `json:"by,omitempty"` // the packages of the stage that failed
	Seconds float64 `json:"seconds"`
}

type report struct {
	Seed       uint64   `json:"seed"`
	Places     int      `json:"places"`      // all faults that could be tried
	NoProgram  int      `json:"no_program"`  // drawn, but it does not compile
	Results    []result `json:"results"`     // tried to the end
	Seconds    float64  `json:"seconds"`     // time of the whole run
	CPUSeconds float64  `json:"cpu_seconds"` // of all commands
	Stale      []string `json:"stale,omitempty"`
}

func main() {
	seed := flag.Uint64("seed", 1, "the order of the faults")
	limit := flag.Duration("time", 40*time.Minute, "the whole run ends after this time")
	count := flag.Int("count", 0, "stop after this many faults (0: only the time counts)")
	out := flag.String("json", "", "also write the report to this file")
	flag.Parse()
	r, err := run(".", *seed, *limit, *count, os.Stderr)
	if err == nil && *out != "" {
		var data []byte
		if data, err = json.MarshalIndent(r, "", "  "); err == nil {
			err = os.WriteFile(*out, append(data, '\n'), 0o644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "trials:", err)
		os.Exit(1)
	}
	fmt.Print(r.markdown())
}

func run(root string, seed uint64, limit time.Duration, count int, log io.Writer) (*report, error) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	known, err := readKnown(filepath.Join(root, "scripts", "trials", "equal.txt"))
	if err != nil {
		return nil, err
	}
	all, err := findFaults(root, directories)
	if err != nil {
		return nil, err
	}
	faults, stale := known.remove(all)
	if len(faults) == 0 {
		return nil, errors.New("no place for a fault")
	}
	dir, err := os.MkdirTemp("", "trials")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	r := &report{Seed: seed, Places: len(faults), Stale: stale}
	g := &goCommand{ctx: ctx, root: root}
	// Without a fault every test has to pass, or a failure says nothing.
	for _, stage := range stages {
		if output, ok, err := g.test(stage); err != nil {
			return nil, fmt.Errorf("the tests without a fault: %w", err)
		} else if !ok {
			return nil, fmt.Errorf("the tests fail without a fault:\n%s", output)
		}
	}
	shuffle(faults, seed)
	for _, f := range faults {
		if count > 0 && len(r.Results) == count {
			break
		}
		start := time.Now()
		if g.overlay, err = writeOverlay(root, dir, f); err != nil {
			return nil, err
		}
		_, ok, err := g.run("build", "./...")
		if err == nil && !ok {
			r.NoProgram++
			continue
		}
		res := result{Fault: f}
		for _, stage := range append([][]string{{"./" + filepath.ToSlash(filepath.Dir(f.File))}}, stages...) {
			if err != nil || res.Noticed {
				break
			}
			if _, ok, err = g.test(stage); err == nil && !ok {
				res.Noticed, res.By = true, strings.Join(stage, " ")
			}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			break // This fault was not tried to the end, so it does not count.
		}
		if err != nil {
			return nil, err
		}
		res.Seconds = time.Since(start).Seconds()
		r.Results = append(r.Results, res)
		fmt.Fprintf(log, "noticed %-5t %4.0f s  %s\n", res.Noticed, res.Seconds, f)
	}
	r.Seconds, r.CPUSeconds = time.Since(began).Seconds(), g.cpu.Seconds()
	return r, nil
}

// goCommand runs the go command with the current overlay. Tests that build the
// compiler themselves get the overlay too, through GOFLAGS.
type goCommand struct {
	ctx     context.Context
	root    string
	overlay string
	cpu     time.Duration
}

func (g *goCommand) test(packages []string) (string, bool, error) {
	// A fault can make a loop endless; no package needs this long without one.
	// The go command does not know that some tests build the compiler, so a
	// stored result would say nothing (-count=1).
	return g.run(append([]string{"test", "-count=1", "-vet=off", "-failfast", "-timeout=10m"}, packages...)...)
}

// run reports whether the command ended well. The error is for a command that
// could not run to its end.
func (g *goCommand) run(args ...string) (string, bool, error) {
	cmd := exec.CommandContext(g.ctx, "go", args...)
	cmd.Dir = g.root
	cmd.Env = os.Environ()
	if g.overlay != "" {
		cmd.Env = append(cmd.Env, "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -overlay="+g.overlay))
	}
	// The programs under test end with the go command.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	output, err := cmd.CombinedOutput()
	if s := cmd.ProcessState; s != nil {
		g.cpu += s.UserTime() + s.SystemTime()
	}
	if g.ctx.Err() != nil {
		return "", false, g.ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(output), false, nil
	}
	return string(output), err == nil, err
}

func writeOverlay(root, dir string, f fault) (string, error) {
	path := filepath.Join(root, f.File)
	source, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	changed := filepath.Join(dir, "changed.go")
	if err := os.WriteFile(changed, f.apply(source), 0o600); err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]map[string]string{"Replace": {path: changed}})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(dir, "overlay.json")
	return overlay, os.WriteFile(overlay, data, 0o600)
}

func (r *report) markdown() string {
	var b strings.Builder
	noticed := 0
	for _, res := range r.Results {
		if res.Noticed {
			noticed++
		}
	}
	share := "no fault tried to the end"
	if n := len(r.Results); n > 0 {
		share = fmt.Sprintf("%d of %d noticed (%d %%)", noticed, n, 100*noticed/n)
	}
	fmt.Fprintf(&b, "## Trials of faults\n\n%s. Seed %d, %.0f minutes, %.0f minutes of computing time. %d places for a fault; %d drawn did not compile.\n",
		share, r.Seed, r.Seconds/60, r.CPUSeconds/60, r.Places, r.NoProgram)
	if noticed < len(r.Results) {
		b.WriteString("\nNot noticed. Check by hand first: does it change the meaning, and does a rule cover it? One that changes nothing goes into `scripts/trials/equal.txt` with its reason:\n\n```text\n")
		for _, res := range r.Results {
			if !res.Noticed {
				fmt.Fprintf(&b, "# line %d\n%s\n", res.Fault.Line, res.Fault.key())
			}
		}
		b.WriteString("```\n")
	}
	if len(r.Stale) > 0 {
		b.WriteString("\nEntries of `equal.txt` that match nothing any more; remove them:\n\n```text\n" + strings.Join(r.Stale, "\n") + "\n```\n")
	}
	return b.String()
}
