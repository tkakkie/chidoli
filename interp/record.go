package interp

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const (
	// DefaultRecordVersion is the version in the first line of a record (18.2)
	// when no other version is requested.
	DefaultRecordVersion = "v0.0.6"
	hashDigits           = 2 * sha256.Size

	// maxName is the longest name in C (4.8, 18.4). No value but an x... word
	// (27.4) is as long.
	maxName = 255

	// maxCallLine is more than the longest line that fits a call: "call", a
	// name, 127 arguments (12.6) and a result of at most 20 characters, less
	// than 3000 bytes together. A longer line fits none.
	maxCallLine = 4096
)

func validRecordVersion(version string) bool {
	return version == "v0.0.5" || version == "v0.0.6"
}

func recordPrefix(version string) string {
	return "chidoli-record " + version + "\nprogram "
}

func recordProgramHash(version string, src []byte) [sha256.Size]byte {
	sum := sha256.Sum256(src)
	if version == "v0.0.5" {
		return sum
	}
	// 23.14: single-module program hash is SHA-256 of "<sha256-hex>\n".
	return sha256.Sum256([]byte(fmt.Sprintf("%x\n", sum)))
}

// RecordProgramHash computes the program hash for a record (18.2, 23.14) over
// all modules in 23.3 order.
func RecordProgramHash(version string, mods []*Module) [sha256.Size]byte {
	if len(mods) == 0 {
		return recordProgramHash(version, nil)
	}
	if version == "v0.0.5" {
		return sha256.Sum256(mods[0].Src)
	}
	var b strings.Builder
	for _, m := range mods {
		sum := sha256.Sum256(m.Src)
		fmt.Fprintf(&b, "%x", sum)
		if m.Name != "" {
			b.WriteByte(' ')
			b.WriteString(m.Name)
		}
		b.WriteByte('\n')
	}
	return sha256.Sum256([]byte(b.String()))
}

// Record is a checked record (18.2) that a run reads line by line.
type Record struct {
	file  *os.File // the copy, which has no name any more
	lines *bufio.Reader
	line  int    // number of the line read last
	hash  string // hash recorded in line 2
	// otherProgram: the record is from a source with another hash (18.4).
	otherProgram bool
}

// SetProgramHash updates whether the record's hash matches sum (18.4, 23.14).
func (rec *Record) SetProgramHash(sum [sha256.Size]byte) {
	rec.otherProgram = rec.hash != hex.EncodeToString(sum[:])
}

// recordOpenHook, if not nil, is called with the path between the check of
// OpenRecord and the opening of the file. Only tests set it.
var recordOpenHook func(path string)

// OpenRecord checks the record at path (18.4) for a run of the program with
// the source src, and copies it whole in the same pass, so that the run does
// not depend on the file (18.1). Every error is one with exit code 2.
func OpenRecord(path string, src []byte) (*Record, error) {
	return OpenRecordVersion(path, src, DefaultRecordVersion)
}

// OpenRecordVersion is like OpenRecord, but checks that the first line of the
// record names version instead of DefaultRecordVersion.
func OpenRecordVersion(path string, src []byte, version string) (*Record, error) {
	if !validRecordVersion(version) {
		return nil, fmt.Errorf("invalid record version %q", version)
	}
	// 18.1: a regular file, found without opening the file.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if recordOpenHook != nil {
		recordOpenHook(path)
	}
	// The path may name another file by now. O_NONBLOCK keeps the opening of
	// a FIFO from waiting for a writer; a regular file reads as without it.
	in, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, errors.New("not a regular file when it was opened")
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("the path names a different file from the one checked")
	}
	tmp, err := os.CreateTemp("", "chidoli-record-")
	if err != nil {
		return nil, err
	}
	rec, err := copyRecord(tmp, in, src, version)
	if err != nil {
		tmp.Close()
		return nil, err
	}
	return rec, nil
}

func copyRecord(tmp *os.File, in io.Reader, src []byte, version string) (*Record, error) {
	// Without its name the copy goes away with the process, however it ends.
	if err := os.Remove(tmp.Name()); err != nil {
		return nil, err
	}
	hash, err := checkRecordVersion(io.TeeReader(in, tmp), version)
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	rec, err := newRecord(tmp, hash, src, version)
	if err != nil {
		return nil, err
	}
	rec.file = tmp
	return rec, nil
}

