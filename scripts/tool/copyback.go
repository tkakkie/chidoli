package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

// copyBackLimit bounds one file, so a run cannot fill the disk through it.
const copyBackLimit = 64 << 20

// copyBack copies each regular file directly in from whose name matches
// pattern into to, by writing a new file there and renaming it over the
// old one (scripts/isolate.sh, agy). It runs outside the sandbox while a
// process of the run may still change from, so it never follows a link:
// a link, a directory or any other kind of file is left out, and a file
// that turns into one between the listing and the opening is refused by
// O_NOFOLLOW and by checking the opened file. It reports every file it
// could not copy and goes on with the others.
//
//	tool copy-back <from> <to> <pattern>
func copyBack(args []string) (int, error) {
	if len(args) != 3 {
		return 2, errors.New("usage: tool copy-back <from> <to> <pattern>")
	}
	from, to := args[0], args[1]
	pattern, err := regexp.Compile(args[2])
	if err != nil {
		return 2, err
	}
	if info, err := os.Lstat(to); err != nil || !info.IsDir() {
		return 2, fmt.Errorf("%s is not a directory", to)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return 2, err
	}
	status := 0
	for _, e := range entries {
		if !e.Type().IsRegular() || !pattern.MatchString(e.Name()) {
			continue
		}
		if err := copyOne(filepath.Join(from, e.Name()), to, e.Name()); err != nil {
			fmt.Fprintln(os.Stderr, "tool: copy-back:", err)
			status = 1
		}
	}
	return status, nil
}

func copyOne(src, dir, name string) (err error) {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	tmp := filepath.Join(dir, "."+name+".chidoli-copy")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	n, err := io.Copy(out, io.LimitReader(in, copyBackLimit+1))
	if err == nil && n > copyBackLimit {
		err = fmt.Errorf("%s is larger than %d bytes", name, copyBackLimit)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}
