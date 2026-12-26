// Command trials puts one small fault at a time into the compiler or the
// interpreter and looks whether a test notices it (docs/fault-trials.md). It
// changes no file: the go command reads the changed source through -overlay.
//
//	go run ./scripts/trials -seed 1 -time 40m [-count n] [-json file]
//
// The report, in Markdown, goes to standard output, also after an error. A
// fault that no test notices is no error. The program fails if the tests fail
// without a fault or if it cannot do its work. It runs only on Linux.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// packages have the faults.
var packages = []string{"./compiler/...", "./interp/..."}

// stages are the tests, quick ones first. The package with the fault comes
// before them.
var stages = [][]string{packages, {"./tests/..."}}

type result struct {
	Fault   fault   `json:"fault"`
	Noticed bool    `json:"noticed"`
	By      string  `json:"by,omitempty"` // the first test or package that failed
	Seconds float64 `json:"seconds"`
}

type report struct {
	Seed       uint64   `json:"seed"`
	Places     int      `json:"places"`      // all faults that could be tried
	NoProgram  int      `json:"no_program"`  // drawn, but the code or its tests do not compile
	Results    []result `json:"results"`     // tried to the end
	Seconds    float64  `json:"seconds"`     // time of the whole run
	CPUSeconds float64  `json:"cpu_seconds"` // of all commands that ended
	Stale      []string `json:"stale,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type options struct {
	seed  uint64
	limit time.Duration
	count int                   // 0: only the time counts
	save  func(r *report) error // after each fault, so that a killed run leaves a report
	log   io.Writer
}

func main() {
	seed := flag.Uint64("seed", 1, "the order of the faults")
	limit := flag.Duration("time", 40*time.Minute, "the whole run ends after this time")
	count := flag.Int("count", 0, "stop after this many faults (0: only the time counts)")
	out := flag.String("json", "", "also write the report to this file")
	flag.Parse()
	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "trials: only on Linux: elsewhere it could not end what a stopped test leaves running")
		os.Exit(1)
	}
	save := func(r *report) error {
		if *out == "" {
			return nil
		}
		return r.write(*out)
	}
	r := run(".", options{*seed, *limit, *count, save, os.Stderr})
	fmt.Print(r.markdown())
	if r.Error != "" {
		fmt.Fprintln(os.Stderr, "trials:", r.Error)
		os.Exit(1)
	}
}

func run(root string, o options) *report {
	r := &report{Seed: o.seed}
	began := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), o.limit)
	defer cancel()
	g := &goCommand{ctx: ctx, root: root}
	update := func() { r.Seconds, r.CPUSeconds = time.Since(began).Seconds(), g.cpu.Seconds() }
	if err := try(r, g, o, update); err != nil {
		r.Error = err.Error()
	}
	update()
	if err := o.save(r); err != nil && r.Error == "" {
		r.Error = err.Error()
	}
	return r
}

func try(r *report, g *goCommand, o options, update func()) error {
	root, err := filepath.EvalSymlinks(g.root)
	if err == nil {
		root, err = filepath.Abs(root)
	}
	if err != nil {
		return err
	}
	g.root = root
	known, err := readKnown(filepath.Join(root, "scripts", "trials", "equal.txt"))
	if err != nil {
		return err
	}
	files, err := g.files(packages)
	if err != nil {
		return err
	}
	all, err := findFaults(root, files)
	if err != nil {
		return err
	}
	faults, stale := known.remove(all)
	r.Places, r.Stale = len(faults), stale
	if len(faults) == 0 {
		return errors.New("no place for a fault")
	}
	dir, err := os.MkdirTemp("", "trials")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// Without a fault all has to pass, or a failure says nothing.
	if outcome, detail, err := g.build(); err != nil || outcome != passed {
		return fmt.Errorf("the build without a fault: %s%w", detail, orFailed(err))
	}
	for _, stage := range stages {
		if outcome, detail, err := g.test(stage); err != nil || outcome != passed {
			return fmt.Errorf("the tests without a fault: %s%w", detail, orFailed(err))
		}
	}
	if name, err := g.untested([]string{"compiler", "interp", "tests"}); err != nil {
		return err
	} else if name != "" {
		return fmt.Errorf("without a fault no test of %s ran and passed", name)
	}
	shuffle(faults, o.seed)
	for _, f := range faults {
		if o.count > 0 && len(r.Results) == o.count {
			break
		}
		start := time.Now()
		if g.overlay, err = writeOverlay(root, dir, f); err != nil {
			return err
		}
		outcome, by, err := g.build()
		for _, stage := range append([][]string{{"./" + filepath.ToSlash(filepath.Dir(f.File))}}, stages...) {
			if err != nil || outcome != passed {
				break
			}
			outcome, by, err = g.test(stage)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			break // This fault was not tried to the end, so it does not count.
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if outcome == notBuilt {
			r.NoProgram++
		} else {
			res := result{Fault: f, Noticed: outcome == failed, By: by, Seconds: time.Since(start).Seconds()}
			r.Results = append(r.Results, res)
			fmt.Fprintf(o.log, "noticed %-5t %4.0f s  %s\n", res.Noticed, res.Seconds, f)
		}
		update()
		if err := o.save(r); err != nil {
			return err
		}
	}
	if len(r.Results) == 0 {
		return errors.New("no fault was tried to the end")
	}
	return nil
}

func orFailed(err error) error {
	if err == nil {
		return errors.New("failed")
	}
	return err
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

func (r *report) write(path string) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	// A failed or stopped write must not destroy the report before it.
	next := path + ".new"
	if err := os.WriteFile(next, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(next, path)
}

func (r *report) markdown() string {
	var b strings.Builder
	noticed := 0
	for _, res := range r.Results {
		if res.Noticed {
			noticed++
		}
	}
	share := "No fault tried to the end"
	if n := len(r.Results); n > 0 {
		share = fmt.Sprintf("%d of %d noticed (%d %%)", noticed, n, 100*noticed/n)
	}
	fmt.Fprintf(&b, "## Trials of faults\n\n%s. Seed %d, %.0f minutes, %.0f minutes of computing time. %d places for a fault; %d drawn did not compile.\n",
		share, r.Seed, r.Seconds/60, r.CPUSeconds/60, r.Places, r.NoProgram)
	block := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n%s\n\n```text\n%s\n```\n", title, strings.Join(lines, "\n"))
		}
	}
	if r.Error != "" {
		block("**The run failed:**", []string{r.Error})
	}
	var missed []string
	for _, res := range r.Results {
		if !res.Noticed {
			missed = append(missed, fmt.Sprintf("# line %d\n%s", res.Fault.Line, res.Fault.key()))
		}
	}
	block("Not noticed; check each by hand as `docs/fault-trials.md` says:", missed)
	block("Entries of `equal.txt` that match nothing any more. Check them again or remove them:", r.Stale)
	return b.String()
}
