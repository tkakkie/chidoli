package interp

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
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
	DefaultRecordVersion = "v0.1.0"
	hashDigits           = 2 * sha256.Size

	// maxName is the longest name in C (4.8, 18.4). No value but an x... word
	// (27.4) is as long.
	maxName = 255

	// recordBufSize is the fixed buffer size used to stream a record during
	// replay, so memory does not grow with line or word length (12.6, 27.4).
	recordBufSize = 16 * 1024

	// Canonical NaN bit patterns in 27.4 (lowest byte first: 0000c07f and
	// 000000000000f87f).
	canonF32NaN uint32 = 0x7fc00000
	canonF64NaN uint64 = 0x7ff8000000000000

	hexDigitsLower = "0123456789abcdef"
)

var (
	canonF32NaNBytes = [4]byte{0x00, 0x00, 0xc0, 0x7f}
	canonF64NaNBytes = [8]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x7f}
)

func validRecordVersion(version string) bool {
	return version == "v0.0.7" || version == "v0.1.0"
}

func recordPrefix(version string) string {
	return "chidoli-record " + version + "\nprogram "
}

func recordProgramHash(src []byte) [sha256.Size]byte {
	sum := sha256.Sum256(src)
	// 23.14: single-module program hash is SHA-256 of "<sha256-hex>\n".
	return sha256.Sum256([]byte(fmt.Sprintf("%x\n", sum)))
}

