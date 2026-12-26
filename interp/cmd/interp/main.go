package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/tkakkie/chidoli/interp"
)

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	return runCLIWithOpts(args, interp.RunOptions{WriteLine: writeStdoutLine}, os.Stderr)
}

func runCLIWithOpts(args []string, opts interp.RunOptions, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			// Turn an unexpected panic into an internal error (exit 3) so exit 2 is only for usage errors and unrecorded extern calls.
			msg := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(fmt.Sprint(r))
			_, _ = fmt.Fprintf(stderr, "internal: %s\n%s", msg, debug.Stack())
			code = 3
		}
	}()
	signal.Ignore(syscall.SIGPIPE, syscall.SIGXFSZ)

	var filePath string
	var hasFile bool
	var virtualClock bool
	var recordPath string
	var replay bool
	var recordVersion string
	var hasRecordVersion bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			if arg == "--virtual-clock" {
				if virtualClock {
					fmt.Fprintf(stderr, "usage error: repeated option %s\n", arg)
					return 2
				}
				virtualClock = true
				continue
			}
			if arg == "--replay" {
				if replay {
					fmt.Fprintf(stderr, "usage error: repeated option %s\n", arg)
					return 2
				}
				// The next argument is the value, whatever it is (12.2).
				i++
				if i == len(args) {
					fmt.Fprintf(stderr, "usage error: option %s without its value\n", arg)
					return 2
				}
				replay, recordPath = true, args[i]
				continue
			}
			if arg == "--record-version" {
				if hasRecordVersion {
					fmt.Fprintf(stderr, "usage error: repeated option %s\n", arg)
					return 2
				}
				i++
				if i == len(args) {
					fmt.Fprintf(stderr, "usage error: option %s without its value\n", arg)
					return 2
				}
				hasRecordVersion, recordVersion = true, args[i]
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

	if replay && virtualClock {
		fmt.Fprintf(stderr, "usage error: --replay together with --virtual-clock\n")
		return 2
	}
	if hasRecordVersion && !replay {
		fmt.Fprintf(stderr, "usage error: --record-version without --replay\n")
		return 2
	}
	if !hasFile {
		fmt.Fprintf(stderr, "usage error: missing source file\n")
		return 2
	}
	if !validPath(filePath, true) {
		fmt.Fprintf(stderr, "usage error: invalid source path %q\n", filePath)
		return 2
	}
	if replay && !validPath(recordPath, false) {
		fmt.Fprintf(stderr, "usage error: invalid replay path %q\n", recordPath)
		return 2
	}

	var rec *interp.Record
	if replay {
		ver := interp.DefaultRecordVersion
		if hasRecordVersion {
			ver = recordVersion
		}
		var err error
		rec, err = interp.OpenRecordVersion(recordPath, ver)
		if err != nil {
			fmt.Fprintf(stderr, "usage error: cannot replay %q: %v\n", recordPath, err)
			return 2
		}
		defer rec.Close()
		opts.Replay = rec
	}

	prog, err := interp.LoadProgram(filePath)
	if err != nil {
		var le *interp.LoadError
		if errors.As(err, &le) && le.IsUsage {
			fmt.Fprintf(stderr, "usage error: %s\n", le.Msg)
			return 2
		}
		fmt.Fprintf(stderr, "load error: %v\n", err)
		return 1
	}
	if rec != nil {
		rec.SetProgramHash(interp.RecordProgramHash(prog.Modules))
	}
	checked, err := interp.Check(prog)
	if err != nil {
		fmt.Fprintf(stderr, "check error: %v\n", err)
		return 1
	}

	opts.VirtualClock = virtualClock
	return exitCode(interp.Run(checked, opts), filePath, stderr)
}

// exitCode reports how the run ended and gives the exit code for it.
func exitCode(stop *interp.StopError, filePath string, stderr io.Writer) int {
	if stop == nil {
		return 0
	}
	if stop.IsWriteErr || stop.IsReadErr {
		return 103
	}
	if stop.IsMemErr {
		return 104
	}
	path := filePath
	if stop.File != "" {
		path = stop.File
	}
	if stop.IsExtern {
		_, _ = fmt.Fprintf(stderr, "interp: %s:%d:%d: %s: the interpreter calls no C function\n",
			path, stop.Pos.Line, stop.Pos.Col, stop.Msg)
		return 2
	}
	if stop.IsInternal {
		_, _ = fmt.Fprintf(stderr, "internal: %s\n", stop.Msg)
		return 3
	}
	_, _ = fmt.Fprintf(stderr, "stop[%s] %s:%d:%d: %s\n",
		stop.Code, path, stop.Pos.Line, stop.Pos.Col, stop.Msg)
	return 101
}

func validPath(p string, requireChi bool) bool {
	if p == "" || strings.HasSuffix(p, "/") {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 {
			return false
		}
	}
	if !requireChi {
		return true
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
