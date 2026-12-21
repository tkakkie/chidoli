package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func requireFileContents(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Errorf("%s: got %q, %v, want %q", path, data, err, want)
	}
}

func checkBuildTemps(t *testing.T, dir string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, ".chidoli-build-*"))
	if err != nil || len(files) != 0 {
		t.Errorf("replacement files left behind: %v, %v", files, err)
	}
}

// Rule 12.2 allows an executable to be written in place when rename is denied.
func TestBuildWritesInPlaceWhenRenameDenied(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS ACLs")
	}
	for _, denyChild := range []bool{false, true} {
		name := "file ACL"
		if denyChild {
			name = "file and directory ACLs"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			targetDir := filepath.Join(dir, "destination")
			if err := os.Mkdir(targetDir, 0700); err != nil {
				t.Fatal(err)
			}
			output := testFile(t, filepath.Join(targetDir, "out"), "old", 0755)
			setACL := func(path, rule string) {
				t.Helper()
				if data, err := exec.Command("chmod", "+a", rule, path).CombinedOutput(); err != nil {
					t.Skipf("cannot set ACL: %v, %s", err, data)
				}
				t.Cleanup(func() {
					if data, err := exec.Command("chmod", "-N", path).CombinedOutput(); err != nil {
						t.Errorf("cannot clear ACL: %v, %s", err, data)
					}
				})
			}
			setACL(output, "everyone deny delete")
			probe := testFile(t, filepath.Join(targetDir, "probe"), "probe", 0600)
			if err := os.Rename(probe, output); err == nil {
				t.Skip("the file ACL did not prevent rename")
			} else if !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.EBUSY) {
				t.Fatal(err)
			}
			if err := os.Remove(probe); err != nil {
				t.Fatal(err)
			}
			if denyChild {
				setACL(targetDir, "everyone deny delete_child")
			}
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			compiled := strings.Repeat("binary data\n", 8192)
			binary := testFile(t, filepath.Join(dir, "binary"), compiled, 0700)
			outputs, err := reserveOutputs(options{source: source, exe: output})
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			if err := outputs.exe.write(binary, true); err != nil {
				t.Fatal(err)
			}
			requireFileContents(t, output, compiled)
			checkBuildTemps(t, targetDir)
		})
	}
}

