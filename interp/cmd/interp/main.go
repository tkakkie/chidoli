package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tkakkie/chidoli/interp"
)

// exitNotImplemented is the exit code of a program that uses `?`, `defer` or
// `extern`, which this interpreter does not run yet. It runs nothing of it.
const exitNotImplemented = 4

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	return runCLIWithOpts(args, interp.RunOptions{WriteLine: writeStdoutLine}, os.Stderr)
}

func runCLIWithOpts(args []string, opts interp.RunOptions, stderr io.Writer) int {
	signal.Ignore(syscall.SIGPIPE, syscall.SIGXFSZ)

	var filePath string
	var hasFile bool
	var virtualClock bool
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			if arg == "--virtual-clock" {
				if virtualClock {
					fmt.Fprintf(stderr, "usage error: repeated option %s\n", arg)
					return 2
				}
				virtualClock = true
				continue
			}
			fmt.Fprintf(stderr, "usage error: unknown option %s\n", arg)
			return 2
		}
		if hasFile {
			fmt.Fprintf(stderr, "usage error: more than one source file\n")
			return 2
		}
		filePath = arg
		hasFile = true
	}

	if !hasFile {
		fmt.Fprintf(stderr, "usage error: missing source file\n")
		return 2
	}
	if !validSourcePath(filePath) {
		fmt.Fprintf(stderr, "usage error: invalid source path %q\n", filePath)
		return 2
	}

	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		fmt.Fprintf(stderr, "usage error: cannot read %s\n", filePath)
		return 2
	}
	src, err := os.ReadFile(filePath)
	if err != nil {
		fmt.Fprintf(stderr, "usage error: cannot read %s: %v\n", filePath, err)
		return 2
	}

	tokens, err := interp.Lex(src)
	if err != nil {
		fmt.Fprintf(stderr, "lex error: %v\n", err)
		return 1
	}
	prog, err := interp.Parse(tokens)
	if err != nil {
		fmt.Fprintf(stderr, "parse error: %v\n", err)
		return 1
	}
	checked, err := interp.Check(prog)
	if err != nil {
		var ni *interp.NotImplementedError
		if errors.As(err, &ni) {
			fmt.Fprintf(stderr, "interp: %v\n", err)
			return exitNotImplemented
		}
		fmt.Fprintf(stderr, "check error: %v\n", err)
		return 1
	}

	opts.VirtualClock = virtualClock
	stop := interp.Run(checked, opts)
	if stop != nil {
		if stop.IsWriteErr {
			return 103
		}
		if stop.IsMemErr {
			return 104
		}
		if stop.IsInternal {
			_, _ = fmt.Fprintf(stderr, "internal: %s\n", stop.Msg)
			return 3
		}
		_, _ = fmt.Fprintf(stderr, "stop[%s] %s:%d:%d: %s\n",
			stop.Code, filePath, stop.Pos.Line, stop.Pos.Col, stop.Msg)
		return 101
	}
	return 0
}

func validSourcePath(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 {
			return false
		}
	}
	if strings.HasSuffix(p, "/") {
		return false
	}
	base := p
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		base = p[idx+1:]
	}
	return strings.HasSuffix(base, ".chi") && len(base) > len(".chi")
}

func writeStdoutLine(data []byte) error {
	for len(data) > 0 {
		n, err := syscall.Write(1, data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return err
		}
	}
	return nil
}
