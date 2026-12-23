package lexer

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestTokenSize(t *testing.T) {
	type positionLayout struct {
		line, column int32
		file         uint16
	}
	// Token padding can hide growth of Position.
	if size, maxSize := unsafe.Sizeof(Position{}), unsafe.Sizeof(positionLayout{}); size > maxSize {
		t.Errorf("Position is %d bytes, want at most %d", size, maxSize)
	}

	// A token holds two strings, a position and a byte slice.
	const maxSize = unsafe.Sizeof(struct {
		kind  string
		text  string
		at    positionLayout
		value []byte
	}{})
	if size := unsafe.Sizeof(Token{}); size > maxSize {
		t.Errorf("Token is %d bytes, want at most %d", size, maxSize)
	}
}

func TestModuleTokenBudgetPrecedesLexicalErrors(t *testing.T) {
	const file = 7
	tokens, count, diagnostic := ScanModule([]byte("import score\n"), file, 64, 2)
	if diagnostic != nil || count != 2 || len(tokens) != 4 || tokens[0].File != file {
		t.Fatalf("token accounting: %v, %d, %+v", tokens, count, diagnostic)
	}
	_, _, diagnostic = ScanModule([]byte("; 1"), file, 64, 1)
	if diagnostic == nil || diagnostic.Code != "E9001" ||
		diagnostic.Position != (Position{File: file, Line: 1, Column: 3}) {
		t.Fatalf("token limit: %+v", diagnostic)
	}
}

func TestScanFileRetainsIndexOnDiagnostic(t *testing.T) {
	_, d := ScanFile([]byte("first\r\n  \"\\q\""), 17)
	want := Position{File: 17, Line: 2, Column: 4}
	if d == nil || d.Code != "E1008" || d.Position != want {
		t.Fatalf("diagnostic = %+v, want E1008 at %+v", d, want)
	}
	_, d = ScanFile([]byte("\n"+strings.Repeat(" ", MaxSourceBytes)), 17)
	want = Position{File: 17, Line: 2, Column: MaxSourceBytes}
	if d == nil || d.Code != "E9001" || d.Position != want {
		t.Fatalf("diagnostic = %+v, want E9001 at %+v", d, want)
	}
}

