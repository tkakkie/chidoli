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
	path        string
	resolved    string
	created     bool
	info        os.FileInfo
	reservation *os.File
	protected   []outputFile
	chmod       func(os.FileMode) error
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
	results := findResultsDirectory()
	for i, path := range paths {
		name, err := resolvePath(path)
		if i != 0 {
			if conflict := results.checkOutput(path, name); conflict != nil {
				return nil, conflict
			}
		}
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
	outputs.exe.protected = []outputFile{{path: opts.source, info: source}}
	for _, path := range opts.links {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		prior = append(prior, info)
		outputs.exe.protected = append(outputs.exe.protected, outputFile{path: path, info: info})
	}
	for _, out := range []*outputFile{outputs.exe, outputs.c} {
		if out == nil {
			continue
		}
		err := out.reserve()
		if err == nil {
			err = results.checkOpenedOutput(out.path, out.resolved, out.info)
		}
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
	if outputs.c != nil {
		outputs.exe.protected = append(outputs.exe.protected, *outputs.c)
	}
	return outputs, nil
}

// Resolve components in lookup order, including dangling symlinks. Cleaning
// the path first would let a '..' erase a symlink before following its target.
func resolvePath(path string) (string, error) {
	return resolvePathComponents(path, false)
}

func resolvePathComponents(path string, allowMissingParents bool) (string, error) {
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
			if !allowMissingParents && len(remaining) != 0 {
				return "", err
			}
			resolved = name
			continue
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

func (out *outputFile) createReservation() error {
	// Keep a fork from inheriting a writable reservation descriptor.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if runtime.GOOS == "darwin" {
		// Keep a read-only descriptor from creation for ACL cleanup. An
		// inherited ACL may deny reopening the reservation for reading.
		flags = os.O_RDONLY | os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(out.resolved, flags, 0666)
	if err != nil {
		return err
	}
	out.created = true
	out.info, err = file.Stat()
	if runtime.GOOS == "darwin" {
		out.reservation = file
		return err
	}
	closeErr := file.Close()
	return errors.Join(err, closeErr)
}

func (outputs *buildOutputs) cleanup() {
	// Cleanup can race between checking and removing a reservation, and
	// concurrent in-place writes can overlap when the directory forbids rename.
	for _, out := range []*outputFile{outputs.exe, outputs.c} {
		if out == nil {
			continue
		}
		if out.created && out.info != nil {
			_ = removeCreatedFile(out.resolved, out.info, out.reservation, true)
		}
		if out.reservation != nil {
			_ = out.reservation.Close()
			out.reservation = nil
		}
	}
}

func (out *outputFile) write(input string, executable bool) (err error) {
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
	to, err := os.OpenFile(out.path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	refreshReservation := false
	defer func() {
		if refreshReservation {
			// A failed write can change the inode of an empty ExFAT file.
			// Take its identity from the verified descriptor before closing it.
			if latest, statErr := to.Stat(); statErr == nil {
				out.info = latest
			}
		}
		if closeErr := to.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			out.created = false
		}
	}()
	info, err := to.Stat()
	if err != nil {
		return err
	}
	current := out.info
	if executable {
		current, err = out.executableTarget()
	} else if latest, statErr := os.Stat(out.path); statErr != nil || !os.SameFile(latest, current) {
		return out.changed()
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, current) {
		return out.changed()
	}
	// The executable fallback can also open another build's output.
	refreshReservation = out.created && os.SameFile(info, out.info)
	if err := to.Truncate(0); err != nil {
		return err
	}
	if _, err := io.Copy(to, from); err != nil {
		return err
	}
	if executable {
		after, err := to.Stat()
		if err != nil {
			return err
		}
		chmod := to.Chmod
		if out.chmod != nil {
			chmod = out.chmod
		}
		if err := setExecutableMode(after.Mode(), executeBits, chmod); err != nil {
			return err
		}
	}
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

// A missing target is valid: a failed build may have removed its reservation.
func (out *outputFile) executableTarget() (os.FileInfo, error) {
	resolved, err := resolvePath(out.path)
	if err != nil || resolved != out.resolved {
		return nil, out.changed()
	}
	info, err := os.Lstat(resolved)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, out.changed()
	}
	for _, other := range out.protected {
		current, _ := os.Stat(other.path)
		if os.SameFile(info, other.info) || os.SameFile(info, current) {
			return nil, out.changed()
		}
	}
	// Access also works when the kernel refuses a writable open of a running executable.
	if err := syscall.Access(resolved, 2); err != nil { // W_OK
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot write %q: %w", out.path, err)
	}
	return info, nil
}

func (out *outputFile) replaceExecutable(from io.Reader, executeBits os.FileMode) (fallback bool, err error) {
	dir := filepath.Dir(out.resolved)
	const deleteFile = 1 << 12 // _DELETE_OK
	if runtime.GOOS == "darwin" {
		// An ACL can permit creating a file but deny removing it.
		const removeChild = 1 << 14 // _RMFILE_OK
		if err := syscall.Access(dir, removeChild); errors.Is(err, os.ErrPermission) {
			return true, err
		}
		if err := syscall.Access(out.resolved, deleteFile); errors.Is(err, os.ErrPermission) {
			return true, err
		}
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	temp, err := os.CreateTemp(dir, ".chidoli-build-*")
	if err != nil {
		// The destination can be writable even if its directory is not.
		return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS), err
	}
	identity, cleanupFile, err := replacementIdentity(temp)
	writerOpen := true
	defer func() {
		if cleanupFile != nil {
			defer cleanupFile.Close()
		}
		if err != nil {
			if removeErr := removeReplacement(temp, identity, cleanupFile, writerOpen); removeErr != nil {
				fallback, err = false, errors.Join(err, removeErr)
			}
		}
		if writerOpen {
			err = errors.Join(err, temp.Close())
		}
	}()
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(temp, from); err != nil {
		return false, err
	}
	target, err := out.executableTarget()
	if err != nil {
		return false, err
	}
	if target == nil {
		target = out.info
	}
	info, err := temp.Stat()
	if err != nil {
		return false, err
	}
	wanted := owner(target)
	if owner(info) != wanted {
		if err := temp.Chown(wanted.uid, wanted.gid); err != nil {
			return true, err
		}
	}
	if err := temp.Chmod(target.Mode().Perm() | executeBits); err != nil {
		return false, err
	}
	if runtime.GOOS == "darwin" && cleanupFile == nil {
		// If an inherited ACL denies rename, keep the writer open for cleanup.
		if err := syscall.Access(temp.Name(), deleteFile); errors.Is(err, os.ErrPermission) {
			return true, err
		}
	}
	// Close the writer before publishing so the executable can run immediately.
	identity, err = statReplacement(temp)
	if err != nil {
		return false, err
	}
	writerOpen = false
	if err := temp.Close(); err != nil {
		return false, err
	}
	err = os.Rename(temp.Name(), out.resolved)
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EBUSY), err
}

var (
	openReplacementForCleanup = os.OpenFile
	statReplacement           = (*os.File).Stat
)

func replacementIdentity(temp *os.File) (os.FileInfo, *os.File, error) {
	identity, err := statReplacement(temp)
	if err != nil || runtime.GOOS != "darwin" {
		return identity, nil, err
	}
	// Reopen while the creating descriptor still pins the file. O_NOFOLLOW
	// rejects symlinks, O_NONBLOCK avoids waiting on a FIFO, and SameFile
	// rejects a different inode. The read-only descriptor can stay open
	// after the writer closes, including when the executable is published.
	// If an inherited ACL denies reopening, callers can clean up through
	// the creating descriptor while it is still open.
	file, err := openReplacementForCleanup(temp.Name(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return identity, nil, nil
	}
	info, err := statReplacement(file)
	if err == nil && os.SameFile(info, identity) {
		return identity, file, nil
	}
	file.Close()
	return identity, nil, nil
}

func removeReplacement(temp *os.File, identity os.FileInfo, cleanupFile *os.File, writerOpen bool) error {
	if writerOpen {
		// The first write can change the inode on FAT volumes. Refresh it
		// through the writer even if the write failed after writing some bytes.
		var err error
		identity, err = statReplacement(temp)
		if err != nil {
			return err
		}
		cleanupFile = temp
	}
	return removeCreatedFile(temp.Name(), identity, cleanupFile, false)
}

func removeCreatedFile(path string, identity os.FileInfo, file *os.File, emptyOnly bool) error {
	var clearACL func() error
	if file != nil {
		clearACL = func() error {
			return clearExtendedACL(file)
		}
	}
	return removeCreatedFileWithACL(path, identity, file, emptyOnly, os.Remove, clearACL)
}

func retryACLRemoval(clearACL func() error) error {
	for attempt := 1; ; attempt++ {
		err := clearACL()
		if attempt == 3 || !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func removeCreatedFileWithACL(path string, identity os.FileInfo, file *os.File, emptyOnly bool, unlink func(string) error, clearACL func() error) error {
	if identity == nil {
		return nil
	}
	matchesCreatedFile := func() (bool, error) {
		info, err := os.Lstat(path)
		return err == nil && os.SameFile(info, identity) && (!emptyOnly || info.Size() == 0), err
	}
	remove := func() error {
		matches, err := matchesCreatedFile()
		if err != nil || !matches {
			return err
		}
		return unlink(path)
	}
	err := remove()
	if runtime.GOOS == "darwin" && clearACL != nil && errors.Is(err, os.ErrPermission) {
		// A file-inherited ACL can deny renaming and removing our own file.
		matches, statErr := matchesCreatedFile()
		if errors.Is(statErr, os.ErrNotExist) || (statErr == nil && !matches) {
			return nil
		}
		if statErr != nil && !errors.Is(statErr, os.ErrPermission) {
			return errors.Join(err, statErr)
		}
		if statErr != nil && emptyOnly {
			info, fileErr := file.Stat()
			if fileErr != nil {
				return errors.Join(err, fileErr)
			}
			if !os.SameFile(info, identity) || info.Size() != 0 {
				return nil
			}
		}
		// The ACL can also deny stat. Clear it through the descriptor and
		// require a matching pathname before trying to remove the file.
		if aclErr := retryACLRemoval(clearACL); aclErr != nil {
			return errors.Join(err, aclErr)
		}
		// Publication can replace or fill the reservation while the ACL is cleared.
		err = remove()
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func compilerName() string {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	return cc
}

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
		// Match user and column helper definitions. Declarations end with
		// a semicolon, and wrapper definitions are never in marked.
		const used = "static __attribute__((used)) "
		const noinline = "__attribute__((noinline)) "
		if tail, ok := strings.CutPrefix(line, used); ok && strings.HasSuffix(tail, ") {\n") {
			tail = strings.TrimPrefix(tail, noinline)
			tail = strings.TrimPrefix(tail, "__attribute__((const)) ")
			tail, inline := strings.CutPrefix(tail, "inline ")
			head, _, _ := strings.Cut(tail, "(")
			name := head[strings.LastIndexByte(head, ' ')+1:]
			if marked[name] {
				if _, err := writer.WriteString("CHD_STACK_UNOPTIMIZED "); err != nil {
					return err
				}
				if inline {
					line = used + noinline + tail
				}
				delete(marked, name)
			}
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

func (signals interrupts) compileC(cc, source, exe string, sanitize bool, stderr io.Writer, links ...string) (int, error) {
	args := cCompilerFlags(sanitize)
	inputs, code, err := signals.compileLinkInputs(cc, filepath.Dir(source), stderr, args, links)
	if code != 0 || err != nil {
		return code, err
	}
	return signals.linkC(cc, source, exe, stderr, args, inputs)
}

func cCompilerFlags(sanitize bool) []string {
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
	return args
}

func (signals interrupts) compileLinkInputs(cc, dir string, stderr io.Writer, args, links []string) ([]string, int, error) {
	inputs := make([]string, 0, len(links))
	for i, path := range links {
		// Preserve symlinks followed by ".." and protect option-like paths.
		if !filepath.IsAbs(path) && !strings.HasPrefix(path, "./") {
			path = "./" + path
		}
		if strings.HasSuffix(path, ".c") {
			// Keep external stack reports outside checkStackReports' directory.
			subdir := filepath.Join(dir, "link")
			if err := os.MkdirAll(subdir, 0700); err != nil {
				return nil, 0, err
			}
			object := filepath.Join(subdir, strconv.Itoa(i)+".o")
			code, err := signals.invokeCC(cc, dir, stderr, append(args, "-c", path, "-o", object))
			if code != 0 || err != nil {
				return nil, code, err
			}
			path = object
		}
		inputs = append(inputs, path)
	}
	return inputs, 0, nil
}

func (signals interrupts) linkC(cc, source, exe string, stderr io.Writer, args, inputs []string) (int, error) {
	if runtime.GOOS == "darwin" {
		args = append(args, "-Wl,-stack_size,0x14800000")
	}
	args = append(args, source)
	args = append(args, inputs...)
	return signals.invokeCC(cc, filepath.Dir(source), stderr, append(args, "-o", exe, "-lm"))
}

func (signals interrupts) invokeCC(cc, dir string, stderr io.Writer, args []string) (int, error) {
	cmd := exec.Command(cc, args...)
	// The driver can also pass paths for its own temporary files to tools.
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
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

func (signals interrupts) execute(exe string, stderr io.Writer, record *os.File, args ...string) int {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
	if record != nil {
		// The recording runtime takes the first extra file, descriptor 3.
		cmd.ExtraFiles = []*os.File{record}
	}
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