// RecordProgramHash computes the program hash for a record (18.2, 23.14) over
// all modules in 23.3 order.
func RecordProgramHash(mods []*Module) [sha256.Size]byte {
	if len(mods) == 0 {
		return recordProgramHash(nil)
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
	rs    io.ReadSeeker
	lines *bufio.Reader
	mem   []byte // when non-nil, readByte reads from mem instead of lines
	line  int    // number of the line read last
	hash  string // hash recorded in line 2
	// otherProgram: the record is from a source with another hash (18.4).
	otherProgram bool
	// nextRes is the last resource number handed out by a result Some (27.4).
	nextRes uint64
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

// newRecord reads a record that checkRecord accepted, from its start.
func newRecord(r io.ReadSeeker, hash string, src []byte, version string) (*Record, error) {
	if _, err := io.CopyN(io.Discard, r, int64(len(recordPrefix(version))+hashDigits+1)); err != nil {
		return nil, err
	}
	sum := recordProgramHash(src)
	return &Record{
		rs:           r,
		lines:        bufio.NewReaderSize(r, recordBufSize),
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
		state = state.nextBytes(part, xHex && !xHexOdd)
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
func (s lineState) next(part string, isXHex bool) lineState {
	return s.nextBytes([]byte(part), isXHex)
}

func (s lineState) nextBytes(part []byte, isXHex bool) lineState {
	switch s {
	case lineStart:
		switch string(part) {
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
		if len(part) == 1 && part[0] == '=' {
			return lineEquals
		}
		if isXHex || isRecordValue(part) {
			return lineArgs
		}
	case lineClock:
		if isXHex || isRecordValue(part) {
			return lineFull
		}
	case lineEquals:
		if isXHex || isRecordValue(part) {
			return lineEquals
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

func parseDecimalBounded(digits []byte, limit uint64) bool {
	var n uint64
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
		d := uint64(c - '0')
		if n > (limit-d)/10 {
			return false
		}
		n = n*10 + d
	}
	return true
}

func parseLowerHexUint(digits []byte) (uint64, bool) {
	var u uint64
	for _, c := range digits {
		d, ok := fromLowerHex(c)
		if !ok {
			return 0, false
		}
		u = u<<4 | uint64(d)
	}
	return u, true
}

func isResourceNumber(digits []byte) bool {
	if len(digits) == 0 || digits[0] < '1' || digits[0] > '9' {
		return false
	}
	return parseDecimalBounded(digits, math.MaxInt64)
}

func isCName(s []byte) bool {
	if len(s) == 0 || len(s) > maxName || isDigit(s[0]) {
		return false
	}
	for _, c := range s {
		if !isAlpha(c) && !isDigit(c) && c != '_' {
			return false
		}
	}
	return true
}

// isRecordValue reports whether the table of 18.2 or 27.4 writes text for some
// type. Long x... byte values are checked while streaming.
// The smaller integer types write nothing that i64 and u64 do not.
func isRecordValue(text []byte) bool {
	switch string(text) {
	case "none", "true", "false", "nan":
		return true
	}
	if len(text) == 0 {
		return false
	}
	if text[0] == '#' {
		return isResourceNumber(text[1:])
	}
	if len(text) >= 2 && text[0] == '0' && text[1] == 'x' {
		switch len(text) {
		case 10:
			u, ok := parseLowerHexUint(text[2:])
			return ok && uint32(u)&0x7fffffff <= 0x7f800000
		case 18:
			u, ok := parseLowerHexUint(text[2:])
			return ok && u&0x7fffffffffffffff <= 0x7ff0000000000000
		default:
			return false
		}
	}
	if len(text) == 1 && text[0] == '0' {
		return true
	}
	neg := text[0] == '-'
	digits := text
	limit := uint64(math.MaxUint64)
	if neg {
		digits = text[1:]
		limit = 1 << 63
	}
	if len(digits) == 0 || digits[0] < '1' || digits[0] > '9' {
		return false
	}
	return parseDecimalBounded(digits, limit)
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

func fromLowerHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

func (rec *Record) offset() int64 {
	cur, err := rec.rs.Seek(0, io.SeekCurrent)
	if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	return cur - int64(rec.lines.Buffered())
}

func (rec *Record) seekTo(off int64) {
	if _, err := rec.rs.Seek(off, io.SeekStart); err != nil {
		panic(&StopError{IsReadErr: true})
	}
	rec.lines.Reset(rec.rs)
}

func (rec *Record) readByte() (byte, bool) {
	if rec.mem != nil {
		if len(rec.mem) == 0 {
			return 0, false
		}
		c := rec.mem[0]
		rec.mem = rec.mem[1:]
		return c, true
	}
	c, err := rec.lines.ReadByte()
	if err == nil {
		return c, true
	}
	if err == io.EOF {
		return 0, false
	}
	panic(&StopError{IsReadErr: true})
}

func (rec *Record) matchByte(want byte) bool {
	c, ok := rec.readByte()
	return ok && c == want
}

func (rec *Record) matchLiteral(s string) bool {
	for i := 0; i < len(s); i++ {
		if !rec.matchByte(s[i]) {
			return false
		}
	}
	return true
}

func (rec *Record) readSmallWord(buf []byte) (string, byte, bool) {
	n := 0
	for {
		c, ok := rec.readByte()
		if !ok {
			return "", 0, false
		}
		if c == ' ' || c == '\n' {
			return string(buf[:n]), c, n > 0
		}
		if n >= len(buf) {
			return "", 0, false
		}
		buf[n] = c
		n++
	}
}

func (rec *Record) matchHexByte(b byte) bool {
	hi, ok := rec.readByte()
	if !ok || hi != hexDigitsLower[b>>4] {
		return false
	}
	lo, ok := rec.readByte()
	return ok && lo == hexDigitsLower[b&0x0f]
}

func (rec *Record) matchHexBytes(b []byte) bool {
	for _, x := range b {
		if !rec.matchHexByte(x) {
			return false
		}
	}
	return true
}

func (rec *Record) readHexByte() (byte, bool) {
	hi, ok := rec.readByte()
	if !ok {
		return 0, false
	}
	h, ok := fromLowerHex(hi)
	if !ok {
		return 0, false
	}
	lo, ok := rec.readByte()
	if !ok {
		return 0, false
	}
	l, ok := fromLowerHex(lo)
	if !ok {
		return 0, false
	}
	return h<<4 | l, true
}

// unwrapSingle skips levels that hold a single part at offset 0. The answer
// is stored in the type, so it takes no longer for a deep chain.
func unwrapSingle(typ *Type) *Type {
	if typ.singleInner != nil {
		return typ.singleInner
	}
	return typ
}

func (rec *Record) matchSlotHex(typ *Type, slot localSlot) bool {
	if !rec.matchByte('x') {
		return false
	}
	switch typ.Kind {
	case TyStr:
		sv := slot.ref.(*strView)
		checkArena(sv.mem)
		if sv.length == 0 {
			return true
		}
		return rec.matchHexBytes(sv.mem.buf[sv.off : sv.off+sv.length])
	case TySlice:
		sv := slot.ref.(*sliceView)
		checkArena(sv.mem)
		elem := sv.elemType
		stride := elem.Size
		for i := int64(0); i < sv.length; i++ {
			if !rec.matchValueHex(elem, sv.mem.buf, sv.off+i*stride) {
				return false
			}
		}
		return true
	default:
		checkArena(slot.mem)
		return rec.matchValueHex(typ, slot.mem.buf, slot.off)
	}
}

func (rec *Record) matchValueHex(typ *Type, buf []byte, off int64) bool {
	typ = unwrapSingle(typ)
	switch typ.Kind {
	case TyI8, TyU8, TyI16, TyU16, TyI32, TyU32, TyI64, TyU64:
		return rec.matchHexBytes(buf[off : off+typ.Size])
	case TyBool:
		b := buf[off]
		if b != 0 {
			b = 1
		}
		return rec.matchHexByte(b)
	case TyF32:
		bits := binary.LittleEndian.Uint32(buf[off : off+4])
		if bits&0x7fffffff > 0x7f800000 {
			return rec.matchHexBytes(canonF32NaNBytes[:])
		}
		return rec.matchHexBytes(buf[off : off+4])
	case TyF64:
		bits := binary.LittleEndian.Uint64(buf[off : off+8])
		if bits&0x7fffffffffffffff > 0x7ff0000000000000 {
			return rec.matchHexBytes(canonF64NaNBytes[:])
		}
		return rec.matchHexBytes(buf[off : off+8])
	case TyStruct:
		for _, f := range typ.Fields {
			if !rec.matchValueHex(f.Type, buf, off+f.Offset) {
				return false
			}
		}
		return true
	case TyArray:
		stride := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			if !rec.matchValueHex(typ.Elem, buf, off+i*stride) {
				return false
			}
		}
		return true
	default:
		panic(fmt.Sprintf("unexpected type kind in record argument: %d", typ.Kind))
	}
}

func (rec *Record) readSlotHex(typ *Type, slot localSlot, write bool) bool {
	if !rec.matchByte('x') {
		return false
	}
	if typ.Kind == TySlice {
		sv := slot.ref.(*sliceView)
		var buf []byte
		if write {
			checkArena(sv.mem)
			if sv.length > 0 {
				buf = sv.mem.buf
			}
		}
		elem := sv.elemType
		stride := elem.Size
		for i := int64(0); i < sv.length; i++ {
			if !rec.readValueHex(elem, buf, sv.off+i*stride, write) {
				return false
			}
		}
		return true
	}
	var buf []byte
	if write {
		checkArena(slot.mem)
		buf = slot.mem.buf
	}
	return rec.readValueHex(typ, buf, slot.off, write)
}

func (rec *Record) readValueHex(typ *Type, buf []byte, off int64, write bool) bool {
	typ = unwrapSingle(typ)
	switch typ.Kind {
	case TyI8, TyU8, TyI16, TyU16, TyI32, TyU32, TyI64, TyU64, TyF32, TyF64:
		var raw [8]byte
		for i := int64(0); i < typ.Size; i++ {
			b, ok := rec.readHexByte()
			if !ok {
				return false
			}
			raw[i] = b
		}
		if !write {
			switch typ.Kind {
			case TyF32:
				bits := binary.LittleEndian.Uint32(raw[:4])
				return bits&0x7fffffff <= 0x7f800000 || bits == canonF32NaN
			case TyF64:
				bits := binary.LittleEndian.Uint64(raw[:8])
				return bits&0x7fffffffffffffff <= 0x7ff0000000000000 || bits == canonF64NaN
			}
			return true
		}
		copy(buf[off:off+typ.Size], raw[:typ.Size])
		return true
	case TyStruct:
		for _, f := range typ.Fields {
			if !rec.readValueHex(f.Type, buf, off+f.Offset, write) {
				return false
			}
		}
		return true
	case TyArray:
		stride := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			if !rec.readValueHex(typ.Elem, buf, off+i*stride, write) {
				return false
			}
		}
		return true
	default:
		panic(fmt.Sprintf("unexpected type kind in record written value: %d", typ.Kind))
	}
}

func (rec *Record) badCall(pos Pos, cname string) {
	rec.stop("R0601", pos, fmt.Sprintf("line %d of the record does not fit this call: call %s", rec.line, cname))
	panic("unreachable")
}

// clockNs replays a call of clock_ns() at pos.
func (rec *Record) clockNs(pos Pos) Value {
	rec.line++
	if _, err := rec.lines.Peek(1); err == io.EOF {
		rec.stop("R0601", pos, "the record has no line left for this call: clock")
	} else if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	var buf [32]byte
	if rec.matchLiteral("clock ") {
		if word, delim, ok := rec.readSmallWord(buf[:]); ok && delim == '\n' {
			if v, ok := parseRecorded(TypeI64, word); ok {
				return v
			}
		}
	}
	rec.stop("R0601", pos, fmt.Sprintf("line %d of the record does not fit this call: clock", rec.line))
	panic("unreachable")
}

func resourceWord(num uint64) string {
	if num == 0 {
		internalf("invalid resource number 0")
	}
	return "#" + strconv.FormatUint(num, 10)
}

func slotResourceNum(slot localSlot) uint64 {
	checkArena(slot.mem)
	return binary.LittleEndian.Uint64(slot.mem.buf[slot.off : slot.off+8])
}

func (rec *Record) readMutWords(x *ExternDecl, slots []localSlot, write bool) bool {
	firstMut := true
	si := 0
	for i, p := range x.Params {
		if p.Mode == ModeNone || p.Mode == ModeMove {
			continue
		}
		if p.Mode == ModeMut && x.ParamTypes[i].Kind != TyResource {
			if !firstMut && !rec.matchByte(' ') {
				return false
			}
			firstMut = false
			if !rec.readSlotHex(x.ParamTypes[i], slots[si], write) {
				return false
			}
		}
		si++
	}
	return rec.matchByte('\n')
}

// call replays a call at pos of the external function x (18.4, 27.4).
// vals holds the arguments for parameters without a mode; slots holds the
// arguments for parameters with ref or mut, each in parameter order.
func (rec *Record) call(pos Pos, x *ExternDecl, vals []Value, slots []localSlot) Value {
	rec.line++
	if _, err := rec.lines.Peek(1); err == io.EOF {
		rec.stop("R0601", pos, "the record has no line left for this call: call "+x.CName)
	} else if err != nil {
		panic(&StopError{IsReadErr: true})
	}
	if !rec.matchLiteral("call ") || !rec.matchLiteral(x.CName) {
		rec.badCall(pos, x.CName)
	}
	vi, si := 0, 0
	hasMut := false
	for i, p := range x.Params {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
		pt := x.ParamTypes[i]
		if p.Mode == ModeNone {
			if !rec.matchLiteral(formatRecorded(pt, vals[vi])) {
				rec.badCall(pos, x.CName)
			}
			vi++
		} else if p.Mode == ModeMove {
			if !rec.matchLiteral(resourceWord(vals[vi].u)) {
				rec.badCall(pos, x.CName)
			}
			vi++
		} else if pt.Kind == TyResource {
			if !rec.matchLiteral(resourceWord(slotResourceNum(slots[si]))) {
				rec.badCall(pos, x.CName)
			}
			si++
		} else {
			if !rec.matchSlotHex(pt, slots[si]) {
				rec.badCall(pos, x.CName)
			}
			if p.Mode == ModeMut {
				hasMut = true
			}
			si++
		}
	}
	if !rec.matchLiteral(" =") {
		rec.badCall(pos, x.CName)
	}
	var res Value
	if x.ReturnType != nil {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
		var buf [32]byte
		word, delim, ok := rec.readSmallWord(buf[:])
		wantDelim := byte('\n')
		if hasMut {
			wantDelim = ' '
		}
		if !ok || delim != wantDelim {
			rec.badCall(pos, x.CName)
		}
		if x.ReturnType.Kind == TyOption && x.ReturnType.Elem.Kind == TyResource {
			if word == "none" {
				res = makeCase(x.ReturnType, 0, Value{})
			} else if next := rec.nextRes + 1; next <= math.MaxInt64 && word == "#"+strconv.FormatUint(next, 10) {
				rec.nextRes = next
				res = makeCase(x.ReturnType, 1, Value{u: next})
			} else {
				rec.badCall(pos, x.CName)
			}
		} else {
			res, ok = parseRecorded(x.ReturnType, word)
			if !ok {
				rec.badCall(pos, x.CName)
			}
		}
		if !hasMut {
			return res
		}
	} else if !hasMut {
		if !rec.matchByte('\n') {
			rec.badCall(pos, x.CName)
		}
		return Value{}
	} else {
		if !rec.matchByte(' ') {
			rec.badCall(pos, x.CName)
		}
	}
	// If the rest of the line is already in the buffer, validate and write
	// directly from it without seeking back and re-reading the file.
	if n := rec.lines.Buffered(); n > 0 {
		if peek, err := rec.lines.Peek(n); err == nil {
			if lf := bytes.IndexByte(peek, '\n'); lf >= 0 {
				line := peek[:lf+1]
				rec.mem = line
				ok := rec.readMutWords(x, slots, false)
				rec.mem = nil
				if !ok {
					rec.badCall(pos, x.CName)
				}
				rec.mem = line
				ok = rec.readMutWords(x, slots, true)
				rec.mem = nil
				if !ok {
					panic(&StopError{IsReadErr: true})
				}
				if _, err := rec.lines.Discard(lf + 1); err != nil {
					panic(&StopError{IsReadErr: true})
				}
				return res
			}
		}
	}
	// Validate all written mut words and the terminating LF first, then seek
	// back and write them into place (27.4).
	writtenOff := rec.offset()
	for _, write := range [2]bool{false, true} {
		if write {
			rec.seekTo(writtenOff)
		}
		if !rec.readMutWords(x, slots, write) {
			if write {
				panic(&StopError{IsReadErr: true})
			}
			rec.badCall(pos, x.CName)
		}
	}
	return res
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