func TestTokens(t *testing.T) {
	const source = "fn struct let var if else for in break continue return and or not true false ref mut arena " +
		"match type distinct defer union extern " +
		"name_2 i64 print Option Result ref_count 0 1_000 0x1A 0b1_0 " +
		"0.5 1_000.2_3E-5_6 18446744073709551616.0 0x1e-3 0..n " +
		"0xFFFF_FFFF_FFFF_FFFF 18446744073709551615 " +
		"+ - * / % x & | ^ ~ << >> == != < <= > >= = += -= *= /= %= &= |= ^= <<= >>= " +
		"( ) [ ] { } , : . .. ->"
	want := []Kind{
		"fn", "struct", "let", "var", "if", "else", "for", "in", "break", "continue",
		"return", "and", "or", "not", "true", "false", "ref", "mut", "arena",
		"match", "type", "distinct", "defer", "union", "extern",
		Identifier, Identifier, Identifier, Identifier, Identifier, Identifier, Integer, Integer, Integer, Integer,
		Float, Float, Float, Integer, "-", Integer, Integer, "..", Identifier, Integer, Integer,
		"+", "-", "*", "/", "%", Identifier, "&", "|", "^", "~", "<<", ">>",
		"==", "!=", "<", "<=", ">", ">=", "=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=",
		"(", ")", "[", "]", "{", "}", ",", ":", ".", "..", "->", EOF,
	}
	tokens, err := Scan([]byte(source))
	if err != nil {
		t.Fatal(err.Format("tokens.chi"))
	}
	var kinds []Kind
	var spelling strings.Builder
	for _, token := range tokens {
		kinds = append(kinds, token.Kind)
		spelling.WriteString(token.Text)
		if token.Kind != EOF {
			start := token.Column - 1
			if !strings.HasPrefix(source[start:], token.Text) || token.Line != 1 {
				t.Errorf("incorrect position for %#v", token)
			}
		}
	}
	if !slices.Equal(kinds, want) {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	if spelling.String() != strings.ReplaceAll(source, " ", "") {
		t.Errorf("spelling = %q", spelling.String())
	}
}

func TestTerminators(t *testing.T) {
	const source = "\r\n// only comment\r\na + // keep going\r\n  b // é\ufeff\r\n\t\n(\ntrue\nfalse\n)\n1\n0.5\nbreak\ncontinue\nreturn\n]\n}"
	want := []Token{
		{Identifier, "a", Position{Line: 3, Column: 1}, nil},
		{"+", "+", Position{Line: 3, Column: 3}, nil},
		{Identifier, "b", Position{Line: 4, Column: 3}, nil},
		{NL, "", Position{Line: 4, Column: 13}, nil},
		{"(", "(", Position{Line: 6, Column: 1}, nil},
		{"true", "true", Position{Line: 7, Column: 1}, nil},
		{NL, "", Position{Line: 7, Column: 5}, nil},
		{"false", "false", Position{Line: 8, Column: 1}, nil},
		{NL, "", Position{Line: 8, Column: 6}, nil},
		{")", ")", Position{Line: 9, Column: 1}, nil},
		{NL, "", Position{Line: 9, Column: 2}, nil},
		{Integer, "1", Position{Line: 10, Column: 1}, nil},
		{NL, "", Position{Line: 10, Column: 2}, nil},
		{Float, "0.5", Position{Line: 11, Column: 1}, nil},
		{NL, "", Position{Line: 11, Column: 4}, nil},
		{"break", "break", Position{Line: 12, Column: 1}, nil},
		{NL, "", Position{Line: 12, Column: 6}, nil},
		{"continue", "continue", Position{Line: 13, Column: 1}, nil},
		{NL, "", Position{Line: 13, Column: 9}, nil},
		{"return", "return", Position{Line: 14, Column: 1}, nil},
		{NL, "", Position{Line: 14, Column: 7}, nil},
		{"]", "]", Position{Line: 15, Column: 1}, nil},
		{NL, "", Position{Line: 15, Column: 2}, nil},
		{"}", "}", Position{Line: 16, Column: 1}, nil},
		{NL, "", Position{Line: 16, Column: 2}, nil},
		{EOF, "", Position{Line: 16, Column: 2}, nil},
	}
	got, err := Scan([]byte(source))
	if err != nil {
		t.Fatal(err.Format("lines.chi"))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tokens = %#v\nwant %#v", got, want)
	}
}

func TestQuestionMark(t *testing.T) {
	const source = "a? & b? // end of statement\r\nlet x = c?"
	want := []Token{
		{Identifier, "a", Position{Line: 1, Column: 1}, nil},
		{"?", "?", Position{Line: 1, Column: 2}, nil},
		{"&", "&", Position{Line: 1, Column: 4}, nil},
		{Identifier, "b", Position{Line: 1, Column: 6}, nil},
		{"?", "?", Position{Line: 1, Column: 7}, nil},
		{NL, "", Position{Line: 1, Column: 28}, nil},
		{"let", "let", Position{Line: 2, Column: 1}, nil},
		{Identifier, "x", Position{Line: 2, Column: 5}, nil},
		{"=", "=", Position{Line: 2, Column: 7}, nil},
		{Identifier, "c", Position{Line: 2, Column: 9}, nil},
		{"?", "?", Position{Line: 2, Column: 10}, nil},
		{NL, "", Position{Line: 2, Column: 11}, nil},
		{EOF, "", Position{Line: 2, Column: 11}, nil},
	}
	got, diagnostic := Scan([]byte(source))
	if diagnostic != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan returned %+v, %+v\nwant %+v", got, diagnostic, want)
	}
}

