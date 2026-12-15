package lexer

import (
	"slices"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	const source = "fn struct let var if else for in break continue return and or not true false " +
		"name_2 i64 print Options ref_count 0 1_000 0x1A 0b1_0 " +
		"0.5 1_000.2_3E-5_6 18446744073709551616.0 0x1e-3 0..n " +
		"0xFFFF_FFFF_FFFF_FFFF 18446744073709551615 " +
		"+ - * / % x & | ^ ~ << >> == != < <= > >= = += -= *= /= %= &= |= ^= <<= >>= " +
		"( ) [ ] { } , : . .. ->"
	want := []Kind{
		"fn", "struct", "let", "var", "if", "else", "for", "in", "break", "continue",
		"return", "and", "or", "not", "true", "false",
		Identifier, Identifier, Identifier, Identifier, Identifier, Integer, Integer, Integer, Integer,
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
		{Identifier, "a", Position{3, 1}},
		{"+", "+", Position{3, 3}},
		{Identifier, "b", Position{4, 3}},
		{NL, "", Position{4, 13}},
		{"(", "(", Position{6, 1}},
		{"true", "true", Position{7, 1}},
		{NL, "", Position{7, 5}},
		{"false", "false", Position{8, 1}},
		{NL, "", Position{8, 6}},
		{")", ")", Position{9, 1}},
		{NL, "", Position{9, 2}},
		{Integer, "1", Position{10, 1}},
		{NL, "", Position{10, 2}},
		{Float, "0.5", Position{11, 1}},
		{NL, "", Position{11, 4}},
		{"break", "break", Position{12, 1}},
		{NL, "", Position{12, 6}},
		{"continue", "continue", Position{13, 1}},
		{NL, "", Position{13, 9}},
		{"return", "return", Position{14, 1}},
		{NL, "", Position{14, 7}},
		{"]", "]", Position{15, 1}},
		{NL, "", Position{15, 2}},
		{"}", "}", Position{16, 1}},
		{NL, "", Position{16, 2}},
		{EOF, "", Position{16, 2}},
	}
	got, err := Scan([]byte(source))
	if err != nil {
		t.Fatal(err.Format("lines.chi"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("tokens = %#v\nwant %#v", got, want)
	}
}

func TestDiagnostics(t *testing.T) {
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
		{"range", "x = 0..=2", "E1003", 1, 6, "Ranges exclude"},
		{"longest forbidden token", "x--y", "E1003", 1, 2, "x -= 1"},
		{"unary ampersand", "f(&mut x)", "E1003", 1, 3, "Write `f(x)`"},
		{"ampersand after NL", "x\n// comment\n& x", "E1003", 3, 1, "Write `f(x)`"},
		{"ampersand after return", "return & x", "E1003", 1, 8, "Write `f(x)`"},
		{"reserved", "let x: Option", "E1004", 1, 8, ""},
		{"let mut help", "let\nmut x", "E1004", 2, 1, "for a variable that changes"},
		{"standalone mut help", "f(mut x)", "E1004", 1, 3, "Argument modes"},
		{"semicolon before invalid UTF-8", "x\n;\xff", "E1005", 2, 1, "A newline ends"},
		{"block comment", "x /* ; */", "E1006", 1, 3, "Start each line"},
		{"integer range", "x = -0x1_0000_0000_0000_0000", "E1007", 1, 6, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkDiagnostic(t, tc.source, tc.code, Position{tc.line, tc.column})
			if (tc.help == "" && got.Help != "") || !strings.Contains(got.Help, tc.help) {
				t.Errorf("help = %q, want %q", got.Help, tc.help)
			}
		})
	}
}

func TestMalformedNumbers(t *testing.T) {
	for _, number := range []string{
		"01", "0_1", "1_", "1__2", "0x", "0b", "0x_1", "0b2", "123abc", "0x1G",
		"1.", "1.foo", "1.e5", "1e5", "01.0", "1.0e", "1.0e-2x", "1.0e+_2",
		"0x1.0", "0b1.0", ".5", "1.2.3",
	} {
		t.Run(number, func(t *testing.T) {
			checkDiagnostic(t, "x = "+number, "E1002", Position{1, 5})
		})
	}
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		name, atLimit, extra string
		over                 Position
	}{
		{"source size", "\r\n" + strings.Repeat(" ", (4<<20)-2), ";", Position{2, (4 << 20) - 1}},
		{"tokens", strings.Repeat("x\n", 1_000_000), "x", Position{1_000_001, 1}},
		{"identifier", strings.Repeat("a", 255), "b", Position{1, 1}},
		{"brackets", "))(]" + strings.Repeat("(", 256), "[", Position{1, 261}},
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
	checkDiagnostic(t, prefix, "E1006", Position{1, 999_991})
	checkDiagnostic(t, prefix+"x", "E9001", Position{1, len(prefix) + 1})
	checkDiagnostic(t, ";;\n_"+strings.Repeat("a", 255)+" "+strings.Repeat("(", 257),
		"E9001", Position{2, 1})
	checkDiagnostic(t, ";;\n"+strings.Repeat("(", 257), "E9001", Position{2, 257})
	checkDiagnostic(t, "_"+strings.Repeat("a", 255)+strings.Repeat(" ", (4<<20)-255),
		"E9001", Position{1, (4 << 20) + 1})
}

func checkDiagnostic(t *testing.T, source, code string, pos Position) *Diagnostic {
	t.Helper()
	tokens, got := Scan([]byte(source))
	if len(tokens) != 0 || got == nil || got.Code != code || got.Position != pos {
		t.Fatalf("got %d tokens and %+v, want %s at %+v", len(tokens), got, code, pos)
	}
	return got
}