// Rule 12.2 permits two builds that reserved the same destination to publish.
func TestBuildsWithOverlappingReservations(t *testing.T) {
	dir := t.TempDir()
	const program = "fn main() {\n    print(42)\n}\n"
	source := testFile(t, filepath.Join(dir, "main.chi"), program, 0600)
	const firstProgram = "fn main() {\n    print(17)\n}\n"
	firstSource := testFile(t, filepath.Join(dir, "first.chi"), firstProgram, 0600)
	output := filepath.Join(dir, "out")
	opts := options{command: "build", source: source, exe: output}
	for _, tc := range []struct {
		name      string
		firstExit int
	}{{"both succeed", 0}, {"creator fails", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			firstOpts := opts
			firstOpts.source = firstSource
			first, err := reserveOutputs(firstOpts)
			if err != nil {
				t.Fatal(err)
			}
			defer first.cleanup()
			second, err := reserveOutputs(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer second.cleanup()
			var stderr bytes.Buffer
			if code := compileSource(opts, []byte(program), second, &stderr, nil); code != 0 {
				t.Fatalf("second build exited %d: %s", code, &stderr)
			}
			if tc.firstExit != 0 {
				t.Setenv("CC", filepath.Join(dir, "missing-cc"))
			}
			if code := compileSource(firstOpts, []byte(firstProgram), first, &stderr, nil); code != tc.firstExit {
				t.Fatalf("first build exited %d, want %d: %s", code, tc.firstExit, &stderr)
			}
			first.cleanup()
			want := "17\n"
			if tc.firstExit != 0 {
				want = "42\n"
			}
			if data, err := testCommand(t, output).CombinedOutput(); err != nil || string(data) != want {
				t.Errorf("output program: %q, %v, want %q", data, err, want)
			}
			checkBuildTemps(t, dir)
			if err := os.Remove(output); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Rule 12.2 allows publication after a failed build removes its reservation.
func TestBuildPublishesAfterReservationCleanup(t *testing.T) {
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
	binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
	output := filepath.Join(dir, "out")
	opts := options{source: source, exe: output}
	first, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer first.cleanup()
	second, err := reserveOutputs(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer second.cleanup()

	first.cleanup()
	checkAbsent(t, output)
	if err := second.exe.write(binary, true); err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, output, "compiled")
	checkBuildTemps(t, dir)
}

func TestBuildExecutableMetadata(t *testing.T) {
	for _, preserveGroup := range []bool{false, true} {
		name := "permission bits only"
		if preserveGroup {
			name = "preserve group"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
			output := testFile(t, filepath.Join(dir, "out"), "old", 0700)
			before, err := os.Stat(output)
			if err != nil {
				t.Fatal(err)
			}
			if preserveGroup {
				groups, err := os.Getgroups()
				if err != nil {
					t.Fatal(err)
				}
				changed := false
				for _, gid := range groups {
					if gid != owner(before).gid && os.Chown(output, -1, gid) == nil {
						changed = true
						break
					}
				}
				if !changed {
					t.Skip("cannot assign a group different from the staging directory's default")
				}
			}
			const special = os.ModeSetuid | os.ModeSetgid | os.ModeSticky
			if err := os.Chmod(output, 0700|special); err != nil {
				t.Fatal(err)
			}
			outputs, err := reserveOutputs(options{source: source, exe: output})
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			before = outputs.exe.info
			if !preserveGroup && before.Mode()&special == 0 {
				t.Skip("filesystem does not retain special mode bits")
			}
			if err := outputs.exe.write(binary, true); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(output)
			if err != nil {
				t.Fatal(err)
			}
			if preserveGroup {
				if owner(after) != owner(before) {
					t.Errorf("owner = %+v, want %+v", owner(after), owner(before))
				}
			} else if after.Mode() != 0700 {
				t.Errorf("mode = %v, want 0700", after.Mode())
			}
			requireFileContents(t, output, "compiled")
		})
	}
}

// Rule 12.2 protects the source and any file substituted for the reserved C output.
func TestBuildRejectsOutputSwappedAfterReservation(t *testing.T) {
	dir := t.TempDir()
	const program = "fn main() {}\n"
	source := testFile(t, filepath.Join(dir, "main.chi"), program, 0600)
	for _, flag := range []string{"--emit-c", "-o"} {
		t.Run(flag, func(t *testing.T) {
			destination := t.TempDir()
			opts := options{command: "build", source: source, exe: filepath.Join(destination, "out")}
			target, untouched, contents := opts.exe, source, program
			if flag == "--emit-c" {
				opts.emitC, opts.hasC = filepath.Join(destination, "out.c"), true
				target = opts.emitC
				untouched = testFile(t, filepath.Join(dir, "other.c"), "other file", 0600)
				contents = "other file"
			}
			outputs, err := reserveOutputs(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			// Keep the old inode alive so the filesystem cannot reuse its number.
			if err := os.Rename(target, filepath.Join(destination, "original")); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(untouched, target); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			if code := compileSource(opts, []byte(program), outputs, &stderr, nil); code != 2 ||
				!strings.Contains(stderr.String(), "output changed during build") {
				t.Errorf("exit %d and stderr %q, want output-change usage error", code, &stderr)
			}
			outputs.cleanup()
			requireFileContents(t, target, contents)
			requireFileContents(t, untouched, contents)
			if opts.hasC {
				checkAbsent(t, opts.exe)
			}
			checkBuildTemps(t, destination)
		})
	}
}

func TestWriteCRemovesReservationAfterCopyError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.c")
	out := &outputFile{path: path, resolved: path}
	if err := out.reserve(); err != nil {
		t.Fatal(err)
	}
	outputs := buildOutputs{c: out}
	if err := out.write(dir, false); !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("write returned %v, want a directory read error", err)
	}
	outputs.cleanup()
	checkAbsent(t, path)
}

type readFunc func([]byte) (int, error)

func (read readFunc) Read(p []byte) (int, error) { return read(p) }

func TestReplaceExecutableHoldsForkLock(t *testing.T) {
	readFailure := errors.New("read failed")
	for _, tc := range []struct {
		name    string
		readErr error
		wantErr error
	}{
		{"success", io.EOF, nil},
		{"read error", readFailure, readFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := resolvePath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
			out := outputFile{path: path, resolved: path}
			input := readFunc(func(p []byte) (int, error) {
				if syscall.ForkLock.TryLock() {
					syscall.ForkLock.Unlock()
					t.Error("ForkLock is free during replacement write")
				}
				return copy(p, "compiled"), tc.readErr
			})
			fallback, err := out.replaceExecutable(input, 0100)
			if syscall.ForkLock.TryLock() {
				syscall.ForkLock.Unlock()
			} else {
				t.Error("ForkLock is held after replaceExecutable returns")
			}
			if fallback || !errors.Is(err, tc.wantErr) {
				t.Errorf("replaceExecutable returned fallback %v, error %v, want false, %v", fallback, err, tc.wantErr)
			}
			checkBuildTemps(t, dir)
		})
	}
}

func TestBuildRechecksPathsBeforeRename(t *testing.T) {
	for _, changeTarget := range []bool{false, true} {
		name := "argument symlink retargeted"
		if changeTarget {
			name = "resolved path replaced by symlink to the original inode"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			target := testFile(t, filepath.Join(dir, "out"), "old", 0700)
			path := filepath.Join(dir, "link")
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			outputs, err := reserveOutputs(options{source: source, exe: path})
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			other := testFile(t, filepath.Join(dir, "other"), "other", 0700)
			input := readFunc(func(p []byte) (int, error) {
				link, destination := other, path
				if changeTarget {
					saved := filepath.Join(dir, "saved")
					if err := os.Link(target, saved); err != nil {
						t.Fatal(err)
					}
					link, destination = saved, target
				}
				swap := filepath.Join(dir, "swap")
				if err := os.Symlink(link, swap); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(swap, destination); err != nil {
					t.Fatal(err)
				}
				return copy(p, "compiled"), io.EOF
			})
			var stderr bytes.Buffer
			code := interrupts(nil).finishBuild(&stderr, func() error {
				_, err := outputs.exe.replaceExecutable(input, 0100)
				return err
			})
			if code != 2 || !strings.Contains(stderr.String(), "output changed during build") {
				t.Errorf("exit %d and stderr %q, want output-change usage error", code, &stderr)
			}
			requireFileContents(t, target, "old")
			requireFileContents(t, other, "other")
			checkBuildTemps(t, dir)
		})
	}
}

