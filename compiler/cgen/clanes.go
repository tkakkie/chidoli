package cgen

import (
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func lane(value, index string) string { return value + ".e[" + index + "]" }

func (g *generator) laneResult(at lexer.Position, t check.Type, expr func(string) string) string {
	result, i := g.storage(at, t, ""), g.temp()
	g.emit(at, "for (int %s = 0; %s < %d; ++%s) %s = %s;",
		i, i, t.Length(), i, lane(result, i), expr(i))
	return result
}

func (g *generator) laneOperator(op lexer.Token, t check.Type, a, b string) string {
	result := t
	comparison := false
	switch op.Kind {
	case "==", "!=", "<", "<=", ">", ">=":
		result = check.MaskType(t.Length())
		comparison = true
	}
	return g.laneResult(op.Position, result, func(i string) string {
		if b == "" {
			return string(op.Kind) + lane(a, i)
		}
		expr := lane(a, i) + " " + string(op.Kind) + " " + lane(b, i)
		if comparison {
			return "-(int32_t)(" + expr + ")"
		}
		return expr
	})
}

func (g *generator) laneTransfer(at lexer.Position, b builtin.Function, unsigned bool, t check.Type, args []string) string {
	xs, i := args[0], args[1]
	negative := ""
	if !unsigned {
		negative = i + " < 0 || "
	}
	g.emit(at, "if (%s(uint64_t)%s.len < %d || (uint64_t)%s > (uint64_t)%s.len - %d) chd_stop(\"R0201\", %d, %d, chd_oob);",
		negative, xs, b.Lanes, i, xs, b.Lanes, g.stopLine(at), at.Column)
	data := xs + ".p + (uint64_t)" + i
	if b.Op == builtin.LaneStore {
		g.emit(at, "__builtin_memcpy(%s, %s.e, sizeof(%s.e));", data, args[2], args[2])
		return ""
	}
	result := g.storage(at, t, "")
	g.emit(at, "__builtin_memcpy(%s.e, %s, sizeof(%s.e));", result, data, result)
	return result
}

func (g *generator) maskReduce(at lexer.Position, t check.Type, width int64, op, mask string) string {
	initial := "0"
	if op == "&" {
		initial = "true"
	}
	result, i := g.storage(at, t, initial), g.temp()
	g.emit(at, "for (int %s = 0; %s < %d; ++%s) %s %s= (%s != 0);",
		i, i, width, i, result, op, lane(mask, i))
	return result
}

func (g *generator) laneLiteral(t check.Type, v check.Constant, i int) string {
	elem := v.Repeated()
	if elem == (check.Constant{}) {
		elem = v.Element(i)
	}
	if t.Mask() {
		if elem.Bool() {
			return "-1"
		}
		return "0"
	}
	return g.formatScalarConstant(t.Elem(), elem)
}
