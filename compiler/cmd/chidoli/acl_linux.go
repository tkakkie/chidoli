package main

import (
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// The cache's mode check bounds POSIX ACL grants. NFSv4 ACLs can grant
// access beyond the mode bits, so require both NFSv4 attributes to be absent.
func noACL(f *os.File) bool {
	present, err := hasNFSv4ACL(f, aclXattrSize)
	return !present && err == nil
}

const (
	posixAccessACL = "system.posix_acl_access"
	nfs4ACL        = "system.nfs4_acl"
	nfs4ACLXDR     = "system.nfs4_acl_xdr"
)

func hasExtendedACL(f *os.File) (bool, error) {
	return readExtendedACL(f, aclXattrSize, func(f *os.File, attr string) ([]byte, bool, error) {
		return aclXattrValue(f, attr, fgetACLXattr)
	})
}

func clearExtendedACL(f *os.File) error {
	name := []byte(posixAccessACL + "\x00")
	_, _, errno := syscall.Syscall(syscall.SYS_FREMOVEXATTR, f.Fd(), uintptr(unsafe.Pointer(&name[0])), 0)
	runtime.KeepAlive(f)
	if errno == 0 || errno == syscall.ENODATA {
		return nil
	}
	return os.NewSyscallError("fremovexattr "+posixAccessACL, errno)
}

func readExtendedACL(f *os.File, readSize func(*os.File, string) (uintptr, bool, error),
	readValue func(*os.File, string) ([]byte, bool, error)) (bool, error) {
	size, present, err := readSize(f, posixAccessACL)
	// A POSIX access ACL has a four-byte header and eight bytes per
	// entry. Owner, owning group and other are always present.
	if err != nil || (present && size != 4+3*8) {
		return present, err
	}
	value, present, err := readValue(f, nfs4ACL)
	if err != nil {
		return false, err
	}
	if present {
		extended, err := decodeNFSv4ACL(value)
		if extended || err != nil {
			return extended, err
		}
	}
	// The ZFS attribute's layout is unverified. Its presence is enough to refuse replacement.
	_, present, err = readSize(f, nfs4ACLXDR)
	return present, err
}

func decodeNFSv4ACL(data []byte) (bool, error) {
	const (
		aceAllow = 0
		aceDeny  = 1
	)
	malformed := errors.New("malformed " + nfs4ACL)
	if len(data) < 4 {
		return false, malformed
	}
	count := binary.BigEndian.Uint32(data)
	data = data[4:]
	extended := false
	for range count {
		// Each ACE starts with type, flag, mask and the length of who.
		if len(data) < 16 {
			return false, malformed
		}
		kind := binary.BigEndian.Uint32(data)
		length := uint64(binary.BigEndian.Uint32(data[12:]))
		padded := (length + 3) &^ 3
		data = data[16:]
		if padded > uint64(len(data)) {
			return false, malformed
		}
		for _, b := range data[length:padded] {
			if b != 0 {
				return false, malformed
			}
		}
		who := string(data[:length])
		if (kind != aceAllow && kind != aceDeny) || (who != "OWNER@" && who != "GROUP@" && who != "EVERYONE@") {
			extended = true
		}
		data = data[padded:]
	}
	if len(data) != 0 {
		return false, malformed
	}
	return extended, nil
}

func hasNFSv4ACL(f *os.File, readXattr func(*os.File, string) (uintptr, bool, error)) (bool, error) {
	for _, name := range []string{nfs4ACL, nfs4ACLXDR} {
		if _, present, err := readXattr(f, name); present || err != nil {
			return present, err
		}
	}
	return false, nil
}

func aclXattrSize(f *os.File, attr string) (uintptr, bool, error) {
	size, errno := fgetACLXattr(f, attr, nil)
	switch errno {
	case syscall.ENODATA, syscall.ENOTSUP:
		return 0, false, nil
	case 0:
		return size, true, nil
	default:
		return 0, false, os.NewSyscallError("fgetxattr "+attr, errno)
	}
}

func aclXattrValue(f *os.File, attr string, get func(*os.File, string, []byte) (uintptr, syscall.Errno)) ([]byte, bool, error) {
	const attempts = 3
	for range attempts {
		size, errno := get(f, attr, nil)
		switch errno {
		case syscall.ENODATA, syscall.ENOTSUP:
			return nil, false, nil
		case 0:
		default:
			return nil, false, os.NewSyscallError("fgetxattr "+attr, errno)
		}
		// A zero-length buffer would query the size again.
		value := make([]byte, max(size, 1))
		n, errno := get(f, attr, value)
		switch errno {
		case 0:
			return value[:n], true, nil
		case syscall.ERANGE:
			continue
		default:
			return nil, false, os.NewSyscallError("fgetxattr "+attr, errno)
		}
	}
	return nil, false, os.NewSyscallError("fgetxattr "+attr, syscall.ERANGE)
}

func fgetACLXattr(f *os.File, attr string, value []byte) (uintptr, syscall.Errno) {
	name := []byte(attr + "\x00")
	size, _, errno := syscall.Syscall6(syscall.SYS_FGETXATTR, f.Fd(),
		uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(unsafe.SliceData(value))), uintptr(len(value)), 0, 0)
	runtime.KeepAlive(f)
	return size, errno
}
