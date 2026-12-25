package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

var errMissingRetryDefinition = errors.New("missing C function definition for stack frame retry")

func (signals interrupts) compileCheckedC(cc, source, exe string, generatedFlags, linkFlags []string, stderr io.Writer,
	frames cgen.StackFrames, translateSingle func(path string, functions map[string]bool) error, links ...string) (interrupted int, err, stackErr error) {
	dir := filepath.Dir(source)
	inputs, interrupted, err := signals.compileLinkInputs(cc, dir, stderr, linkFlags, links)
	if interrupted != 0 || err != nil {
		return interrupted, err, nil
	}
	// compile compiles source and checks its frames. With link inputs it makes
	// only an object, which finish links; otherwise it makes image.
	compile := func(source, image string, stderr io.Writer) (object string, failures []stackFrameFailure, interrupted int, err, stackErr error) {
		reportBase := image
		if len(inputs) == 0 {
			interrupted, err = signals.linkC(cc, source, image, stderr, generatedFlags, nil)
		} else {
			// LTO can write a report at the executable's report path.
			// Check the generated object's reports before starting the linker.
			reportBase = filepath.Join(filepath.Dir(source), "generated")
			object = reportBase + ".o"
			args := append(generatedFlags, "-c", source, "-o", object)
			interrupted, err = signals.invokeCC(cc, filepath.Dir(source), stderr, args)
		}
		if interrupted != 0 || err != nil {
			return object, nil, interrupted, err, nil
		}
		// Clang uses the output name. GCC can append the source stem.
		stem := strings.TrimSuffix(filepath.Base(source), ".c")
		failures, stackErr = checkStackReports(frames, source, reportBase+".su", reportBase+"-"+stem+".su")
		return object, failures, 0, nil, stackErr
	}
	// The last step with --link is not part of the compilation whose diagnostics
	// 11.8 speaks of: it is the same with and without the marks.
	finish := func(object, image string) (int, error, error) {
		if object != "" {
			interrupted, err := signals.linkC(cc, object, exe, stderr, linkFlags, inputs)
			return interrupted, err, nil
		}
		if image != exe {
			return 0, os.Rename(image, exe), nil
		}
		return 0, nil, nil
	}
	if len(frames.Inline) != 0 {
		// Whatever fails here, the builds below decide, and only they report.
		inlineDir := filepath.Join(dir, "inline")
		inlined, image := filepath.Join(inlineDir, filepath.Base(source)), filepath.Join(inlineDir, filepath.Base(exe))
		var output bytes.Buffer
		var object string
		var failures []stackFrameFailure
		var stackErr error
		err := os.Mkdir(inlineDir, 0700)
		if err == nil {
			err = writeInline(source, inlined, frames.Inline)
		}
		if err == nil {
			object, failures, interrupted, err, stackErr = compile(inlined, image, &output)
			if interrupted != 0 {
				return interrupted, nil, nil
			}
		}
		if err == nil && stackErr == nil && len(failures) == 0 && output.Len() == 0 {
			return finish(object, image)
		}
		// Make room: the space for temporary files may be what was missing.
		_ = os.RemoveAll(inlineDir)
		missing := slices.ContainsFunc(failures, func(f stackFrameFailure) bool { return f.missing })
		if err != nil || stackErr != nil || output.Len() != 0 || missing {
			// The next build may not have this failure, so this one stores
			// no result (12.9), as after a diagnostic.
			if diagnostics, ok := stderr.(*compilerDiagnostics); ok {
				diagnostics.written = true
			}
		}
	}
	original, image := source, exe
	for attempt := range 3 {
		object, failures, interrupted, err, stackErr := compile(source, image, stderr)
		if interrupted != 0 || err != nil || stackErr != nil {
			return interrupted, err, stackErr
		}
		if len(failures) == 0 {
			return finish(object, image)
		}
		marked := make(map[string]bool)
		for _, failure := range failures {
			// Only Chidoli functions can be retried (11.8).
			if frames.Costs[failure.name] <= 0 {
				return 0, nil, failure.err
			}
			marked[failure.name] = true
		}
		if attempt == 2 {
			return 0, nil, failures[0].err
		}
		if attempt == 0 {
			clear(marked)
		}
		// Keep the first C for output and the result key. Use a fresh
		// directory so the reports are only from the current compilation.
		dir = filepath.Join(dir, "retry")
		if err := os.Mkdir(dir, 0700); err != nil {
			return 0, err, nil
		}
		source = filepath.Join(dir, filepath.Base(original))
		unmarked := original
		if len(marked) != 0 {
			unmarked = filepath.Join(dir, "single.c")
			if err := translateSingle(unmarked, marked); err != nil {
				return 0, err, nil
			}
		}
		if err := writeStackRetry(unmarked, source, frames.Costs, marked); err != nil {
			if errors.Is(err, errMissingRetryDefinition) {
				return 0, nil, err
			}
			return 0, err, nil
		}
		image = filepath.Join(dir, filepath.Base(exe))
	}
	panic("unreachable stack check")
}

// writeInline copies the C at source with functions marked to be always inlined.
func writeInline(source, marked string, functions map[string]bool) error {
	return rewriteC(source, marked, "", func(line string) string {
		if name, definition := cgen.InlineDefinition(line); functions[name] {
			return definition
		}
		return line
	})
}

