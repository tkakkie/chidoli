package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/tkakkie/chidoli/compiler/format"
)

func formatSource(opts options, source []byte, info os.FileInfo, stderr io.Writer, signals interrupts) (code int) {
	defer func() {
		if interrupted := signals.pending(); interrupted != 0 {
			code = interrupted
		}
	}()
	out, diagnostic := format.Format(source)
	if diagnostic != nil {
		fmt.Fprintln(stderr, diagnostic.Format(opts.source))
		return 1
	}
	if bytes.Equal(source, out) {
		return 0
	}
	if opts.formatCheck {
		fmt.Fprintf(stderr, "layout %s:%d: source differs from canonical layout\n", opts.source, firstDiffLine(source, out))
		return 1
	}
	if err := replaceSource(opts.source, info, out, signals); err != nil {
		return usage(stderr, fmt.Errorf("cannot replace %q: %w", opts.source, err))
	}
	return 0
}

func firstDiffLine(in, out []byte) int {
	end := 0
	for end < min(len(in), len(out)) && in[end] == out[end] {
		end++
	}
	if end == len(in) && end > 0 && in[end-1] == '\n' {
		end--
	}
	return bytes.Count(in[:end], []byte{'\n'}) + 1
}

func replaceSource(path string, original os.FileInfo, out []byte, signals interrupts) (err error) {
	target, err := resolvePath(path)
	if err != nil {
		return err
	}
	// Check write access without truncating, including when rename alone
	// would succeed because the directory is writable.
	old, err := os.OpenFile(target, os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	info, statErr := old.Stat()
	if statErr != nil {
		return errors.Join(statErr, old.Close())
	}
	if !sameSource(original, info) {
		return errors.Join(errors.New("source changed during formatting"), old.Close())
	}
	hasACL, aclErr := hasExtendedACL(old)
	if err := errors.Join(aclErr, old.Close()); err != nil {
		return err
	}
	if hasACL {
		return errors.New("source has an extended access control list")
	}
	temp, err := os.CreateTemp(filepath.Dir(target), ".chidoli-fmt-*")
	if err != nil {
		return err
	}
	identity, cleanupFile, err := replacementIdentity(temp)
	if cleanupFile != nil {
		defer cleanupFile.Close()
	}
	writerOpen := true
	renamed := false
	defer func() {
		if !renamed {
			var file *os.File
			if writerOpen {
				file = cleanupFile
				// An inherited ACL can prevent reopening the file for reading.
				if file == nil {
					file = temp
				}
			}
			if removeErr := removeCreatedFile(temp.Name(), identity, file, false); removeErr != nil {
				err = errors.Join(err, removeErr)
			}
		}
		if writerOpen {
			err = errors.Join(err, temp.Close())
		}
	}()
	if err != nil {
		return err
	}
	if err := writeReplacement(temp, info, out); err != nil {
		return err
	}
	writerOpen = false
	if err := temp.Close(); err != nil {
		return err
	}
	// Leave the signal queued for formatSource to report after cleanup.
	if len(signals) != 0 {
		return nil
	}
	current, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !sameSource(info, current) {
		return errors.New("source changed during formatting")
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	renamed = true
	return nil
}

func sameSource(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) &&
		a.Mode() == b.Mode() && owner(a) == owner(b) && changed(a) == changed(b)
}

type fileOwner struct{ uid, gid int }

func owner(info os.FileInfo) fileOwner {
	stat := info.Sys().(*syscall.Stat_t)
	return fileOwner{int(stat.Uid), int(stat.Gid)}
}

var (
	probeReplacementACL = hasExtendedACL
	clearReplacementACL = clearExtendedACL
)

func writeReplacement(temp *os.File, original os.FileInfo, out []byte) error {
	hasACL, err := probeReplacementACL(temp)
	if err != nil && !errors.Is(err, os.ErrPermission) {
		return err
	}
	// An inherited ACL can deny reading the ACL itself.
	if hasACL || err != nil {
		if err := retryACLRemoval(func() error { return clearReplacementACL(temp) }); err != nil {
			return fmt.Errorf("cannot clear replacement access control list: %w", err)
		}
		remaining, err := probeReplacementACL(temp)
		if err != nil {
			return err
		}
		if remaining {
			return errors.New("replacement still has an extended access control list")
		}
	}
	if _, err := temp.Write(out); err != nil {
		return err
	}
	// Apply the source mode after clearing the ACL. On Linux, chmod updates
	// an existing POSIX access ACL but does not recreate a removed one.
	return preserveReplacementMetadata(temp, original)
}

type replacementFile interface {
	Stat() (os.FileInfo, error)
	Chown(uid, gid int) error
	Chmod(mode os.FileMode) error
}

func preserveReplacementMetadata(temp replacementFile, original os.FileInfo) error {
	info, err := temp.Stat()
	if err != nil {
		return err
	}
	wanted := owner(original)
	if owner(info) != wanted {
		if err := temp.Chown(wanted.uid, wanted.gid); err != nil {
			return err
		}
	}
	const permissionBits = os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
	mode := original.Mode() & permissionBits
	if err := temp.Chmod(mode); err != nil {
		return err
	}
	info, err = temp.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&permissionBits != mode || owner(info) != wanted {
		return errors.New("could not preserve source permissions and ownership")
	}
	return nil
}
