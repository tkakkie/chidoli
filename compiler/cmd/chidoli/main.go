package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/cgen"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func main() {
	// Let writes to closed pipes return errors. A caught disposition is
	// reset on exec, so children start with the default SIGPIPE action.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	os.Exit(recoverInternal(os.Stderr, func() int { return run(os.Args[1:], os.Stderr) }))
}

func recoverInternal(stderr io.Writer, action func() int) (code int) {
	defer func() {
		if failure := recover(); failure != nil {
			fmt.Fprintln(stderr, "internal error:", failure)
			code = 3
		}
	}()
	return action()
}

func run(args []string, stderr io.Writer) int {
	options, err := parseOptions(args)
	if err != nil {
		fmt.Fprintln(stderr, "usage error:", err)
		return 2
	}
	var signals interrupts
	if options.command != "check" {
		ch := make(chan os.Signal, 3)
		signal.Notify(ch, syscall.SIGTERM)
		// Go records inherited ignored dispositions only for SIGHUP and SIGINT.
		for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGHUP} {
			if !signal.Ignored(sig) {
				signal.Notify(ch, sig)
			}
		}
		defer signal.Stop(ch)
		signals = ch
	}
	path := options.source
	loader := programLoader{
		keepInputs: options.record != "",
		hashRecord: options.record != "" || options.replay != "",
	}
	defer loader.closeInputs()
	source, info, err := loader.readSource(path, lexer.MaxSourceBytes)
	if interrupted := signals.pending(); interrupted != 0 {
		return interrupted
	}
	if err != nil {
		fmt.Fprintf(stderr, "usage error: cannot read %q: %q\n", path, err.Error())
		return 2
	}
	if options.command == "check" {
		return checkSource(options, source, os.Stdout, stderr)
	}
	if options.command == "fmt" {
		return formatSource(options, source, info, stderr, signals)
	}
	program, diagnostic, err := loader.loadProgram(path, source, info)
	if interrupted := signals.pending(); interrupted != 0 {
		return interrupted
	}
	if err != nil {
		return usage(stderr, err)
	}
	// Once loading stops, preserve build's output validation for an error
	// in the main file. An error in a later file ends loading immediately.
	if diagnostic != nil && options.replay == "" && (options.command != "build" || diagnostic.File != 0) {
		fmt.Fprintln(stderr, diagnostic.Format(path))
		return 1
	}
	options.inputs = program.files
	if options.record != "" {
		for _, path := range options.links {
			file, info, err := openRegular(path)
			if err != nil {
				return usage(stderr, fmt.Errorf("cannot read --link file %q: %w", path, err))
			}
			loader.inputs = append(loader.inputs, file)
			options.inputs = append(options.inputs, inputFile{path, info})
		}
		if _, err := options.prepareRecord(false); err != nil {
			return usage(stderr, err)
		}
	}
	if options.command == "build" {
		outputs, err := reserveOutputs(options)
		if err != nil {
			if interrupted := signals.pending(); interrupted != 0 {
				return interrupted
			}
			return usage(stderr, err)
		}
		defer outputs.cleanup()
		return compileProgram(options, program, diagnostic, outputs, stderr, signals)
	}
	return compileProgram(options, program, diagnostic, nil, stderr, signals)
}

var loadStoredResult = resultKey.load

var testBeforeRecordedRun func() // Test hook after preparing the record file.

