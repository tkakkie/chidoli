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
	path      string
	resolved  string
	created   bool
	info      os.FileInfo
	protected []*outputFile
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
	protectedSource := &outputFile{path: opts.source, info: source}
	outputs.exe.protected = []*outputFile{protectedSource}
	if outputs.c != nil {
		outputs.exe.protected = append(outputs.exe.protected, outputs.c)
		outputs.c.protected = []*outputFile{protectedSource, outputs.exe}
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
	// Keep a fork from inheriting a writable reservation descriptor.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	// Stat first so that a dangling symlink can be opened with O_EXCL at
	// its destination. Use the original path for existing file identities.
	info, err := os.Stat(out.path)
	if errors.Is(err, os.ErrNotExist) {
		err = out.createReservation()
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Stat(out.path)
		if errors.Is(err, os.ErrNotExist) {
			return out.createReservation()
		}
	}
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("output must be a regular file: %q", out.path)
		}
		out.info = info
		return nil
	}
	return err
}

// The caller holds ForkLock through the close.
func (out *outputFile) createReservation() error {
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
	// Cleanup can race between checking and removing a reservation, and
	// concurrent in-place writes can overlap when the directory forbids rename.
	for _, out := range []*outputFile{outputs.exe, outputs.c} {
		if out == nil || !out.created {
			continue
		}
		if info, err := os.Lstat(out.resolved); err == nil && os.SameFile(info, out.info) && info.Size() == 0 {
			_ = removeCreatedFile(out.resolved)
		}
	}
}

func (out *outputFile) write(input string, executable bool) error {
	from, err := os.Open(input)
	if err != nil {
		return err
	}
	defer from.Close()
	var executeBits os.FileMode
	if executable {
		binary, err := from.Stat()
		if err != nil {
			return err
		}
		executeBits = binary.Mode().Perm() & 0111
		fallback, err := out.replaceExecutable(from, executeBits)
		if !fallback {
			if err == nil {
				out.created = false
			}
			return err
		}
		if _, err := from.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}

	// Keep a fork from inheriting a writable output descriptor.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	// A FIFO swapped in after reservation must not block the open.
	const flags = os.O_WRONLY | syscall.O_NONBLOCK
	to, err := os.OpenFile(out.path, flags, 0)
	if !executable && errors.Is(err, os.ErrNotExist) {
		if !out.resolvesToDestination() {
			return out.changed()
		}
		// Another build may have removed the empty reservation it created.
		if err := out.createReservation(); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		to, err = os.OpenFile(out.path, flags, 0)
	}
	if err != nil {
		return err
	}
	defer to.Close()
	info, err := to.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return out.changed()
	}
	if executable {
		current, err := out.executableTarget()
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			return out.changed()
		}
	} else {
		latest, statErr := os.Lstat(out.resolved)
		if statErr != nil || !os.SameFile(latest, info) || !out.resolvesToDestination() || out.aliasesProtected(info) {
			return out.changed()
		}
		if !os.SameFile(info, out.info) {
			if info.Size() != 0 {
				return out.changed()
			}
			out.info, out.created = info, false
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
		after, err := to.Stat()
		if err != nil {
			return err
		}
		if err := setExecutableMode(after.Mode(), executeBits, to.Chmod); err != nil {
			return err
		}
	}
	if err := to.Close(); err != nil {
		return err
	}
	out.created = false
	return nil
}

func setExecutableMode(mode, executeBits os.FileMode, chmod func(os.FileMode) error) error {
	if mode&executeBits != executeBits || mode&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return chmod(mode.Perm() | executeBits)
	}
	return nil
}

func (out *outputFile) changed() error {
	return fmt.Errorf("output changed during build: %q", out.path)
}

func (out *outputFile) resolvesToDestination() bool {
	resolved, err := resolvePath(out.path)
	return err == nil && resolved == out.resolved
}

func (out *outputFile) aliasesProtected(info os.FileInfo) bool {
	for _, other := range out.protected {
		current, _ := os.Stat(other.path)
		if os.SameFile(info, other.info) || os.SameFile(info, current) {
			return true
		}
	}
	return false
}

// A missing target is valid: a failed build may have removed its reservation.
func (out *outputFile) executableTarget() (os.FileInfo, error) {
	if !out.resolvesToDestination() {
		return nil, out.changed()
	}
	info, err := os.Lstat(out.resolved)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || out.aliasesProtected(info) {
		return nil, out.changed()
	}
	// Access also works when the kernel refuses a writable open of a running executable.
	if err := syscall.Access(out.resolved, 2); err != nil { // W_OK
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot write %q: %w", out.path, err)
	}
	return info, nil
}

func (out *outputFile) replaceExecutable(from io.Reader, executeBits os.FileMode) (fallback bool, err error) {
	dir := filepath.Dir(out.resolved)
	if runtime.GOOS == "darwin" {
		// An ACL can permit creating a file but deny removing it.
		const removeChild = 1 << 14 // _RMFILE_OK
		if err := syscall.Access(dir, removeChild); errors.Is(err, os.ErrPermission) {
			return true, err
		}
		const deleteFile = 1 << 12 // _DELETE_OK
		if err := syscall.Access(out.resolved, deleteFile); errors.Is(err, os.ErrPermission) {
			return true, err
		}
	}
	// Register removal before taking ForkLock so ACL cleanup can start chmod.
	var temp *os.File
	defer func() {
		if temp != nil {
			if removeErr := removeCreatedFile(temp.Name()); removeErr != nil {
				fallback, err = false, errors.Join(err, removeErr)
			}
		}
	}()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	temp, err = os.CreateTemp(dir, ".chidoli-build-*")
	if err != nil {
		// The destination can be writable even if its directory is not.
		return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS), err
	}
	defer temp.Close()
	if _, err := io.Copy(temp, from); err != nil {
		return false, errors.Join(err, temp.Close())
	}
	target, err := out.executableTarget()
	if err != nil {
		return false, errors.Join(err, temp.Close())
	}
	if target == nil {
		target = out.info
	}
	info, err := temp.Stat()
	if err != nil {
		return false, errors.Join(err, temp.Close())
	}
	wanted := owner(target)
	if owner(info) != wanted {
		if err := temp.Chown(wanted.uid, wanted.gid); err != nil {
			temp.Close()
			return true, err
		}
	}
	if err := errors.Join(temp.Chmod(target.Mode().Perm()|executeBits), temp.Close()); err != nil {
		return false, err
	}
	err = os.Rename(temp.Name(), out.resolved)
	if err == nil {
		temp = nil
	}
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EBUSY), err
}

// Call without ForkLock held because ACL cleanup may start chmod.
func removeCreatedFile(path string) error {
	err := os.Remove(path)
	if runtime.GOOS == "darwin" && errors.Is(err, os.ErrPermission) {
		// A file-inherited ACL can deny renaming and removing our own file.
		if chmodErr := exec.Command("/bin/chmod", "-N", path).Run(); chmodErr != nil {
			return errors.Join(err, chmodErr)
		}
		err = os.Remove(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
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
