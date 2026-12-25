package parser

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestNoAllocSyntaxHelp(t *testing.T) {
	for _, tc := range []struct {
		source, code, help string
	}{
		{"@noalloc fn main() {}", "E2001", "line of its own"},
		{"@noalloc ref", "E2010", "stand before the type"},
		{"@noallocs\nfn main() {}", "E1003", "without a space"},
	} {
		tokens, d := lexer.Scan([]byte(tc.source))
		if d == nil {
			_, d = Parse(tokens)
		}
		if d == nil || d.Code != tc.code || !strings.Contains(d.Help, tc.help) {
			t.Errorf("%q: got %+v, want %s with help containing %q", tc.source, d, tc.code, tc.help)
		}
	}
}
