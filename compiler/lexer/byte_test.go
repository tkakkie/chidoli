package lexer

import (
	"slices"
	"strings"
	"testing"
)

// Rules 2.10, 2.12 and 31.1.
func TestByteLiteralTokens(t *testing.T) {
	for _, tc := range []struct {
		text  string
		value byte
	}{
		{`'A'`, 65}, {`'#'`, 35}, {`' '`, 32}, {`';'`, 59}, {`'"'`, 34}, {`'@'`, 64},
		{`'\n'`, 10}, {`'\t'`, 9}, {`'\\'`, 92}, {`'\''`, 39},
	} {
		t.Run(tc.text, func(t *testing.T) {
			tokens, d := Scan([]byte(tc.text + "\r\n" + tc.text + " & " + tc.text))
			if d != nil {
				t.Fatal(d)
			}
			var kinds []Kind
			for _, token := range tokens {
				kinds = append(kinds, token.Kind)
				if token.Kind == Byte && (token.Text != tc.text || !slices.Equal(token.Value, []byte{tc.value})) {
					t.Errorf("got %+v, want %q with value %d", token, tc.text, tc.value)
				}
			}
			if want := []Kind{Byte, NL, Byte, "&", Byte, NL, EOF}; !slices.Equal(kinds, want) {
				t.Fatalf("got kinds %v, want %v", kinds, want)
			}
			if tokens[1].Position != (Position{Line: 1, Column: int32(len(tc.text) + 1)}) ||
				tokens[2].Position != (Position{Line: 2, Column: 1}) {
				t.Errorf("wrong positions at CRLF: %+v", tokens)
			}
		})
	}
	checkDiagnostic(t, "'a'\n& x", "E1003", Position{Line: 2, Column: 1})
}

// Rules 31.1 and 31.4.
func TestByteLiteralDiagnostics(t *testing.T) {
	const (
		long     = "A byte literal holds one byte. Write a string as `\"...\"`."
		empty    = "A byte literal holds one byte. The empty string is `\"\"`."
		unclosed = "Close it with `'` on the same line. A `'` itself is `'\\''`."
		escape   = "The escapes are `\\n`, `\\t`, `\\\\` and `\\'`. Write `'\"'` for `\"`, and a number for any other byte."
		nonASCII = "It has more than one byte in UTF-8. Write a string, such as `\"é\"`."
	)
	for _, tc := range []struct {
		source, code, help string
		column             int32
	}{
		{`''`, "E1009", empty, 1},
		{`'ab'`, "E1009", long, 1},
		{`'\n\t'`, "E1009", long, 1},
		{`'//'`, "E1009", long, 1},
		{`'/*'`, "E1009", long, 1},
		{`'\"'`, "E1009", escape, 2},
		{`'a\u{41}\q'`, "E1009", escape, 3},
		{`'\\\q'`, "E1009", escape, 4},
		{`'a`, "E1009", unclosed, 1},
		{`'\'`, "E1009", unclosed, 1},
		{`'\`, "E1009", unclosed, 1},
		{"'a\n'", "E1009", unclosed, 1},
		{"'a\r\n'", "E1009", unclosed, 1},
		{`'é'`, "E1001", nonASCII, 2},
		{`'\xé'`, "E1001", nonASCII, 4},
		{"'a\ufeff'", "E1001", "", 3},
		{"'\\x\t'", "E1001", "", 4},
		{"'a\ré'", "E1001", "", 3},
		{"'\x00'", "E1001", "", 2},
		{"'\x7f'", "E1001", "", 2},
		{"'a\xff'", "E1001", "", 3},
		{"'\xff", "E1009", unclosed, 1},
	} {
		t.Run(tc.source, func(t *testing.T) {
			d := checkDiagnostic(t, tc.source, tc.code, Position{Line: 1, Column: tc.column})
			if d.Help != tc.help {
				t.Errorf("help = %q, want %q", d.Help, tc.help)
			}
		})
	}
}

// Rule 12.6 counts the entire candidate, including malformed contents.
func TestByteLiteralTokenLimits(t *testing.T) {
	contents := `"; // /* ` + strings.Repeat("([{", 300) + strings.Repeat("a", 256)
	for _, literal := range []string{"'" + contents + "'", "'\\q" + contents + "'", "'\xff" + contents + "'", "'" + contents} {
		source := []byte(literal + "\r\nname")
		for _, limit := range []int{1, 2} {
			_, _, d := ScanModule(source, 0, len(source), limit)
			if limit == 1 {
				if d == nil || d.Code != "E9001" || d.Position != (Position{Line: 2, Column: 1}) {
					t.Errorf("limit 1: got %+v, want E9001 at name", d)
				}
			} else if d == nil || d.Line != 1 || (d.Code != "E1009" && d.Code != "E1001") {
				t.Errorf("limit 2: got %+v, want lexical error at literal", d)
			}
		}
	}
}