func compileProgram(options options, source programSource, loadDiagnostic *check.Diagnostics, outputs *buildOutputs, stderr io.Writer, signals interrupts) (code int) {
	// Replay clears the link inputs below. Cache eligibility depends on the
	// original command line.
	allowStoredResult := len(options.links) == 0
	var dir, cFile string
	var generated *os.File
	defer func() {
		if generated != nil {
			generated.Close()
		}
		if dir != "" {
			removeBuildDir(func() error { return os.RemoveAll(dir) }, code > 128)
		}
	}()
	makeDir := func() error {
		if dir != "" {
			return nil
		}
		tempRoot, err := filepath.Abs(os.TempDir())
		if err != nil {
			return err
		}
		dir, err = os.MkdirTemp(tempRoot, "chidoli-")
		return err
	}
	var args []string
	if options.replay != "" {
		if err := makeDir(); err != nil {
			return usage(stderr, err)
		}
		copyPath := filepath.Join(dir, "replay")
		if err := copyRecord(options.replay, copyPath); err != nil {
			return usage(stderr, err)
		}
		args = append(args, copyPath)
		options.links = nil
	}
	if loadDiagnostic != nil {
		fmt.Fprintln(stderr, loadDiagnostic.Format(options.source))
		return 1
	}
	frames, diagnostic, err := translateSource(options, source, nil, func() (io.Writer, error) {
		if err := makeDir(); err != nil {
			return nil, err
		}
		var err error
		cFile = filepath.Join(dir, "program.c")
		generated, err = os.Create(cFile)
		return generated, err
	})
	if interrupted := signals.pending(); interrupted != 0 {
		return interrupted
	}
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(options.source))
		return 1
	}
	if err != nil {
		return usage(stderr, err)
	}
	if err := generated.Close(); err != nil {
		return usage(stderr, err)
	}
	exe := filepath.Join(dir, "program")
	cc, lookupErr := exec.LookPath(compilerName())
	var interrupted int
	var family cCompilerFamily
	if lookupErr == nil {
		family, interrupted, err = signals.cCompilerFamily(cc, dir, stderr)
	}
	linkFlags := cCompilerFlags(options.sanitize, family, runtime.GOARCH)
	generatedFlags := generatedCFlags(linkFlags, family)
	tools := buildTools{cc, runningCompiler, runtime.GOOS + "/" + runtime.GOARCH, generatedFlags}
	var key resultKey
	var eligible bool
	if lookupErr == nil && interrupted == 0 && err == nil && allowStoredResult {
		key, eligible = tools.buildKey(options, cFile, processStart)
	}
	hit := eligible && loadStoredResult(key, exe, signals)
	if hit {
		// Inputs can change while the stored executable is being copied.
		after, ok := tools.buildKey(options, cFile, processStart)
		if !ok || after != key {
			hit, eligible = false, false
			if err := os.Remove(exe); err != nil {
				exe = filepath.Join(dir, "rebuilt")
			}
		}
	}
	var image []byte
	var stackErr error
	if lookupErr != nil {
		err = fmt.Errorf("C compiler %q: %w", compilerName(), lookupErr)
	} else if !hit && interrupted == 0 && err == nil {
		diagnostics := &compilerDiagnostics{Writer: stderr}
		interrupted, err, stackErr = signals.compileCheckedC(cc, cFile, exe, generatedFlags, linkFlags, diagnostics, frames, translateSingleLoops(options, source), options.links...)
		if eligible && !diagnostics.written && interrupted == 0 && err == nil && stackErr == nil {
			image = key.capture(exe)
		}
	}
	if outputs != nil && outputs.c != nil {
		if writeErr := outputs.c.write(cFile, false); writeErr != nil {
			return usage(stderr, writeErr)
		}
	}
	if interrupted != 0 {
		return interrupted
	}
	if err != nil {
		return usage(stderr, err)
	}
	if stackErr != nil {
		fmt.Fprintln(stderr, "internal error:", stackErr)
		return 3
	}
	if outputs == nil {
		var record *os.File
		if options.record != "" {
			if code := signals.pending(); code != 0 {
				return code
			}
			record, err = options.prepareRecord(true)
			if err != nil {
				return usage(stderr, err)
			}
			// Preserve the program's exit code even if closing the record fails.
			defer record.Close()
			if testBeforeRecordedRun != nil {
				testBeforeRecordedRun()
			}
			// 19.5: the path is still the only argument; the program writes
			// only through the descriptor.
			args = append(args, options.record)
		}
		code = signals.execute(exe, stderr, record, args...)
	} else {
		code = signals.finishBuild(stderr, func() error { return outputs.exe.write(exe, true) })
	}
	// Conservatively, run stores a result only when the program exits with 0.
	if code == 0 && image != nil {
		after, ok := tools.buildKey(options, cFile, processStart)
		if ok && after == key {
			key.publish(image, signals)
			if outputs != nil {
				return signals.pending()
			}
		}
	}
	return code
}

