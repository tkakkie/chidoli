package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

// Version identifies the Chidoli release in records and stored result keys.
const Version = "v0.0.7"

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
	fmt.Fprintf(out, "%s {\n    chd_literal(\"call %s\");\n", g.signature(fn, t, names, true), symbol)
	var outputs []string
	for _, p := range fn.Params {
		typ := g.program.Resolve(p.Type)
		arg := "chd_args->" + user(p.Name.Text)
		if p.Mode.Kind == "" {
			fmt.Fprintf(out, "    chd_put_%s(%s);\n", typ.PrimitiveName(), arg)
			continue
		}
		g.traceResources = true
		if typ.Kind() == check.ResourceKind {
			fmt.Fprintf(out, "    chd_put_resource(%s, %t);\n", arg, p.Mode.Kind == "move")
			continue
		}
		fmt.Fprint(out, g.traceValue(arg, typ, false))
		if p.Mode.Kind == "mut" {
			outputs = append(outputs, g.traceValue(arg, typ, g.Replay))
		}
	}
	fmt.Fprintln(out, `    chd_literal(" =");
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
				fmt.Fprintf(out, "    return chd_get_%s();\n", t.PrimitiveName())
			} else {
				fmt.Fprintf(out, "    %s chd_result = chd_get_%s();\n", g.cType(t), t.PrimitiveName())
			}
			if len(outputs) > 0 {
				fmt.Fprintln(out, "    chd_more = false;")
			}
		}
		if len(outputs) > 0 {
			fmt.Fprintln(out, `    chd_save_outputs();
    for (bool restore = false; ; restore = true) {`)
			for _, data := range outputs {
				fmt.Fprint(out, data)
			}
			fmt.Fprintln(out, `        if (chd_next() != '\n') chd_bad_call();
        if (restore) break;
        chd_rewind_outputs();
    }`)
		} else if t == (check.Type{}) {
			fmt.Fprintln(out, "    if (chd_next() != '\\n') chd_bad_call();")
		}
	} else {
		call := "chdx_" + symbol + "(" + strings.Join(args, ", ") + ")"
		if t == (check.Type{}) {
			fmt.Fprintf(out, "    %s;\n", call)
		} else if opening {
			fmt.Fprintf(out, "    %s p = %s;\n    chd_opened(p);\n", g.cType(t.Elem()), call)
		} else {
			fmt.Fprintf(out, "    %s chd_result = %s;\n    chd_put_%s(chd_result);\n", g.cType(t), call, t.PrimitiveName())
		}
		for _, data := range outputs {
			fmt.Fprint(out, data)
		}
		fmt.Fprintln(out, `    chd_literal("\n");
    chd_part();`)
	}
	if opening {
		fmt.Fprintf(out, "    return (%s){ .tag = p != 0, .u.e1 = p };\n", g.cType(t))
	} else if t != (check.Type{}) && (!g.Replay || len(outputs) > 0) {
		fmt.Fprintln(out, "    return chd_result;")
	}
	fmt.Fprintln(out, "}")
}

func (g *generator) traceValue(arg string, t check.Type, restore bool) string {
	var code strings.Builder
	visit := "chd_put_value"
	indent, pass := "    ", ""
	if restore {
		fmt.Fprintln(&code, "        if (chd_next() != ' ' || chd_next() != 'x') chd_bad_call();")
		visit, indent, pass = "chd_read_value", "        ", ", restore"
	} else {
		fmt.Fprintln(&code, `    chd_literal(" x");`)
	}
	fmt.Fprint(&code, indent)
	if t.Kind() == check.SliceKind || t.Kind() == check.StringKind {
		fmt.Fprintf(&code, "for (int64_t i = 0; i < %s.len; ++i) ", arg)
		arg, t = "&"+arg+".p[i]", t.Elem()
	}
	fmt.Fprintf(&code, "%s(%s, &%s%s);\n", visit, arg, g.traceLayout(t), pass)
	if !restore {
		fmt.Fprintln(&code, "    chd_part();")
	}
	return code.String()
}

func (g *generator) traceLayout(t check.Type) string {
	t = t.Underlying()
	if name := g.traceLayouts[t]; name != "" {
		return name
	}
	if g.traceLayouts == nil {
		g.traceLayouts = make(map[check.Type]string)
	}
	name := fmt.Sprintf("chd_value_%d", len(g.traceLayouts))
	g.traceLayouts[t] = name
	var layout string
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind MapKind HandleKind ResourceKind parameterKind LaneKind
	switch t.Kind() {
	case check.BoolKind, check.IntegerKind, check.FloatKind:
		layout = ".scalar = CHD_HEX_" + t.PrimitiveName()
	case check.ArrayKind:
		layout = fmt.Sprintf(".count = %d, .element = &%s", t.Length(), g.traceLayout(t.Elem()))
	case check.StructKind:
		var fields strings.Builder
		count := g.program.FieldCount(t)
		for i := range count {
			_, ft := g.program.Field(t, i)
			fmt.Fprintf(&fields, "{%d, &%s},\n", g.program.FieldOffset(t, i), g.traceLayout(ft))
		}
		layout = fmt.Sprintf(".count = %d, .fields = (const chd_value_field[]){\n%s}", count, &fields)
	default:
		panic("unexpected recorded type")
	}
	fmt.Fprintf(&g.traceTypes, "static const chd_value_layout %s = { .size = %d, %s };\n", name, t.Size(), layout)
	return name
}
