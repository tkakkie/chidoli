package interp

import (
	"fmt"
	"unicode/utf8"
)

type Pos struct {
	Line int
	Col  int
}

type TokenKind int

const (
	TokEOF TokenKind = iota
	TokNL
	TokIdent
	TokInt
	TokFloat
	TokString
	TokByte

	// Keywords (2.4)
	TokFn
	TokStruct
	TokLet
	TokVar
	TokIf
	TokElse
	TokFor
	TokIn
	TokBreak
	TokContinue
	TokReturn
	TokAnd
	TokOr
	TokNot
	TokTrue
	TokFalse
	TokRef
	TokMut
	TokArena
	TokMatch
	TokType
	TokDistinct
	TokDefer
	TokUnion
	TokExtern
	TokSoa
	TokResource
	TokMove
	TokImport
	TokPub
	TokAtNoalloc

	// Operators and punctuation (2.9)
	TokPlus
	TokMinus
	TokStar
	TokSlash
	TokPercent
	TokAmp
	TokPipe
	TokCaret
	TokTilde
	TokShl
	TokShr

	TokEqEq
	TokNotEq
	TokLt
	TokLtEq
	TokGt
	TokGtEq

	TokEq
	TokPlusEq
	TokMinusEq
	TokStarEq
	TokSlashEq
	TokPercentEq
	TokAmpEq
	TokPipeEq
	TokCaretEq
	TokShlEq
	TokShrEq

	TokLParen
	TokRParen
	TokLBracket
	TokRBracket
	TokLBrace
	TokRBrace
	TokComma
	TokColon
	TokDot
	TokDotDot
	TokArrow
	TokQuestion
)

type Token struct {
	Kind TokenKind
	Text string
	Pos  Pos
}

var keywords = map[string]TokenKind{
	"fn": TokFn, "struct": TokStruct, "let": TokLet, "var": TokVar,
	"if": TokIf, "else": TokElse, "for": TokFor, "in": TokIn,
	"break": TokBreak, "continue": TokContinue, "return": TokReturn,
	"and": TokAnd, "or": TokOr, "not": TokNot, "true": TokTrue, "false": TokFalse,
	"ref": TokRef, "mut": TokMut, "arena": TokArena,
	"match": TokMatch, "type": TokType, "distinct": TokDistinct, "defer": TokDefer,
	"union": TokUnion, "extern": TokExtern, "soa": TokSoa,
	"resource": TokResource, "move": TokMove,
	"import": TokImport, "pub": TokPub,
}

var twoCharOps = map[string]TokenKind{
	"<<": TokShl, ">>": TokShr, "==": TokEqEq, "!=": TokNotEq,
	"<=": TokLtEq, ">=": TokGtEq, "+=": TokPlusEq, "-=": TokMinusEq,
	"*=": TokStarEq, "/=": TokSlashEq, "%=": TokPercentEq, "&=": TokAmpEq,
	"|=": TokPipeEq, "^=": TokCaretEq, "..": TokDotDot, "->": TokArrow,
}

var oneCharOps = map[byte]TokenKind{
	'+': TokPlus, '-': TokMinus, '*': TokStar, '/': TokSlash, '%': TokPercent,
	'&': TokAmp, '|': TokPipe, '^': TokCaret, '~': TokTilde, '<': TokLt,
	'>': TokGt, '=': TokEq, '(': TokLParen, ')': TokRParen, '[': TokLBracket,
	']': TokRBracket, '{': TokLBrace, '}': TokRBrace, ',': TokComma,
	':': TokColon, '.': TokDot, '?': TokQuestion,
}

func insertsNL(k TokenKind) bool {
	switch k {
	case TokIdent, TokInt, TokFloat, TokString, TokByte, TokTrue, TokFalse,
		TokBreak, TokContinue, TokReturn,
		TokRParen, TokRBracket, TokRBrace, TokQuestion, TokAtNoalloc:
		return true
	case TokEOF, TokNL,
		TokFn, TokStruct, TokLet, TokVar, TokIf, TokElse, TokFor, TokIn, TokAnd, TokOr, TokNot,
		TokRef, TokMut, TokArena, TokMatch, TokType, TokDistinct, TokDefer, TokUnion, TokExtern, TokSoa, TokResource, TokMove, TokImport, TokPub,
		TokPlus, TokMinus, TokStar, TokSlash, TokPercent, TokAmp, TokPipe, TokCaret, TokTilde, TokShl, TokShr,
		TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq,
		TokEq, TokPlusEq, TokMinusEq, TokStarEq, TokSlashEq, TokPercentEq, TokAmpEq, TokPipeEq, TokCaretEq, TokShlEq, TokShrEq,
		TokLParen, TokLBracket, TokLBrace, TokComma, TokColon, TokDot, TokDotDot, TokArrow:
		return false
	default:
		panic(fmt.Sprintf("unexpected token kind: %d", k))
	}
}

