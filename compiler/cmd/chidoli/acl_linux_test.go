package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Rule 12.9 requires private stored results.
func TestNFSv4ACLProbe(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attr    string
		present bool
		err     error
	}{
		{name: "both absent"},
		{name: "NFS ACL", attr: "system.nfs4_acl", present: true},
		{name: "XDR ACL", attr: "system.nfs4_acl_xdr", present: true},
		{name: "NFS ACL unreadable", attr: "system.nfs4_acl", err: syscall.EACCES},
		{name: "XDR ACL unreadable", attr: "system.nfs4_acl_xdr", err: syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			present, err := hasNFSv4ACL(nil, func(_ *os.File, attr string) (uintptr, bool, error) {
				if attr == tc.attr {
					return 0, tc.present, tc.err
				}
				return 0, false, nil
			})
			if present != tc.present || err != tc.err {
				t.Errorf("NFSv4 ACL probe = (%v, %v), want (%v, %v)", present, err, tc.present, tc.err)
			}
		})
	}
}

// Rule 16.4 counts all Linux ACL entries except the mode entries.
func TestExtendedNFSv4ACL(t *testing.T) {
	modeACL := nfs4TestACL(
		nfs4TestACE{1, 0, "OWNER@"},
		nfs4TestACE{0, 0, "OWNER@"},
		nfs4TestACE{1, 0, "GROUP@"},
		nfs4TestACE{0, 0, "GROUP@"},
		nfs4TestACE{1, 0, "EVERYONE@"},
		nfs4TestACE{0, 0, "EVERYONE@"},
	)
	namedUser := nfs4TestACL(nfs4TestACE{0, 0, "alice@example.org"})
	wrongCount := nfs4TestACL(nfs4TestACE{0, 0, "OWNER@"})
	binary.BigEndian.PutUint32(wrongCount, 2)
	badPadding := nfs4TestACL(nfs4TestACE{0, 0, "OWNER@"})
	badPadding[len(badPadding)-1] = 1
	longWho := nfs4TestACL(nfs4TestACE{0, 0, "OWNER@"})
	binary.BigEndian.PutUint32(longWho[16:], ^uint32(0))
	for _, tc := range []struct {
		name     string
		value    []byte
		readErr  error
		zfs      bool
		extended bool
		wantErr  bool
	}{
		{name: "absent"},
		{name: "mode entries", value: modeACL},
		{name: "named user", value: namedUser, extended: true},
		{name: "named group", value: nfs4TestACL(nfs4TestACE{0, 0x40, "staff@example.org"}), extended: true},
		{name: "audit", value: nfs4TestACL(nfs4TestACE{2, 0, "EVERYONE@"}), extended: true},
		{name: "alarm", value: nfs4TestACL(nfs4TestACE{3, 0, "OWNER@"}), extended: true},
		{name: "unknown type", value: nfs4TestACL(nfs4TestACE{4, 0, "GROUP@"}), extended: true},
		{name: "exact principal match", value: nfs4TestACL(nfs4TestACE{0, 0, "OWNER@x"}), extended: true},
		{name: "mixed", value: nfs4TestACL(nfs4TestACE{1, 0, "OWNER@"}, nfs4TestACE{0, 0, "alice@example.org"}, nfs4TestACE{0, 0, "EVERYONE@"}), extended: true},
		{name: "empty attribute", value: []byte{}, wantErr: true},
		{name: "truncated count", value: modeACL[:3], wantErr: true},
		{name: "truncated entry header", value: modeACL[:19], wantErr: true},
		{name: "truncated principal", value: modeACL[:25], wantErr: true},
		{name: "wrong count", value: wrongCount, wantErr: true},
		{name: "trailing bytes after named entry", value: append(append([]byte(nil), namedUser...), 0), wantErr: true},
		{name: "bad padding", value: badPadding, wantErr: true},
		{name: "over-long principal", value: longWho, wantErr: true},
		{name: "read failure", readErr: syscall.EIO, wantErr: true},
		{name: "ZFS attribute", zfs: true, extended: true},
		{name: "ZFS attribute alongside mode entries", value: modeACL, zfs: true, extended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readSize := func(_ *os.File, attr string) (uintptr, bool, error) {
				switch attr {
				case posixAccessACL:
					return 0, false, nil
				case nfs4ACLXDR:
					return 0, tc.zfs, nil
				default:
					t.Fatalf("unexpected size probe for %q", attr)
					return 0, false, nil
				}
			}
			readValue := func(_ *os.File, attr string) ([]byte, bool, error) {
				if attr != nfs4ACL {
					t.Fatalf("unexpected value read for %q", attr)
				}
				return tc.value, tc.value != nil, tc.readErr
			}
			extended, err := readExtendedACL(nil, readSize, readValue)
			if extended != tc.extended || (err != nil) != tc.wantErr {
				t.Errorf("extended ACL = (%v, %v), want extended %v and error %v", extended, err, tc.extended, tc.wantErr)
			}
		})
	}
}

type nfs4TestACE struct {
	kind, flag uint32
	who        string
}

func nfs4TestACL(entries ...nfs4TestACE) []byte {
	data := binary.BigEndian.AppendUint32(nil, uint32(len(entries)))
	for _, ace := range entries {
		data = binary.BigEndian.AppendUint32(data, ace.kind)
		data = binary.BigEndian.AppendUint32(data, ace.flag)
		data = binary.BigEndian.AppendUint32(data, 1)
		data = binary.BigEndian.AppendUint32(data, uint32(len(ace.who)))
		data = append(data, ace.who...)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
	}
	return data
}

