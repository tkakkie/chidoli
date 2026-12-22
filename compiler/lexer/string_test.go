package lexer

import (
	"bytes"
	"strings"
	"testing"
)

func TestStringValues(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{`""`, ""},
		{`"a\\"`, "a\\"},
		{`"a\"b"`, "a\"b"},
		{`"\n\t"`, "\n\t"},
		{`"\u{0}\u{000041}\u{e9}\u{1F600}\u{10FFFF}"`, "\x00Aé😀\U0010ffff"},
		{"\"e\u0301 é 😀 \ufffd\"", "e\u0301 é 😀 \ufffd"},
		{`"// /* ; && ' ref mut arena []{}()"`, "// /* ; && ' ref mut arena []{}()"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			tokens, err := Scan([]byte(tc.source))
			if err != nil {
				t.Fatal(err.Format("string.chi"))
			}
			end := Position{Line: 1, Column: int32(len(tc.source) + 1)}
			if len(tokens) != 3 || tokens[0].Kind != String || tokens[0].Text != tc.source ||
				tokens[0].Position != (Position{Line: 1, Column: 1}) || !bytes.Equal(tokens[0].Value, []byte(tc.want)) ||
				tokens[1].Kind != NL || tokens[1].Position != end || tokens[2].Kind != EOF || tokens[2].Position != end {
				t.Fatalf("tokens = %+v, want string %q followed by NL and EOF at %+v", tokens, tc.want, end)
			}
		})
	}
}

func TestStringTerminator(t *testing.T) {
	tokens, err := Scan([]byte("\"é\" // comment\r\n\"a\" & x\n"))
	if err != nil {
		t.Fatal(err.Format("lines.chi"))
	}
	want := []Kind{String, NL, String, "&", Identifier, NL, EOF}
	if len(tokens) != len(want) {
		t.Fatalf("got %d tokens, want %d", len(tokens), len(want))
	}
	for i, kind := range want {
		if tokens[i].Kind != kind {
			t.Errorf("token %d has kind %q, want %q", i, tokens[i].Kind, kind)
		}
	}
	if tokens[1].Position != (Position{Line: 1, Column: 16}) || tokens[2].Position != (Position{Line: 2, Column: 1}) {
		t.Errorf("wrong positions near CRLF: %+v", tokens)
	}
	checkDiagnostic(t, "\"a\"\n& x", "E1003", Position{Line: 2, Column: 1})
}

func TestBadStringEscapes(t *testing.T) {
	const wantHelp = "The escapes are `\\n`, `\\t`, `\\\\`, `\\\"` and `\\u{...}`. Write `\\\\` for a backslash."
	for _, escape := range []string{
		`\d`, `\r`, `\0`, `\x41`, `\U{41}`, `\u`, `\u41`, `\u{}`, `\u{1`,
		`\u{g}`, `\u{+1}`, `\u{1_2}`, `\u{0x1}`, `\u{ 1}`, `\u{0000000}`,
		`\u{110000}`, `\u{D800}`, `\u{dfff}`,
	} {
		t.Run(escape, func(t *testing.T) {
			got := checkDiagnostic(t, "\"é"+escape+"\"", "E1008", Position{Line: 1, Column: 4})
			if got.Help != wantHelp {
				t.Errorf("help = %q, want %q", got.Help, wantHelp)
			}
		})
	}
}

func TestStringErrorOrder(t *testing.T) {
	for _, tc := range []struct {
		name, source, code string
		pos                Position
	}{
		{"escaped final quote", `"a\"`, "E1008", Position{Line: 1, Column: 1}},
		{"final backslash", `"a\`, "E1008", Position{Line: 1, Column: 1}},
		{"empty unclosed at EOF", `"`, "E1008", Position{Line: 1, Column: 1}},
		{"LF ends unclosed string", "\"a\nx\"", "E1008", Position{Line: 1, Column: 1}},
		{"CRLF ends unclosed string", "x\r\n  \"a\r\n\"", "E1008", Position{Line: 2, Column: 3}},
		{"tab", "\"é\t\"", "E1001", Position{Line: 1, Column: 4}},
		{"BOM", "\"é\ufeff\"", "E1001", Position{Line: 1, Column: 4}},
		{"NUL", "\"é\x00\"", "E1001", Position{Line: 1, Column: 4}},
		{"DEL", "\"é\x7f\"", "E1001", Position{Line: 1, Column: 4}},
		{"lone CR", "\"é\r\"", "E1001", Position{Line: 1, Column: 4}},
		{"invalid UTF-8", "\"é\xff\"", "E1001", Position{Line: 1, Column: 4}},
		{"truncated UTF-8", "\"é\xe2\x82\"", "E1001", Position{Line: 1, Column: 4}},
		{"unclosed before invalid characters", "\"a\\d\t\xff", "E1008", Position{Line: 1, Column: 1}},
		{"invalid character before escape", "\"\t\\d\"", "E1001", Position{Line: 1, Column: 2}},
		{"escape before invalid character", "\"\\d\t\"", "E1008", Position{Line: 1, Column: 2}},
		{"earlier error outside string", `; "a`, "E1005", Position{Line: 1, Column: 1}},
		{"earlier error inside string", `"\d" ;`, "E1008", Position{Line: 1, Column: 2}},
		{"error after closed string", "\"é\" ;", "E1005", Position{Line: 1, Column: 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkDiagnostic(t, tc.source, tc.code, tc.pos)
		})
	}
}

func TestStringLimits(t *testing.T) {
	contents := "// /* ; " + strings.Repeat("([{", 300) + strings.Repeat("x", 256)
	brackets := strings.Repeat("(", 256)
	tokenPrefix := strings.Repeat("~", 999_999)
	for _, tc := range []struct {
		name, literal, code string
		offset              int
	}{
		{"valid", "\"" + contents + "\"", "", 0},
		{"bad escape", "\"\\d" + contents + "\"", "E1008", 1},
		{"bad character", "\"\t" + contents + "\"", "E1001", 1},
		{"unclosed", "\"" + contents, "E1008", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, prefix := range []string{brackets, tokenPrefix} {
				source := prefix + tc.literal
				if tc.code != "" {
					checkDiagnostic(t, source, tc.code, Position{Line: 1, Column: int32(len(prefix) + 1 + tc.offset)})
				} else if _, err := Scan([]byte(source)); err != nil {
					t.Fatal(err.Format("limit.chi"))
				}
			}
			checkDiagnostic(t, brackets+tc.literal+"\r\n(", "E9001", Position{Line: 2, Column: 1})
			checkDiagnostic(t, tokenPrefix+tc.literal+"\nx", "E9001", Position{Line: 2, Column: 1})
			checkDiagnostic(t, tokenPrefix+"~"+tc.literal, "E9001", Position{Line: 1, Column: 1_000_001})
		})
	}

	// Closers in a string cannot create space for another open bracket.
	checkDiagnostic(t, brackets+`")]}"(`, "E9001", Position{Line: 1, Column: 262})
}