// Rules 12.2 and 12.3 require a mode change only if the written mode needs one.
func TestSetExecutableMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
		want os.FileMode
	}{
		{"already executable", 0755, 0},
		{"missing execute bit", 0745, 0755},
		{"setuid remains", 0755 | os.ModeSetuid, 0755},
		{"setgid remains", 0755 | os.ModeSetgid, 0755},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var called bool
			err := setExecutableMode(tc.mode, 0111, func(mode os.FileMode) error {
				called = true
				if mode != tc.want {
					t.Errorf("chmod mode %v, want %v", mode, tc.want)
				}
				return os.ErrPermission
			})
			var wantErr error
			if tc.want != 0 {
				wantErr = os.ErrPermission
			}
			if called != (tc.want != 0) || !errors.Is(err, wantErr) {
				t.Errorf("chmod called = %t, error = %v", called, err)
			}
		})
	}
}

// Rules 12.2 and 12.3 require chmod only if the in-place mode needs changing.
func TestWriteExecutableWithoutChmod(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
		want []os.FileMode
	}{
		{"already executable", 0700, nil},
		{"missing execute bits", 0600, []os.FileMode{0700}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := testFile(t, filepath.Join(dir, "out"), "old", tc.mode)
			setTestACL(t, path, "everyone deny delete")
			if err := os.Remove(path); err == nil {
				t.Skip("filesystem does not enforce delete denial")
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
			binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
			resolved, err := resolvePath(path)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			var modes []os.FileMode
			out := outputFile{path: path, resolved: resolved, chmod: func(mode os.FileMode) error {
				modes = append(modes, mode)
				return nil
			}}
			if err := out.write(binary, true); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(modes, tc.want) {
				t.Errorf("chmod modes = %#o, want %#o", modes, tc.want)
			}
			if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
				t.Fatalf("executable was not written in place: %v", err)
			}
			requireFileContents(t, path, "compiled")
		})
	}
}

