package lexer

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type wordToken struct {
	kind Kind
	help string
}

var words = func() map[string]wordToken {
	words := make(map[string]wordToken)
	for _, word := range strings.Fields("fn struct let var if else for in break continue return and or not true false ref mut arena " +
		"match type distinct defer union extern soa resource move import pub") {
		words[word] = wordToken{kind: Kind(word)}
	}
	reserve := func(spellings, help string) {
		for _, word := range strings.Fields(spellings) {
			words[word] = wordToken{Identifier, help}
		}
	}
	reserve("enum module switch case null nil self impl trait", "")
	reserve("while loop do", "Write `for cond {` or `for {`.")
	reserve("const static", "Write a top-level `let`.")
	return words
}()

type symbolToken struct {
	kind                Kind
	code, message, help string
}

// Index by the first byte and try longer spellings first within each bucket.
var symbols = func() [utf8.RuneSelf][]symbolToken {
	var table [utf8.RuneSelf][]symbolToken
	add := func(spellings, code, message, help string) {
		for _, spelling := range strings.Fields(spellings) {
			bucket := &table[spelling[0]]
			diagnostic := message
			if code == "E1003" {
				diagnostic = "disallowed token " + strconv.Quote(spelling)
			}
			*bucket = append(*bucket, symbolToken{Kind(spelling), code, diagnostic, help})
		}
	}
	add("+ - * / % & | ^ ~ << >> == != < <= > >= = += -= *= /= %= &= |= ^= <<= >>= ( ) [ ] { } , : . .. -> ?", "", "", "")
	add("&&", "E1003", "", "Write `and`.")
	add("||", "E1003", "", "Write `or`.")
	add("!", "E1003", "", "Write `not`.")
	add("++", "E1003", "", "Write `x += 1`.")
	add("--", "E1003", "", "Write `x -= 1`.")
	add(":=", "E1003", "", "Write `let x = ...` or `var x = ...`.")
	add("..=", "E1003", "", "Ranges exclude the end. Write the end one higher, `a..(b + 1)`, or use a condition `for` if `b + 1` can overflow.")
	add("?.", "E1003", "", "Give the value a name first: `let x = a?`, then `x.f`. Before the `..` of a range, write a space: `a? ..n`.")
	add("??", "E1003", "", "There is no operator for a default. Write a `match` with an arm for `None`.")
	add("'", "E1003", "", "Write a string as `\"...\"`. There are no character literals.")
	add("@noalloc", "", "", "")
	add("@", "E1003", "", "The only word after `@` is `noalloc`, without a space.")
	add("$ # ` \\", "E1003", "", "")
	add(";", "E1005", "semicolon", "Remove `;`. A newline ends a statement. A counting loop is `for i in a..b {`.")
	add("/*", "E1006", "block comment", "There are no block comments. Start each line with `//`.")
	for _, bucket := range table {
		slices.SortFunc(bucket, func(a, b symbolToken) int { return len(b.kind) - len(a.kind) })
	}
	return table
}()

func (s *scanner) symbol(text string) Kind {
	for _, symbol := range symbols[text[0]] {
		if strings.HasPrefix(text, string(symbol.kind)) {
			if symbol.kind == "@noalloc" && len(text) > len(symbol.kind) && wordByte(text[len(symbol.kind)]) {
				continue
			}
			if symbol.code != "" {
				s.fail(symbol.code, symbol.message, symbol.help)
			} else if symbol.kind == "&" && !operandEnd(s.previous) {
				s.fail("E1003", "unexpected unary `&`", "There is no address operator. Write `f(x)`, or `f(mut x)` if the parameter is `mut`.")
			}
			return symbol.kind
		}
	}
	panic("unclassified ASCII character")
}
