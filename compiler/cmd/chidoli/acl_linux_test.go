package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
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
	if err := syscall.Setxattr(path, "system.posix_acl_access", acl, 0); err != nil {
		if errors.Is(err, syscall.ENOTSUP) {
			t.Skip("filesystem does not support POSIX ACLs")
		}
		t.Fatal(err)
	}
	if hasACL, err := hasExtendedACL(file); err != nil || !hasACL {
		t.Fatalf("mask entry was missed: %v, %v", hasACL, err)
	}
}