func Lex(src []byte) ([]Token, error) {
	var tokens []Token
	n, i, line, col := len(src), 0, 1, 1
	lastKind := TokEOF

	emit := func(k TokenKind, text string, pos Pos) {
		tokens = append(tokens, Token{Kind: k, Text: text, Pos: pos})
		lastKind = k
	}

	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' {
			i++
			col++
			continue
		}
		if c == '\n' || (c == '\r' && i+1 < n && src[i+1] == '\n') {
			if insertsNL(lastKind) {
				emit(TokNL, "\n", Pos{Line: line, Col: col})
			}
			if c == '\r' {
				i += 2
			} else {
				i++
			}
			line++
			col = 1
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' && !(src[i] == '\r' && i+1 < n && src[i+1] == '\n') {
				i++
				col++
			}
			continue
		}

		pos := Pos{Line: line, Col: col}

		if c == '@' {
			const mark = "@noalloc"
			if i+len(mark) <= n && string(src[i:i+len(mark)]) == mark &&
				(i+len(mark) == n || !(isAlpha(src[i+len(mark)]) || isDigit(src[i+len(mark)]) || src[i+len(mark)] == '_')) {
				emit(TokAtNoalloc, mark, pos)
				i += len(mark)
				col += len(mark)
				continue
			}
			return nil, fmt.Errorf("unexpected character %q at %d:%d", c, line, col)
		}

		if c == '"' {
			val, nextI, nextCol, err := lexString(src, i, line, col)
			if err != nil {
				return nil, err
			}
			i, col = nextI, nextCol
			emit(TokString, string(val), pos)
			continue
		}

		if c == '\'' {
			b, nextI, nextCol, err := lexByte(src, i, line, col)
			if err != nil {
				return nil, err
			}
			i, col = nextI, nextCol
			emit(TokByte, string([]byte{b}), pos)
			continue
		}

		if isAlpha(c) {
			start := i
			for i < n && (isAlpha(src[i]) || isDigit(src[i]) || src[i] == '_') {
				i++
				col++
			}
			text := string(src[start:i])
			if kw, ok := keywords[text]; ok {
				emit(kw, text, pos)
			} else {
				emit(TokIdent, text, pos)
			}
			continue
		}

		if isDigit(c) {
			start := i
			if c == '0' && i+1 < n && (src[i+1] == 'x' || src[i+1] == 'b') {
				i += 2
				col += 2
				for i < n && (isHexDigit(src[i]) || src[i] == '_') {
					i++
					col++
				}
				emit(TokInt, string(src[start:i]), pos)
				continue
			}
			for i < n && (isDigit(src[i]) || src[i] == '_') {
				i++
				col++
			}
			isFloat := false
			if i+1 < n && src[i] == '.' && isDigit(src[i+1]) {
				isFloat = true
				i++
				col++
				for i < n && (isDigit(src[i]) || src[i] == '_') {
					i++
					col++
				}
				if i < n && (src[i] == 'e' || src[i] == 'E') {
					i++
					col++
					if i < n && (src[i] == '+' || src[i] == '-') {
						i++
						col++
					}
					for i < n && (isDigit(src[i]) || src[i] == '_') {
						i++
						col++
					}
				}
			}
			if isFloat {
				emit(TokFloat, string(src[start:i]), pos)
			} else {
				emit(TokInt, string(src[start:i]), pos)
			}
			continue
		}

		if i+2 < n {
			s3 := string(src[i : i+3])
			if s3 == "<<=" {
				emit(TokShlEq, s3, pos)
				i += 3
				col += 3
				continue
			}
			if s3 == ">>=" {
				emit(TokShrEq, s3, pos)
				i += 3
				col += 3
				continue
			}
		}
		if i+1 < n {
			if k2, ok := twoCharOps[string(src[i:i+2])]; ok {
				emit(k2, string(src[i:i+2]), pos)
				i += 2
				col += 2
				continue
			}
		}
		if k1, ok := oneCharOps[c]; ok {
			emit(k1, string(c), pos)
			i++
			col++
			continue
		}
		return nil, fmt.Errorf("unexpected character %q at %d:%d", c, line, col)
	}

	eofPos := Pos{Line: line, Col: col}
	if insertsNL(lastKind) {
		emit(TokNL, "\n", eofPos)
	}
	emit(TokEOF, "", eofPos)
	return tokens, nil
}