// newRecord reads a record that checkRecordVersion accepted, from its start.
func newRecord(r io.Reader, hash string, src []byte, version string) (*Record, error) {
	prefix := recordPrefix(version)
	if _, err := io.CopyN(io.Discard, r, int64(len(prefix)+hashDigits+1)); err != nil {
		return nil, err
	}
	sum := recordProgramHash(version, src)
	return &Record{
		lines:        bufio.NewReaderSize(r, maxCallLine),
		line:         2,
		hash:         hash,
		otherProgram: hash != hex.EncodeToString(sum[:]),
	}, nil
}

// Close gives the copy of the record back.
func (rec *Record) Close() error { return rec.file.Close() }

// lineState says what the parts of a line so far are.
type lineState int

const (
	lineStart  lineState = iota // nothing yet
	lineClock                   // clock
	lineCall                    // call
	lineArgs                    // call, a name and any number of values
	lineEquals                  // the same and =
	lineFull                    // a form that takes no other part
	lineBad                     // no form of 18.4
)

// checkRecord reads r to its end, checks it as 18.4 says for
// DefaultRecordVersion, and returns its hash.
func checkRecord(r io.Reader) (hash string, err error) {
	return checkRecordVersion(r, DefaultRecordVersion)
}

// checkRecordVersion reads r to its end, checks it as 18.4 says for version,
// and returns its hash. It keeps one part of one line at a time, so its memory
// does not grow with the record or with a line of it (12.6).
func checkRecordVersion(r io.Reader, version string) (hash string, err error) {
	if !validRecordVersion(version) {
		return "", fmt.Errorf("invalid record version %q", version)
	}
	v6 := version == "v0.0.6"
	prefix := recordPrefix(version)
	in := bufio.NewReaderSize(r, 1<<16)
	head := make([]byte, len(prefix)+hashDigits+1)
	if _, err := io.ReadFull(in, head); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	rest, ok := strings.CutPrefix(string(head), prefix)
	hash, ended := strings.CutSuffix(rest, "\n")
	if !ok || !ended || strings.Trim(hash, "0123456789abcdef") != "" {
		return "", fmt.Errorf("it does not begin with the two first lines of a record of %s", version)
	}
	state, line := lineStart, 3
	part := make([]byte, 0, maxName+1)
	partLen := 0
	xHex, xHexOdd := false, false
	for {
		c, err := in.ReadByte()
		if err == io.EOF {
			// What follows the last LF is an incomplete line, not checked.
			return hash, nil
		}
		if err != nil {
			return "", err
		}
		if c != ' ' && c != '\n' {
			if partLen == 0 {
				xHex = c == 'x'
				xHexOdd = false
			} else if xHex {
				if isLowerHex(c) {
					xHexOdd = !xHexOdd
				} else {
					xHex = false
				}
			}
			partLen++
			// One byte more than maxName is enough to see that a name or non-x value is too long.
			if len(part) <= maxName {
				part = append(part, c)
			}
			continue
		}
		state = state.next(string(part), v6, v6 && xHex && !xHexOdd)
		part = part[:0]
		partLen = 0
		xHex, xHexOdd = false, false
		if c == '\n' {
			if state != lineEquals && state != lineFull {
				return "", fmt.Errorf("line %d has no form of a line of a record", line)
			}
			state = lineStart
			line++
		}
	}
}

// next is the state after one more part.
func (s lineState) next(part string, v6, isXHex bool) lineState {
	switch s {
	case lineStart:
		switch part {
		case "clock":
			return lineClock
		case "call":
			return lineCall
		}
	case lineCall:
		if isCName(part) {
			return lineArgs
		}
	case lineArgs:
		if part == "=" {
			return lineEquals
		}
		if isXHex || isRecordValue(part, v6) {
			return lineArgs
		}
	case lineClock:
		if isXHex || isRecordValue(part, v6) {
			return lineFull
		}
	case lineEquals:
		if isXHex || isRecordValue(part, v6) {
			if v6 {
				return lineEquals
			}
			return lineFull
		}
	case lineFull, lineBad:
	default:
		panic(fmt.Sprintf("unexpected lineState: %d", s))
	}
	return lineBad
}

func isLowerHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