func TestACLXattrValue(t *testing.T) {
	type call struct {
		bufferSize int
		resultSize uintptr
		errno      syscall.Errno
	}
	for _, tc := range []struct {
		name    string
		calls   []call
		present bool
		size    int
		err     error
	}{
		{name: "absent", calls: []call{{0, 0, syscall.ENODATA}}},
		{name: "unsupported", calls: []call{{0, 0, syscall.ENOTSUP}}},
		{name: "empty", calls: []call{{0, 0, 0}, {1, 0, 0}}, present: true},
		{name: "shrinks", calls: []call{{0, 8, 0}, {8, 4, 0}}, present: true, size: 4},
		{name: "grows", calls: []call{{0, 4, 0}, {4, 0, syscall.ERANGE}, {0, 8, 0}, {8, 8, 0}}, present: true, size: 8},
		{name: "keeps growing", calls: []call{
			{0, 4, 0}, {4, 0, syscall.ERANGE},
			{0, 8, 0}, {8, 0, syscall.ERANGE},
			{0, 12, 0}, {12, 0, syscall.ERANGE},
		}, err: syscall.ERANGE},
		{name: "size read fails", calls: []call{{0, 0, syscall.EACCES}}, err: syscall.EACCES},
		{name: "value read fails", calls: []call{{0, 4, 0}, {4, 0, syscall.EIO}}, err: syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := 0
			value, present, err := aclXattrValue(nil, nfs4ACL, func(_ *os.File, attr string, buf []byte) (uintptr, syscall.Errno) {
				if attr != nfs4ACL || next >= len(tc.calls) {
					t.Fatalf("unexpected read %d for %q", next+1, attr)
				}
				want := tc.calls[next]
				next++
				if len(buf) != want.bufferSize {
					t.Fatalf("read %d used a %d-byte buffer, want %d", next, len(buf), want.bufferSize)
				}
				return want.resultSize, want.errno
			})
			if next != len(tc.calls) || present != tc.present || len(value) != tc.size || !errors.Is(err, tc.err) {
				t.Errorf("value read = (%d bytes, present %v, %v) in %d calls, want (%d bytes, present %v, %v) in %d calls",
					len(value), present, err, next, tc.size, tc.present, tc.err, len(tc.calls))
			}
		})
	}
}

func TestCacheRejectsUnreadableACL(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	if noACL(dir) {
		t.Fatal("cache ACL check accepted an unreadable ACL")
	}
}

func TestExtendedACLWithMaskOnly(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "source.chi"), "fn main(){}\n", 0644)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if hasACL, err := hasExtendedACL(file); err != nil || hasACL {
		t.Fatalf("plain file has ACL: %v, %v", hasACL, err)
	}
	setMaskOnlyACL(t, path)
	if hasACL, err := hasExtendedACL(file); err != nil || !hasACL {
		t.Fatalf("mask entry was missed: %v, %v", hasACL, err)
	}
	if !noACL(file) {
		t.Fatal("cache ACL check rejected a POSIX ACL")
	}
}

// Rule 16.4 protects files with explicit ACL entries from replacement.
func TestFormatPreservesPOSIXSourceACL(t *testing.T) {
	dir := t.TempDir()
	const unformatted = "fn main(){}\n"
	path := testFile(t, filepath.Join(dir, "source.chi"), unformatted, 0644)
	setMaskOnlyACL(t, path)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	if code := run([]string{"fmt", path}, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "source has an extended access control list") {
		t.Fatalf("fmt exited %d with %q, want exit 2 for the source ACL", code, stderr.String())
	}
	requireFileContents(t, path, unformatted)
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Errorf("formatter replaced the source file: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, ".chidoli-fmt-*"))
	if err != nil || len(files) != 0 {
		t.Errorf("formatter temporary files left behind: %v, %v", files, err)
	}
}

func setMaskOnlyACL(t *testing.T, path string) {
	t.Helper()
	setTestPOSIXACL(t, path, posixAccessACL)
}

// Rule 16.4 clears inherited POSIX ACLs and restores the source group bits.
func TestFormatClearsInheritedPOSIXACL(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{"group read", 0640},
		{"no group access", 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := testFile(t, filepath.Join(dir, "main.chi"), "fn main(){}\n", tc.mode)
			setTestPOSIXACL(t, dir, "system.posix_acl_default")
			probe, err := os.CreateTemp(dir, "probe")
			if err != nil {
				t.Fatal(err)
			}
			defer probe.Close()
			if hasACL, err := hasExtendedACL(probe); err != nil || !hasACL {
				t.Fatalf("probe did not inherit an extended ACL: %v, %v", hasACL, err)
			}
			requireFormatWithoutACL(t, path, tc.mode)
		})
	}
}

func setTestPOSIXACL(t *testing.T, path, attr string) {
	t.Helper()
	// POSIX ACL xattr version 2, followed by object entries and a mask.
	acl := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range []struct{ tag, perm uint16 }{
		{1, 6},  // Owner.
		{4, 4},  // Owning group.
		{16, 4}, // Mask with identical permissions.
		{32, 4}, // Other.
	} {
		acl = binary.LittleEndian.AppendUint16(acl, entry.tag)
		acl = binary.LittleEndian.AppendUint16(acl, entry.perm)
		acl = binary.LittleEndian.AppendUint32(acl, ^uint32(0))
	}
	if err := syscall.Setxattr(path, attr, acl, 0); err != nil {
		if errors.Is(err, syscall.ENOTSUP) {
			t.Skip("filesystem does not support POSIX ACLs")
		}
		t.Fatal(err)
	}
}
