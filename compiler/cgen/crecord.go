package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

// Version identifies the Chidoli release in records and stored result keys.
const Version = "v0.0.5"

// RecordHeader is the first line written by run --record and read by run --replay.
const RecordHeader = "chidoli-record " + Version + "\n"

// Recording selects the translation of section 19.5. A zero value emits
// ordinary C. Only the source hash, never a record path, enters the C.
type Recording struct {
	Hash   string
	Replay bool
}

// Arguments have already been evaluated. At most one wrapper uses chd_text
// at a time, and 127 values of at most 20 bytes plus separators and a
// 255-byte symbol fit. Replay formats exactly the same prefix.
func (g *generator) traceWrapper(fn *ast.Function, symbol string, args []string) {
	out := &g.declarations
	t := g.program.Resolve(fn.Result)
	fmt.Fprintf(out, "%s {\n    chd_add(\"call %s\");\n", g.signature(fn, t, namesForFunction(fn.Name.Text, 0)), symbol)
	for i, p := range fn.Params {
		fmt.Fprintf(out, "    chd_put_%s(%s);\n", primitiveName(g.program.Resolve(p.Type)), args[i])
	}
	fmt.Fprintln(out, `    chd_add(" =");
    chd_part();`)
	if g.Replay {
		if t == (check.Type{}) {
			fmt.Fprintln(out, "    if (chd_next() != '\\n') chd_bad_call();")
		} else {
			fmt.Fprintf(out, "    return chd_get_%s();\n", primitiveName(t))
		}
	} else {
		call := "chdx_" + symbol + "(" + strings.Join(args, ", ") + ")"
		if t == (check.Type{}) {
			fmt.Fprintf(out, "    %s;\n", call)
		} else {
			fmt.Fprintf(out, "    %s chd_result = %s;\n    chd_put_%s(chd_result);\n", g.cType(t), call, primitiveName(t))
		}
		fmt.Fprintln(out, `    chd_add("\n");
    chd_part();`)
		if t != (check.Type{}) {
			fmt.Fprintln(out, "    return chd_result;")
		}
	}
	fmt.Fprintln(out, "}")
}
