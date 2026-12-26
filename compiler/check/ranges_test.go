package check

import (
	"fmt"
	"math/big"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestExpressionRanges(t *testing.T) {
	const declarations = `type Count = distinct i8
let global: Count = -7
let len: i64 = 3

struct Record {
    len: i64
}

fn value() -> i64 {
    return 1
}

fn main() {}

`
	const signed = "let a = select(c, -9, 7)\n"
	const negativeDivisor = "let b = select(c, -4, -2)\n"
	const positiveDivisor = "let b = select(c, 2, 4)\n"
	for _, tc := range []struct {
		name, setup, expr, low, high string
	}{
		{"literal", "", "18446744073709551615", "18446744073709551615", "18446744073709551615"},
		{"byte literal", "", "'A'", "65", "65"},
		{"escaped byte literal", "", "'\\n'", "10", "10"},
		{"byte sum", "", "'a' + 1", "98", "98"},
		{"byte counter", "for i in 'a'..'z' {\n", "i", "97", "121"},
		{"folded sign", "", "-9223372036854775808", "-9223372036854775808", "-9223372036854775808"},
		{"global distinct", "", "global", "-7", "-7"},
		{"global named len", "", "len", "3", "3"},
		{"let chain", signed + "let alias = ((a))\n", "alias", "-9", "7"},
		{"counter", signed + "for i in (a + 1)..12 {\n", "i", "-8", "11"},
		{"empty counter", "let end: u8 = 0\nfor i in 1..end {\n", "i", "0", "255"},
		{"wide counter", "let end: u64 = 9223372036854775810\nfor i in 1..end {\n", "i", "1", "9223372036854775809"},
		{"array len", "let x: [5]u8 = zeroed()\n", "x.len", "5", "5"},
		{"column array len", "let x: soa [4]Record = zeroed()\n", "x.len", "4", "4"},
		{"slice len", "", "xs.len", "0", "9223372036854775807"},
		{"column slice len", "", "cols.len", "0", "9223372036854775807"},
		{"list len", "", "items.len", "0", "9223372036854775807"},
		{"string len", "", "\"hi\".len", "0", "9223372036854775807"},
		{"pool rows len", "", "pool.rows.len", "0", "9223372036854775807"},
		{"map keys len", "", "table.keys.len", "0", "9223372036854775807"},
		{"map values len", "", "table.values.len", "0", "9223372036854775807"},
		{"struct len field", "", "record.len", "-9223372036854775808", "9223372036854775807"},
		{"add", signed, "a + 2", "-7", "9"},
		{"add cut", "let x: i8 = select(c, -10, 127)\n", "x + 1", "-9", "127"},
		{"add signed limit", "", "n + 1", "-9223372036854775807", "9223372036854775807"},
		{"add wholly below signed limit", "let x = -9223372036854775808\n", "x + -1", "-9223372036854775808", "9223372036854775807"},
		{"subtract", signed + positiveDivisor, "a - b", "-13", "5"},
		{"subtract signed limit", "", "n - 1", "-9223372036854775808", "9223372036854775806"},
		{"subtract unsigned cut", "let x: u8 = select(c, 0, 10)\n", "x - 2", "0", "8"},
		{"negate", signed, "-(a)", "-7", "9"},
		{"negate signed limit", "", "-n", "-9223372036854775807", "9223372036854775807"},
		{"negate empty cut", "let x: i8 = -128\n", "-(x)", "-128", "127"},
		{"multiply mixed", signed + "let b = select(c, -8, 5)\n", "a * b", "-56", "72"},
		{"multiply positive", signed + positiveDivisor, "a * b", "-36", "28"},
		{"multiply negative", signed + negativeDivisor, "a * b", "-28", "36"},
		{"multiply unsigned empty cut", "let x: u64 = 18446744073709551615\n", "x * x", "0", "18446744073709551615"},
		{"divide positive", signed + positiveDivisor, "a / b", "-4", "3"},
		{"divide negative", signed + negativeDivisor, "a / b", "-3", "4"},
		{"divide empty cut", "let x = -9223372036854775808\n", "x / -1", "-9223372036854775808", "9223372036854775807"},
		{"divide crosses zero", signed + "let b = select(c, -1, 1)\n", "a / b", "-9223372036854775808", "9223372036854775807"},
		{"remainder larger low", signed + negativeDivisor, "a % b", "-3", "3"},
		{"remainder larger high", signed + positiveDivisor, "a % b", "-3", "3"},
		{"remainder positive dividend", positiveDivisor, "b % 7", "0", "4"},
		{"remainder negative dividend", negativeDivisor, "b % 7", "-4", "0"},
		{"remainder min divisor", "", "n % -9223372036854775808", "-9223372036854775807", "9223372036854775807"},
		{"remainder includes zero", "let b = select(c, 0, 4)\n", "7 % b", "-9223372036854775808", "9223372036854775807"},
		{"and left", "", "7 & n", "0", "7"},
		{"and right", "", "n & 7", "0", "7"},
		{"and both", positiveDivisor, "b & 1", "0", "1"},
		{"and neither", negativeDivisor, "n & b", "-9223372036854775808", "9223372036854775807"},
		{"right shift corners", signed + "let k: u64 = select(c, 1, 2)\n", "a >> k", "-5", "3"},
		{"right shift huge", signed + "let k: u64 = 18446744073709551615\n", "a >> k", "-1", "0"},
		{"right shift unsigned", "let x: u64 = 18446744073709551615\n", "x >> 63", "1", "1"},
		{"right shift unsigned by width", "let x: u64 = 9223372036854775808\n", "x >> 64", "0", "0"},
		{"convert cut", signed, "u8(a)", "0", "7"},
		{"convert unsigned to signed", "", "i64(q)", "0", "9223372036854775807"},
		{"convert negative empty cut", "let x = -1\n", "u64(x)", "0", "18446744073709551615"},
		{"convert to distinct", "", "Count(3)", "3", "3"},
		{"convert from distinct", "", "i8(global)", "-7", "-7"},
		{"float convert", "", "i8(1.0)", "-128", "127"},
		{"select across operands", signed, "select(true, a, -10)", "-10", "7"},
		{"select literal condition", "", "select(false, -10, 7)", "-10", "7"},
		{"parameter", "", "n", "-9223372036854775808", "9223372036854775807"},
		{"match payload", "match Some(1) {\nNone {}\nSome(x) {\n", "x", "-9223372036854775808", "9223372036854775807"},
		{"var", "var x: i8 = 0\n", "x", "-128", "127"},
		{"late let", "let x: i8\nx = 0\n", "x", "-128", "127"},
		{"element", "let x: [1]i8 = [0]\n", "x[0]", "-128", "127"},
		{"call", "", "value()", "-9223372036854775808", "9223372036854775807"},
		{"left shift", "let x: i8 = 1\n", "x << 0", "-128", "127"},
		{"bitwise or", "let x: i8 = 1\n", "x | 2", "-128", "127"},
		{"bitwise xor", "let x: i8 = 1\n", "x ^ 2", "-128", "127"},
		{"bitwise not", "let x: i8 = 1\n", "~x", "-128", "127"},
		{"assert", "assert(n >= 0)\n", "n", "-9223372036854775808", "9223372036854775807"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding := "let got = "
			if tc.name == "literal" {
				binding = "let got: u64 = "
			}
			body := tc.setup + binding + tc.expr + "\n"
			body += strings.Repeat("}\n", strings.Count(tc.setup, "{\n"))
			p := parse(t, declarations+`fn ranges(c: bool, n: i64, q: u64, xs: ref []u8, cols: ref soa []Record, items: ref List[u8], pool: ref Pool[i64], table: ref Map[u8, i64], record: Record) {
`+body+"}\n")
			c, diagnostic := analyzeAll(p)
			if diagnostic != nil {
				t.Fatal(diagnostic.Format("ranges.chi"))
			}
			fn := p.Decls[len(p.Decls)-1].(*ast.Function)
			c.body = c.bodies[fn]
			stmts := fn.Body.Stmts
			switch last := stmts[len(stmts)-1].(type) {
			case *ast.For:
				stmts = last.Body.Stmts
			case *ast.Match:
				stmts = last.Arms[len(last.Arms)-1].Body.Stmts
			case *ast.Binding:
			default:
				t.Fatalf("unexpected final statement %T", last)
			}
			got := c.expressionRange(stmts[len(stmts)-1].(*ast.Binding).Value)
			format := func(n uint64) string {
				if got.typ.unsigned {
					return strconv.FormatUint(n, 10)
				}
				return strconv.FormatInt(int64(n), 10)
			}
			if got.typ == nil {
				t.Fatal("missing range")
			}
			if low, high := format(got.low), format(got.high); low != tc.low || high != tc.high {
				t.Errorf("range = [%s, %s], want [%s, %s]", low, high, tc.low, tc.high)
			}
		})
	}
}