func TestDiagnostics(t *testing.T) {
	const ampHelp = "There is no address operator. Write `f(x)`, or `f(mut x)` if the parameter is `mut`."
	const loopHelp = "Write `for cond {` or `for {`."
	const globalHelp = "Write a top-level `let`."
	const questionDotHelp = "Give the value a name first: `let x = a?`, then `x.f`. Before the `..` of a range, write a space: `a? ..n`."
	for _, tc := range []struct {
		name, source, code string
		line, column       int
		help               string
	}{
		{"BOM", "\ufefflet x = 0", "E1001", 1, 1, ""},
		{"UTF-8", "x\r\n//é\xff", "E1001", 2, 5, ""},
		{"replacement rune", "//\ufffd\x00", "E1001", 1, 6, ""},
		{"non-ASCII", "x é", "E1001", 1, 3, ""},
		{"lone CR in comment", "//x\r\t", "E1001", 1, 4, ""},
		{"DEL", "\t\x7f", "E1001", 1, 2, ""},
		{"underscore", "let _x = 1", "E1001", 1, 5, ""},
		{"malformed number", "x\r\n  -1.2.3", "E1002", 2, 4, ""},
		{"overflow with suffix", "18446744073709551616x", "E1002", 1, 1, ""},
		{"leading dot", "x = .5", "E1002", 1, 5, ""},
		// Rule 13.5 requires a suggestion for each of these tokens.
		{"logical and", "x && y", "E1003", 1, 3, "Write `and`."},
		{"logical or", "x || y", "E1003", 1, 3, "Write `or`."},
		{"logical negation", "!x", "E1003", 1, 1, "Write `not`."},
		{"increment", "x++", "E1003", 1, 2, "Write `x += 1`."},
		{"short declaration", "x := 1", "E1003", 1, 3, "Write `let x = ...` or `var x = ...`."},
		{"question dot", "a?.b", "E1003", 1, 2, questionDotHelp},
		{"question before range", "a?..n", "E1003", 1, 2, questionDotHelp},
		{"double question", "a??b", "E1003", 1, 2, "There is no operator for a default. Write a `match` with an arm for `None`."},
		{"while", "while", "E1004", 1, 1, loopHelp},
		{"loop", "loop", "E1004", 1, 1, loopHelp},
		{"do", "do", "E1004", 1, 1, loopHelp},
		{"const", "const", "E1004", 1, 1, globalHelp},
		{"static", "static", "E1004", 1, 1, globalHelp},
		{"range", "x = 0..=2", "E1003", 1, 6, "Ranges exclude the end. Write the end one higher, `a..(b + 1)`, or use a condition `for` if `b + 1` can overflow."},
		{"longest forbidden token", "x--y", "E1003", 1, 2, "Write `x -= 1`."},
		{"unary ampersand", "f(&x)", "E1003", 1, 3, ampHelp},
		{"unary ampersand before mut", "f(&mut x)", "E1003", 1, 3, ampHelp},
		{"ampersand after NL", "x\n// comment\n& x", "E1003", 3, 1, ampHelp},
		{"ampersand after question and NL", "a?\n& b", "E1003", 2, 1, ampHelp},
		{"ampersand after return", "return & x", "E1003", 1, 8, ampHelp},
		{"single quote", "'a'", "E1003", 1, 1, "Write a string as `\"...\"`. There are no character literals."},
		{"backslash outside a literal", `\n`, "E1003", 1, 1, ""},
		{"reserved", "let x = enum", "E1004", 1, 9, ""},
		{"semicolon before invalid UTF-8", "x\n;\xff", "E1005", 2, 1, "Remove `;`. A newline ends a statement. A counting loop is `for i in a..b {`."},
		{"block comment", "x /* ; */", "E1006", 1, 3, "There are no block comments. Start each line with `//`."},
		{"integer range", "x = -0x1_0000_0000_0000_0000", "E1007", 1, 6, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkDiagnostic(t, tc.source, tc.code, Position{Line: int32(tc.line), Column: int32(tc.column)})
			if got.Help != tc.help {
				t.Errorf("help = %q, want %q", got.Help, tc.help)
			}
		})
	}
}

