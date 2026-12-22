package main

import (
	"bufio"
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

func (signals interrupts) compileCheckedC(cc, source, exe string, sanitize bool, stderr io.Writer,
	costs map[string]int64, links ...string) (interrupted int, err, stackErr error) {
	dir := filepath.Dir(source)
	args := cCompilerFlags(sanitize)
	// Reuse these inputs when a stack frame check requires recompiling the generated C.
	inputs, interrupted, err := signals.compileLinkInputs(cc, dir, stderr, args, links)
	if interrupted != 0 || err != nil {
		return interrupted, err, nil
	}
	image := exe
	for attempt := range 2 {
		interrupted, err = signals.linkC(cc, source, image, stderr, args, inputs)
		if interrupted != 0 || err != nil {
			return interrupted, err, nil
		}
		failures, err := checkStackReports(dir, costs)
		if err != nil {
			return 0, nil, err
		}
		if len(failures) == 0 {
			if image != exe {
				return 0, os.Rename(image, exe), nil
			}
			return 0, nil, nil
		}
		if attempt == 1 {
			return 0, nil, failures[0].err
		}
		marked := make(map[string]bool)
		for _, failure := range failures {
			if costs[failure.name] != 0 {
				marked[failure.name] = true
			}
		}
		if len(marked) == 0 {
			return 0, nil, failures[0].err
		}
		// Keep the original C for output and the result key. A fresh
		// directory also keeps the first compilation's reports out of the
		// second check.
		dir = filepath.Join(dir, "retry")
		if err := os.Mkdir(dir, 0700); err != nil {
			return 0, err, nil
		}
		retry := filepath.Join(dir, filepath.Base(source))
		if err := writeStackRetry(source, retry, marked); err != nil {
			return 0, err, nil
		}
		if len(marked) != 0 {
			return 0, nil, errors.New("missing C function definition for stack frame retry")
		}
		source = retry
		image = filepath.Join(dir, filepath.Base(exe))
	}
	panic("unreachable stack check")
}

// writeStackRetry removes each function from marked when it finds its definition.
func writeStackRetry(source, retry string, marked map[string]bool) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(retry)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	reader, writer := bufio.NewReader(in), bufio.NewWriter(out)
	// Test Clang first because it also defines __GNUC__.
	const preamble = `#if defined(__clang__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optnone))
#elif defined(__GNUC__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optimize("O0")))
#else
#define CHD_STACK_UNOPTIMIZED
#endif
`
	if _, err := writer.WriteString(preamble); err != nil {
		return err
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if name, definition := cgen.StackRetryDefinition(line); name != "" && marked[name] {
			if _, err := writer.WriteString("CHD_STACK_UNOPTIMIZED "); err != nil {
				return err
			}
			line = definition
			delete(marked, name)
		}
		if _, err := writer.WriteString(line); err != nil {
			return err
		}
		if err == io.EOF {
			break
		}
	}
	return writer.Flush()
}

type stackFrameFailure struct {
	name string
	err  error
}

func checkStackReports(dir string, costs map[string]int64) ([]stackFrameFailure, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var failures []stackFrameFailure
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".su") {
			continue
		}
		if err := checkStackReport(filepath.Join(dir, entry.Name()), costs, seen, &failures); err != nil {
			return nil, err
		}
	}
	var missing []string
	for name := range costs {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		slices.Sort(missing)
		return nil, fmt.Errorf("missing C stack usage report for %s", missing[0])
	}
	return failures, nil
}

func checkStackReport(path string, costs map[string]int64, seen map[string]bool, failures *[]stackFrameFailure) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		fields := strings.Split(lines.Text(), "\t")
		location := fields[0]
		symbol := location[strings.LastIndexByte(location, ':')+1:]
		// GCC can also report optimized clones such as .constprop.N.
		name, _, _ := strings.Cut(symbol, ".")
		cost, ok := costs[name]
		if !ok {
			continue
		}
		if len(fields) != 3 {
			return fmt.Errorf("invalid C stack usage record for %s", symbol)
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("invalid C stack frame size %q for %s", fields[1], symbol)
		}
		limit := 4*cost - 16
		if cost == 0 {
			limit = 16 << 10 // External wrapper (19.2).
		}
		seen[name] = true
		var failure error
		switch fields[2] {
		case "static", "dynamic,bounded":
			if size > limit {
				failure = fmt.Errorf("C stack frame for %s exceeds its limit (%d bytes, limit %d)", symbol, size, limit)
			}
		case "dynamic":
			failure = fmt.Errorf("C stack frame for %s is unbounded", symbol)
		default:
			failure = fmt.Errorf("unknown C stack usage qualifier %q for %s", fields[2], symbol)
		}
		if failure != nil {
			*failures = append(*failures, stackFrameFailure{name, failure})
		}
	}
	return lines.Err()
}
