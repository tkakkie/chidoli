package main

import (
	"encoding/binary"
	"io/fs"
	"os"
	"reflect"
	"runtime"
	"syscall"
)

func fileStamp(buf []byte, path string, st fs.FileInfo, ctime int64) []byte {
	s := st.Sys().(*syscall.Stat_t)
	// Paths cannot contain NUL. Use fixed-width fields for the many SDK entries.
	buf = append(buf[:0], path...)
	buf = append(buf, 0)
	for _, n := range [...]uint64{uint64(s.Dev), s.Ino, uint64(s.Size), uint64(st.ModTime().UnixNano()), uint64(ctime)} {
		buf = binary.LittleEndian.AppendUint64(buf, n)
	}
	return buf
}

// Stat_t spells the status time differently on the two systems.
func changed(st os.FileInfo) int64 {
	field := "Ctimespec"
	if runtime.GOOS == "linux" {
		field = "Ctim"
	}
	ts := reflect.ValueOf(st.Sys()).Elem().FieldByName(field).Interface().(syscall.Timespec)
	return ts.Nano()
}
