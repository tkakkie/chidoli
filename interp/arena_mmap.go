//go:build darwin || linux

package interp

import "syscall"

func osAllocArena(size int64) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	if int64(int(size)) != size {
		return nil, syscall.ENOMEM
	}
	return syscall.Mmap(-1, 0, int(size), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
}

func osFreeArena(buf []byte) {
	if len(buf) > 0 {
		_ = syscall.Munmap(buf)
	}
}
