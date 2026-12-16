package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func usage(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "usage error:", err)
	return 2
}

type outputFile struct {
	path     string
	resolved string
	created  bool
	info     os.FileInfo
}

type buildOutputs struct {
	exe, c *outputFile
}

func reserveOutputs(opts options) (*buildOutputs, error) {
	paths := []string{opts.source, opts.exe}
	if opts.hasC {
		paths = append(paths, opts.emitC)
	}
	resolved := make(map[string]bool, len(paths))
	names := make([]string, len(paths))
	for i, path := range paths {
		name, err := resolvePath(path)
		if err != nil {
			return nil, err
		}
		if resolved[name] {
			return nil, fmt.Errorf("source and output paths must name distinct files: %q", path)
		}
		resolved[name] = true
		names[i] = name
	}

	source, err := os.Stat(opts.source)
	if err != nil {
		return nil, err
	}
	outputs := &buildOutputs{exe: &outputFile{path: opts.exe, resolved: names[1]}}
	if opts.hasC {
		outputs.c = &outputFile{path: opts.emitC, resolved: names[2]}
	}
	prior := []os.FileInfo{source}
	for _, out := range []*outputFile{outputs.exe, outputs.c} {
		if out == nil {
			continue
		}
		err := out.reserve()
		if err == nil {
			for _, info := range prior {
				if os.SameFile(out.info, info) {
					err = fmt.Errorf("source and output paths must name distinct files: %q", out.path)
					break
				}
			}
		}
		if err != nil {
			outputs.cleanup()
			return nil, err
		}
		prior = append(prior, out.info)
	}
	return outputs, nil
}

// Resolve components in lookup order, including dangling symlinks. Cleaning
// the path first would let a '..' erase a symlink before following its target.
func resolvePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty output path")
	}
	resolved := string(filepath.Separator)
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// The environment's PWD may itself be a symbolic path.
		resolved, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			return "", err
		}
	}
	remaining := strings.Split(path, string(filepath.Separator))
	links := 0
	for len(remaining) > 0 {
		part := remaining[0]
		remaining = remaining[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		name := filepath.Join(resolved, part)
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			if len(remaining) != 0 {
				return "", err
			}
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			if len(remaining) != 0 && !info.IsDir() {
				return "", fmt.Errorf("path component is not a directory: %q", name)
			}
			resolved = name
			continue
		}
		links++
		if links > 40 {
			return "", fmt.Errorf("too many symbolic links in %q", path)
		}
		target, err := os.Readlink(name)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			resolved = string(filepath.Separator)
		}
		remaining = append(strings.Split(target, string(filepath.Separator)), remaining...)
	}
	return resolved, nil
}

func (out *outputFile) reserve() error {
	// Stat first so that a dangling symlink can be opened with O_EXCL at
	// its destination. Use the original path for existing file identities.
	info, err := os.Stat(out.path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("output must be a regular file: %q", out.path)
		}
		out.info = info
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Keep a fork from inheriting a writable reservation descriptor.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	file, err := os.OpenFile(out.resolved, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return err
	}
	out.created = true
	out.info, err = file.Stat()
	closeErr := file.Close()
	return errors.Join(err, closeErr)
}

func (outputs *buildOutputs) cleanup() {
	for _, out := range []*outputFile{outputs.exe, outputs.c} {
		if out == nil || !out.created {
			continue
		}
		if info, err := os.Stat(out.resolved); err == nil && out.info != nil && os.SameFile(info, out.info) {
			_ = os.Remove(out.resolved)
		}
	}
}

