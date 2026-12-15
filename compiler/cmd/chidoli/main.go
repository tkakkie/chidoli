package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func main() {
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
	path, err := sourcePath(args)
	if err != nil {
		fmt.Fprintln(stderr, "usage error:", err)
		return 2
	}
	source, err := readSource(path)
	if err != nil {
		fmt.Fprintf(stderr, "usage error: cannot read %q: %q\n", path, err.Error())
		return 2
	}
	tokens, diagnostic := lexer.Scan(source)
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(path))
		return 1
	}
	tree, diagnostic := parser.Parse(tokens)
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(path))
		return 1
	}
	if diagnostic := check.Check(tree); diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(path))
		return 1
	}
	fmt.Fprintln(stderr, "internal error: not implemented yet: initialization and flow")
	return 3
}

func sourcePath(args []string) (string, error) {
	if len(args) == 0 || (args[0] != "build" && args[0] != "run") {
		return "", errors.New("expected build or run")
	}
	command, args := args[0], args[1:]
	seen := make(map[string]bool)
	path := ""
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case command == "build" && (arg == "-o" || arg == "--emit-c"):
			if len(args) == 0 {
				return "", fmt.Errorf("missing value for %s", arg)
			}
			args = args[1:]
		case arg == "--sanitize" || arg == "--virtual-clock":
		case strings.HasPrefix(arg, "-"):
			return "", fmt.Errorf("unknown option %q", arg)
		default:
			_, base := filepath.Split(arg)
			if path != "" || len(base) <= len(".chi") || !strings.HasSuffix(base, ".chi") ||
				strings.IndexFunc(arg, func(r rune) bool { return r < 0x20 }) >= 0 {
				return "", errors.New("expected exactly one valid .chi source path")
			}
			path = arg
			continue
		}
		if seen[arg] {
			return "", fmt.Errorf("repeated option %s", arg)
		}
		seen[arg] = true
	}
	if path == "" {
		return "", errors.New("missing .chi source path")
	}
	return path, nil
}

func readSource(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("source must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, lexer.MaxSourceBytes+1))
}