func TestMalformedNumbers(t *testing.T) {
	for _, number := range []string{
		"01", "0_1", "1_", "1__2", "0x", "0b", "0x_1", "0b2", "123abc", "0x1G",
		"1.", "1.foo", "1.e5", "1e5", "01.0", "1.0e", "1.0e+", "1.0e-2x", "1.0e+_2",
		"0x1.0", "0b1.0", ".5", "1.2.3",
	} {
		t.Run(number, func(t *testing.T) {
			checkDiagnostic(t, "x = "+number, "E1002", Position{Line: 1, Column: 5})
		})
	}
}

func TestIntegerLimits(t *testing.T) {
	// Rule 2.7 allows the full unsigned range in every base.
	for _, tc := range []struct {
		name, maximum, overflow string
	}{
		{"binary", "0b" + strings.Repeat("1", 64), "0b1" + strings.Repeat("0", 64)},
		{"decimal", "18446744073709551615", "18446744073709551616"},
		{"hexadecimal", "0xFFFFFFFFFFFFFFFF", "0x10000000000000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens, diagnostic := Scan([]byte(tc.maximum))
			if diagnostic != nil || len(tokens) == 0 || tokens[0].Kind != Integer || tokens[0].Text != tc.maximum {
				t.Fatalf("maximum integer %s: got %v, %v", tc.maximum, tokens, diagnostic)
			}
			got := checkDiagnostic(t, "x = "+tc.overflow, "E1007", Position{Line: 1, Column: 5})
			if got.Message != "integer exceeds 2^64 - 1" || got.Help != "" {
				t.Fatalf("unexpected overflow diagnostic: %+v", got)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		name, atLimit, extra string
		over                 Position
	}{
		{"source size", "\r\n" + strings.Repeat(" ", (4<<20)-2), ";", Position{Line: 2, Column: (4 << 20) - 1}},
		{"tokens", strings.Repeat("x?\n", 499_998) + "union U{}\n", "extern", Position{Line: 500_000, Column: 1}},
		{"identifier", strings.Repeat("a", 255), "b", Position{Line: 1, Column: 1}},
		{"brackets", "))(]" + strings.Repeat("(", 256), "[", Position{Line: 1, Column: 261}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Scan([]byte(tc.atLimit)); err != nil {
				t.Fatal(err.Format("limit.chi"))
			}
			checkDiagnostic(t, tc.atLimit+tc.extra, "E9001", tc.over)
		})
	}
}

func TestLimitPriorityAndRecovery(t *testing.T) {
	const malformed = "/*;while && & _ 1.2.3 0b1.0 1.0e-2x\ufeff+\xff\r\t"
	prefix := strings.Repeat("~", 1_000_000-10) + malformed
	checkDiagnostic(t, prefix, "E1006", Position{Line: 1, Column: 999_991})
	checkDiagnostic(t, prefix+"x", "E9001", Position{Line: 1, Column: int32(len(prefix) + 1)})
	checkDiagnostic(t, ";;\n_"+strings.Repeat("a", 255)+" "+strings.Repeat("(", 257),
		"E9001", Position{Line: 2, Column: 1})
	checkDiagnostic(t, ";;\n"+strings.Repeat("(", 257), "E9001", Position{Line: 2, Column: 257})
	checkDiagnostic(t, "_"+strings.Repeat("a", 255)+strings.Repeat(" ", (4<<20)-255),
		"E9001", Position{Line: 1, Column: (4 << 20) + 1})
}

func checkDiagnostic(t *testing.T, source, code string, pos Position) *Diagnostic {
	t.Helper()
	tokens, got := Scan([]byte(source))
	if len(tokens) != 0 || got == nil || got.Code != code || got.Position != pos {
		t.Fatalf("got %d tokens and %+v, want %s at %+v", len(tokens), got, code, pos)
	}
	return got
}