// 30.1 and 30.2. Evaluate the arithmetic endpoints and intersect them
// with the target range in exact arithmetic, using a fixed seed.
func TestArithmeticRangesAgainstBigIntegers(t *testing.T) {
	random := rand.New(rand.NewSource(30))
	for _, name := range []string{"i8", "u8", "i64", "u64"} {
		target := typeRange(primitives[name])
		number := func(n uint64) *big.Int {
			if target.typ.unsigned {
				return new(big.Int).SetUint64(n)
			}
			return big.NewInt(int64(n))
		}
		minimum, maximum := number(target.low), number(target.high)
		endpoint := func() *big.Int {
			switch random.Intn(4) {
			case 0:
				return new(big.Int).Set(minimum)
			case 1:
				return new(big.Int).Set(maximum)
			default:
				return new(big.Int).Add(minimum, new(big.Int).SetUint64(random.Uint64()>>uint(64-target.typ.bits)))
			}
		}
		bits := func(n *big.Int) uint64 {
			if n.Sign() < 0 {
				return uint64(n.Int64())
			}
			return n.Uint64()
		}
		for range 500 {
			al, ah := endpoint(), endpoint()
			bl, bh := endpoint(), endpoint()
			if al.Cmp(ah) > 0 {
				al, ah = ah, al
			}
			if bl.Cmp(bh) > 0 {
				bl, bh = bh, bl
			}
			a := integerRange{bits(al), bits(ah), target.typ}
			for _, op := range []lexer.Kind{"+", "-", "*", "/", ">>"} {
				lowB, highB, rightType := bl, bh, target.typ
				if op == ">>" {
					lo, hi := random.Intn(80), random.Intn(80)
					lowB, highB = big.NewInt(int64(min(lo, hi))), big.NewInt(int64(max(lo, hi)))
					rightType = primitives["u32"]
				}
				b := integerRange{bits(lowB), bits(highB), rightType}
				want, fits := target, false
				if op != "/" || lowB.Sign() > 0 || highB.Sign() < 0 {
					var lower, upper *big.Int
					for _, x := range []*big.Int{al, ah} {
						for _, y := range []*big.Int{lowB, highB} {
							z := new(big.Int)
							switch op {
							case "+":
								z.Add(x, y)
							case "-":
								z.Sub(x, y)
							case "*":
								z.Mul(x, y)
							case "/":
								z.Quo(x, y)
							case ">>":
								z.Rsh(x, uint(y.Uint64()))
							}
							if lower == nil || z.Cmp(lower) < 0 {
								lower = z
							}
							if upper == nil || z.Cmp(upper) > 0 {
								upper = z
							}
						}
					}
					fits = lower.Cmp(minimum) >= 0 && upper.Cmp(maximum) <= 0
					if upper.Cmp(minimum) >= 0 && lower.Cmp(maximum) <= 0 {
						want.low, want.high = bits(lower), bits(upper)
						if lower.Cmp(minimum) < 0 {
							want.low = target.low
						}
						if upper.Cmp(maximum) > 0 {
							want.high = target.high
						}
					}
				}
				var work rangeArithmetic
				if got, gotFits := work.arithmeticRange(op, target, a, b); got != want || gotFits != fits {
					t.Fatalf("%s [%s,%s] %s [%s,%s]: got [%s,%s], fits %t, want [%s,%s], fits %t",
						name, al, ah, op, lowB, highB, number(got.low), number(got.high), gotFits, number(want.low), number(want.high), fits)
				}
			}
		}
	}
}

func TestWideRangeProducts(t *testing.T) {
	typ := typeRange(primitives["i64"])
	var work rangeArithmetic
	_, fits := work.arithmeticRange("*", typ, typ, typ)
	got := fmt.Sprintf("[%s, %s]", &work.lo, &work.hi)
	const want = "[-85070591730234615856620279821087277056, 85070591730234615865843651857942052864]"
	if fits || got != want {
		t.Errorf("uncut products = %s, fit = %t, want %s and false", got, fits, want)
	}
}