func (out *outputFile) write(input string, executable bool) error {
	from, err := os.Open(input)
	if err != nil {
		return err
	}
	defer from.Close()
	// A forked child can keep the output busy until exec closes its inherited
	// descriptor. Hold the lock from before open until after close.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	// A FIFO swapped in after reservation must not block the open.
	to, openErr := os.OpenFile(out.path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	var info os.FileInfo
	switch {
	case openErr == nil:
		defer to.Close()
		info, err = to.Stat()
	case executable && errors.Is(openErr, syscall.ETXTBSY):
		// A running executable can be renamed over even where the
		// kernel refuses to open it for writing. Still check write access.
		if err := syscall.Access(out.path, 2); err != nil { // W_OK
			return fmt.Errorf("cannot write %q: %w", out.path, err)
		}
		info, err = os.Stat(out.path)
	default:
		return openErr
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, out.info) {
		return fmt.Errorf("output changed during build: %q", out.path)
	}
	var mode os.FileMode
	if executable {
		binary, err := from.Stat()
		if err != nil {
			return err
		}
		mode = info.Mode() | binary.Mode().Perm()&0111
		fallback, err := out.replaceExecutable(from, mode)
		if !fallback {
			if err == nil {
				out.created = false
			}
			return err
		}
		if openErr != nil {
			return openErr
		}
	}
	if err := to.Truncate(0); err != nil {
		return err
	}
	n, err := io.Copy(to, from)
	if !executable && n != 0 {
		out.created = false
	}
	if err != nil {
		return err
	}
	if executable {
		if err := to.Chmod(mode); err != nil {
			return err
		}
	}
	if err := to.Close(); err != nil {
		return err
	}
	out.created = false
	return nil
}

func (out *outputFile) replaceExecutable(from *os.File, mode os.FileMode) (fallback bool, err error) {
	temp, err := os.CreateTemp(filepath.Dir(out.resolved), ".chidoli-build-*")
	if err != nil {
		// The destination can be writable even if its directory is not.
		return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS), err
	}
	defer func() {
		if err != nil {
			os.Remove(temp.Name())
		}
	}()
	_, writeErr := io.Copy(temp, from)
	if writeErr == nil {
		writeErr = temp.Chmod(mode)
	}
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return false, err
	}
	current, err := os.Stat(out.path)
	if err != nil || !os.SameFile(current, out.info) {
		return false, fmt.Errorf("output changed during build: %q", out.path)
	}
	target, err := os.Lstat(out.resolved)
	if err != nil || !os.SameFile(target, out.info) {
		return false, fmt.Errorf("output changed during build: %q", out.path)
	}
	return false, os.Rename(temp.Name(), out.resolved)
}

func (signals interrupts) compileC(source, exe string, sanitize bool, stderr io.Writer) (int, error) {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	args := []string{
		"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
		"-fno-optimize-sibling-calls", "-fno-finite-loops", "-fstack-usage", "-pthread",
	}
	if runtime.GOARCH == "amd64" {
		args = append(args, "-mno-red-zone")
	}
	if runtime.GOOS == "linux" {
		args = append(args, "-fstack-clash-protection")
	}
	if sanitize {
		args = append(args, "-fsanitize=undefined,float-cast-overflow", "-fno-sanitize-recover=all")
	}
	// Keep the compiler's working directory so relative CC paths resolve
	// as specified. Clang and GCC place the report beside the executable.
	cmd := exec.Command(cc, append(args, source, "-o", exe, "-lm")...)
	// The driver can also pass paths for its own temporary files to tools.
	cmd.Env = append(os.Environ(), "TMPDIR="+filepath.Dir(source))
	cmd.Stdout, cmd.Stderr = stderr, stderr
	code, err := signals.runChild(cmd)
	if code != 0 {
		return code, nil
	}
	if err != nil {
		return 0, fmt.Errorf("C compiler %q: %w", cc, err)
	}
	return 0, nil
}

func checkStackReports(dir string, costs map[string]int64) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".su") {
			continue
		}
		if err := checkStackReport(filepath.Join(dir, entry.Name()), costs, seen); err != nil {
			return err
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
		return fmt.Errorf("missing C stack usage report for %s", missing[0])
	}
	return nil
}

func checkStackReport(path string, costs map[string]int64, seen map[string]bool) error {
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
		switch fields[2] {
		case "static", "dynamic,bounded":
		case "dynamic":
			return fmt.Errorf("C stack frame for %s is unbounded", symbol)
		default:
			return fmt.Errorf("unknown C stack usage qualifier %q for %s", fields[2], symbol)
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("invalid C stack frame size %q for %s", fields[1], symbol)
		}
		if limit := 4*cost - 16; size > limit {
			return fmt.Errorf("C stack frame for %s exceeds its limit (%d bytes, limit %d)", symbol, size, limit)
		}
		seen[name] = true
	}
	return lines.Err()
}

type interrupts <-chan os.Signal

func (signals interrupts) pending() int {
	select {
	case sig := <-signals:
		return 128 + int(sig.(syscall.Signal))
	default:
		return 0
	}
}

func (signals interrupts) runChild(cmd *exec.Cmd) (int, error) {
	if code := signals.pending(); code != 0 {
		return code, nil
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	code := 0
	for {
		select {
		case err := <-done:
			if code == 0 {
				code = signals.pending()
			}
			return code, err
		case sig := <-signals:
			// Leave the child in the terminal's process group and direct
			// forwarded signals only to this child.
			_ = cmd.Process.Signal(sig)
			if code == 0 {
				code = 128 + int(sig.(syscall.Signal))
			}
		}
	}
}

func (signals interrupts) execute(exe string, stderr io.Writer) int {
	cmd := exec.Command(exe)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
	code, err := signals.runChild(cmd)
	if cmd.Process == nil && code != 0 {
		return code
	}
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	return usage(stderr, err)
}
