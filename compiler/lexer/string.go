package lexer

import (
	"strconv"
	"unicode/utf8"
)

const helpEscape = "The escapes are `\\n`, `\\t`, `\\\\`, `\\\"` and `\\u{...}`. Write `\\\\` for a backslash."

func (s *scanner) stringLiteral(text string) (width int, value []byte) {
	end, closed := literalEnd(text, '"')
	if !closed {
		s.fail("E1008", "unclosed string literal", "")
		return end, nil
	}
	if s.first == nil {
		value = s.decodeString(text[:end])
	}
	return end + 1, value
}

func literalEnd(text string, quote byte) (end int, closed bool) {
	// Find the boundary first. An unclosed literal has its error at the
	// opening quote, and even malformed contents count as just one token.
	end = 1
	for end < len(text) {
		c := text[end]
		if c == '\n' || c == '\r' && end+1 < len(text) && text[end+1] == '\n' {
			break
		}
		if c == quote {
			return end, true
		}
		if c == '\\' && end+1 < len(text) && (text[end+1] == '\\' || text[end+1] == quote) {
			end++
		}
		end++
	}
	return end, false
}

// text includes the opening quote. Its indexes are offsets from the token start.
func (s *scanner) decodeString(text string) []byte {
	value := make([]byte, 0, len(text)-1)
	for i := 1; i < len(text); {
		if text[i] == '\\' {
			r, width := stringEscape(text[i:])
			if width == 0 {
				s.failAt(i, "E1008", "invalid string escape", helpEscape)
				return nil
			}
			value = utf8.AppendRune(value, r)
			i += width
			continue
		}
		r, width := utf8.DecodeRuneInString(text[i:])
		message := ""
		switch {
		case r == utf8.RuneError && width == 1:
			message = "invalid UTF-8"
		case r == '\ufeff':
			message = "byte order mark in string literal"
		case r == '\t':
			message = "tab in string literal"
		case r < ' ' || r == 0x7f:
			message = "disallowed control character"
		}
		if message != "" {
			s.failAt(i, "E1001", message, "")
			return nil
		}
		value = append(value, text[i:i+width]...)
		i += width
	}
	return value
}

// stringEscape returns zero width for an invalid escape.
func stringEscape(text string) (rune, int) {
	if len(text) < 2 {
		return 0, 0
	}
	switch text[1] {
	case 'n':
		return '\n', 2
	case 't':
		return '\t', 2
	case '\\', '"':
		return rune(text[1]), 2
	case 'u':
		if len(text) < 5 || text[2] != '{' {
			return 0, 0
		}
		for end := 4; end < min(len(text), 10); end++ {
			if text[end] == '}' {
				code, err := strconv.ParseUint(text[3:end], 16, 32)
				if err == nil && utf8.ValidRune(rune(code)) {
					return rune(code), end + 1
				}
				break
			}
		}
	}
	return 0, 0
}
