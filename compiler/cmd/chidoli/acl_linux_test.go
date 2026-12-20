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
	if err := syscall.Setxattr(path, posixAccessACL, acl, 0); err != nil {
		if errors.Is(err, syscall.ENOTSUP) {
			t.Skip("filesystem does not support POSIX ACLs")
		}
		t.Fatal(err)
	}
}
