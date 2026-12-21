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
	pcExtendedSecurity   = 13         // _PC_EXTENDED_SECURITY_NP
)

func readDarwinAttributes(f *os.File, common uint32, buf []byte) syscall.Errno {
	// The attrlist has five bitmaps, starting with common attributes.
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

func volumeHasNoACLs(f *os.File) (bool, error) {
	value, err := syscall.Fpathconf(int(f.Fd()), pcExtendedSecurity)
	return err == nil && value == 0, os.NewSyscallError("fpathconf(_PC_EXTENDED_SECURITY_NP)", err)
}

func hasExtendedACL(f *os.File) (bool, error) {
	return readDarwinACL(f, readDarwinAttributes, volumeHasNoACLs)
}

func clearExtendedACL(f *os.File) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		// Keep the owner, group and mode. Remove the ACL through the open
		// descriptor, even when the ACL denies reading path metadata.
		const unchangedID = uintptr(^uint32(0) - 100) // KAUTH_UID_NONE and KAUTH_GID_NONE
		const unchangedMode = ^uintptr(0)
		const removeACL = 1 // _FILESEC_REMOVE_ACL
		_, _, errno = syscall.Syscall6(syscall.SYS_FCHMOD_EXTENDED, fd,
			unchangedID, unchangedID, unchangedMode, removeACL, 0)
	})
	if err != nil {
		return err
	}
	if errno != 0 {
		return os.NewSyscallError("fchmod_extended", errno)
	}
	return nil
}

func readDarwinACL(f *os.File, readAttributes func(*os.File, uint32, []byte) syscall.Errno,
	noVolumeACLs func(*os.File) (bool, error)) (bool, error) {
	// Covers kauth_filesec plus KAUTH_ACL_MAX_ENTRIES (128) entries.
	var buf [4096]byte
	errno := readAttributes(f, attrExtendedSecurity, buf[:])
	switch errno {
	case syscall.EINVAL:
		// A strict request can fail with EINVAL for an unsupported attribute.
		// Repeat it with ATTR_CMN_RETURNED_ATTRS, which allows the kernel to
		// omit the attribute. The result can include eight bytes of padding
		// for the omitted attrreference_t after the returned bitmaps.
		const returnedHeaderSize = 24
		const paddedSize = returnedHeaderSize + 8
		clear(buf[:paddedSize])
		if retryErr := readAttributes(f, attrExtendedSecurity|attrReturned, buf[:]); retryErr != 0 {
			return false, errors.Join(errno, retryErr)
		}
		size := binary.NativeEndian.Uint32(buf[:4])
		if (size != returnedHeaderSize && size != paddedSize) ||
			binary.NativeEndian.Uint32(buf[4:8]) != attrReturned || [24]byte(buf[8:paddedSize]) != [24]byte{} {
			return false, errno
		}
		fallthrough
	case syscall.ENOTSUP, syscall.EOPNOTSUPP:
		absent, err := noVolumeACLs(f)
		if err != nil {
			return false, errors.Join(errno, err)
		}
		if absent {
			return false, nil
		}
		return false, errno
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
