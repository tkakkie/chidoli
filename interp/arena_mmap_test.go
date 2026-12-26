//go:build darwin || linux

package interp

import (
	"syscall"
	"testing"
)

func TestOSArenaMmapAndFree(t *testing.T) {
	// Size 0 gives no mapping and freeing it does nothing.
	zeroBuf, err := osAllocArena(0)
	if err != nil {
		t.Fatalf("osAllocArena(0) returned error: %v", err)
	}
	if zeroBuf != nil {
		t.Fatalf("osAllocArena(0) returned len=%d non-nil slice, want nil", len(zeroBuf))
	}
	osFreeArena(zeroBuf)
	osFreeArena([]byte{})

	const size = 64 * 1024
	buf, err := osAllocArena(size)
	if err != nil {
		t.Fatalf("osAllocArena(%d) failed: %v", size, err)
	}
	if len(buf) != size {
		t.Fatalf("osAllocArena(%d) returned len=%d", size, len(buf))
	}

	// Write to the mapped memory.
	buf[0] = 0x5a
	buf[len(buf)-1] = 0xa5
	if buf[0] != 0x5a || buf[len(buf)-1] != 0xa5 {
		t.Fatalf("mapped memory did not retain written bytes")
	}

	// A direct Munmap on a live buffer must succeed, proving it is an OS mapping
	// rather than ordinary heap memory.
	directBuf, err := osAllocArena(size)
	if err != nil {
		t.Fatalf("osAllocArena(%d) for direct munmap failed: %v", size, err)
	}
	if err := syscall.Munmap(directBuf); err != nil {
		t.Fatalf("first direct syscall.Munmap failed: %v", err)
	}

	// Freeing must unmap the slice, so a second Munmap of the same slice fails.
	osFreeArena(buf)
	if err := syscall.Munmap(buf); err == nil {
		t.Fatalf("second syscall.Munmap succeeded after osFreeArena; mapping was not released")
	}
}
