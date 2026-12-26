package lexer

import "unicode/utf8"

func (s *scanner) byteLiteral(text string) (width int, value []byte) {
	end, closed := literalEnd(text, '\'')
	if !closed {
		s.fail("E1009", "unclosed byte literal", "Close it with `'` on the same line. A `'` itself is `'\\''`.")
		return end, nil
	}
	if s.first == nil {
		value = s.decodeByte(text[:end])
	}
	return end + 1, value
}

// text includes the opening quote so indexes are offsets from the token start.
func (s *scanner) decodeByte(text string) []byte {
	// Invalid source characters take priority over escape and length errors.
	for i := 1; i < len(text); i++ {
		c := text[i]
		switch {
		case c >= utf8.RuneSelf:
			r, width := utf8.DecodeRuneInString(text[i:])
			switch {
			case r == utf8.RuneError && width == 1:
				s.failAt(i, "E1001", "invalid UTF-8", "")
			case r == '\ufeff':
				s.failAt(i, "E1001", "byte order mark in byte literal", "")
			default:
				s.failAt(i, "E1001", "non-ASCII character in byte literal", "It has more than one byte in UTF-8. Write a string, such as `\"é\"`.")
			}
			return nil
		case c == '\t':
			s.failAt(i, "E1001", "tab in byte literal", "")
			return nil
		case c < ' ' || c == 0x7f:
			s.failAt(i, "E1001", "disallowed control character", "")
			return nil
		}
	}

	var value byte
	count := 0
	for i := 1; i < len(text); i++ {
		value = text[i]
		if value == '\\' {
			// A backslash cannot immediately precede the closing quote.
			value = byteEscape(text[i+1])
			if value == 0 {
				s.failAt(i, "E1009", "invalid byte escape", "The escapes are `\\n`, `\\t`, `\\\\` and `\\'`. Write `'\"'` for `\"`, and a number for any other byte.")
				return nil
			}
			i++
		}
		count++
	}
	switch count {
	case 0:
		s.fail("E1009", "empty byte literal", "A byte literal holds one byte. The empty string is `\"\"`.")
	case 1:
		return []byte{value}
	default:
		s.fail("E1009", "byte literal holds more than one byte", "A byte literal holds one byte. Write a string as `\"...\"`.")
	}
	return nil
}

func byteEscape(c byte) byte {
	switch c {
	case 'n':
		return '\n'
	case 't':
		return '\t'
	case '\\', '\'':
		return c
	default:
		return 0
	}
}