func setTestACL(t *testing.T, path, rule string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS ACLs")
	}
	if data, err := exec.Command("/bin/chmod", "+a", rule, path).CombinedOutput(); err != nil {
		t.Skipf("cannot set ACL: %v, %s", err, data)
	}
	t.Cleanup(func() {
		if data, err := exec.Command("/bin/chmod", "-N", path).CombinedOutput(); err != nil {
			t.Errorf("cannot clear ACL: %v, %s", err, data)
		}
	})
}

func aclTestReservation(t *testing.T, path string) *outputFile {
	t.Helper()
	out := &outputFile{resolved: path}
	if err := out.createReservation(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.reservation.Close() })
	return out
}

// Rule 12.2 cleanup retries when a signal interrupts ACL removal.
func TestRemoveCreatedFileRetriesInterruptedACL(t *testing.T) {
	for _, tc := range []struct {
		name        string
		interrupted int
		wantCalls   int
	}{
		{"recovers", 1, 2},
		{"stops after three attempts", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireInheritedDeleteACL(t, dir)
			path := filepath.Join(dir, "out")
			out := aclTestReservation(t, path)
			var calls int
			err := removeCreatedFileWithACL(path, out.info, out.reservation, true, os.Remove, func() error {
				calls++
				if calls > tc.interrupted {
					return clearExtendedACL(out.reservation)
				}
				return syscall.EINTR
			})
			if calls != tc.wantCalls {
				t.Errorf("ACL cleanup called %d times, want %d", calls, tc.wantCalls)
			}
			if tc.interrupted == tc.wantCalls {
				if !errors.Is(err, os.ErrPermission) || !errors.Is(err, syscall.EINTR) {
					t.Errorf("cleanup returned %v, want removal and interruption errors", err)
				}
				return
			}
			if err != nil {
				t.Error(err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("stat after cleanup returned %v, want file gone", err)
			}
		})
	}
}

// Rule 12.2 cleanup rechecks a reservation after clearing its inherited ACL.
func TestRemoveCreatedFilePreservesPublication(t *testing.T) {
	for _, tc := range []struct {
		name     string
		contents string
		replace  bool
	}{
		{"in place", "compiled", false},
		{"replacement", "compiled", true},
		{"new reservation", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			staged := testFile(t, filepath.Join(dir, "staged"), tc.contents, 0700)
			requireInheritedDeleteACL(t, dir)
			path := filepath.Join(dir, "out")
			out := aclTestReservation(t, path)
			var published bool
			err := removeCreatedFileWithACL(path, out.info, out.reservation, true, os.Remove, func() error {
				if err := clearExtendedACL(out.reservation); err != nil {
					return err
				}
				published = true
				if tc.replace {
					return os.Rename(staged, path)
				}
				return os.WriteFile(path, []byte(tc.contents), 0700)
			})
			if err != nil || !published {
				t.Fatalf("cleanup returned %v, published = %t", err, published)
			}
			requireFileContents(t, path, tc.contents)
		})
	}
}

