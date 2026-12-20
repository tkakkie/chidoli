package main

import (
	"os"
	"syscall"
	"unsafe"
)

// On Linux the cache's mode check also bounds any ACL grants.
func noACL(*os.File) bool { return true }

const posixAccessACL = "system.posix_acl_access"

func hasExtendedACL(f *os.File) (bool, error) {
	size, present, err := aclXattrSize(f, posixAccessACL)
	// A POSIX access ACL has a four-byte header and eight bytes per
	// entry. Owner, owning group and other are always present.
	if err != nil || (present && size != 4+3*8) {
		return present, err
	}
	// NFS and TrueNAS ZFS expose different NFSv4 ACL formats. Treat
	// either as an extended ACL without trying to match the mode bits.
	for _, name := range []string{"system.nfs4_acl", "system.nfs4_acl_xdr"} {
		if _, present, err := aclXattrSize(f, name); present || err != nil {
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
