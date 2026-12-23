package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

// Version identifies the Chidoli release in records and stored result keys.
const Version = "v0.0.6"

// RecordHeader is the first line written by run --record and read by run --replay.
const RecordHeader = "chidoli-record " + Version + "\n"

// Recording selects the translation of section 19.5. A zero value emits
// ordinary C. Only the source hash, never a record path, enters the C.
type Recording struct {
	Hash   string
	Replay bool
}

// Arguments have already been evaluated. Each byte string flushes the
// shared buffer. All remaining words together fit even at maximum arity.
func (g *generator) traceWrapper(fn *ast.Function, names functionNames, symbol string, args []string) {
	out := &g.declarations
	t := g.program.Resolve(fn.Result)
	opening := t != (check.Type{}) && t.Kind() == check.OptionKind
	fmt.Fprintf(out, "%s {\n    chd_add(\"call %s\");\n", g.signature(fn, t, names), symbol)
	var outputs []string
	for _, p := range fn.Params {
		typ := g.program.Resolve(p.Type)
		arg := "chd_args->" + user(p.Name.Text)
		if p.Mode.Kind == "" {
			fmt.Fprintf(out, "    chd_put_%s(%s);\n", primitiveName(typ), arg)
			continue
		}
		g.traceResources = true
		if typ.Kind() == check.ResourceKind {
			fmt.Fprintf(out, "    chd_put_resource(%s, %t);\n", arg, p.Mode.Kind == "move")
			continue
		}
		ptr, count := arg, "1"
		if typ.Kind() == check.SliceKind || typ.Kind() == check.StringKind {
			ptr, count, typ = arg+".p", arg+".len", typ.Elem()
		}
		data := fmt.Sprintf("(%s, %s, %d, %t);\n", ptr, count, typ.Size(), typ.Kind() == check.FloatKind)
		fmt.Fprint(out, "    chd_put_bytes"+data)
		if p.Mode.Kind == "mut" {
			if g.Replay {
				data = fmt.Sprintf("(%s, %s, %s, %t);\n", g.cType(typ), ptr, count, typ.Kind() == check.FloatKind)
			}
			outputs = append(outputs, data)
		}
	}
	fmt.Fprintln(out, `    chd_add(" =");
    chd_part();`)
	if opening {
		g.traceResources = true
	}
	if g.Replay {
		if t != (check.Type{}) {
			if len(outputs) > 0 {
				fmt.Fprintln(out, "    chd_more = true;")
			}
			if opening {
				fmt.Fprintf(out, "    %s p = chd_opened();\n", g.cType(t.Elem()))
			} else if len(outputs) == 0 {
				fmt.Fprintf(out, "    return chd_get_%s();\n", primitiveName(t))
			} else {
				fmt.Fprintf(out, "    %s chd_result = chd_get_%s();\n", g.cType(t), primitiveName(t))
			}
			if len(outputs) > 0 {
				fmt.Fprintln(out, "    chd_more = false;")
			}
		}
		for _, data := range outputs {
			fmt.Fprint(out, "    CHD_GET_BYTES"+data)
		}
		if t == (check.Type{}) || len(outputs) > 0 {
			fmt.Fprintln(out, "    if (chd_next() != '\\n') chd_bad_call();")
		}
	} else {
		call := "chdx_" + symbol + "(" + strings.Join(args, ", ") + ")"
		if t == (check.Type{}) {
			fmt.Fprintf(out, "    %s;\n", call)
		} else if opening {
			fmt.Fprintf(out, "    %s p = %s;\n    chd_opened(p);\n", g.cType(t.Elem()), call)
		} else {
			fmt.Fprintf(out, "    %s chd_result = %s;\n    chd_put_%s(chd_result);\n", g.cType(t), call, primitiveName(t))
		}
		for _, data := range outputs {
			fmt.Fprint(out, "    chd_put_bytes"+data)
		}
		fmt.Fprintln(out, `    chd_add("\n");
    chd_part();`)
	}
	if opening {
		fmt.Fprintf(out, "    return (%s){ .tag = p != 0, .u.e1 = p };\n", g.cType(t))
	} else if t != (check.Type{}) && (!g.Replay || len(outputs) > 0) {
		fmt.Fprintln(out, "    return chd_result;")
	}
	fmt.Fprintln(out, "}")
}
