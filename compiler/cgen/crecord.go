package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

// RecordHeader is the first line written by run --record and read by run --replay.
const RecordHeader = "chidoli-record v0.0.4\n"

// Recording selects the translation of section 19.5. A zero value emits
// ordinary C. Only the source hash, never a record path, enters the C.
type Recording struct {
	Hash   string
	Replay bool
}

func (g *generator) traceWrapper(fn *ast.Function, symbol string, args []string) {
	out := &g.declarations
	fmt.Fprintf(out, "%s {\n    chd_add(\"call %s\");\n", g.signature(fn), symbol)
	for i, p := range fn.Params {
		fmt.Fprintf(out, "    chd_put_%s(%s);\n", primitiveName(g.program.Resolve(p.Type)), args[i])
	}
	fmt.Fprintln(out, `    chd_add(" =");
    chd_part();`)
	t := g.program.Resolve(fn.Result)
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
