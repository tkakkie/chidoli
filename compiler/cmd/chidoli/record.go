package main

import (
	"bufio"
	"errors"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

// Check without opening before the build. Repeat the path check before opening
// and the file check before truncating, since the C compiler ran in between.
// On success with create set, the caller owns the open file.
// The program writes through that descriptor, so it writes to the file checked.
func (o options) prepareRecord(create bool) (*os.File, error) {
	results := findResultsDirectory()
	if err := results.checkOutput(o.record, ""); err != nil {
		return nil, err
	}
	if !create {
		info, err := os.Stat(o.record)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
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
		if conflict := results.checkOpenedOutput(o.record, createdPath, info); conflict != nil {
			if createdPath != "" {
				conflict = errors.Join(conflict, removeCreatedFile(createdPath, info, f, true))
			}
			return nil, errors.Join(conflict, f.Close())
		}
	}
	if err == nil {
		err = o.checkRecordTarget(info)
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// Return the resolved path only when this open created the file.
func openRecordOutput(path string) (*os.File, string, error) {
	const flags = os.O_WRONLY | syscall.O_NONBLOCK
	f, err := os.OpenFile(path, flags, 0)
	if !errors.Is(err, os.ErrNotExist) {
		return f, "", err
	}
	// Follow a dangling symlink before using O_EXCL, so rejecting a new
	// record can remove its file without removing the symlink.
	resolved, resolveErr := resolvePath(path)
	if resolveErr != nil {
		return nil, "", err
	}
	f, err = os.OpenFile(resolved, flags|os.O_CREATE|os.O_EXCL, 0666)
	if errors.Is(err, os.ErrExist) {
		f, err = os.OpenFile(path, flags, 0)
		return f, "", err
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = &os.PathError{Op: pathErr.Op, Path: path, Err: pathErr.Err}
		}
		return nil, "", err
	}
	return f, resolved, nil
}

func (o options) checkRecordTarget(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("--record requires a regular file")
	}
	conflict := errors.New("--record must be distinct from inputs and standard output and error")
	for _, path := range append([]string{o.source}, o.links...) {
		other, err := os.Stat(path)
		if err == nil && os.SameFile(info, other) {
			return conflict
		}
	}
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if other, err := f.Stat(); err == nil && os.SameFile(info, other) {
			return conflict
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
	// No token in a valid line exceeds 255 bytes.
	const (
		start = iota
		name
		arguments
		result
		invalid
	)
	state := start
	var token [255]byte
	n := 0
	for {
		b, err := r.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if b != ' ' && b != '\n' {
			if n == len(token) {
				state = invalid
			} else {
				token[n] = b
				n++
			}
			continue
		}
		word := string(token[:n])
		n = 0
		switch {
		case state == start && word == "call":
			state = name
		case state == arguments && word == "=" && b == '\n':
			state = start
			continue
		case state == start && word == "clock", state == arguments && word == "=":
			state = result
		case state == name && recordName.MatchString(word):
			state = arguments
		case state == arguments && recordValue(word):
		case state == result && b == '\n' && recordValue(word):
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
	case "true", "false", "nan":
		return true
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