func isResourceNumber(digits string) bool {
	if len(digits) == 0 || digits[0] < '1' || digits[0] > '9' {
		return false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return err == nil && n >= 1 && strconv.FormatInt(n, 10) == digits
}

func isCName(s string) bool {
	if s == "" || len(s) > maxName || isDigit(s[0]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isAlpha(s[i]) && !isDigit(s[i]) && s[i] != '_' {
			return false
		}
	}
	return true
}

// isRecordValue reports whether the table of 18.2 (or, for v0.0.6, 27.4) writes
// text for some type. Long x... byte values are checked while streaming.
// The smaller integer types write nothing that i64 and u64 do not.
func isRecordValue(text string, v6 bool) bool {
	if v6 {
		if text == "none" {
			return true
		}
		if digits, ok := strings.CutPrefix(text, "#"); ok {
			return isResourceNumber(digits)
		}
	}
	for _, typ := range []*Type{TypeI64, TypeU64, TypeBool, TypeF32, TypeF64} {
		if _, ok := parseRecorded(typ, text); ok {
			return true
		}
	}
	return false
}

// formatRecorded writes a value as the table of 18.2 says.
func formatRecorded(typ *Type, v Value) string {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return strconv.FormatInt(int64(v.u), 10)
	case TyU8, TyU16, TyU32, TyU64:
		return strconv.FormatUint(v.u, 10)
	case TyBool:
		return strconv.FormatBool(v.u != 0)
	case TyF32:
		if math.IsNaN(float64(math.Float32frombits(uint32(v.u)))) {
			return "nan"
		}
		return fmt.Sprintf("0x%08x", uint32(v.u))
	case TyF64:
		if math.IsNaN(math.Float64frombits(v.u)) {
			return "nan"
		}
		return fmt.Sprintf("0x%016x", v.u)
	default:
		panic(fmt.Sprintf("unexpected type kind in a record: %d", typ.Kind))
	}
}

// parseRecorded reads a value of type typ. There is one way to write a value,
// so text is right only if formatRecorded gives it back.
func parseRecorded(typ *Type, text string) (Value, bool) {
	var v Value
	var err error
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		var n int64
		n, err = strconv.ParseInt(text, 10, int(typ.BitWidth()))
		v.u = uint64(n)
	case TyU8, TyU16, TyU32, TyU64:
		v.u, err = strconv.ParseUint(text, 10, int(typ.BitWidth()))
	case TyBool:
		v = boolVal(text == "true")
	case TyF32, TyF64:
		if text != "nan" {
			v.u, err = strconv.ParseUint(strings.TrimPrefix(text, "0x"), 16, int(8*typ.Size))
		} else if typ.Kind == TyF32 {
			v.u = uint64(math.Float32bits(float32(math.NaN())))
		} else {
			v.u = math.Float64bits(math.NaN())
		}
	default:
		panic(fmt.Sprintf("unexpected type kind in a record: %d", typ.Kind))
	}
	return v, err == nil && formatRecorded(typ, v) == text
}

// clockNs replays a call of clock_ns() at pos.
func (rec *Record) clockNs(pos Pos) Value {
	return rec.take(pos, "clock", TypeI64)
}

// call replays a call at pos of the external function x.
func (rec *Record) call(pos Pos, x *ExternDecl, args []Value) Value {
	parts := []string{"call", x.CName}
	for i, arg := range args {
		parts = append(parts, formatRecorded(x.ParamTypes[i], arg))
	}
	return rec.take(pos, strings.Join(append(parts, "="), " "), x.ReturnType)
}

// take reads the next line, which must be complete and be start and then, if
// result is not nil, one value of that type (18.4).
func (rec *Record) take(pos Pos, start string, result *Type) Value {
	rec.line++
	line, err := rec.lines.ReadSlice('\n')
	switch err {
	case nil:
		rest, ok := strings.CutPrefix(string(line[:len(line)-1]), start)
		if ok && result == nil && rest == "" {
			return Value{}
		}
		if text, one := strings.CutPrefix(rest, " "); ok && one && result != nil {
			if v, ok := parseRecorded(result, text); ok {
				return v
			}
		}
	case io.EOF:
		if len(line) == 0 {
			rec.stop("R0601", pos, "the record has no line left for this call: "+start)
		}
	case bufio.ErrBufferFull:
		// Longer than any line that fits.
	default:
		panic(&StopError{IsReadErr: true})
	}
	rec.stop("R0601", pos, fmt.Sprintf("line %d of the record does not fit this call: %s", rec.line, start))
	panic("unreachable")
}

// finish checks that nothing is left when main returns from its first call.
func (rec *Record) finish(mainPos Pos) {
	switch _, err := rec.lines.Peek(1); err {
	case nil:
		rec.stop("R0602", mainPos, fmt.Sprintf("the record goes on with line %d after the end of the program", rec.line+1))
	case io.EOF:
	default:
		panic(&StopError{IsReadErr: true})
	}
}

func (rec *Record) stop(code string, pos Pos, msg string) {
	if rec.otherProgram {
		msg += " (this program is not the one that was recorded)"
	}
	stopf(code, pos, msg)
}
