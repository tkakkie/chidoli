package main

import (
	"os"
	"syscall"
	"unsafe"
)

// On Linux the cache's mode check also bounds any ACL grants.
func noACL(*os.File) bool { return true }

func hasExtendedACL(f *os.File) (bool, error) {
	name := []byte("system.posix_acl_access\x00")
	size, _, errno := syscall.Syscall6(syscall.SYS_FGETXATTR, f.Fd(),
		uintptr(unsafe.Pointer(&name[0])), 0, 0, 0, 0)
	switch errno {
	case syscall.ENODATA, syscall.ENOTSUP:
		return false, nil
	case 0:
		// A POSIX access ACL has a four-byte header and eight bytes
		// per entry. Owner, owning group and other are always present.
		return size > 4+3*8, nil
	default:
		return false, errno
	}
}
