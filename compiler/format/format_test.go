package format

import (
	"bytes"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/internal/fuzzseed"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

func TestFormat(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"line endings", "\r\n\tfn main() {} \r\n\r\n", "fn main() {}\n"},
		{"missing final LF", "fn main() {}", "fn main() {}\n"},
		{"whitespace only", " \t\r\n\n", ""},
		{"indentation", "struct Point {\nx:\n//Metres.\ni32\n//No other field.\n}\n\nfn\nmain() {\nlet a = 1 +\n2\nprint(a)\n}\n",
			"struct Point {\n    x:\n        // Metres.\n        i32\n    // No other field.\n}\n\nfn\n    main() {\n    let a = 1 +\n        2\n    print(a)\n}\n"},
		{"block braces", "struct S {\n}\nfn main() {\nif true {  \n\n} else if false { //x\n}\n}\n",
			"struct S {}\n\nfn main() {\n    if true {} else if false {  // x\n    }\n}\n"},
		{"blank lines", "\nlet a=0\nlet b=1\n// first\n\n// second\n\nfn main(){\n\nprint(a)\n\n\nprint(b)\n\n}\n",
			"let a = 0\nlet b = 1\n// first\n\n// second\nfn main() {\n    print(a)\n\n    print(b)\n}\n"},
		{"blank lines before the first declaration", "\n//a\n\n\n//b\n\nfn main() {}\n", "// a\n\n// b\n\nfn main() {}\n"},
		{"blank lines after the last declaration", "fn main() {}\n\n//a\n\n//b\n\n", "fn main() {}\n\n// a\n\n// b\n"},
		{"blank inserted before comments", "fn f(){}\n// main\nfn main(){}\n", "fn f() {}\n\n// main\nfn main() {}\n"},
		{"spaces", "fn f ( a : mut [ 3 ] [ ] List [ I ] ,b:ref []I )->I{\nfor i in 0 .. a . len {\na [ i ] += - - ~ ( b [ i ] + 1 )\n}\nreturn not true or false and 1 . foo == f (1,2)\n}\n",
			"fn f(a: mut [3][]List[I], b: ref []I) -> I {\n    for i in 0..a.len {\n        a[i] += - -~(b[i] + 1)\n    }\n    return not true or false and 1 .foo == f(1, 2)\n}\n"},
		{"lists and element continuations", "fn f(a:I,b:I,\nc:I,\n){\nprint(1, 2 +\n3, S{x: 0,}, [1,2,],\n//end\n)\n}\n",
			"fn f(\n    a: I,\n    b: I,\n    c: I,\n) {\n    print(\n        1,\n        2 +\n            3,\n        S{x: 0},\n        [1, 2],\n        // end\n    )\n}\n"},
		{"nested lists", "let a = f(g(1,\n2,\n), [3,\n4,\n],\n)\n",
			"let a = f(\n    g(\n        1,\n        2,\n    ),\n    [\n        3,\n        4,\n    ],\n)\n"},
		{"16.2 continuation after a multi-line list", "let x = f(\n1,\n) +\n2\n",
			"let x = f(\n    1,\n) +\n    2\n"},
		{"16.2 and 16.3 float before a dot", "let x=1.0   . foo\n", "let x = 1.0 .foo\n"},
		{"list split with trailing comments", "let a = f(1, 2, // two\n3, 4, // four\n)\n",
			"let a = f(\n    1,\n    2,  // two\n    3,\n    4,  // four\n)\n"},
		{"groups indices and types", "fn main(){\n arena frame (1+\n2){\nvar x:[n [1+\n2]]I\nlet y=(a [1+\n2]+\n3)\n}\n}\n",
			"fn main() {\n    arena frame(1 +\n        2) {\n        var x: [n[1 +\n            2]]I\n        let y = (a[1 +\n            2] +\n            3)\n    }\n}\n"},
		{"comments", "\n//\n //  two  \n//\tx\t \nfn main(){//abc  \n// last  \n}\n\t//尾   \n",
			"//\n//  two\n// \tx\t\nfn main() {  // abc\n    // last\n}\n// 尾\n"},
		{"literal spelling", "let AbC_0=0xA_B+0b01\nlet y=1.0E+02\nlet s=\"//\\u{E9}\"\n",
			"let AbC_0 = 0xA_B + 0b01\nlet y = 1.0E+02\nlet s = \"//\\u{E9}\"\n"},
		{"31.3 byte literal spelling", "let a=' '&'\\n'\r\nlet b='\\t'\nlet c='\\\\'//c\nlet d='\\''\nlet e='\"'",
			"let a = ' ' & '\\n'\nlet b = '\\t'\nlet c = '\\\\'  // c\nlet d = '\\''\nlet e = '\"'\n"},
		{"16.3 accepted", "//x\nfn main() {}\n", "// x\nfn main() {}\n"},
		{"16.2 column types", "fn f(p:mut soa[]Tile)->[2] soa[3]Tile{}\n",
			"fn f(p: mut soa []Tile) -> [2]soa [3]Tile {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, d := Format([]byte(tc.in))
			if d != nil || string(out) != tc.want {
				t.Fatalf("Format = %q, %v; want %q", out, d, tc.want)
			}
			checkFormat(t, []byte(tc.in))
		})
	}
}

