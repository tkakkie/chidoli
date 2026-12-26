package interp

import (
	"testing"
)

func TestLexByteLiterals(t *testing.T) {
	t.Run("escapes", func(t *testing.T) {
		cases := []struct {
			src  string
			want byte
		}{
			{`'\n'`, 10},
			{`'\t'`, 9},
			{`'\\'`, 92},
			{`'\''`, 39},
		}
		for _, tc := range cases {
			toks, err := Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex(%s): unexpected error: %v", tc.src, err)
			}
			if len(toks) != 3 || toks[0].Kind != TokByte || toks[1].Kind != TokNL || toks[2].Kind != TokEOF {
				t.Fatalf("Lex(%s): got tokens %+v, want [TokByte TokNL TokEOF]", tc.src, toks)
			}
			if len(toks[0].Text) != 1 || toks[0].Text[0] != tc.want {
				t.Fatalf("Lex(%s): got byte %v, want %d", tc.src, []byte(toks[0].Text), tc.want)
			}
		}
	})

	t.Run("punctuation_and_delimiters_inside", func(t *testing.T) {
		cases := []byte{' ', '~', ';', '/', '"', '(', ')', '[', ']', '{', '}', '&', '@'}
		for _, b := range cases {
			src := []byte{'\'', b, '\''}
			toks, err := Lex(src)
			if err != nil {
				t.Fatalf("Lex(%q): unexpected error: %v", string(src), err)
			}
			if len(toks) != 3 || toks[0].Kind != TokByte || toks[0].Text != string([]byte{b}) || toks[1].Kind != TokNL {
				t.Fatalf("Lex(%q): got %+v", string(src), toks)
			}
		}
	})

	t.Run("comment_and_string_markers_inside", func(t *testing.T) {
		// Inside a byte literal, '/', ';', and '"' are ordinary characters; "'" in a string or comment starts no byte literal.
		src := "let a = ';'\nlet b = '/'\nlet c = '\"'\nlet d = \"'\" // ' /* ;\nlet e = '('\nlet f = '['\nlet g = '{'\n"
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var byteToks []Token
		for _, tok := range toks {
			if tok.Kind == TokByte {
				byteToks = append(byteToks, tok)
			}
		}
		want := []byte{';', '/', '"', '(', '[', '{'}
		if len(byteToks) != len(want) {
			t.Fatalf("got %d byte tokens (%+v), want %d", len(byteToks), byteToks, len(want))
		}
		for i, w := range want {
			if byteToks[i].Text[0] != w {
				t.Errorf("byte[%d]: got %q, want %q", i, byteToks[i].Text, string([]byte{w}))
			}
		}
	})

	t.Run("line_ending_nl", func(t *testing.T) {
		src := "let c = 'A'\nlet d = 'B'\r\nlet e = 'C'"
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var afterBytes []TokenKind
		for i := 0; i < len(toks)-1; i++ {
			if toks[i].Kind == TokByte {
				afterBytes = append(afterBytes, toks[i+1].Kind)
			}
		}
		if len(afterBytes) != 3 {
			t.Fatalf("got %d byte tokens, want 3", len(afterBytes))
		}
		for i, k := range afterBytes {
			if k != TokNL {
				t.Errorf("after byte[%d]: got token kind %d, want TokNL (%d)", i, k, TokNL)
			}
		}
	})

	t.Run("malformed_fail_loudly", func(t *testing.T) {
		cases := []struct {
			name string
			src  []byte
		}{
			{"three_quotes", []byte(`'''`)},
			{"empty", []byte(`''`)},
			{"unclosed_eof", []byte(`'a`)},
			{"unclosed_lf", []byte("'a\n")},
			{"unclosed_crlf", []byte("'a\r\n")},
			{"escaped_quote_unclosed", []byte(`'\''`[:3])}, // '\'' -> '\'
			{"wrong_escape_quote", []byte(`'\"'`)},
			{"wrong_escape_unicode", []byte(`'\u{41}'`)},
			{"wrong_escape_zero", []byte(`'\0'`)},
			{"two_chars", []byte(`'ab'`)},
			{"two_escapes", []byte(`'\n\t'`)},
			{"comment_like_inside", []byte(`'//'`)},
			{"block_comment_like_inside", []byte(`'/*'`)},
			{"non_ascii", []byte("'é'")},
			{"tab", []byte("'\t'")},
			{"control", []byte{'\'', 0x01, '\''}},
			{"control_0x1f", []byte{'\'', 0x1F, '\''}},
			{"del_0x7f", []byte{'\'', 0x7F, '\''}},
			{"invalid_utf8", []byte{'\'', 0xFF, '\''}},
			{"bom", []byte{'\'', 0xEF, 0xBB, 0xBF, '\''}},
		}
		for _, tc := range cases {
			if _, err := Lex(tc.src); err == nil {
				t.Errorf("%s (%q): expected error, got nil", tc.name, tc.src)
			}
		}
	})
}

func TestByteLitNoUnaryMinusFold(t *testing.T) {
	toks, err := Lex([]byte("fn main() {\n    let x = -'a'\n}\n"))
	if err != nil {
		t.Fatalf("Lex error: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	fn := prog.Funcs[0]
	ld := fn.Body.Stmts[0].(*LetDecl)
	u, ok := ld.Init.(*UnaryExpr)
	if !ok {
		t.Fatalf("expected UnaryExpr for -'a', got %T", ld.Init)
	}
	if u.Op != TokMinus {
		t.Fatalf("expected TokMinus, got %v", u.Op)
	}
	if b, ok := u.Operand.(*ByteLitExpr); !ok || b.Val != 'a' {
		t.Fatalf("expected ByteLitExpr('a') operand, got %T %+v", u.Operand, u.Operand)
	}
}

func TestByteLitTypingPairAndGeneric(t *testing.T) {
	src := `fn value_or[T](option: Option[T], other: T) -> T {
    match copy(option) {
        Some(v) {
            return copy(v)
        }
        None {
            return copy(other)
        }
    }
}

fn take_u8(v: u8) -> u8 {
    return v
}

fn main() {
    let a = '0' + 9
    let b = 9 + '0'
    let x = value_or(Some(1), 'A')
    let y = value_or(None, 'Z')
    print(take_u8(a))
    print(take_u8(b))
    print(take_u8(x))
    print(take_u8(y))
}
`
	stdout, stop, _ := runCollect(t, src)
	if stop != nil {
		t.Fatalf("unexpected stop: %v", stop)
	}
	want := "57\n57\n1\n90\n"
	if stdout != want {
		t.Fatalf("stdout=%q, want %q", stdout, want)
	}
}
