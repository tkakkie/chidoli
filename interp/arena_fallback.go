//go:build !darwin && !linux

package interp

import "errors"

func osAllocArena(size int64) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	if int64(int(size)) != size {
		return nil, errors.New("arena size exceeds addressable memory")
	}
	return make([]byte, int(size)), nil
}

func osFreeArena([]byte) {}