// Rule 12.2 cleanup preserves a filled reservation when its path cannot be checked.
func TestRemoveCreatedFilePreservesFilledReservationWithStatDenyACL(t *testing.T) {
	dir := t.TempDir()
	setTestACL(t, dir, "everyone deny readattr,file_inherit,only_inherit")
	file, err := os.CreateTemp(dir, "out-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	identity, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(file.Name()); err == nil {
		t.Skip("filesystem does not enforce inherited stat denial")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := file.WriteString("compiled"); err != nil {
		t.Fatal(err)
	}
	err = removeCreatedFileWithACL(file.Name(), identity, file, true, os.Remove, func() error {
		t.Fatal("attempted ACL cleanup for a filled reservation")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, file.Name(), "compiled")
}

func TestRemoveCreatedFileSkipsSwappedReservation(t *testing.T) {
	testRemoveCreatedFileSkipsSwappedName(t, "")
}

func TestRemoveCreatedFileSkipsSwappedReplacement(t *testing.T) {
	t.Run("executable", func(t *testing.T) {
		testRemoveCreatedFileSkipsSwappedName(t, ".chidoli-build-*")
	})
	t.Run("source", func(t *testing.T) {
		testRemoveCreatedFileSkipsSwappedName(t, ".chidoli-fmt-*")
	})
}

func testRemoveCreatedFileSkipsSwappedName(t *testing.T, pattern string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires the macOS ACL cleanup path")
	}
	for _, tc := range []struct {
		name string
		link func(string, string) error
	}{
		{"symbolic link", os.Symlink},
		{"hard link", os.Link},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "out")
			emptyOnly := pattern == ""
			var identity os.FileInfo
			var file *os.File
			var contents string
			if emptyOnly {
				out := aclTestReservation(t, path)
				identity, file = out.info, out.reservation
			} else {
				temp, err := os.CreateTemp(dir, pattern)
				if err != nil {
					t.Fatal(err)
				}
				defer temp.Close()
				path = temp.Name()
				before, cleanupFile, err := replacementIdentity(temp)
				if err != nil {
					t.Fatal(err)
				}
				defer cleanupFile.Close()
				identity, file = before, cleanupFile
				contents = "staged data"
				if _, err := temp.WriteString(contents); err != nil {
					t.Fatal(err)
				}
				if err := temp.Close(); err != nil {
					t.Fatal(err)
				}
			}
			// Give both files the same size so identity must distinguish them.
			other := testFile(t, filepath.Join(dir, "other"), contents, 0600)
			setTestACL(t, other, "everyone deny delete")
			target, err := os.Open(other)
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			if noACL(target) {
				t.Skip("filesystem does not retain file ACLs")
			}
			var replacement os.FileInfo
			err = removeCreatedFileWithACL(path, identity, file, emptyOnly, func(name string) error {
				if replacement != nil {
					t.Fatal("retried removal after the name was replaced")
				}
				// Simulate a name swap between the permission failure and recovery.
				if err := os.Rename(name, filepath.Join(dir, "original")); err != nil {
					t.Fatal(err)
				}
				if err := tc.link(other, name); err != nil {
					t.Fatal(err)
				}
				var err error
				replacement, err = os.Lstat(name)
				if err != nil {
					t.Fatal(err)
				}
				return os.ErrPermission
			}, func() error {
				t.Fatal("attempted ACL cleanup for a replaced name")
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			current, err := os.Lstat(path)
			if err != nil || replacement == nil || !os.SameFile(replacement, current) {
				t.Fatalf("replacement changed during cleanup: %v", err)
			}
			requireFileContents(t, other, contents)
			if noACL(target) {
				t.Fatal("target lost its ACL")
			}
		})
	}
}

func TestRemoveCreatedFileWithReadDenyACL(t *testing.T) {
	dir := t.TempDir()
	requireInheritedDeleteACL(t, dir)
	setTestACL(t, dir, "everyone deny read,file_inherit")
	path := filepath.Join(dir, "out")
	out := aclTestReservation(t, path)
	if file, err := os.Open(path); err == nil {
		file.Close()
		t.Skip("filesystem does not enforce inherited read denial")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if err := removeCreatedFile(path, out.info, out.reservation, true); err != nil {
		t.Fatal(err)
	}
	checkAbsent(t, path)
}

func TestReplacementPublishesWithoutCleanupDescriptor(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires the macOS ACL cleanup path")
	}
	for _, scenario := range []string{"reopen refused", "different file"} {
		t.Run(scenario, func(t *testing.T) {
			dir, err := resolvePath(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			other := testFile(t, filepath.Join(dir, "other"), "other", 0600)
			previous := openReplacementForCleanup
			t.Cleanup(func() { openReplacementForCleanup = previous })
			var reopened []*os.File
			var attempts int
			checkClosed := func(file *os.File) {
				if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Errorf("stat on rejected descriptor returned %v, want closed-file error", err)
				}
			}
			openReplacementForCleanup = func(name string, flags int, mode os.FileMode) (*os.File, error) {
				attempts++
				if scenario == "reopen refused" {
					return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrPermission}
				}
				file, err := previous(other, flags, mode)
				if err == nil {
					reopened = append(reopened, file)
					t.Cleanup(func() { _ = file.Close() })
				}
				return file, err
			}

			path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
			out := outputFile{path: path, resolved: path}
			input := readFunc(func(p []byte) (int, error) {
				for _, file := range reopened {
					checkClosed(file)
				}
				return copy(p, "compiled"), io.EOF
			})
			if fallback, err := out.replaceExecutable(input, 0100); fallback || err != nil {
				t.Fatalf("build replacement returned fallback %t, error %v", fallback, err)
			}
			requireFileContents(t, path, "compiled")
			checkBuildTemps(t, dir)

			path = testFile(t, filepath.Join(dir, "main.chi"), "fn main(){}\n", 0600)
			var stderr strings.Builder
			if code := run([]string{"fmt", path}, &stderr); code != 0 {
				t.Fatalf("fmt exited %d: %s", code, &stderr)
			}
			requireFileContents(t, path, "fn main() {}\n")
			requireFileContents(t, other, "other")
			if attempts != 2 || (scenario == "different file" && len(reopened) != 2) {
				t.Fatalf("got %d reopen attempts and %d opened descriptors", attempts, len(reopened))
			}
			for _, file := range reopened {
				checkClosed(file)
			}
		})
	}
}

