package cgen

import (
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

// Keep the verbatim runtime fragments in sync without changing the emitted C.
func TestRuntimeTypeNames(t *testing.T) {
	primitives := map[string]bool{}
	for name, info := range builtin.Types {
		if info.Primitive {
			primitives[name] = true
		}
	}
	printable := maps.Clone(primitives)
	printable[ast.StringName] = true
	scalarEnum, _, _ := strings.Cut(cResourceBytes, "} scalar;")
	intWidths := regexp.MustCompile(`(?m)^CHD_(?:PRINT_DECL|TRACE_INT|PUT_INT|GET_INT)\(([0-9]+)\)`)
	floatWidths := regexp.MustCompile(`(?m)^CHD_GET_FLOAT\(([0-9]+),`)
	for _, tc := range []struct {
		name, source, pattern string
		want                  map[string]bool
	}{
		{"print declarations", cABIPrologue, `chd_print_(\w+)\(`, printable},
		{"print definitions", cPreamble, `(?:^CHD_PRINT_INT\(\w+, |void chd_print_)(\w+)`, printable},
		{"trace declarations", cABITrace, `^CHD_TRACE_DECL\((\w+),`, primitives},
		{"record", cTrace, `void chd_put_(\w+)\(`, primitives},
		{"replay", cReplay, `^static \w+ chd_get_(\w+)\(`, primitives},
		{"layout", scalarEnum, `CHD_HEX_(\w+)`, primitives},
		{"restore", cResourceReplay, `(?:^\s*CHD_RESTORE\(|case CHD_HEX_)(\w+)`, primitives},
	} {
		got := map[string]bool{}
		for _, m := range regexp.MustCompile("(?m)"+tc.pattern).FindAllStringSubmatch(tc.source, -1) {
			got[m[1]] = true
		}
		// The integer width macros declare both signed and unsigned helpers.
		for _, m := range intWidths.FindAllStringSubmatch(tc.source, -1) {
			got["i"+m[1]], got["u"+m[1]] = true, true
		}
		for _, m := range floatWidths.FindAllStringSubmatch(tc.source, -1) {
			got["f"+m[1]] = true
		}
		if tc.name == "print definitions" {
			delete(got, "float") // Internal formatting helper.
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s types %v, want %v", tc.name, got, tc.want)
		}
	}
}
