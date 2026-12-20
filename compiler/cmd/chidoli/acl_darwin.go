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
	attrVolumeInfo       = 0x80000000 // ATTR_VOL_INFO
	attrVolumeCaps       = 0x00020000 // ATTR_VOL_CAPABILITIES
	volumeCapACL         = 0x00000400 // VOL_CAP_INT_EXTENDED_SECURITY
)

func readDarwinAttributes(f *os.File, common, volume uint32, buf []byte) syscall.Errno {
	// The attrlist has five bitmaps, starting with common and volume.
	fields := [6]uint32{5, common, volume}
	_, _, errno := syscall.Syscall6(syscall.SYS_FGETATTRLIST, f.Fd(),
		uintptr(unsafe.Pointer(&fields)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	return errno
}

// A macOS ACL can grant write access to cached results even with mode 0600.
func noACL(f *os.File) bool {
	var buf [12]byte
	return readDarwinAttributes(f, attrExtendedSecurity, 0, buf[:]) == 0 &&
		binary.NativeEndian.Uint32(buf[:4]) == 12 && binary.NativeEndian.Uint32(buf[8:]) == 0
}

func volumeHasNoACLs(f *os.File) bool {
	// Size, five returned-attribute bitmaps, four capability and four
	// validity bitmaps. Extended security is in the interfaces bitmap.
	var buf [56]byte
	if readDarwinAttributes(f, attrReturned, attrVolumeInfo|attrVolumeCaps, buf[:]) != 0 ||
		binary.NativeEndian.Uint32(buf[:4]) != uint32(len(buf)) ||
		binary.NativeEndian.Uint32(buf[8:12])&attrVolumeCaps == 0 {
		return false
	}
	capabilities := binary.NativeEndian.Uint32(buf[28:32])
	valid := binary.NativeEndian.Uint32(buf[44:48])
	return valid&volumeCapACL != 0 && capabilities&volumeCapACL == 0
}

func hasExtendedACL(f *os.File) (bool, error) {
	// Covers kauth_filesec plus KAUTH_ACL_MAX_ENTRIES (128) entries.
	var buf [4096]byte
	// ATTR_CMN_RETURNED_ATTRS lets the kernel omit this attribute for either
	// an unsupported request or a file without an ACL. A strict request can
	// fail with EINVAL for the former or return an empty reference for the latter.
	switch errno := readDarwinAttributes(f, attrExtendedSecurity, 0, buf[:]); errno {
	case syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.EINVAL:
		if volumeHasNoACLs(f) {
			return false, nil
		}
		return false, errors.New("cannot determine source access control list")
	case 0:
	default:
		return false, errno
	}
	size := int(binary.NativeEndian.Uint32(buf[:4]))
	const refOffset = 4    // Size followed by attrreference_t.
	const headerSize = 12  // Includes attrreference_t.
	const filesecSize = 44 // Magic, two UUIDs, ACL entry count and flags.
	if size < headerSize || size > len(buf) {
		return false, errors.New("invalid source access control list")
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