func TestReplaceExecutableCleansWithWriterWhenReopenIsDenied(t *testing.T) {
	dir, err := resolvePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
	requireInheritedDeleteACL(t, dir)
	setTestACL(t, dir, "everyone deny read,file_inherit")
	probe := testFile(t, filepath.Join(dir, "read-probe"), "", 0600)
	if file, err := os.Open(probe); err == nil {
		file.Close()
		t.Skip("filesystem does not enforce inherited read denial")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}

	out := outputFile{path: path, resolved: path}
	input := readFunc(func(p []byte) (int, error) {
		return copy(p, "partial executable"), io.ErrUnexpectedEOF
	})
	fallback, err := out.replaceExecutable(input, 0100)
	if fallback || !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, os.ErrPermission) {
		t.Fatalf("fallback = %t, error = %v, want the read error without fallback", fallback, err)
	}
	checkBuildTemps(t, dir)
	requireFileContents(t, path, "old")
}

// Rule 12.2 removes a partially written executable staging file on failure.
func TestReplaceExecutableCleansReplacementWithInheritedDeleteACL(t *testing.T) {
	dir, err := resolvePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
	requireInheritedDeleteACL(t, dir)
	out := outputFile{path: path, resolved: path}
	input := readFunc(func(p []byte) (int, error) {
		return copy(p, "partial executable"), io.ErrUnexpectedEOF
	})
	if fallback, err := out.replaceExecutable(input, 0100); fallback || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("fallback = %t, error = %v, want the read failure without fallback", fallback, err)
	}
	checkBuildTemps(t, dir)
	requireFileContents(t, path, "old")
}

// Simulate the identity reported for an empty FAT staging file. Once written,
// the descriptor and pathname report the real identity of the staging file.
func changeReplacementIdentityOnWrite(t *testing.T, dir string) {
	t.Helper()
	path := testFile(t, filepath.Join(dir, "empty-identity"), "", 0600)
	empty, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	oldStat := statReplacement
	t.Cleanup(func() { statReplacement = oldStat })
	statReplacement = func(file *os.File) (os.FileInfo, error) {
		info, err := file.Stat()
		if err == nil && info.Size() == 0 {
			return empty, nil
		}
		return info, err
	}
}

// Rule 12.2 cleans up when a staging write fails after changing the file number.
func TestReplaceExecutableCleansAfterIdentityChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"write failure", syscall.ENOSPC},
		{"interrupted write", syscall.EINTR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			changeReplacementIdentityOnWrite(t, dir)
			path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
			out := outputFile{path: path, resolved: path}
			input := readFunc(func(p []byte) (int, error) {
				return copy(p, "partial executable"), tc.err
			})
			if fallback, err := out.replaceExecutable(input, 0100); fallback || !errors.Is(err, tc.err) {
				t.Fatalf("fallback = %t, error = %v, want %v without fallback", fallback, err, tc.err)
			}
			checkBuildTemps(t, dir)
			requireFileContents(t, path, "old")
		})
	}
}

func TestReplaceExecutablePreservesSwappedStagingPath(t *testing.T) {
	dir := t.TempDir()
	changeReplacementIdentityOnWrite(t, dir)
	path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
	out := outputFile{path: path, resolved: path}
	var staging string
	wrote := false
	input := readFunc(func(p []byte) (int, error) {
		if !wrote {
			wrote = true
			return copy(p, "partial executable"), nil
		}
		files, err := filepath.Glob(filepath.Join(dir, ".chidoli-build-*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("staging files = %v, %v, want one file", files, err)
		}
		staging = files[0]
		if err := os.Rename(staging, filepath.Join(dir, "moved")); err != nil {
			t.Fatal(err)
		}
		testFile(t, staging, "other", 0600)
		return 0, syscall.ENOSPC
	})
	if fallback, err := out.replaceExecutable(input, 0100); fallback || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("fallback = %t, error = %v, want ENOSPC without fallback", fallback, err)
	}
	requireFileContents(t, staging, "other")
	requireFileContents(t, path, "old")
}