func removeBuildDir(remove func() error, interrupted bool) {
	for attempt := 0; remove() != nil && interrupted && attempt < 3; attempt++ {
		time.Sleep(10 * time.Millisecond)
	}
}

func (signals interrupts) finishBuild(stderr io.Writer, write func() error) int {
	if interrupted := signals.pending(); interrupted != 0 {
		return interrupted
	}
	if err := write(); err != nil {
		return usage(stderr, err)
	}
	// The output is complete, but a caller that was interrupted must see it.
	return signals.pending()
}

// translateSingleLoops returns the function that writes the C for the last
// build of rule 11.8, from the source that the first translation read.
func translateSingleLoops(options options, program programSource) func(string, map[string]bool) error {
	return func(path string, functions map[string]bool) (err error) {
		out, err := os.Create(path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, out.Close()) }()
		_, diagnostic, err := translateSource(options, program, functions, func() (io.Writer, error) { return out, nil })
		if diagnostic != nil {
			panic("a second translation of the same program was rejected")
		}
		return err
	}
}

func translateSource(options options, program programSource, singleLoops map[string]bool, openC func() (io.Writer, error)) (cgen.StackFrames, *check.Diagnostics, error) {
	var trace cgen.Recording
	if options.record != "" || options.replay != "" {
		trace = cgen.Recording{Hash: program.recordHash, Replay: options.replay != ""}
	}
	return trace.Translate(program.tree, options.source, options.virtualClock, singleLoops, &cOutput{open: openC})
}

func checkSource(opts options, source []byte, stdout, stderr io.Writer) int {
	loader := programLoader{keepTokens: !opts.cHeader}
	program, diagnostic, err := loader.loadProgram(opts.source, source, nil)
	if err != nil {
		return usage(stderr, err)
	}
	var notices []check.Notice
	if diagnostic == nil {
		if opts.cHeader {
			diagnostic, err = cgen.WriteHeader(program.tree, stdout)
			if err != nil {
				return usage(stderr, fmt.Errorf("cannot write standard output: %w", err))
			}
		} else {
			notices, diagnostic = check.Notices(program.tree, program.tokens, opts.checks, opts.layout)
		}
	}
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(opts.source))
		return 1
	}
	return writeCheckNotices(opts.source, program.tree, notices, stdout, stderr)
}

func writeCheckNotices(path string, tree *ast.Program, notices []check.Notice, stdout, stderr io.Writer) (code int) {
	if len(notices) == 0 {
		return 0
	}
	out := bufio.NewWriter(stdout)
	defer func() {
		// Flush before panic recovery in main. A write error returned by
		// the loop has already been reported.
		if err := out.Flush(); err != nil && code == 0 {
			code = usage(stderr, fmt.Errorf("cannot write standard output: %w", err))
		}
	}()
	for _, notice := range notices {
		if _, err := fmt.Fprintf(out, "%s:%d:%d: %s\n", tree.SourcePath(notice.Position, path), notice.Line, notice.Column, notice.Text); err != nil {
			return usage(stderr, fmt.Errorf("cannot write standard output: %w", err))
		}
	}
	return 0
}

type cOutput struct {
	open func() (io.Writer, error)
	out  io.Writer
}

func (w *cOutput) Write(p []byte) (int, error) {
	if w.out == nil {
		out, err := w.open()
		if err != nil {
			return 0, err
		}
		w.out = out
	}
	return w.out.Write(p)
}

