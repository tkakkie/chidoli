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

// Rule 12.2 allows an empty C reservation to be restored after cleanup.
func TestBuildRestoresCReservation(t *testing.T) {
	for _, name := range []string{"recreate", "use new empty file", "clean up recreated file", "reject populated file", "reject source link", "reject executable link", "reject symlink", "reject directory"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			const program = "fn main() {}\n"
			source := testFile(t, filepath.Join(dir, "main.chi"), program, 0600)
			opts := options{command: "build", source: source, exe: filepath.Join(dir, "out"), emitC: filepath.Join(dir, "out.c"), hasC: true}
			first, err := reserveOutputs(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer first.cleanup()
			secondOpts := opts
			secondOpts.exe = filepath.Join(dir, "second")
			second, err := reserveOutputs(secondOpts)
			if err != nil {
				t.Fatal(err)
			}
			defer second.cleanup()
			// Keep the old inode alive while its name is removed.
			old, err := os.Open(opts.emitC)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			first.cleanup()
			checkAbsent(t, opts.emitC)
			var replacement string
			switch name {
			case "use new empty file", "reject populated file":
				contents := ""
				if name == "reject populated file" {
					contents = "keep"
				}
				replacement = testFile(t, opts.emitC, contents, 0600)
			case "reject source link", "reject executable link", "reject symlink":
				replacement = source
				link := os.Link
				if name == "reject executable link" {
					replacement = secondOpts.exe
				}
				if name == "reject symlink" {
					replacement = testFile(t, filepath.Join(dir, "other.c"), "", 0600)
					link = os.Symlink
				}
				if err := link(replacement, opts.emitC); err != nil {
					t.Fatal(err)
				}
			case "reject directory":
				if err := os.Mkdir(opts.emitC, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if name == "clean up recreated file" {
				if err := second.c.write(dir, false); err == nil {
					t.Fatal("copying from a directory succeeded")
				}
				requireFileContents(t, opts.emitC, "")
				second.cleanup()
				checkAbsent(t, opts.emitC)
				return
			}
			input := testFile(t, filepath.Join(dir, "generated.c"), "generated C", 0600)
			var stderr bytes.Buffer
			code := interrupts(nil).finishBuild(&stderr, func() error { return second.c.write(input, false) })
			if strings.HasPrefix(name, "reject ") {
				if code != 2 {
					t.Fatalf("exit %d and stderr %q, want exit 2", code, &stderr)
				}
				switch name {
				case "reject populated file":
					requireFileContents(t, replacement, "keep")
				case "reject source link":
					requireFileContents(t, replacement, program)
				case "reject executable link":
					requireFileContents(t, replacement, "")
				case "reject symlink":
					requireFileContents(t, replacement, "")
				}
				return
			}
			if code != 0 {
				t.Fatalf("exit %d and stderr %q, want exit 0", code, &stderr)
			}
			second.cleanup()
			requireFileContents(t, opts.emitC, "generated C")
		})
	}
}

// Rules 12.2 and 12.3 protect the C written by this build from an executable alias.
func TestBuildRejectsExecutableLinkedToWrittenC(t *testing.T) {
	for _, name := range []string{"hard link", "symbolic link", "hard link to recreated C"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			opts := options{source: source, exe: filepath.Join(dir, "out"), emitC: filepath.Join(dir, "out.c"), hasC: true}
			outputs, err := reserveOutputs(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			if name == "hard link to recreated C" {
				if err := os.Rename(opts.emitC, filepath.Join(dir, "original.c")); err != nil {
					t.Fatal(err)
				}
			}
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
			cPath := opts.emitC
			if name == "hard link to recreated C" {
				// Only the updated reservation identity can recognize this alias.
				cPath = filepath.Join(dir, "moved.c")
				if err := os.Rename(opts.emitC, cPath); err != nil {
					t.Fatal(err)
				}
			}
			binary := testFile(t, filepath.Join(dir, "binary"), "compiled", 0700)
			var stderr bytes.Buffer
			code := interrupts(nil).finishBuild(&stderr, func() error { return outputs.exe.write(binary, true) })
			if code != 2 || !strings.Contains(stderr.String(), "output changed during build") {
				t.Errorf("exit %d and stderr %q, want output-change usage error", code, &stderr)
			}
			requireFileContents(t, cPath, "generated C")
			requireFileContents(t, opts.exe, "generated C")
			checkBuildTemps(t, dir)
		})
	}
}

func TestReplaceExecutableHoldsForkLock(t *testing.T) {
	for _, readErr := range []error{io.EOF, io.ErrUnexpectedEOF} {
		t.Run(readErr.Error(), func(t *testing.T) {
			dir := t.TempDir()
			source := testFile(t, filepath.Join(dir, "main.chi"), "fn main() {}\n", 0600)
			outputs, err := reserveOutputs(options{source: source, exe: filepath.Join(dir, "out")})
			if err != nil {
				t.Fatal(err)
			}
			defer outputs.cleanup()
			input := readFunc(func(p []byte) (int, error) {
				if syscall.ForkLock.TryLock() {
					syscall.ForkLock.Unlock()
					t.Error("ForkLock was free while staging the executable")
				}
				return copy(p, "compiled"), readErr
			})
			want := readErr
			if want == io.EOF {
				want = nil
			}
			if fallback, err := outputs.exe.replaceExecutable(input, 0100); fallback || !errors.Is(err, want) {
				t.Errorf("fallback = %t, error = %v, want %v", fallback, err, want)
			}
			if !syscall.ForkLock.TryLock() {
				t.Fatal("ForkLock still held after staging")
			}
			syscall.ForkLock.Unlock()
			checkBuildTemps(t, dir)
		})
	}
}