// Rule 12.2 reports failure to remove an executable staging file.
func TestReplaceExecutableReportsFailedRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to restrict removal")
	}
	dir, err := resolvePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	changeReplacementIdentityOnWrite(t, dir)
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Error(err)
		}
	})
	path := testFile(t, filepath.Join(dir, "out"), "old", 0700)
	out := outputFile{path: path, resolved: path}
	input := readFunc(func(p []byte) (int, error) {
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		return copy(p, "compiled"), io.EOF
	})
	fallback, err := out.replaceExecutable(input, 0100)
	var renameErr *os.LinkError
	var removeErr *os.PathError
	if fallback || !errors.As(err, &renameErr) || renameErr.Op != "rename" ||
		!errors.As(err, &removeErr) || removeErr.Op != "remove" || !errors.Is(removeErr, os.ErrPermission) {
		t.Fatalf("fallback = %t, error = %v, want rename and removal errors without fallback", fallback, err)
	}
	requireFileContents(t, path, "old")
}

func requireInheritedDeleteACL(t *testing.T, dest string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS ACLs")
	}
	chmod := func(args ...string) error {
		data, err := exec.Command("/bin/chmod", args...).CombinedOutput()
		if err != nil {
			t.Logf("chmod %v: %v, %s", args, err, data)
		}
		return err
	}
	if err := chmod("+a", "everyone deny delete,file_inherit", dest); err != nil {
		t.Skip("cannot set inherited ACL")
	}
	t.Cleanup(func() {
		entries, err := os.ReadDir(dest)
		if err != nil {
			t.Error(err)
		}
		for _, entry := range entries {
			if err := chmod("-N", filepath.Join(dest, entry.Name())); err != nil {
				t.Error(err)
			}
		}
		if err := chmod("-N", dest); err != nil {
			t.Error(err)
		}
	})
	probe := testFile(t, filepath.Join(dest, "probe"), "", 0600)
	if err := os.Remove(probe); err == nil {
		t.Skip("filesystem does not enforce inherited delete denial")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
}

// Rule 12.2 allows in-place publication when inherited ACLs forbid rename.
func TestBuildWithInheritedDeleteACL(t *testing.T) {
	for _, name := range []string{"older output", "inherited output", "inherited reservation"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "destination")
			if err := os.Mkdir(dest, 0700); err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(dest, "out")
			if name == "older output" {
				testFile(t, output, "old", 0700)
			}
			requireInheritedDeleteACL(t, dest)
			if name == "inherited output" {
				testFile(t, output, "old", 0700)
			}
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
			outputs, err := reserveOutputs(options{source: source, exe: output})
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			if name != "older output" {
				reader := readFunc(func([]byte) (int, error) {
					t.Error("started staging even though the output denies deletion")
					return 0, io.EOF
				})
				if fallback, err := outputs.exe.replaceExecutable(reader, 0100); !fallback || !errors.Is(err, os.ErrPermission) {
					t.Errorf("fallback = %t, error = %v", fallback, err)
				}
			}
			if err := outputs.exe.write(binary, true); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(output)
			if err != nil || !os.SameFile(outputs.exe.info, info) {
				t.Errorf("output was not written in place: %v", err)
			}
			requireFileContents(t, output, "compiled")
			checkBuildTemps(t, dest)
		})
	}
}

