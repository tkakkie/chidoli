// Package lexer scans Chidoli source and checks its lexical limits.
package lexer

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MaxSourceBytes = 4 << 20
	MaxTokens      = 1_000_000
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

// FileIndex identifies a source file within a compilation. Single-file callers use zero.
type FileIndex uint16

type Position struct {
	// Both coordinates are bounded by MaxSourceBytes + 1.
	Line, Column int32
	File         FileIndex
}

// Before orders positions by file, then line, then byte column.
func (p Position) Before(other Position) bool {
	if p.File != other.File {
		return p.File < other.File
	}
	return p.Line < other.Line || p.Line == other.Line && p.Column < other.Column
}

type Token struct {
	Kind Kind
	Text string
	Position
	Value     []byte // Decoded UTF-8 for String tokens.
	Qualifier string // Set by the parser on the second token of a qualified name.
}

// Unqualified returns the spelling used to recognize predeclared names.
func (t Token) Unqualified() string {
	if t.Qualifier != "" {
		return ""
	}
	return t.Text
}

func (t Token) Spelling() string {
	if t.Qualifier != "" {
		return t.Qualifier + "." + t.Text
	}
	return t.Text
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

// Scan returns tokens through EOF, or the first diagnostic in phase order.
func Scan(source []byte) ([]Token, *Diagnostic) {
	return ScanFile(source, 0)
}

// ScanFile scans a source with the given file index on every position.
func ScanFile(source []byte, file FileIndex) ([]Token, *Diagnostic) {
	tokens, _, diagnostic := ScanModule(source, file, MaxSourceBytes, MaxTokens)
	return tokens, diagnostic
}

// ScanModule applies the remaining byte and token budgets of the program.
func ScanModule(source []byte, file FileIndex, bytesLeft, tokensLeft int) ([]Token, int, *Diagnostic) {
	return scan(source, file, bytesLeft, tokensLeft, nil)
}

// Comment is the original text from // through the last byte before the line ending.
type Comment struct {
	Text string
	Position
}

// ScanWithComments scans the same tokens as Scan and also retains comments.
func ScanWithComments(source []byte) ([]Token, []Comment, *Diagnostic) {
	var comments []Comment
	tokens, _, diagnostic := scan(source, 0, MaxSourceBytes, MaxTokens, &comments)
	if diagnostic != nil {
		return nil, nil, diagnostic
	}
	return tokens, comments, diagnostic
}

func scan(source []byte, file FileIndex, bytesLeft, tokensLeft int, comments *[]Comment) ([]Token, int, *Diagnostic) {
	if len(source) > bytesLeft {
		prefix := source[:bytesLeft]
		pos := Position{
			Line:   int32(bytes.Count(prefix, []byte{'\n'}) + 1),
			Column: int32(len(prefix) - bytes.LastIndexByte(prefix, '\n')),
			File:   file,
		}
		message := "source exceeds 4 MiB"
		if bytesLeft < MaxSourceBytes {
			message = "program exceeds 4 MiB"
		}
		return nil, 0, &Diagnostic{"E9001", message, "", pos}
	}
	s := scanner{rest: string(source), pos: Position{Line: 1, Column: 1, File: file}, comments: comments, tokenLimit: tokensLeft}
	for len(s.rest) != 0 {
		if limit := s.step(); limit != nil {
			return nil, 0, limit
		}
	}
	if s.first != nil {
		return nil, 0, s.first
	}
	s.endLine()
	s.emit(EOF, "", nil)
	return s.tokens, s.count, nil
}

type scanner struct {
	rest         string
	pos          Position
	first        *Diagnostic
	tokens       []Token
	previous     Kind
	count, depth int
	tokenLimit   int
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
		s.pos.Line++
		s.pos.Column = 1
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
		} else if entry, ok := words[word]; ok {
			kind = entry.kind
			if kind == Identifier {
				s.fail("E1004", "reserved word "+word, entry.help)
			}
		}
	case digit(c) || (c == '.' && len(text) > 1 && digit(text[1])):
		kind, width = s.number(text)
	case c == '"':
		kind = String
		width, value = s.stringLiteral(text)
	default:
		kind = s.symbol(text)
		width = len(kind)
	}

	s.count++
	switch kind {
	case "(", "[", "{":
		s.depth++
	case ")", "]", "}":
		if s.depth > 0 {
			s.depth--
		}
	}
	message := ""
	switch {
	case s.count > s.tokenLimit:
		message = "source exceeds 1,000,000 tokens"
		if s.tokenLimit < MaxTokens {
			message = "program exceeds 1,000,000 tokens"
		}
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

func (s *scanner) advance(width int) {
	s.rest = s.rest[width:]
	s.pos.Column += int32(width)
}

func (s *scanner) endLine() {
	if operandEnd(s.previous) || s.previous == "break" || s.previous == "continue" || s.previous == "return" {
		s.emit(NL, "", nil)
	}
}

func operandEnd(kind Kind) bool {
	switch kind {
	case Identifier, Integer, Float, String, "true", "false", ")", "]", "}", "?":
		return true
	default:
		return false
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
		at := s.pos
		at.Column += int32(offset)
		s.first = &Diagnostic{code, message, help, at}
	}
}

func letter(c byte) bool   { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func digit(c byte) bool    { return '0' <= c && c <= '9' }
func wordByte(c byte) bool { return letter(c) || digit(c) || c == '_' }