func TestQualifiedPatternWithoutCase(t *testing.T) {
	const source = `import level

fn main() {
    match value {
        level.Nothing {}
        level.Nothing(x) {}
    }
}
`
	if out, d := Format([]byte(source)); d != nil || string(out) != source {
		t.Fatalf("got %q, %v, want unchanged patterns", out, d)
	}
}

func TestImportModeDiagnostics(t *testing.T) {
	for _, prefix := range []string{"import ", "import level "} {
		for _, mode := range []string{"mut", "ref", "move"} {
			source := []byte(prefix + mode)
			out, d := Format(source)
			if out != nil || d == nil || d.Code != "E2010" || d.Line != 1 || int(d.Column) != len(prefix)+1 {
				t.Errorf("%s: got %q, %+v", source, out, d)
			}
			checkFormat(t, source)
		}
	}
}

func TestOutputLimit(t *testing.T) {
	for _, tc := range []struct {
		name, source string
	}{
		{"16.3 rejected", strings.Repeat("//x\n", 1_048_570) + "fn main() {}\n"},
		{"indentation", "fn main() {\n" + strings.Repeat("if true {\n", 120) +
			strings.Repeat("f()\n", 9000) + strings.Repeat("}\n", 121)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, d := Format([]byte(tc.source))
			if out != nil || d == nil || d.Code != "E9001" || d.Line != 1 || d.Column != 1 {
				t.Fatalf("got %d bytes and %v; want E9001 at 1:1", len(out), d)
			}
			checkFormat(t, []byte(tc.source))
		})
	}
}

func FuzzFormat(f *testing.F) {
	for _, source := range []string{
		"", "☃", "let x = f(1, 2, // two\n3,\n)\n", "let x = f(1, 2,)\n",
		"fn main() {\r\n//x\r\n}\n", "let x = a[1 .foo] - -2\n", "let x = 1.0 .foo\n",
		propagatedRange,
	} {
		f.Add([]byte(source))
	}
	fuzzseed.Add(f, "../../tests", ".chi", ".in")
	f.Fuzz(checkFormat)
}

func checkFormat(t *testing.T, source []byte) {
	t.Helper()
	out, got := Format(source)
	original, comments, want := lexer.ScanWithComments(source)
	if want == nil {
		_, want = parser.Parse(original)
	}
	if want != nil {
		if got == nil || *got != *want || out != nil {
			t.Fatalf("Format returned %q, %v; want %v", out, got, want)
		}
		return
	}
	if got != nil {
		if !validOutputLimit(len(source), len(original)+len(comments), out, got, func() []byte {
			layout, syntax := parser.ParseLayout(original)
			if syntax != nil {
				return nil
			}
			return render(original, comments, layout)
		}) {
			t.Fatalf("unexpected formatter diagnostic %v", got)
		}
		return
	}
	again, d := Format(out)
	if d != nil || !bytes.Equal(again, out) {
		t.Fatalf("formatting %q again gives %q, %v", out, again, d)
	}
	if !slices.Equal(signature(t, source, true), signature(t, out, false)) {
		t.Fatalf("tokens or comments changed between %q and %q", source, out)
	}
}