type options struct {
	record, replay                       string
	links                                []string
	inputs                               []inputFile
	command, source, exe, emitC          string
	hasExe, hasC, sanitize, virtualClock bool
	formatCheck, checks, layout, noCache bool
	cHeader                              bool
}

func parseOptions(args []string) (options, error) {
	var opts options
	if len(args) == 0 || (args[0] != "build" && args[0] != "run" && args[0] != "check" && args[0] != "fmt") {
		return opts, errors.New("expected build, run, check or fmt")
	}
	opts.command, args = args[0], args[1:]
	translates := opts.command == "build" || opts.command == "run"
	seen := make(map[string]bool)
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case opts.command == "run" && (arg == "--record" || arg == "--replay"):
			if len(args) == 0 || args[0] == "" {
				return opts, fmt.Errorf("missing path for %s", arg)
			}
			if hasByteBelowSpace(args[0]) {
				return opts, fmt.Errorf("invalid path for %s: %q", arg, args[0])
			}
			if arg == "--record" {
				opts.record = args[0]
			} else {
				opts.replay = args[0]
			}
			args = args[1:]
		case translates && arg == "--link":
			if len(args) == 0 {
				return opts, errors.New("missing value for --link")
			}
			opts.links = append(opts.links, args[0])
			args = args[1:]
			continue
		case translates && arg == "--no-cache":
			opts.noCache = true
		case opts.command == "build" && (arg == "-o" || arg == "--emit-c"):
			if len(args) == 0 {
				return opts, fmt.Errorf("missing value for %s", arg)
			}
			if arg == "-o" {
				opts.exe, opts.hasExe = args[0], true
			} else {
				opts.emitC, opts.hasC = args[0], true
			}
			args = args[1:]
		case opts.command == "fmt" && arg == "--check":
			opts.formatCheck = true
		case opts.command == "check" && arg == "--checks":
			opts.checks = true
		case opts.command == "check" && arg == "--layout":
			opts.layout = true
		case opts.command == "check" && arg == "--c-header":
			opts.cHeader = true
		case translates && arg == "--sanitize":
			opts.sanitize = true
		case translates && arg == "--virtual-clock":
			opts.virtualClock = true
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("unknown option %q", arg)
		default:
			_, base := filepath.Split(arg)
			if opts.source != "" || len(base) <= len(".chi") || !strings.HasSuffix(base, ".chi") ||
				hasByteBelowSpace(arg) {
				return opts, errors.New("expected exactly one valid .chi source path")
			}
			opts.source = arg
			continue
		}
		if seen[arg] {
			return opts, fmt.Errorf("repeated option %s", arg)
		}
		seen[arg] = true
	}
	if opts.source == "" {
		return opts, errors.New("missing .chi source path")
	}
	if opts.cHeader && (opts.checks || opts.layout) {
		return opts, errors.New("--c-header conflicts with --checks and --layout")
	}
	if opts.replay != "" && (opts.record != "" || opts.virtualClock) {
		return opts, errors.New("--replay conflicts with --record and --virtual-clock")
	}
	for _, path := range opts.links {
		if err := validateLink(path); err != nil {
			return opts, err
		}
	}
	if opts.record != "" {
		_, err := opts.prepareRecord(false)
		return opts, err
	}
	if !opts.hasExe {
		opts.exe = strings.TrimSuffix(filepath.Base(opts.source), ".chi")
	}
	return opts, nil
}

func hasByteBelowSpace(path string) bool {
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 {
			return true
		}
	}
	return false
}

func validateLink(path string) error {
	switch filepath.Ext(path) {
	case ".c", ".o", ".a", ".so", ".dylib", ".tbd":
	default:
		return fmt.Errorf("invalid --link file name %q", path)
	}
	file, _, err := openRegular(path)
	if err != nil {
		return fmt.Errorf("cannot read --link file %q: %w", path, err)
	}
	return file.Close()
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("expected a regular file")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err = file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("expected a regular file")
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}
