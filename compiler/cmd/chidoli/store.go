package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

const resultLimit = 1 << 30
const maxExecutable = 64 << 20

type resultKey [sha256.Size]byte

func (k resultKey) name() string { return "result-" + hex.EncodeToString(k[:]) }

func private(info os.FileInfo) bool {
	return info.Mode()&0022 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func safeResult(info os.FileInfo) bool {
	return info.Mode().IsRegular() && private(info) && info.Sys().(*syscall.Stat_t).Nlink == 1
}

// Lock only while copying or publishing. Anchor every operation to the
// directory we checked, even if its parent is renamed.
func (signals interrupts) withResults(create bool, action func(*os.Root)) {
	d := findResultsDirectory()
	if d.path == "" {
		return
	}
	if create {
		if os.MkdirAll(strings.TrimSuffix(d.configured, "/chidoli"), 0700) != nil {
			return
		}
		if err := os.Mkdir(d.configured, 0700); err != nil && !os.IsExist(err) {
			return
		}
	}
	info, err := os.Lstat(d.configured)
	if err != nil || !info.IsDir() || !private(info) {
		return
	}
	root, err := os.OpenRoot(d.configured)
	if err != nil {
		return
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return
	}
	defer lock.Close()
	current, err := lock.Stat()
	if err != nil || !os.SameFile(info, current) || !private(current) || !noACL(lock) {
		return
	}
	// Leave any signal queued for the caller to report.
	deadline := time.Now().Add(time.Second)
	for len(signals) == 0 && time.Now().Before(deadline) {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			action(root)
			return
		}
		if err != syscall.EWOULDBLOCK {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Bind the execute bits and the complete image to the input digest.
// Verify the private copy, never reopen a checked entry to execute it.
func (k resultKey) load(exe string, signals interrupts) bool {
	var data []byte
	signals.withResults(false, func(root *os.Root) {
		before, err := root.Lstat(k.name())
		if err != nil || !safeResult(before) {
			return
		}
		f, err := root.OpenFile(k.name(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !os.SameFile(st, before) || !safeResult(st) || !noACL(f) || st.Size() <= 33 || st.Size() > maxExecutable+33 {
			return
		}
		b, err := io.ReadAll(io.LimitReader(f, st.Size()+1))
		if err != nil || int64(len(b)) != st.Size() || !bytes.Equal(b[:32], k.checksum(b[32:])) {
			return
		}
		now := syscall.NsecToTimeval(time.Now().UnixNano())
		if syscall.Futimes(int(f.Fd()), []syscall.Timeval{now, now}) == nil {
			data = b[32:]
		}
	})
	if data == nil {
		return false
	}
	f, err := os.OpenFile(exe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	_, err = f.Write(data[1:])
	if err == nil {
		err = f.Chmod(0600 | os.FileMode(data[0])&0111)
	}
	if f.Close() != nil || err != nil {
		os.Remove(exe)
		return false
	}
	return true
}

func (k resultKey) checksum(data []byte) []byte {
	h := sha256.New()
	h.Write(k[:])
	h.Write(data)
	return h.Sum(nil)
}

func (k resultKey) capture(exe string) []byte {
	f, st, err := openRegular(exe)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st.Size() <= 0 || st.Size() > maxExecutable {
		return nil
	}
	b := make([]byte, 33+st.Size())
	if _, err := io.ReadFull(f, b[33:]); err != nil {
		return nil
	}
	b[32] = byte(st.Mode() & 0111)
	copy(b, k.checksum(b[32:]))
	return b
}

func (k resultKey) publish(data []byte, signals interrupts) {
	signals.withResults(true, func(root *os.Root) {
		if !makeRoom(root, k.name(), int64(len(data)), resultLimit) {
			return
		}
		// Exclusive creation under the directory lock. A partial write left
		// by a killed process cannot pass the checksum.
		f, err := root.OpenFile(k.name(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return
		}
		st, err := f.Stat()
		if err == nil && safeResult(st) && noACL(f) {
			_, err = f.Write(data)
		}
		if f.Close() != nil || err != nil {
			root.Remove(k.name())
		}
	})
}

func makeRoom(root *os.Root, name string, size, limit int64) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return false
	}
	var old []os.FileInfo
	for _, n := range names {
		suffix, ok := strings.CutPrefix(n, "result-")
		if !ok || len(suffix) != 64 {
			continue
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			continue
		}
		st, err := root.Lstat(n)
		if err != nil {
			return false
		}
		if !safeResult(st) {
			if n == name || st.Size() > limit {
				return false
			}
			limit -= st.Size()
			continue
		}
		if n == name {
			if root.Remove(n) != nil {
				return false
			}
			continue
		}
		size += st.Size()
		old = append(old, st)
	}
	slices.SortFunc(old, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, st := range old {
		if size <= limit {
			break
		}
		if root.Remove(st.Name()) != nil {
			return false
		}
		size -= st.Size()
	}
	return size <= limit
}
