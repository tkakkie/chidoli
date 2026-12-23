package main

import (
	"bufio"
	"errors"
	"io"
	"math"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

var recordInputConflict = errors.New("--record must be distinct from inputs and standard output and error")

// Check without opening before the build. Repeat the path check before opening
// and the file check before truncating, since the C compiler ran in between.
// On success with create set, the caller owns the open file.
// The program writes through that descriptor, so it writes to the file checked.
func (o options) prepareRecord(create bool) (*os.File, error) {
	results := findResultsDirectory()
	if err := results.checkOutput(o.record, ""); err != nil {
		return nil, err
	}
	// A file removed during the build is still an input path. Refuse a
	// record there, including through a dangling symlink.
	if create {
		target, targetErr := resolvePath(o.record)
		for _, input := range o.inputs {
			if input.path == o.record {
				return nil, recordInputConflict
			}
			if targetErr == nil {
				if path, err := resolvePath(input.path); err == nil && path == target {
					return nil, recordInputConflict
				}
			}
		}
	}
	if !create {
		info, err := os.Stat(o.record)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if err := results.checkOpenedOutput(o.record, "", info); err != nil {
			return nil, err
		}
		return nil, o.checkRecordTarget(info)
	}
	f, createdPath, err := openRecordOutput(o.record)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		err = results.checkOpenedOutput(o.record, createdPath, info)
	}
	if err == nil {
		err = o.checkRecordTarget(info)
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err != nil {
		if createdPath != "" && info != nil {
			err = errors.Join(err, removeCreatedFile(createdPath, info, f, true))
		}
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// Return a cleanup path only when exclusive creation established ownership.
func openRecordOutput(path string) (*os.File, string, error) {
	return openRecordOutputWith(path, os.OpenFile)
}

func openRecordOutputWith(path string, open func(string, int, os.FileMode) (*os.File, error)) (*os.File, string, error) {
	const flags = os.O_WRONLY | syscall.O_NONBLOCK
	f, err := open(path, flags, 0)
	if !errors.Is(err, os.ErrNotExist) {
		return f, "", err
	}
	// Follow a dangling symlink before using O_EXCL, so rejecting a new
	// record can remove its file without removing the symlink.
	if resolved, err := resolvePath(path); err == nil {
		createFlags := flags | os.O_CREATE | os.O_EXCL
		if runtime.GOOS == "darwin" {
			// fstat needs a readable descriptor when an inherited ACL denies reading the file status.
			createFlags = os.O_RDWR | syscall.O_NONBLOCK | os.O_CREATE | os.O_EXCL
		}
		f, err = open(resolved, createFlags, 0666)
		if errors.Is(err, os.ErrExist) {
			f, err = open(path, flags, 0)
			if !errors.Is(err, os.ErrNotExist) {
				return f, "", err
			}
			f, err = open(resolved, createFlags, 0666)
		}
		if err == nil {
			return f, resolved, nil
		}
	}
	// A relative open may work even when the working directory is inaccessible
	// by its absolute path. The original path also reports the original error.
	f, err = open(path, flags|os.O_CREATE, 0666)
	return f, "", err
}

func (o options) checkRecordTarget(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("--record requires a regular file")
	}
	for _, input := range o.inputs {
		current, _ := os.Stat(input.path)
		if os.SameFile(info, input.info) || os.SameFile(info, current) {
			return recordInputConflict
		}
	}
	if len(o.inputs) == 0 {
		// The option check runs before the program and link files are pinned.
		for _, path := range append([]string{o.source}, o.links...) {
			other, err := os.Stat(path)
			if err == nil && os.SameFile(info, other) {
				return recordInputConflict
			}
		}
	}
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if other, err := f.Stat(); err == nil && os.SameFile(info, other) {
			return recordInputConflict
		}
	}
	return nil
}

func copyRecord(path, dest string) error {
	in, _, err := openRegular(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	return errors.Join(validateRecord(bufio.NewReader(io.TeeReader(in, out))), out.Close())
}

var (
	programLine = regexp.MustCompile("^program [0-9a-f]{64}\n$")
	recordName  = regexp.MustCompile("^[A-Za-z_][A-Za-z_0-9]*$")
	badRecord   = errors.New("invalid Chidoli record")
)

func validateRecord(r *bufio.Reader) error {
	version, err := r.ReadSlice('\n')
	if err != nil || string(version) != cgen.RecordHeader {
		return badRecord
	}
	program, err := r.ReadSlice('\n')
	if err != nil || !programLine.Match(program) {
		return badRecord
	}
	// A malformed token matters only once LF proves the line complete.
	// Byte strings have no length limit. Check their digits as they pass.
	const (
		start = iota
		name
		arguments
		callResults
		clockValue
		invalid
	)
	state := start
	var token [255]byte
	n := 0
	byteString, odd := false, false
	for {
		b, err := r.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if b != ' ' && b != '\n' {
			if byteString {
				if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
					state = invalid
				}
				odd = !odd
				continue
			}
			if n == 0 && b == 'x' && (state == arguments || state == callResults || state == clockValue) {
				byteString = true
				continue
			}
			if n == len(token) {
				state = invalid
			} else {
				token[n] = b
				n++
			}
			continue
		}
		word := string(token[:n])
		value := byteString && !odd
		if !byteString && (state == arguments || state == callResults || state == clockValue) && word != "=" {
			value = recordValue(word)
		}
		n = 0
		byteString, odd = false, false
		switch {
		case state == start && word == "call":
			state = name
		case state == arguments && word == "=" && b == '\n':
			state = start
			continue
		case state == arguments && word == "=":
			state = callResults
		case state == start && word == "clock":
			state = clockValue
		case state == name && recordName.MatchString(word):
			state = arguments
		case state == arguments && value, state == callResults && value && b == ' ':
		case (state == callResults || state == clockValue) && b == '\n' && value:
			state = start
			continue
		default:
			state = invalid
		}
		if b == '\n' {
			return badRecord
		}
	}
}

func recordValue(s string) bool {
	switch s {
	case "true", "false", "nan", "none":
		return true
	}
	if strings.HasPrefix(s, "#") {
		_, err := strconv.ParseInt(s[1:], 10, 64)
		return err == nil && s[1] >= '1' && s[1] <= '9'
	}
	if strings.HasPrefix(s, "0x") {
		if len(s) != 10 && len(s) != 18 || strings.ContainsAny(s, "ABCDEF") {
			return false
		}
		bits, err := strconv.ParseUint(s[2:], 16, 64)
		if len(s) == 10 {
			return err == nil && !math.IsNaN(float64(math.Float32frombits(uint32(bits))))
		}
		return err == nil && !math.IsNaN(math.Float64frombits(bits))
	}
	if strings.HasPrefix(s, "-") {
		_, err := strconv.ParseInt(s, 10, 64)
		return err == nil && s[1] != '0'
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil && (len(s) == 1 || s[0] != '0')
}