func validOutputLimit(sourceBytes, items int, out []byte, d *lexer.Diagnostic, rendered func() []byte) bool {
	if d.Code != "E9001" || d.Line != 1 || d.Column != 1 || out != nil {
		return false
	}
	// Under 12.6 and 16.2, each open bracket (at most 256) can add two
	// 4-space steps (a continuation and a list element). Allow one more
	// step each for the current continuation and a comment before a closer.
	// Token and comment text fits in sourceBytes. Allow each token or comment
	// up to 4 extra bytes for spaces and a comma, plus an LF and a blank line.
	const overhead = 4*(2*256+2) + 6
	return int64(sourceBytes)+int64(items)*overhead > lexer.MaxSourceBytes &&
		len(rendered()) > lexer.MaxSourceBytes
}

func TestUnexpectedOutputLimit(t *testing.T) {
	source := []byte("fn main() {}\n")
	tokens, comments, d := lexer.ScanWithComments(source)
	if d != nil {
		t.Fatal(d)
	}
	d = &lexer.Diagnostic{Code: "E9001", Position: lexer.Position{Line: 1, Column: 1}}
	if validOutputLimit(len(source), len(tokens)+len(comments), nil, d, func() []byte {
		return bytes.Repeat([]byte(" "), lexer.MaxSourceBytes+1)
	}) {
		t.Fatal("accepted E9001 for a small valid input")
	}
}

// Record comments in order among the tokens and NLs, including whether the
// comment was alone on its line. Only the input may have optional commas.
func signature(t *testing.T, source []byte, dropComma bool) []string {
	t.Helper()
	tokens, comments, d := lexer.ScanWithComments(source)
	if d != nil {
		t.Fatal(d)
	}
	var sig []string
	var opens []int32
	var lastCode int32
	for i, token := range tokens {
		for len(comments) != 0 && (comments[0].Line < token.Line ||
			comments[0].Line == token.Line && (token.Kind == lexer.NL || token.Kind == lexer.EOF)) {
			comment := comments[0]
			text := strings.TrimRight(comment.Text[2:], " ")
			// A second space or a tab belongs to the original comment text.
			if dropComma && text != "" && text[0] != ' ' {
				text = " " + text
			}
			sig = append(sig, fmt.Sprintf("comment %t %s", lastCode == comment.Line, text))
			comments = comments[1:]
		}
		switch token.Kind {
		case "(", "[", "{":
			opens = append(opens, token.Line)
		case ")", "]", "}":
			if dropComma && opens[len(opens)-1] == token.Line && tokens[i-1].Kind == "," {
				sig = sig[:len(sig)-1]
			}
			opens = opens[:len(opens)-1]
		}
		if token.Kind != lexer.NL && token.Kind != lexer.EOF {
			lastCode = token.Line
		}
		sig = append(sig, string(token.Kind)+" "+token.Text)
	}
	return sig
}

func TestLinearAllocations(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(int) string
		max  int
	}{
		{"comments", func(n int) string { return strings.Repeat("//x\n", n) }, 800_000},
		{"list", func(n int) string { return "let x = f(" + strings.Repeat("1,", n) + ")\n" }, 300_000},
		{"operators", func(n int) string { return "let x = " + strings.Repeat("1+", n) + "1\n" }, 300_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			small := allocatedBytes(t, []byte(tc.make(tc.max/4)))
			large := allocatedBytes(t, []byte(tc.make(tc.max)))
			// Allow for slice growth thresholds while distinguishing
			// linear growth from quadratic allocation (16x).
			if large > 6*small {
				t.Fatalf("4x input allocated %d bytes, from %d", large, small)
			}
		})
	}
}

func allocatedBytes(t *testing.T, source []byte) uint64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, d := Format(source)
	runtime.ReadMemStats(&after)
	if d != nil || len(out) == 0 {
		t.Fatalf("Format returned %d bytes and %v", len(out), d)
	}
	return after.TotalAlloc - before.TotalAlloc
}
