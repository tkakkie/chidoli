package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
