package main

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	attrExtendedSecurity = 0x00400000 // ATTR_CMN_EXTENDED_SECURITY
	attrReturned         = 0x80000000 // ATTR_CMN_RETURNED_ATTRS
)

func readDarwinAttributes(f *os.File, common uint32, buf []byte) syscall.Errno {
	// The attrlist has five bitmaps, of which we use only the common bitmap.
	fields := [6]uint32{5, common}
	_, _, errno := syscall.Syscall6(syscall.SYS_FGETATTRLIST, f.Fd(),
		uintptr(unsafe.Pointer(&fields)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	return errno
}

// A macOS ACL can grant write access to cached results even with mode 0600.
func noACL(f *os.File) bool {
	var buf [12]byte
	return readDarwinAttributes(f, attrExtendedSecurity, buf[:]) == 0 &&
		binary.NativeEndian.Uint32(buf[:4]) == 12 && binary.NativeEndian.Uint32(buf[8:]) == 0
}

func hasExtendedACL(f *os.File) (bool, error) {
	// Covers kauth_filesec plus KAUTH_ACL_MAX_ENTRIES (128) entries.
	var buf [4096]byte
	switch errno := readDarwinAttributes(f, attrReturned|attrExtendedSecurity, buf[:]); errno {
	case syscall.ENOTSUP:
		return false, nil
	case 0:
	default:
		return false, errno
	}
	size := int(binary.NativeEndian.Uint32(buf[:4]))
	const refOffset = 24   // Size followed by attribute_set_t with five bitmaps.
	const headerSize = 32  // Includes attrreference_t.
	const filesecSize = 44 // Magic, two UUIDs, ACL entry count and flags.
	if size < refOffset || size > len(buf) {
		return false, errors.New("invalid source access control list")
	}
	if binary.NativeEndian.Uint32(buf[4:8])&attrExtendedSecurity == 0 {
		return false, nil
	}
	offset := refOffset + int(int32(binary.NativeEndian.Uint32(buf[refOffset:])))
	length := int(binary.NativeEndian.Uint32(buf[refOffset+4:]))
	if size == headerSize && length == 0 {
		return false, nil
	}
	if offset < headerSize || length < filesecSize || offset+length > size {
		return false, errors.New("invalid source access control list")
	}
	const countOffset = 36
	count := binary.NativeEndian.Uint32(buf[offset+countOffset:])
	const noACL = ^uint32(0) // KAUTH_FILESEC_NOACL.
	return count != 0 && count != noACL, nil
}
