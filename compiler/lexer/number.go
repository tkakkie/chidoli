package lexer

import (
	"strconv"
	"strings"
)

// numberWidth extends a prefix to the end of the candidate, including any
// malformed suffix. A range starts a separate token.
func numberWidth(text string, i int) int {
	for ; i < len(text); i++ {
		c, prev := text[i], text[i-1]
		switch {
		case wordByte(c):
		case c == '.' && !strings.HasPrefix(text[i:], ".."):
		case (c == '+' || c == '-') && (prev == 'e' || prev == 'E') && !strings.HasPrefix(text, "0x"):
		default:
			return i
		}
	}
	return len(text)
}

func (s *scanner) number(text string) (Kind, int) {
	if s.first != nil {
		return Integer, numberWidth(text, 1) // Only the token's contribution to limits still matters.
	}
	kind, end := numberPrefix(text)
	width := numberWidth(text, max(1, end))
	switch {
	case kind == "" || width != end:
		s.fail("E1002", "malformed number", "")
		return Integer, width
	case kind == Integer && width >= len("0x")+17:
		// The shortest overflowing integer is a hex literal with 17 digits.
		if _, err := strconv.ParseUint(text[:width], 0, 64); err != nil {
			s.fail("E1007", "integer exceeds 2^64 - 1", "")
		}
	}
	return kind, width
}

func numberPrefix(text string) (Kind, int) {
	start, base := 0, byte(10)
	switch {
	case strings.HasPrefix(text, "0x"):
		start, base = 2, 16
	case strings.HasPrefix(text, "0b"):
		start, base = 2, 2
	}
	end := scanDigits(text, start, base)
	if end == start || base == 10 && text[0] == '0' && end > 1 {
		return "", 0
	}
	if base != 10 || end == len(text) || text[end] != '.' || strings.HasPrefix(text[end:], "..") {
		return Integer, end
	}
	start = end + 1
	end = scanDigits(text, start, 10)
	if end == start {
		return "", 0
	}
	if end < len(text) && (text[end] == 'e' || text[end] == 'E') {
		start = end + 1
		if start < len(text) && (text[start] == '+' || text[start] == '-') {
			start++
		}
		end = scanDigits(text, start, 10)
		if end == start {
			return "", 0
		}
	}
	return Float, end
}

// scanDigits consumes a run with underscores only between digits.
func scanDigits(text string, i int, base byte) int {
	for i < len(text) && baseDigit(text[i], base) {
		i++
		if i+1 < len(text) && text[i] == '_' && baseDigit(text[i+1], base) {
			i++
		}
	}
	return i
}

func baseDigit(c, base byte) bool {
	if base == 16 {
		return digit(c) || (c|0x20)-'a' < 6
	}
	return c-'0' < base
}
