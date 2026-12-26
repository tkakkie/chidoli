package cgen

import (
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func lane(value, index string) string { return value + ".e[" + index + "]" }

func (g *generator) laneResult(at lexer.Position, t check.Type, expr func(string) string) string {
	// A sanitizer checks every subscript, and a loop costs its C compiler
	// most, so one initializer holds all lanes. Each expr is free of effects.
	lanes := make([]string, t.Length())
	for i := range lanes {
		lanes[i] = expr(strconv.Itoa(i))
	}
	return g.storage(at, t, "{{"+strings.Join(lanes, ", ")+"}}")
}

func (g *generator) laneOperator(op lexer.Token, t check.Type, a, b string) string {
	result := t
	switch op.Kind {
	case "==", "!=", "<", "<=", ">", ">=":
		result = check.MaskType(t.Length())
	}
	return g.laneGroups(op.Position, result, t.Mask(), string(op.Kind), a, b, "")
}

var laneFloatNames = [...]string{"chd_fx", "chd_fy"}
var laneBitNames = [...]string{"chd_ix", "chd_iy", "chd_im"}

// 28.6. Only the scratch vectors have vector alignment. All operands are
// materialized before the first load and each result is copied out before
// another operator can run. A 21.9 loop function has no source of lanes
// among plain elements (1), conversions (2), or outside reads (4).
func (g *generator) laneGroups(at lexer.Position, t check.Type, bits bool, op, a, b, mask string) string {
	result := g.storage(at, t, "")
	names, used := laneFloatNames[:], &g.laneFloats
	if bits {
		names, used = laneBitNames[:], &g.laneBits
	}
	x, y := names[0], names[1]
	dst, expr := x, op+x
	*used = max(*used, 1)
	if b != "" {
		*used = max(*used, 2)
		expr = x + " " + op + " " + y
	}
	m := laneBitNames[2]
	if mask != "" {
		g.laneBits = 3
		expr = "(" + m + " & " + x + ") | (~" + m + " & " + y + ")"
	} else if !bits && t.Mask() {
		g.laneBits = max(g.laneBits, 1)
		dst = laneBitNames[0]
	}
	for offset := int64(0); offset < t.Length(); offset += 4 {
		g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], 16);", x, a, offset)
		if b != "" {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], 16);", y, b, offset)
		}
		if mask != "" {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], 16);", m, mask, offset)
		}
		g.emit(at, "%s = %s;", dst, expr)
		g.emit(at, "__builtin_memcpy(&%s.e[%d], &%s, 16);", result, offset, dst)
	}
	return result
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
