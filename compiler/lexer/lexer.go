// Package lexer scans Chidoli source and checks its lexical limits.
package lexer

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxSourceBytes = 4 << 20
	maxTokens      = 1_000_000
	maxIdentifier  = 255
	maxOpen        = 256
)

// Kind identifies a token. For a keyword or punctuator it is the source spelling.
type Kind string

const (
	Identifier Kind = "identifier"
	Integer    Kind = "integer"
	Float      Kind = "float"
	String     Kind = "string"
	NL         Kind = "NL"
	EOF        Kind = "EOF"
)

type Position struct {
	Line, Column int
}

type Token struct {
	Kind Kind
	Text string
	Position
	Value []byte // Decoded UTF-8 for String tokens.
}

type Diagnostic struct {
	Code, Message, Help string
	Position
}

func (d Diagnostic) Format(path string) string {
	message := fmt.Sprintf("error[%s] %s:%d:%d: %s", d.Code, path, d.Line, d.Column, d.Message)
	if d.Help != "" {
		message += "\nhelp: " + d.Help
	}
	return message
}

var (
	keywords = wordSet("fn struct let var if else for in break continue return and or not true false ref mut arena " +
		"match type distinct defer union extern")
	reserved = wordSet("enum pub import module soa " +
		"while loop do switch case null nil self impl trait const static")
	punctuation = wordSet("+ - * / % & | ^ ~ << >> == != < <= > >= " +
		"= += -= *= /= %= &= |= ^= <<= >>= ( ) [ ] { } , : . .. -> ?")
	operandEnd   = wordSet("identifier integer float string true false ) ] } ?")
	statementEnd = wordSet("break continue return")
	opens        = wordSet("( [ {")
	closes       = wordSet(") ] }")
	forbidden    = map[string]string{
		"&&": "Write `and`.", "||": "Write `or`.", "!": "Write `not`.",
		"++": "Write `x += 1`.", "--": "Write `x -= 1`.",
		":=":  "Write `let x = ...` or `var x = ...`.",
		"..=": "Ranges exclude the end. Write the end one higher, `a..(b + 1)`, or use a condition `for` if `b + 1` can overflow.",
		"?.":  "Give the value a name first: `let x = a?`, then `x.f`. Before the `..` of a range, write a space: `a? ..n`.",
		"??":  "There is no operator for a default. Write a `match` with an arm for `None`.",
		"'":   "Write a string as `\"...\"`. There are no character literals.",
		"@":   "", "$": "", "#": "", "`": "", "\\": "",
	}
	reservedHelp = map[string]string{
		"while":  "Write `for cond {` or `for {`.",
		"loop":   "Write `for cond {` or `for {`.",
		"do":     "Write `for cond {` or `for {`.",
		"const":  "Write a top-level `let`.",
		"static": "Write a top-level `let`.",
	}
)

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// Scan returns tokens through EOF, or the first diagnostic in phase order.
func Scan(source []byte) ([]Token, *Diagnostic) {
	return scan(source, nil)
}

// Comment is the original text from // through the last byte before the line ending.
type Comment struct {
	Text string
	Position
}

// ScanWithComments scans the same tokens as Scan and also retains comments.
func ScanWithComments(source []byte) ([]Token, []Comment, *Diagnostic) {
	var comments []Comment
	tokens, diagnostic := scan(source, &comments)
	if diagnostic != nil {
		return nil, nil, diagnostic
	}
	return tokens, comments, diagnostic
}

func scan(source []byte, comments *[]Comment) ([]Token, *Diagnostic) {
	if len(source) > MaxSourceBytes {
		prefix := source[:MaxSourceBytes]
		pos := Position{bytes.Count(prefix, []byte{'\n'}) + 1, len(prefix) - bytes.LastIndexByte(prefix, '\n')}
		return nil, &Diagnostic{"E9001", "source exceeds 4 MiB", "", pos}
	}
	s := scanner{rest: string(source), pos: Position{1, 1}, comments: comments}
	for len(s.rest) != 0 {
		if limit := s.step(); limit != nil {
			return nil, limit
		}
	}
	if s.first != nil {
		return nil, s.first
	}
	s.endLine()
	s.emit(EOF, "", nil)
	return s.tokens, nil
}

type scanner struct {
	rest         string
	pos          Position
	first        *Diagnostic
	tokens       []Token
	previous     Kind
	count, depth int
	comment      bool
	comments     *[]Comment
}

func (s *scanner) step() *Diagnostic {
	text := s.rest
	c := text[0]
	switch {
	case c == '\n' || strings.HasPrefix(text, "\r\n"):
		s.endLine()
		s.rest = text[1:]
		if c == '\r' {
			s.rest = text[2:]
		}
		s.pos = Position{s.pos.Line + 1, 1}
		s.comment = false
	case c >= utf8.RuneSelf:
		r, width := utf8.DecodeRuneInString(text)
		if r == utf8.RuneError && width == 1 {
			s.fail("E1001", "invalid UTF-8", "")
		} else if !s.comment {
			s.fail("E1001", "non-ASCII character outside a comment or string literal", "")
		}
		s.advance(width)
	case (c < ' ' && c != '\t') || c == 0x7f:
		s.fail("E1001", "disallowed control character", "")
		s.advance(1)
	case s.comment || c == ' ' || c == '\t':
		s.advance(1)
	case strings.HasPrefix(text, "//"):
		s.comment = true
		if s.comments != nil {
			end := strings.IndexByte(text, '\n')
			if end < 0 {
				end = len(text)
			} else if text[end-1] == '\r' {
				end--
			}
			*s.comments = append(*s.comments, Comment{text[:end], s.pos})
		}
		s.advance(2)
	default:
		return s.scanToken()
	}
	return nil
}