func isAlpha(c byte) bool    { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isHexDigit(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }

func hexVal(c byte) uint32 {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0')
	case c >= 'a' && c <= 'f':
		return uint32(c-'a') + 10
	default:
		return uint32(c-'A') + 10
	}
}

func lexString(src []byte, start, line, col int) ([]byte, int, int, error) {
	n := len(src)
	i := start + 1
	col++
	var buf []byte
	for i < n {
		c := src[i]
		if c == '"' {
			return buf, i + 1, col + 1, nil
		}
		if c == '\n' || c == '\r' {
			return nil, i, col, fmt.Errorf("unterminated string literal at %d:%d", line, col)
		}
		if c == '\\' {
			escCol := col
			i++
			col++
			if i >= n {
				return nil, i, col, fmt.Errorf("unterminated escape at %d:%d", line, escCol)
			}
			switch src[i] {
			case 'n':
				buf = append(buf, '\n')
				i++
				col++
			case 't':
				buf = append(buf, '\t')
				i++
				col++
			case '\\':
				buf = append(buf, '\\')
				i++
				col++
			case '"':
				buf = append(buf, '"')
				i++
				col++
			case 'u':
				i++
				col++
				if i >= n || src[i] != '{' {
					return nil, i, col, fmt.Errorf("invalid unicode escape at %d:%d", line, escCol)
				}
				i++
				col++
				var cp uint32
				digits := 0
				for i < n && isHexDigit(src[i]) {
					digits++
					if digits <= 6 {
						cp = (cp << 4) | hexVal(src[i])
					}
					i++
					col++
				}
				if digits == 0 || digits > 6 || i >= n || src[i] != '}' || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) {
					return nil, i, col, fmt.Errorf("invalid unicode escape at %d:%d", line, escCol)
				}
				i++
				col++
				buf = utf8.AppendRune(buf, rune(cp))
			default:
				return nil, i, col, fmt.Errorf("invalid escape \\%c at %d:%d", src[i], line, escCol)
			}
			continue
		}
		buf = append(buf, c)
		i++
		col++
	}
	return nil, i, col, fmt.Errorf("unterminated string literal at %d:%d", line, col)
}

func lexByte(src []byte, start, line, col int) (byte, int, int, error) {
	n := len(src)
	i := start + 1
	c := col + 1
	if i >= n || src[i] == '\n' || src[i] == '\r' {
		return 0, i, c, fmt.Errorf("unterminated byte literal at %d:%d", line, col)
	}
	if src[i] == '\'' {
		return 0, i + 1, c + 1, fmt.Errorf("empty byte literal at %d:%d", line, col)
	}
	var val byte
	if src[i] == '\\' {
		escCol := c
		i++
		c++
		if i >= n || src[i] == '\n' || src[i] == '\r' {
			return 0, i, c, fmt.Errorf("unterminated byte literal at %d:%d", line, col)
		}
		switch src[i] {
		case 'n':
			val = '\n'
		case 't':
			val = '\t'
		case '\\':
			val = '\\'
		case '\'':
			val = '\''
		default:
			return 0, i, c, fmt.Errorf("invalid byte escape \\%c at %d:%d", src[i], line, escCol)
		}
		i++
		c++
	} else {
		b := src[i]
		if b < 0x20 || b > 0x7E {
			return 0, i, c, fmt.Errorf("invalid byte 0x%02x in byte literal at %d:%d", b, line, c)
		}
		val = b
		i++
		c++
	}
	if i >= n || src[i] == '\n' || src[i] == '\r' {
		return 0, i, c, fmt.Errorf("unterminated byte literal at %d:%d", line, col)
	}
	if src[i] != '\'' {
		return 0, i, c, fmt.Errorf("malformed byte literal at %d:%d", line, col)
	}
	return val, i + 1, c + 1, nil
}
