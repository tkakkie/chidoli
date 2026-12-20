package main

import (
	"os"
	"syscall"
	"unsafe"
)

// The cache's mode check bounds POSIX ACL grants. NFSv4 ACLs can grant
// access beyond the mode bits, so require both NFSv4 attributes to be absent.
func noACL(f *os.File) bool {
	present, err := hasNFSv4ACL(f, aclXattrSize)
	return !present && err == nil
}

const posixAccessACL = "system.posix_acl_access"

func hasExtendedACL(f *os.File) (bool, error) {
	size, present, err := aclXattrSize(f, posixAccessACL)
	// A POSIX access ACL has a four-byte header and eight bytes per
	// entry. Owner, owning group and other are always present.
	if err != nil || (present && size != 4+3*8) {
		return present, err
	}
	return hasNFSv4ACL(f, aclXattrSize)
}

func hasNFSv4ACL(f *os.File, readXattr func(*os.File, string) (uintptr, bool, error)) (bool, error) {
	// NFS and TrueNAS ZFS expose different NFSv4 ACL formats. Treat
	// either as an extended ACL without trying to match the mode bits.
	for _, name := range []string{"system.nfs4_acl", "system.nfs4_acl_xdr"} {
		if _, present, err := readXattr(f, name); present || err != nil {
			return present, err
		}
	}
	return false, nil
}

func aclXattrSize(f *os.File, attr string) (uintptr, bool, error) {
	name := []byte(attr + "\x00")
	size, _, errno := syscall.Syscall6(syscall.SYS_FGETXATTR, f.Fd(),
		uintptr(unsafe.Pointer(&name[0])), 0, 0, 0, 0)
	switch errno {
	case syscall.ENODATA, syscall.ENOTSUP:
		return 0, false, nil
	case 0:
		return size, true, nil
	default:
		return 0, false, os.NewSyscallError("fgetxattr "+attr, errno)
	}
}
