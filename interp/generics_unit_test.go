package interp

import (
	"strings"
	"testing"
)

func TestGenericDeclTokenCount(t *testing.T) {
	t.Parallel()

	// 24.6: tokens from fn, struct or union to its last }, without NL.
	src := `struct Box[T] {
    // comment ignored
    val: T
}

union Maybe[T] {
    None
    Some(T)
}

fn id[T](x: T) -> T {
    return copy(x)
}

fn main() {}
`
	toks, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// struct Box [ T ] { val : T } = 10 tokens
	if got := prog.Structs[0].TokenCount; got != 10 {
		t.Fatalf("struct Box TokenCount = %d, want 10", got)
	}
	// union Maybe [ T ] { None Some ( T ) } = 12 tokens
	if got := prog.Unions[0].TokenCount; got != 12 {
		t.Fatalf("union Maybe TokenCount = %d, want 12", got)
	}
	// fn id [ T ] ( x : T ) -> T { return copy ( x ) } = 19 tokens
	if got := prog.Funcs[0].TokenCount; got != 19 {
		t.Fatalf("fn id TokenCount = %d, want 19", got)
	}
}

func TestGenericUseTokenLimitBoundary(t *testing.T) {
	t.Parallel()

	// 24.6: at most 1,000,000 declaration tokens across all uses; each use
	// counts once however often it is written.
	mkProg := func(tokCount int, extraUse bool) *Program {
		src := `struct Box[T] {
    val: T
}

fn main() {
    let a: Box[u8] = Box{val: 1}
    let b: Box[u8] = Box{val: 2}
    let c: Box[i32] = Box{val: 3}
`
		if extraUse {
			src += "    let d: Box[i64] = Box{val: 4}\n"
		}
		src += "}\n"
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		prog.Structs[0].TokenCount = tokCount
		return prog
	}

	// Two distinct uses (Box[u8] written twice + Box[i32]) * 500,000 = 1,000,000: accepted.
	if _, err := Check(mkProg(500_000, false)); err != nil {
		t.Fatalf("exact 1,000,000 tokens (with repeated use): unexpected err=%v", err)
	}

	// Two distinct uses * 500,001 = 1,000,002 > 1,000,000: stops with E9001.
	if _, err := Check(mkProg(500_001, false)); err == nil || !strings.Contains(err.Error(), "E9001") {
		t.Fatalf("1,000,002 tokens: got err=%v, want E9001", err)
	}

	// Exact 1,000,001 via checkUseLimit: 1,000,000 accepted, +1 stops with E9001.
	c := &checker{}
	c.checkUseLimit("A[u8]", maxGenericUseTokens, Pos{Line: 1, Col: 1})
	if c.useTokens != maxGenericUseTokens {
		t.Fatalf("useTokens = %d, want %d", c.useTokens, maxGenericUseTokens)
	}
	var gotErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ie, ok := r.(interpErr); ok {
					gotErr = ie.err
					return
				}
				panic(r)
			}
		}()
		c.checkUseLimit("A[i32]", 1, Pos{Line: 1, Col: 1})
	}()
	if gotErr == nil || !strings.Contains(gotErr.Error(), "E9001") {
		t.Fatalf("1,000,001 tokens: got err=%v, want E9001", gotErr)
	}
}