func (s *scanner) scanToken() *Diagnostic {
	text := s.rest
	c := text[0]
	kind, width := Kind(""), 1
	var value []byte
	switch {
	case letter(c) || c == '_':
		for width < len(text) && wordByte(text[width]) {
			width++
		}
		word := text[:width]
		kind = Identifier
		if c == '_' {
			s.fail("E1001", "identifier starts with an underscore", "")
		} else if reserved[word] {
			s.fail("E1004", "reserved word "+word, reservedHelp[word])
		} else if keywords[word] {
			kind = Kind(word)
		}
	case digit(c) || (c == '.' && len(text) > 1 && digit(text[1])):
		width = numberWidth(text)
		kind = s.number(text[:width])
	case c == '"':
		kind = String
		width, value = s.stringLiteral(text)
	default:
		kind = s.symbol(text)
		width = len(kind)
	}

	s.count++
	if opens[string(kind)] {
		s.depth++
	} else if closes[string(kind)] && s.depth > 0 {
		s.depth--
	}
	message := ""
	switch {
	case s.count > maxTokens:
		message = "source exceeds 1,000,000 tokens"
	case kind == Identifier && width > maxIdentifier:
		message = "identifier exceeds 255 characters"
	case s.depth > maxOpen:
		message = "more than 256 open brackets"
	}
	if message != "" {
		return &Diagnostic{"E9001", message, "", s.pos}
	}

	s.emit(kind, text[:width], value)
	s.advance(width)
	return nil
}

func (s *scanner) symbol(text string) Kind {
	for width := min(3, len(text)); width > 0; width-- {
		symbol := text[:width]
		if help, bad := forbidden[symbol]; bad {
			s.fail("E1003", "disallowed token "+strconv.Quote(symbol), help)
			return Kind(symbol)
		}
		if punctuation[symbol] {
			if symbol == "&" && !operandEnd[string(s.previous)] {
				s.fail("E1003", "unexpected unary `&`", "There is no address operator. Write `f(x)`, or `f(mut x)` if the parameter is `mut`.")
			}
			return Kind(symbol)
		}
		if symbol == ";" {
			s.fail("E1005", "semicolon", "Remove `;`. A newline ends a statement. A counting loop is `for i in a..b {`.")
			return Kind(symbol)
		}
		if symbol == "/*" {
			s.fail("E1006", "block comment", "There are no block comments. Start each line with `//`.")
			return Kind(symbol)
		}
	}
	panic("unclassified ASCII character")
}

func (s *scanner) advance(width int) {
	s.rest = s.rest[width:]
	s.pos.Column += width
}

func (s *scanner) endLine() {
	if operandEnd[string(s.previous)] || statementEnd[string(s.previous)] {
		s.emit(NL, "", nil)
	}
}

func (s *scanner) emit(kind Kind, text string, value []byte) {
	s.previous = kind
	if s.first == nil {
		if s.tokens == nil && kind != EOF {
			// Estimate one token per three source bytes. Wait for the first
			// token so comment-only files need no reservation.
			s.tokens = make([]Token, 0, min(len(s.rest)/3+2, 600_000))
		}
		s.tokens = append(s.tokens, Token{Kind: kind, Text: text, Position: s.pos, Value: value})
	}
}

func (s *scanner) fail(code, message, help string) {
	s.failAt(0, code, message, help)
}

func (s *scanner) failAt(offset int, code, message, help string) {
	if s.first == nil {
		s.first = &Diagnostic{code, message, help, Position{s.pos.Line, s.pos.Column + offset}}
	}
}

func letter(c byte) bool   { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func digit(c byte) bool    { return '0' <= c && c <= '9' }
func wordByte(c byte) bool { return letter(c) || digit(c) || c == '_' }

func numberWidth(text string) int {
	hex := strings.HasPrefix(text, "0x")
	for i := 1; i < len(text); i++ {
		c, prev := text[i], text[i-1]
		switch {
		case wordByte(c):
		case c == '.' && !strings.HasPrefix(text[i:], ".."):
		case !hex && (c == '+' || c == '-') && (prev == 'e' || prev == 'E'):
		default:
			return i
		}
	}
	return len(text)
}

const (
	digits  = `[0-9](_?[0-9])*`
	decimal = `(0|[1-9](_?[0-9])*)`
)

var (
	floatSyntax = regexp.MustCompile(`^` + decimal + `\.` + digits + `([eE][+-]?` + digits + `)?$`)
	intSyntax   = regexp.MustCompile(`^(` + decimal + `|0x[0-9a-fA-F](_?[0-9a-fA-F])*|0b[01](_?[01])*)$`)
)

func (s *scanner) number(text string) Kind {
	if s.first != nil {
		return Integer // Only the token's contribution to limits still matters.
	}
	if floatSyntax.MatchString(text) {
		return Float
	}
	if !intSyntax.MatchString(text) {
		s.fail("E1002", "malformed number", "")
		return Integer
	}
	if _, err := strconv.ParseUint(text, 0, 64); err != nil {
		s.fail("E1007", "integer exceeds 2^64 - 1", "")
	}
	return Integer
}