func writeStackRetry(source, retry string, costs map[string]int64, marked map[string]bool) error {
	preamble := ""
	if len(marked) != 0 {
		// Clang also defines __GNUC__.
		preamble = `#if defined(__clang__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optnone))
#elif defined(__GNUC__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optimize("O0")))
#else
#define CHD_STACK_UNOPTIMIZED
#endif
`
	}
	seen := make(map[string]bool)
	err := rewriteC(source, retry, preamble, func(line string) string {
		name, definition := cgen.StackRetryDefinition(line)
		if costs[name] <= 0 {
			return line
		}
		seen[name] = true
		if marked[name] {
			return "CHD_STACK_UNOPTIMIZED " + definition
		}
		return definition
	})
	if err != nil {
		return err
	}
	for name, cost := range costs {
		if cost > 0 && !seen[name] {
			return errMissingRetryDefinition
		}
	}
	return nil
}

// rewriteC copies the C at source, after preamble, with each line changed by rewrite.
func rewriteC(source, target, preamble string, rewrite func(line string) string) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	reader, writer := bufio.NewReader(in), bufio.NewWriter(out)
	if _, err := writer.WriteString(preamble); err != nil {
		return err
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if _, err := writer.WriteString(rewrite(line)); err != nil {
			return err
		}
		if err == io.EOF {
			return writer.Flush()
		}
	}
}

type stackFrameFailure struct {
	name    string
	err     error
	missing bool
}

type stackUsage struct {
	exact, seen bool
	total       int64
	err         error
}

func checkStackReports(frames cgen.StackFrames, source string, paths ...string) ([]stackFrameFailure, error) {
	usage := make(map[string]stackUsage)
	for _, path := range paths {
		if err := checkStackReport(path, source, frames, usage); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var failures []stackFrameFailure
	add := func(name string, exact bool) {
		u := usage[name]
		missing := exact && !u.exact || !u.seen
		if missing {
			u.err = fmt.Errorf("missing C stack usage report for %s", name)
		}
		if u.err != nil {
			failures = append(failures, stackFrameFailure{name, u.err, missing})
		}
	}
	for name, cost := range frames.Costs {
		add(name, cost > 0)
	}
	for name := range frames.Columns {
		add(name, false)
	}
	slices.SortFunc(failures, func(a, b stackFrameFailure) int { return strings.Compare(a.name, b.name) })
	return failures, nil
}

func checkStackReport(path, source string, frames cgen.StackFrames, usage map[string]stackUsage) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	if strings.ContainsAny(source, "\t\n") {
		lines.Split(stackReportLines(source))
	}
	for lines.Scan() {
		fields := strings.Split(lines.Text(), "\t")
		location := fields[0]
		symbol := location[strings.LastIndexByte(location, ':')+1:]
		// Copies and pieces have a nonempty suffix after the first dot.
		name, suffix, copy := strings.Cut(symbol, ".")
		cost, checked := frames.Costs[name]
		column := frames.Columns[name]
		if copy && suffix == "" || !checked && !column && !frames.Runtime[name] {
			return fmt.Errorf("unknown C stack usage symbol %s", symbol)
		}
		if !checked && !column {
			continue
		}
		if len(fields) != 3 {
			return fmt.Errorf("invalid C stack usage record for %s", symbol)
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("invalid C stack frame size %q for %s", fields[1], symbol)
		}
		u := usage[name]
		u.exact = u.exact || !copy
		u.seen = true
		limit := 4 * cost
		switch {
		case column:
			limit = 4 << 10
		case cost == 0:
			limit = 16 << 10 // External wrapper (19.2).
		}
		var failure error
		switch fields[2] {
		case "static", "dynamic,bounded":
			if cost > 0 || column {
				// Compare before adding so oversized reports cannot overflow.
				if size > limit-u.total-16 {
					failure = fmt.Errorf("C stack frames for %s exceed their limit (adding %s: %d bytes plus 16 to %d bytes, limit %d)", name, symbol, size, u.total, limit)
				} else {
					u.total += size + 16
				}
			} else if size > limit {
				failure = fmt.Errorf("C stack frame for %s exceeds its limit (%d bytes, limit %d)", symbol, size, limit)
			}
		case "dynamic":
			failure = fmt.Errorf("C stack frame for %s is unbounded", symbol)
		default:
			failure = fmt.Errorf("unknown C stack usage qualifier %q for %s", fields[2], symbol)
		}
		if u.err == nil {
			u.err = failure
		}
		usage[name] = u
	}
	return lines.Err()
}

// Drivers can copy TMPDIR verbatim. Clang can omit the directory prefix
// shared with the working directory.
// Only skip the known path at the start of a record, keeping its final colon.
func stackReportLines(source string) bufio.SplitFunc {
	prefixes := [][]byte{[]byte(source + ":")}
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, source); err == nil {
			for strings.HasPrefix(rel, "../") {
				rel = rel[3:]
			}
			prefixes = append(prefixes, []byte(rel+":"))
		}
	}
	return func(data []byte, atEOF bool) (int, []byte, error) {
		for _, prefix := range prefixes {
			if !atEOF && len(data) < len(prefix) && bytes.HasPrefix(prefix, data) {
				return 0, nil, nil
			}
			if bytes.HasPrefix(data, prefix) {
				skip := len(prefix) - 1
				n, line, err := bufio.ScanLines(data[skip:], atEOF)
				return skip + n, line, err
			}
		}
		return bufio.ScanLines(data, atEOF)
	}
}
