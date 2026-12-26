package interp

import (
	"fmt"
	"math"
	"strconv"
)

func formatPrint(typ *Type, v Value) string {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64:
		return strconv.FormatInt(int64(v.u), 10)
	case TyU8, TyU16, TyU32, TyU64:
		return strconv.FormatUint(v.u, 10)
	case TyBool:
		if v.u != 0 {
			return "true"
		}
		return "false"
	case TyF32:
		return formatFloat(float64(math.Float32frombits(uint32(v.u))), 9)
	case TyF64:
		return formatFloat(math.Float64frombits(v.u), 17)
	default:
		panic(fmt.Sprintf("unexpected print type kind: %d", typ.Kind))
	}
}

func formatFloat(f float64, prec int) string {
	if math.IsNaN(f) {
		return "nan"
	}
	if math.IsInf(f, 1) {
		return "inf"
	}
	if math.IsInf(f, -1) {
		return "-inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	return strconv.FormatFloat(f, 'g', prec, 64)
}