// Rule 12.2 publishes to an existing output when a new staging file cannot be renamed.
func TestBuildReplacesExistingOutputWithInheritedDeleteACL(t *testing.T) {
	for _, rights := range []string{"read,delete", "read,delete,readattr", "delete"} {
		t.Run(rights, func(t *testing.T) {
			if runtime.GOOS != "darwin" {
				t.Skip("requires macOS ACLs")
			}
			dir := t.TempDir()
			dest := filepath.Join(dir, "destination")
			if err := os.Mkdir(dest, 0700); err != nil {
				t.Fatal(err)
			}
			output := testFile(t, filepath.Join(dest, "out"), "old", 0700)
			acl := "everyone deny " + rights + ",file_inherit,only_inherit"
			if data, err := exec.Command("/bin/chmod", "+a", acl, dest).CombinedOutput(); err != nil {
				t.Skipf("cannot set inherited ACL: %v, %s", err, data)
			}
			t.Cleanup(func() {
				if data, err := exec.Command("/bin/chmod", "-RN", dest).CombinedOutput(); err != nil {
					t.Errorf("cannot clear inherited ACLs: %v, %s", err, data)
				}
			})
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {\n    print(42)\n}\n", 0600)
			var stderr bytes.Buffer
			code := run([]string{"build", source, "--no-cache", "-o", output}, &stderr)
			checkBuildTemps(t, dest)
			if code != 0 {
				t.Fatalf("build exited %d: %s", code, &stderr)
			}
			if data, err := testCommand(t, output).CombinedOutput(); err != nil || string(data) != "42\n" {
				t.Errorf("output program: %q, %v, want %q", data, err, "42\n")
			}
		})
	}
}

// Rule 12.2 removes both unwritten reservations when compilation fails.
func TestBuildCleansReservationsWithInheritedDeleteACL(t *testing.T) {
	dest := t.TempDir()
	requireInheritedDeleteACL(t, dest)
	source := testFile(t, filepath.Join(t.TempDir(), "main.chi"), "fn main() {\n    clear(mut a)\n}\n", 0600)
	exe := filepath.Join(dest, "out")
	emitC := filepath.Join(dest, "out.c")
	var stderr bytes.Buffer
	if code := run([]string{"build", source, "-o", exe, "--emit-c", emitC}, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "error[E3001]") {
		t.Fatalf("exit %d and stderr %q, want undefined-name compile error", code, &stderr)
	}
	checkAbsent(t, exe)
	checkAbsent(t, emitC)
}

// Rule 12.2 removes new outputs when inherited ACLs prevent checking their paths.
func TestBuildCleansOutputsWithInheritedStatDenyACL(t *testing.T) {
	for _, rights := range []string{"readattr", "readsecurity", "read,readattr", "read,readsecurity"} {
		t.Run(rights, func(t *testing.T) {
			dest := t.TempDir()
			setTestACL(t, dest, "everyone deny "+rights+",file_inherit,only_inherit")
			probe := testFile(t, filepath.Join(dest, "probe"), "", 0600)
			if _, err := os.Lstat(probe); err == nil {
				t.Skip("filesystem does not enforce inherited stat denial")
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
			if err := os.Remove(probe); err != nil {
				t.Fatal(err)
			}
			source := testFile(t, filepath.Join(t.TempDir(), "main.chi"), "fn main() {}\n", 0600)
			exe := filepath.Join(dest, "out")
			var stderr bytes.Buffer
			if code := run([]string{"build", source, "--no-cache", "-o", exe}, &stderr); code != 2 ||
				!strings.Contains(stderr.String(), "output changed during build") {
				t.Errorf("exit %d and stderr %q, want an output path error", code, &stderr)
			}
			checkAbsent(t, exe)
			checkBuildTemps(t, dest)
		})
	}
}

// Rules 12.2 and 12.3 protect the C written by this build from an executable alias.
func TestBuildRejectsExecutableLinkedToWrittenC(t *testing.T) {
	for _, name := range []string{"hard link", "symbolic link"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			opts := options{source: source, exe: filepath.Join(dir, "out"), emitC: filepath.Join(dir, "out.c"), hasC: true}
			outputs, err := reserveOutputs(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			c := testFile(t, filepath.Join(dir, "generated.c"), "generated C", 0600)
			if err := outputs.c.write(c, false); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(opts.exe, filepath.Join(dir, "original")); err != nil {
				t.Fatal(err)
			}
			link := os.Link
			if name == "symbolic link" {
				link = os.Symlink
			}
			if err := link(opts.emitC, opts.exe); err != nil {
				t.Fatal(err)
			}
			binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
			var stderr bytes.Buffer
			code := interrupts(nil).finishBuild(&stderr, func() error { return outputs.exe.write(binary, true) })
			if code != 2 || !strings.Contains(stderr.String(), "output changed during build") {
				t.Errorf("exit %d and stderr %q, want output-change usage error", code, &stderr)
			}
			requireFileContents(t, opts.emitC, "generated C")
			requireFileContents(t, opts.exe, "generated C")
			checkBuildTemps(t, dir)
		})
	}
}
