package tests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Tests of rule 15.8. Every expectation is derived from the specification, the
// records of 18.2 included, so that TestInterpReplay runs without a compiler.
// TestCompilerRecord checks that the compiler writes exactly these records, and
// TestCompilerReplay replays the same ones.

// replayCall is one call in a run of a replayProgram.
type replayCall struct {
	line   string // the line of the record (18.2)
	place  string // where a stop at this call is reported (11.2), line:column
	before string // what the program has printed when the call is made, after its arguments
}

// replayProgram is a program with the run that it has under the virtual clock.
type replayProgram struct {
	name, source string
	calls        []replayCall
	stdout       string
	stop         string // how the run ends: "R0102 11:22", or empty if main returns
	mainPlace    string // the name main in its declaration (11.2)
	replayOnly   bool   // the program declares functions that do not exist
	link         string // a C file in testdata that the run gives with --link (15.8)
	cases        []replayCase
}

// replayCase is a replay of a program with a changed record.
type replayCase struct {
	name, body string // body is the record without its first two lines
	stdout     string
	stop       string
}

// body gives the lines first to last-1 of the record.
func (p *replayProgram) body(first, last int) string {
	var b strings.Builder
	for _, c := range p.calls[first:last] {
		b.WriteString(c.line + "\n")
	}
	return b.String()
}

func (p *replayProgram) whole() string { return p.body(0, len(p.calls)) }

func (p *replayProgram) add(name, body, stdout, stop string) {
	p.cases = append(p.cases, replayCase{name, body, stdout, stop})
}

// stopsAt adds a record with which the program stops at call i.
func (p *replayProgram) stopsAt(i int, name, body string) {
	c := p.calls[i]
	p.add(fmt.Sprintf("call_%d/%s", i, name), body, c.before, "R0601 "+c.place)
}

// changed adds records with another line in place of line i, which call i refuses.
func (p *replayProgram) changed(i int, lines ...string) {
	for _, line := range lines {
		p.stopsAt(i, line, p.body(0, i)+line+"\n"+p.body(i+1, len(p.calls)))
	}
}

// addCommonCases adds the cases that every program has: no line left at each
// call, a line that is incomplete, and lines left at the end.
func (p *replayProgram) addCommonCases() {
	p.add("unchanged", p.whole(), p.stdout, p.stop)
	for i, c := range p.calls {
		p.stopsAt(i, "no_line", p.body(0, i))
		p.stopsAt(i, "incomplete_line", p.body(0, i)+c.line)
	}
	// Lines that are left stop the program where main returns, but do not
	// replace another stop.
	end := p.stop
	if end == "" {
		end = "R0602 " + p.mainPlace
	}
	p.add("left/clock", p.whole()+"clock 0\n", p.stdout, end)
	p.add("left/call", p.whole()+"call abs -3 = 3\n", p.stdout, end)
	p.add("left/two_lines", p.whole()+"clock 0\nclock 0\n", p.stdout, end)
	p.add("left/incomplete", p.whole()+"clock 0", p.stdout, end)
	p.add("left/incomplete_and_unchecked", p.whole()+"call abs -03 +", p.stdout, end)
}

// fitProgram calls functions with and without a result and with one and two arguments.
func fitProgram() *replayProgram {
	p := &replayProgram{
		name: "fit",
		source: `extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

extern "srand" fn seed(x: u32)

extern "ldexp" fn scale(x: f64, power: i32) -> f64

fn main() {
    print(absolute(-3))
    print(clock_ns())
    seed(7)
    print(scale(1.5, 4))
    print(root(2.25))
    print("end")
}
`,
		calls: []replayCall{
			{"call abs -3 = 3", "10:11", ""},
			{"clock 0", "11:11", "3\n"},
			{"call srand 7 =", "12:5", "3\n0\n"},
			{"call ldexp 0x3ff8000000000000 4 = 0x4038000000000000", "13:11", "3\n0\n"},
			{"call sqrt 0x4002000000000000 = 0x3ff8000000000000", "14:11", "3\n0\n24\n"},
		},
		stdout:    "3\n0\n24\n1.5\nend\n",
		mainPlace: "9:4",
	}
	p.addCommonCases()

	p.changed(0,
		"clock 3",           // another kind of line
		"call labs -3 = 3",  // another name
		"call ab -3 = 3",    // a start of the name
		"call main -3 = 3",  // passes the check of 18.4
		"call abs -4 = 3",   // another argument
		"call abs 3 = 3",    //
		"call abs true = 3", //
		"call abs 4294967293 = 3",
		"call abs = 3", // another number of arguments
		"call abs -3 -3 = 3",
		"call abs -3 = true", // a result of another type
		"call abs -3 = 0x00000003",
		"call abs -3 = 0x0000000000000003",
		"call abs -3 = nan",
		"call abs -3 = 2147483648",
		"call abs -3 = -2147483649",
		"call abs -3 =", // no result
		"call "+strings.Repeat("a", 255)+" -3 = 3",
	)
	p.changed(1,
		"call clock = 0",
		"call clock_ns = 0",
		"call abs -3 = 3",
		"clock true", // passes the check of 18.4
		"clock nan",
		"clock 0x0000000000000000",
		"clock 9223372036854775808",
		"clock 18446744073709551615",
	)
	p.changed(2,
		"clock 1000",
		"call srandom 7 =",
		"call srand 8 =",
		"call srand =",
		"call srand 7 7 =",
		"call srand 7 = 7", // a result that is not wanted
		"call srand 7 = 0x00000000",
	)
	p.changed(3,
		"call ldexp 4 0x3ff8000000000000 = 0x4038000000000000",
		"call ldexp 0x3ff8000000000001 4 = 0x4038000000000000",
		"call ldexp 0xbff8000000000000 4 = 0x4038000000000000",
		"call ldexp 0x3fc00000 4 = 0x4038000000000000",
		"call ldexp nan 4 = 0x4038000000000000",
		"call ldexp 0x3ff8000000000000 5 = 0x4038000000000000",
		"call ldexp 0x3ff8000000000000 = 0x4038000000000000",
		"call ldexp 0x3ff8000000000000 4 4 = 0x4038000000000000",
		"call ldexp 0x3ff8000000000000 4 = 0x41c00000",
		"call ldexp 0x3ff8000000000000 4 = 24",
		"call ldexp 0x3ff8000000000000 4 = false",
		"call ldexp 0x3ff8000000000000 4 =",
	)
	p.stopsAt(0, "line_left_out", p.body(1, 5))
	p.stopsAt(1, "line_twice", p.body(0, 1)+p.whole())
	p.stopsAt(0, "incomplete_at_equals", "call abs -3 =")
	p.stopsAt(0, "incomplete_start", "call ab")
	p.stopsAt(2, "incomplete_and_unchecked", p.body(0, 2)+"no line\tof a record")

	// The results of the record are given, not those of the functions.
	p.add("other_results",
		"call abs -3 = -2147483648\nclock 9223372036854775807\ncall srand 7 =\n"+
			"call ldexp 0x3ff8000000000000 4 = nan\ncall sqrt 0x4002000000000000 = 0x8000000000000000\n",
		"-2147483648\n9223372036854775807\nnan\n-0\nend\n", "")
	p.add("least_clock", p.body(0, 1)+"clock -9223372036854775808\n"+p.body(2, 5),
		"3\n-9223372036854775808\n24\n1.5\nend\n", "")
	return p
}

// stopProgram stops by itself, in an argument. Its arguments print, so a test
// sees that they are evaluated before the next line of the record is taken.
func stopProgram() *replayProgram {
	p := &replayProgram{
		name: "stop",
		source: `extern "abs" fn absolute(x: i32) -> i32

fn noted(x: i32) -> i32 {
    print(x)
    return x
}

fn main() {
    print(absolute(noted(-2)))
    let left = 2 - absolute(noted(-1)) * 2
    print(absolute(8 / left))
    print(clock_ns())
}
`,
		calls: []replayCall{
			{"call abs -2 = 2", "9:11", "-2\n"},
			{"call abs -1 = 1", "10:20", "-2\n2\n-1\n"},
		},
		stdout:    "-2\n2\n-1\n",
		stop:      "R0102 11:22",
		mainPlace: "8:4",
	}
	p.addCommonCases()
	p.changed(0, "call abs 2 = 2")
	p.changed(1, "clock 0")
	p.add("other_result_goes_on", "call abs -2 = 5\ncall abs -1 = 0\n", "-2\n5\n-1\n", "R0601 11:11")
	p.add("other_result_to_the_end", "call abs -2 = 2\ncall abs -1 = 0\ncall abs 4 = 4\nclock 6\n", "-2\n2\n-1\n4\n6\n", "")
	return p
}

// deferProgram calls functions while main returns.
func deferProgram() *replayProgram {
	p := &replayProgram{
		name: "defer",
		source: `extern "srand" fn seed(x: u32)

fn main() {
    defer seed(2)
    defer seed(1)
    print(clock_ns())
}
`,
		calls: []replayCall{
			{"clock 0", "6:11", ""},
			{"call srand 1 =", "5:11", "0\n"},
			{"call srand 2 =", "4:11", "0\n"},
		},
		stdout:    "0\n",
		mainPlace: "3:4",
	}
	p.addCommonCases()
	p.stopsAt(1, "other_order", "clock 0\ncall srand 2 =\ncall srand 1 =\n")
	return p
}

// floatProgram passes and returns NaN and both zeros.
func floatProgram() *replayProgram {
	p := &replayProgram{
		name: "float",
		source: `extern "copysign" fn with_sign(x: f64, y: f64) -> f64

extern "copysignf" fn with_sign_small(x: f32, y: f32) -> f32

fn main() {
    let zero = 0.0
    let small: f32 = 0.0
    print(with_sign(zero / zero, -1.0))
    print(with_sign(-(zero / zero), 1.0))
    print(with_sign(zero, -zero))
    print(with_sign_small(small / small, 1.0))
    print(with_sign_small(-small, small))
}
`,
		calls: []replayCall{
			{"call copysign nan 0xbff0000000000000 = nan", "8:11", ""},
			{"call copysign nan 0x3ff0000000000000 = nan", "9:11", "nan\n"},
			{"call copysign 0x0000000000000000 0x8000000000000000 = 0x8000000000000000", "10:11", "nan\nnan\n"},
			{"call copysignf nan 0x3f800000 = nan", "11:11", "nan\nnan\n-0\n"},
			{"call copysignf 0x80000000 0x00000000 = 0x00000000", "12:11", "nan\nnan\n-0\nnan\n"},
		},
		stdout:    "nan\nnan\n-0\nnan\n0\n",
		mainPlace: "5:4",
	}
	p.addCommonCases()
	p.changed(0, "call copysign 0x7ff0000000000000 0xbff0000000000000 = nan")
	p.changed(2,
		"call copysign 0x8000000000000000 0x8000000000000000 = 0x8000000000000000",
		"call copysign 0x0000000000000000 0x0000000000000000 = 0x8000000000000000",
	)
	p.changed(3, "call copysignf nan 0x3f800000 = 0x7ff0000000000000")
	p.changed(4,
		"call copysignf 0x00000000 0x00000000 = 0x00000000",
		"call copysignf 0x80000000 0x80000000 = 0x00000000",
		"call copysignf 0x8000000000000000 0x0000000000000000 = 0x00000000",
	)
	return p
}

// exitProgram ends in a function that does not return, so its record ends with
// an incomplete line (18.3) and a replay stops there.
func exitProgram() *replayProgram {
	p := &replayProgram{
		name: "exit",
		source: `extern "_exit" fn leave(code: i32)

extern "abs" fn absolute(x: i32) -> i32

fn main() {
    defer print(5)
    print(absolute(-3))
    leave(7)
    print(4)
}
`,
		calls: []replayCall{
			{"call abs -3 = 3", "7:11", ""},
			{"call _exit 7 =", "8:5", "3\n"},
		},
	}
	p.stopsAt(1, "as_recorded", "call abs -3 = 3\ncall _exit 7 =")
	p.add("line_completed", p.whole(), "3\n4\n5\n", "")
	return p
}

// flipProgram passes the limits of every integer type and of bool to functions of
// testdata/replay_flip.c, which give them back at the other end of the range: no
// single function of the C library takes and gives them with exactly the types of
// 10.9 on all platforms of 1.3, so 15.8 lets the tests use a C file of their own.
// The compiler makes the record (TestCompilerRecord), and both implementations
// replay it. Each limit of f32 and f64, NaN and negative zero included, is passed
// and returned by copysign and copysignf in the tests of tests/v0.1.0/18/.
func flipProgram() *replayProgram {
	rows := []struct {
		typ   string
		args  []string // the arguments, each an argument and the result of another
		other []string // a neighboring argument for each, which the call refuses
		top   string   // the first argument with only its highest bit changed, refused too
	}{
		{"i8", []string{"-128", "127", "-1"}, []string{"-127", "126", "0"}, "0"},
		{"i16", []string{"-32768", "32767", "-1"}, []string{"-32767", "32766", "0"}, "0"},
		{"i32", []string{"-2147483648", "2147483647", "-1"}, []string{"-2147483647", "2147483646", "0"}, "0"},
		{"i64", []string{"-9223372036854775808", "9223372036854775807", "-1"},
			[]string{"-9223372036854775807", "9223372036854775806", "0"}, "0"},
		{"u8", []string{"0", "255", "1"}, []string{"1", "254", "0"}, "128"},
		{"u16", []string{"0", "65535", "1"}, []string{"1", "65534", "0"}, "32768"},
		{"u32", []string{"0", "4294967295", "1"}, []string{"1", "4294967294", "0"}, "2147483648"},
		{"u64", []string{"0", "18446744073709551615", "1"}, []string{"1", "18446744073709551614", "0"}, "9223372036854775808"},
		{"bool", []string{"true", "false"}, []string{"false", "true"}, ""},
	}
	flip := func(typ, arg string) string {
		switch {
		case typ == "bool":
			return strconv.FormatBool(arg != "true")
		case typ[0] == 'i':
			n, _ := strconv.ParseInt(arg, 10, 64)
			return strconv.FormatInt(-1-n, 10)
		}
		bits, _ := strconv.Atoi(typ[1:])
		n, _ := strconv.ParseUint(arg, 10, 64)
		return strconv.FormatUint(^uint64(0)>>(64-bits)-n, 10)
	}

	p := &replayProgram{name: "flip", link: "replay_flip.c"}
	var src, out strings.Builder
	lineNo := 1
	for _, row := range rows {
		fmt.Fprintf(&src, "extern \"test_flip_%s\" fn flip_%s(x: %s) -> %s\n\n", row.typ, row.typ, row.typ, row.typ)
		lineNo += 2
	}
	src.WriteString("fn main() {\n")
	p.mainPlace = fmt.Sprintf("%d:4", lineNo)
	type change struct {
		call int
		line string
	}
	var changes []change
	for _, row := range rows {
		for j, arg := range row.args {
			lineNo++
			result := flip(row.typ, arg)
			fmt.Fprintf(&src, "    print(flip_%s(%s))\n", row.typ, arg)
			p.calls = append(p.calls, replayCall{
				line:   fmt.Sprintf("call test_flip_%s %s = %s", row.typ, arg, result),
				place:  fmt.Sprintf("%d:11", lineNo),
				before: out.String(),
			})
			changes = append(changes, change{len(p.calls) - 1,
				fmt.Sprintf("call test_flip_%s %s = %s", row.typ, row.other[j], result)})
			if j == 0 && row.top != "" {
				// Only the highest bit differs, so a replay that compares fewer
				// bits than the type has does not refuse it (18.4).
				changes = append(changes, change{len(p.calls) - 1,
					fmt.Sprintf("call test_flip_%s %s = %s", row.typ, row.top, result)})
			}
			out.WriteString(result + "\n")
		}
	}
	src.WriteString("}\n")
	p.source = src.String()
	p.stdout = out.String()
	p.addCommonCases()
	for _, c := range changes {
		p.changed(c.call, c.line)
	}
	return p
}

// limitProgram declares functions that do not exist, which a replay does not look
// for (10.9), to give and take the limits of every type in records written by hand,
// and to change the results into ones that do not fit (18.4). flipProgram has the
// same values of the integer types and bool in a record that the compiler makes.
func limitProgram() *replayProgram {
	rows := []struct{ typ, arg, argText, result, printed string }{
		{"i8", "-128", "-128", "127", "127"},
		{"i8", "127", "127", "-128", "-128"},
		{"i8", "-1", "-1", "0", "0"},
		{"i16", "-32768", "-32768", "32767", "32767"},
		{"i16", "32767", "32767", "-32768", "-32768"},
		{"i16", "-1", "-1", "0", "0"},
		{"i32", "-2147483648", "-2147483648", "2147483647", "2147483647"},
		{"i32", "2147483647", "2147483647", "-2147483648", "-2147483648"},
		{"i32", "-1", "-1", "0", "0"},
		{"i64", "-9223372036854775808", "-9223372036854775808", "9223372036854775807", "9223372036854775807"},
		{"i64", "9223372036854775807", "9223372036854775807", "-9223372036854775808", "-9223372036854775808"},
		{"i64", "-1", "-1", "0", "0"},
		{"u8", "0", "0", "255", "255"},
		{"u8", "255", "255", "0", "0"},
		{"u16", "0", "0", "65535", "65535"},
		{"u16", "65535", "65535", "0", "0"},
		{"u32", "0", "0", "4294967295", "4294967295"},
		{"u32", "4294967295", "4294967295", "0", "0"},
		{"u64", "0", "0", "18446744073709551615", "18446744073709551615"},
		{"u64", "18446744073709551615", "18446744073709551615", "9223372036854775808", "9223372036854775808"},
		{"u64", "1", "1", "0", "0"},
		{"bool", "true", "true", "false", "false"},
		{"bool", "false", "false", "true", "true"},
		{"f32", "0.0", "0x00000000", "0x7f7fffff", "3.40282347e+38"},
		{"f32", "-0.0", "0x80000000", "0x00000001", "1.40129846e-45"},
		{"f32", "0.1", "0x3dcccccd", "0x80000000", "-0"},
		{"f32", "-1.5", "0xbfc00000", "0xff800000", "-inf"},
		{"f32", "1.0", "0x3f800000", "nan", "nan"},
		{"f32", "2.0", "0x40000000", "0x00000000", "0"},
		{"f64", "0.0", "0x0000000000000000", "0x7fefffffffffffff", "1.7976931348623157e+308"},
		{"f64", "-0.0", "0x8000000000000000", "0x0000000000000001", "4.9406564584124654e-324"},
		{"f64", "0.1", "0x3fb999999999999a", "0x8000000000000000", "-0"},
		{"f64", "-1.5", "0xbff8000000000000", "0xfff0000000000000", "-inf"},
		{"f64", "1.0", "0x3ff0000000000000", "nan", "nan"},
		{"f64", "2.0", "0x4000000000000000", "0x0000000000000000", "0"},
	}
	// Results of the type that do not fit, the nearest ones for integers.
	misfits := map[string][]string{
		"i8":   {"-129", "128", "true"},
		"i16":  {"-32769", "32768"},
		"i32":  {"-2147483649", "2147483648"},
		"i64":  {"9223372036854775808"},
		"u8":   {"-1", "256"},
		"u16":  {"-1", "65536"},
		"u32":  {"-1", "4294967296"},
		"u64":  {"-1", "0x0000000000000000"},
		"bool": {"1", "0", "nan"},
		"f32":  {"0x3ff0000000000000", "0"},
		"f64":  {"0x3f800000", "0"},
	}

	p := &replayProgram{name: "limits", replayOnly: true}
	longName := "_" + strings.Repeat("x", 254)
	const parameters = 127
	var src, body strings.Builder
	lineNo := 1
	last := ""
	for _, row := range rows {
		if row.typ != last {
			fmt.Fprintf(&src, "extern \"no_such_%s\" fn give_%s(x: %s) -> %s\n\n", row.typ, row.typ, row.typ, row.typ)
			lineNo += 2
			last = row.typ
		}
	}
	// The longest line that fits a call: name, number of arguments and values (4.8, 12.6, 18.2).
	fmt.Fprintf(&src, "extern \"%s\" fn take(", longName)
	for i := range parameters {
		if i > 0 {
			src.WriteString(", ")
		}
		fmt.Fprintf(&src, "x%d: u64", i)
	}
	src.WriteString(") -> i64\n\nfn main() {\n")
	lineNo += 2
	p.mainPlace = fmt.Sprintf("%d:4", lineNo)
	for _, row := range rows {
		lineNo++
		fmt.Fprintf(&src, "    print(give_%s(%s))\n", row.typ, row.arg)
		p.calls = append(p.calls, replayCall{
			line:   fmt.Sprintf("call no_such_%s %s = %s", row.typ, row.argText, row.result),
			place:  fmt.Sprintf("%d:11", lineNo),
			before: body.String(),
		})
		body.WriteString(row.printed + "\n")
	}
	lineNo++
	const greatest = "18446744073709551615"
	fmt.Fprintf(&src, "    print(take(%s%s))\n}\n", strings.Repeat(greatest+", ", parameters-1), greatest)
	p.calls = append(p.calls, replayCall{
		line:   "call " + longName + strings.Repeat(" "+greatest, parameters) + " = -9223372036854775808",
		place:  fmt.Sprintf("%d:11", lineNo),
		before: body.String(),
	})
	p.source = src.String()
	p.stdout = body.String() + "-9223372036854775808\n"

	p.add("unchanged", p.whole(), p.stdout, "")
	for i, row := range rows {
		if i > 0 && rows[i-1].typ == row.typ {
			continue
		}
		for _, result := range misfits[row.typ] {
			p.changed(i, fmt.Sprintf("call no_such_%s %s = %s", row.typ, row.argText, result))
		}
	}
	// A wrong last argument of the longest line, and one too many.
	n := len(p.calls) - 1
	start := "call " + longName + strings.Repeat(" "+greatest, parameters-1)
	p.stopsAt(n, "last_argument", p.body(0, n)+start+" 1844674407370955161 = 0\n")
	p.stopsAt(n, "one_argument_more", p.body(0, n)+start+" "+greatest+" "+greatest+" = 0\n")
	return p
}

func replayPrograms() []*replayProgram {
	return []*replayProgram{fitProgram(), stopProgram(), deferProgram(), floatProgram(), exitProgram(), flipProgram(), limitProgram()}
}

// replayHeader turns an expectation into the form that the runner compares with.
func replayHeader(stdout, stop string) (testHeader, error) {
	if stop == "" {
		return testHeader{kind: expectRun, stdout: stdout}, nil
	}
	hdr := testHeader{kind: expectStop, stdout: stdout}
	if _, err := fmt.Sscanf(stop, "%5s %d:%d", &hdr.code, &hdr.line, &hdr.column); err != nil {
		return hdr, fmt.Errorf("bad expectation %q: %w", stop, err)
	}
	return hdr, nil
}

// checkReplay replays a record with p and compares exit code, standard output,
// stop code and place.
func (r testRunner) checkReplay(p replayer, dir, source, record, stdout, stop string) error {
	hdr, err := replayHeader(stdout, stop)
	if err != nil {
		return err
	}
	if err := writeReplayFiles(dir, source, record); err != nil {
		return err
	}
	return r.checkRuntime(r.replay(p, dir, "a.chi", "a.rec"), "a.chi", hdr)
}

func writeReplayFiles(dir, source, record string) error {
	if err := os.WriteFile(filepath.Join(dir, "a.chi"), []byte(source), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "a.rec"), []byte(record), 0o644)
}

// replaySuite is what the tests of one implementation share. Failures of a
// compiler whose list has no test of section 18 yet only skip.
type replaySuite struct {
	runner        testRunner
	impl          replayer
	listed        bool
	recordVersion string
}

// compilerRecordVersion returns the record version (18.2) that the compiler
// implements: the newest version in suiteVersions that has a test of its 18/
// section listed in required, or the newest version if none is listed.
func compilerRecordVersion(allTests []string, required map[string]bool) string {
	for i := len(suiteVersions) - 1; i >= 0; i-- {
		v := suiteVersions[i]
		if anySectionTestListed(allTests, required, []string{v}, "18") {
			return v
		}
	}
	return currentVersion()
}

// compilerVersion is compilerRecordVersion for tests that read no list themselves.
func compilerVersion(t *testing.T) string {
	t.Helper()
	const listFile = "../compiler/conformance.txt"
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	return compilerRecordVersion(allTests, required)
}

func (s replaySuite) check(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if !s.listed {
		t.Skip(err.Error())
	}
	t.Fatal(err)
}

// setupCompilerReplay skips the test if the compiler is not there, or if it lists
// no test of section 18 and CHIDOLI_ALL=1 is not set.
func setupCompilerReplay(t *testing.T) replaySuite {
	t.Helper()
	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	sanitize, err := parseSanitizeEnv()
	if err != nil {
		t.Fatal(err)
	}
	requireImplDir(t, "compiler", cmdDir)
	if sanitize == sanitizeAddress {
		t.Skip("CHIDOLI_SANITIZE=address compiles the C of build, which has no --record and no --replay")
	}
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatal(err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	listed := anySectionTestListed(allTests, required, suiteVersions, "18")
	if !listed && !runAll {
		t.Skipf("no test of a 18/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}
	runner := testRunner{kind: implCompiler, bin: buildImpl(t, cmdDir, "chidoli"), timeout: processTimeout, sanitize: sanitize}
	recVer := compilerRecordVersion(allTests, required)
	return replaySuite{
		runner:        runner,
		impl:          runner.replayersFor(recVer)[0],
		listed:        listed,
		recordVersion: recVer,
	}
}

func TestInterpReplay(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "interpreter", kind: implInterp,
		cmdDir: "../interp/cmd/interp", binName: "interp",
	})
	interpRecords := buildInterpRecords(t)
	for _, v := range suiteVersions {
		v := v
		t.Run(v, func(t *testing.T) {
			t.Parallel()
			impl := testRunner{interp: runner.bin, interpRecords: interpRecords}.replayersFor(v)[1]
			runReplaySuite(t, replaySuite{
				runner:        runner,
				impl:          impl,
				listed:        true,
				recordVersion: v,
			})
		})
	}
}

func TestCompilerReplay(t *testing.T) {
	runReplaySuite(t, setupCompilerReplay(t))
}

func runReplaySuite(t *testing.T, s replaySuite) {
	for _, p := range replayPrograms() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			head := recordHeadFor(s.recordVersion, []byte(p.source))
			for i, tc := range p.cases {
				name := tc.name
				if len(name) > 100 {
					name = name[:100]
				}
				t.Run(name, func(t *testing.T) {
					// The first case is not parallel, so that the compiler can
					// use its stored result (12.9) for the others.
					if i > 0 {
						t.Parallel()
					}
					s.check(t, s.runner.checkReplay(s.impl, t.TempDir(), p.source, head+tc.body, tc.stdout, tc.stop))
				})
			}
		})
	}
	t.Run("other_hash", func(t *testing.T) {
		t.Parallel()
		checkOtherHash(t, s)
	})
	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		checkRefusedRecords(t, s)
	})
}

// checkOtherHash replays records of another program (18.4): the hash alone is no
// error, and the message of R0601 and R0602 says that the program is another one,
// so it is not the message that the right hash gives.
func checkOtherHash(t *testing.T, s replaySuite) {
	p := fitProgram()
	right := recordHeadFor(s.recordVersion, []byte(p.source))
	other := recordHeadFor(s.recordVersion, []byte(p.source+"\n"))
	s.check(t, s.runner.checkReplay(s.impl, t.TempDir(), p.source, other+p.whole(), p.stdout, ""))
	for _, tc := range []struct{ body, stdout, stop string }{
		{p.body(0, 1), p.calls[1].before, "R0601 " + p.calls[1].place},
		{p.whole() + "clock 0\n", p.stdout, "R0602 " + p.mainPlace},
	} {
		hdr, err := replayHeader(tc.stdout, tc.stop)
		if err != nil {
			t.Fatal(err)
		}
		var messages []string
		for _, head := range []string{right, other} {
			dir := t.TempDir()
			s.check(t, writeReplayFiles(dir, p.source, head+tc.body))
			res := s.runner.replay(s.impl, dir, "a.chi", "a.rec")
			s.check(t, s.runner.checkRuntime(res, "a.chi", hdr))
			messages = append(messages, res.stderr)
		}
		s.check(t, checkHashMismatchMessage(messages[0], messages[1]))
	}
}

// saysUnchanged matches a message that says the opposite of 18.4.
var saysUnchanged = regexp.MustCompile(`unchanged|(\bnot|\bno|\bnever|n't)( been)? (differ|chang|modif|edit)`)

// checkHashMismatchMessage verifies that diffStderr differs from sameStderr and
// expresses the meaning of 18.4: that the program differs from the recorded one.
// 18.4 leaves the wording free, so this looks for words and cannot judge every
// sentence.
func checkHashMismatchMessage(sameStderr, diffStderr string) error {
	if sameStderr == diffStderr {
		return fmt.Errorf("the message does not say that the program is another one (18.4): %q", diffStderr)
	}
	// Find the part of diffStderr that differs from sameStderr, backing up to a
	// word boundary so words at the start of the change stay intact.
	i := 0
	for i < len(sameStderr) && i < len(diffStderr) && sameStderr[i] == diffStderr[i] {
		i++
	}
	for i > 0 && isIdentPart(diffStderr[i-1]) {
		i--
	}
	low := strings.ToLower(diffStderr[i:])
	hasSubject := false
	for _, w := range []string{"program", "executable", "hash", "source"} {
		if strings.Contains(low, w) {
			hasSubject = true
			break
		}
	}
	hasDiff := false
	for _, w := range []string{"differ", "mismatch", "chang", "modif", "edit", "other", "another", "wrong", "stale", "doesn't", "isn't", "wasn't"} {
		if strings.Contains(low, w) {
			hasDiff = true
			break
		}
	}
	if !hasDiff {
		for _, w := range []string{"not", "no"} {
			if containsWord([]byte(low), w) {
				hasDiff = true
				break
			}
		}
	}
	if !hasSubject || !hasDiff || saysUnchanged.MatchString(low) {
		return fmt.Errorf("the message does not say that the program differs from the recorded one (18.4): %q", diffStderr)
	}
	return nil
}

// refusedRecords gives records that 18.4 refuses before the program starts. A
// wrong line comes after all that the program takes, so an implementation that
// does not check the record first prints something.
func refusedRecords(version string, p *replayProgram) map[string]string {
	head := recordHeadFor(version, []byte(p.source))
	start := "chidoli-record " + version + "\n"
	hash := strings.TrimSuffix(strings.TrimPrefix(head, start+"program "), "\n")
	body := p.whole()
	refused := map[string]string{
		"empty":                 "",
		"first_line_only":       start,
		"no_first_line":         "program " + hash + "\n" + body,
		"no_second_line":        start + body,
		"second_incomplete":     strings.TrimSuffix(head, "\n"),
		"first_twice":           start + head + body,
		"second_twice":          head + "program " + hash + "\n" + body,
		"version_before":        strings.Replace(head, version, versionBefore(version), 1) + body,
		"version_later":         strings.Replace(head, version, laterVersionDir, 1) + body,
		"version_longer":        strings.Replace(head, version, version+"0", 1) + body,
		"first_line_space":      strings.TrimSuffix(start, "\n") + " \nprogram " + hash + "\n" + body,
		"byte_order_mark":       "\xef\xbb\xbf" + head + body,
		"carriage_returns":      strings.ReplaceAll(head+body, "\n", "\r\n"),
		"blank_first_line":      "\n" + head + body,
		"hash_short":            start + "program " + hash[1:] + "\n" + body,
		"hash_long":             start + "program " + hash + "0\n" + body,
		"hash_upper_case":       start + "program " + strings.Repeat("A", 64) + "\n" + body,
		"hash_no_digit":         start + "program " + hash[1:] + "g\n" + body,
		"hash_missing":          start + "program \n" + body,
		"hash_two_spaces":       start + "program  " + hash + "\n" + body,
		"wrong_line_is_first":   head + "other\n" + body,
		"wrong_line_is_between": head + p.body(0, 2) + "\n" + p.body(2, len(p.calls)),
	}
	lines := []string{
		"", " ", "clock", "clock ", "clock 0 0", "clock  0", " clock 0", "clock 0 ", "clock\t0", "clock 0\r", "Clock 0", "clocks 0", "clock =", "clock = 0",
		"call", "call =", "call abs", "call abs -3", "call abs -3 3", "call abs -3 = = 3", "call abs -3 = 3 =",
		"call abs -3 = ", "call abs -3  = 3", "call abs  -3 = 3", "call abs -3 =  3", "call abs -3 = 3 ", "call abs -3= 3", "call abs -3 =3",
		"call abs -3 = 3  3", "call abs -3 = 3 x0", "call abs -3 = 3 #0",
		"call  abs -3 = 3", "call \"abs\" -3 = 3", "call 2abs -3 = 3", "call a-b -3 = 3", "call \xc3\xa4 -3 = 3", "call " + strings.Repeat("a", 256) + " -3 = 3",
		"call abs -03 = 3", "call abs 00 = 3", "call abs -0 = 3", "call abs +3 = 3", "call abs - = 3", "call abs 3.0 = 3", "call abs 1e3 = 3", "call abs 1_0 = 3",
		"clock 18446744073709551616", "clock -9223372036854775809", "clock 100000000000000000000000000000",
		"clock True", "clock TRUE", "clock NaN", "clock -nan", "clock inf",
		"clock None", "clock NONE",
		"clock #", "clock #0", "clock #01", "clock #-1", "clock #+1", "clock #9223372036854775808",
		"clock x0", "clock x000", "clock x0A", "clock x0g", "clock X", "clock X00",
		"clock 0x0", "clock 0x0000000", "clock 0x000000000", "clock 0x000000000000000", "clock 0x00000000000000000", "clock 0X00000000", "clock 0x3F800000", "clock -0x00000000", "clock 00000000",
		"clock 0x7fc00000", "clock 0x7f800001", "clock 0xffffffff", "clock 0x7ff8000000000000", "clock 0x7ff0000000000001", "clock 0xffffffffffffffff",
		"other", "# text", "stop R0601",
	}
	for _, line := range lines {
		refused[fmt.Sprintf("line/%q", line)] = head + body + line + "\n"
	}
	return refused
}

// acceptedLines gives lines that have a form of 18.4 and 27.4, but fit no call
// of fitProgram: the program runs, and they are left when main returns.
var acceptedLines = []string{
	"clock 18446744073709551615", "clock -9223372036854775808", "clock true", "clock nan",
	"clock 0x7f800000", "clock 0xff800000", "clock 0x7ff0000000000000", "clock 0xfff0000000000000", "clock 0x7f7fffff",
	"call main -3 = 3", "call __x =", "call chd_x =", "call X9 0 = 0", "call f" + strings.Repeat(" 0", 200) + " =",
	"clock none", "clock #1", "clock #9223372036854775807", "clock x", "clock x00", "clock x0123456789abcdef",
	"call abs -3 = 3 3", "call f none #1 x x00 = none #1 x x0123456789abcdef 3",
	"call f = x" + strings.Repeat("00", 200),
}

// checkUsageStderr checks that stderr is a single non-empty error line and not
// a Go panic or runtime crash trace, which also exits with code 2. The rules do
// not ask for one line: it is a convention of this repository that tells a
// message from a trace. It does not hold where the C compiler failed (12.3),
// whose messages may have several lines.
func checkUsageStderr(res execResult) error {
	trimmed := strings.TrimSuffix(res.stderr, "\n")
	if strings.TrimSpace(trimmed) == "" {
		return errors.New(formatFailure("no message on stderr", res, nil))
	}
	if strings.Contains(trimmed, "\n") || strings.HasPrefix(trimmed, "panic:") || strings.HasPrefix(trimmed, "fatal error:") {
		return errors.New(formatFailure("stderr is not a single error line (looks like a crash trace)", res, nil))
	}
	return nil
}

func checkRefusal(r testRunner, res execResult) error {
	if err := r.checkExecOK(res, 2, "replay", nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("a refused record gives no standard output (15.8)", res, nil))
	}
	return checkUsageStderr(res)
}

func checkRefusedRecords(t *testing.T, s replaySuite) {
	p := fitProgram()
	for name, record := range refusedRecords(s.recordVersion, p) {
		t.Run(strings.ReplaceAll(name[:min(len(name), 60)], "/", "_"), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s.check(t, writeReplayFiles(dir, p.source, record))
			s.check(t, checkRefusal(s.runner, s.runner.replay(s.impl, dir, "a.chi", "a.rec")))
		})
	}
	t.Run("accepted_forms", func(t *testing.T) {
		t.Parallel()
		body := p.whole() + strings.Join(acceptedLines, "\n") + "\n"
		s.check(t, s.runner.checkReplay(s.impl, t.TempDir(), p.source, recordHeadFor(s.recordVersion, []byte(p.source))+body, p.stdout, "R0602 "+p.mainPlace))
	})
	// Lines accepted by the check (18.4, 27.4) that do not fit the call stop with R0601.
	misfits := []struct {
		call int
		line string
	}{
		{0, "call abs -3 = 3 3"},
		{0, "call abs -3 = none"},
		{0, "call abs -3 = #1"},
		{0, "call abs -3 = x"},
		{0, "call abs -3 = x00"},
		{1, "clock none"},
		{1, "clock #1"},
		{1, "clock x"},
		{1, "clock x00"},
		{2, "call srand 7 = none"},
		{2, "call srand 7 = #1"},
		{2, "call srand 7 = x"},
		{2, "call srand 7 = 1 2"},
	}
	head := recordHeadFor(s.recordVersion, []byte(p.source))
	for _, tc := range misfits {
		tc := tc
		c := p.calls[tc.call]
		body := p.body(0, tc.call) + tc.line + "\n" + p.body(tc.call+1, len(p.calls))
		t.Run(fmt.Sprintf("accepted_misfit_%d_%s", tc.call, strings.ReplaceAll(tc.line, " ", "_")), func(t *testing.T) {
			t.Parallel()
			s.check(t, s.runner.checkReplay(s.impl, t.TempDir(), p.source, head+body, c.before, "R0601 "+c.place))
		})
	}

	// 18.1: what the path of --replay must be, found without opening the file.
	paths := map[string]func(path string) error{
		"missing":   func(string) error { return nil },
		"directory": func(path string) error { return os.Mkdir(path, 0o755) },
		"pipe":      func(path string) error { return syscall.Mkfifo(path, 0o644) },
	}
	if os.Geteuid() != 0 {
		paths["unreadable"] = func(path string) error {
			return os.WriteFile(path, []byte(recordHeadFor(s.recordVersion, []byte(p.source))+p.whole()), 0o000)
		}
	}
	for name, create := range paths {
		t.Run("path_"+name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), p.source)
			if err := create(filepath.Join(dir, "a.rec")); err != nil {
				t.Fatal(err)
			}
			s.check(t, checkRefusal(s.runner, s.runner.replay(s.impl, dir, "a.chi", "a.rec")))
		})
	}
	t.Run("with_virtual_clock", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s.check(t, writeReplayFiles(dir, p.source, recordHeadFor(s.recordVersion, []byte(p.source))+p.whole()))
		args := append(append([]string{}, s.impl.args...), "a.chi", "--replay", "a.rec", "--virtual-clock")
		s.check(t, checkRefusal(s.runner, s.runner.execCmd(dir, s.impl.bin, args...)))
	})
}

// TestCompilerRecord checks what the compiler writes into a record.
func TestCompilerRecord(t *testing.T) {
	s := setupCompilerReplay(t)
	r := s.runner
	r.interp = buildInterp(t)
	r.interpRecords = buildInterpRecords(t)

	// The whole file is what 18.2 gives, so the records of runReplaySuite are
	// changes of records that the compiler wrote.
	for _, p := range replayPrograms() {
		if p.replayOnly {
			continue
		}
		t.Run("exact/"+p.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "a.chi"), p.source)
			// A file that exists is emptied first (18.1).
			writeCLIFile(t, filepath.Join(dir, recordName), strings.Repeat("old text\n", 1000))
			want := recordHeadFor(s.recordVersion, []byte(p.source)) + p.whole()
			var extra []string
			if p.link != "" {
				link := testdataLinkPath(t, p.link)
				extra = []string{"--link", link}
			}
			res := r.recordRun(dir, "a.chi", extra...)
			hdr, err := replayHeader(p.stdout, p.stop)
			if err != nil {
				t.Fatal(err)
			}
			if p.name == "exit" {
				// The C code chose the exit code (10.9), and the last call did not return (18.3).
				want = strings.TrimSuffix(want, "\n")
				s.check(t, r.checkExecOK(res, 7, "run", nil))
				if res.stdout != "3\n" || res.stderr != "" {
					s.check(t, errors.New(formatFailure("stdout is not \"3\\n\" or stderr is not empty", res, nil)))
				}
			} else {
				s.check(t, r.checkRuntime(res, "a.chi", hdr))
			}
			got, err := os.ReadFile(filepath.Join(dir, recordName))
			s.check(t, err)
			if string(got) != want {
				s.check(t, fmt.Errorf("the record is not as 18.2 says:\n%s", diffOutput(want, string(got))))
			}
			if p.name == "exit" {
				return
			}
			// 15.8: both implementations replay the record that the compiler wrote
			// and agree with the run.
			for _, rp := range r.replayersFor(s.recordVersion) {
				if err := r.checkRuntime(r.replay(rp, dir, "a.chi", recordName), "a.chi", hdr); err != nil {
					s.check(t, fmt.Errorf("%s with --replay of the record that the compiler wrote: %w", rp.name, err))
				}
			}
		})
	}

	// 18.5: without the virtual clock a replay gives the same times as the run.
	t.Run("real_clock", func(t *testing.T) {
		t.Parallel()
		const source = `extern "abs" fn absolute(x: i32) -> i32

fn main() {
    let start = clock_ns()
    for i in 0..3 {
        print(clock_ns())
    }
    assert(clock_ns() >= start)
    print(absolute(-3))
    assert(clock_ns() < start)
}
`
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "a.chi"), source)
		args := append(append([]string{}, s.impl.args...), "a.chi", "--record", recordName)
		res := r.execCmd(dir, r.bin, args...)
		hdr := testHeader{kind: expectStop, code: "R0301", line: 10, column: 5, stdout: res.stdout}
		s.check(t, r.checkRuntime(res, "a.chi", hdr))
		lines := strings.Split(res.stdout, "\n")
		if len(lines) != 5 || lines[3] != "3" {
			s.check(t, errors.New(formatFailure("stdout is not three times and 3", res, nil)))
		}
		raw, err := os.ReadFile(filepath.Join(dir, recordName))
		s.check(t, err)
		s.check(t, checkRecordFormFor(s.recordVersion, string(raw), []byte(source)))
		for _, p := range r.replayersFor(s.recordVersion) {
			if err := r.checkRuntime(r.replay(p, dir, "a.chi", recordName), "a.chi", hdr); err != nil {
				s.check(t, fmt.Errorf("%s with --replay: %w", p.name, err))
			}
		}
	})

	run := func(dir string, args ...string) execResult {
		return r.execCmd(dir, r.bin, append([]string{"run", "a.chi"}, args...)...)
	}
	const wrongSource = "fn main() {\n    print(unknown_name)\n}\n"
	p := fitProgram()
	good := recordHeadFor(s.recordVersion, []byte(p.source)) + p.whole()

	// 18.1: the order of the steps.
	t.Run("record_kept_if_build_fails", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s.check(t, writeReplayFiles(dir, wrongSource, "old text\n"))
		s.check(t, r.checkExecOK(run(dir, "--record", "a.rec"), 1, "run", nil))
		got, err := os.ReadFile(filepath.Join(dir, "a.rec"))
		if err != nil || string(got) != "old text\n" {
			s.check(t, fmt.Errorf("the record changed although the build failed (18.1): %q, %v", got, err))
		}
	})
	t.Run("record_checked_before_build", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s.check(t, writeReplayFiles(dir, wrongSource, "no record\n"))
		s.check(t, checkRefusal(r, run(dir, "--replay", "a.rec")))
		s.check(t, writeReplayFiles(dir, wrongSource, good))
		s.check(t, r.checkExecOK(run(dir, "--replay", "a.rec"), 1, "run", nil))
	})
	t.Run("record_and_replay", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s.check(t, writeReplayFiles(dir, p.source, good))
		s.check(t, checkRefusal(r, run(dir, "--replay", "a.rec", "--record", "b.rec")))
		if fileExists(filepath.Join(dir, "b.rec")) {
			s.check(t, errors.New("a usage error created the file of --record"))
		}
	})
	// 18.1: with --replay, files of --link are checked but not compiled.
	t.Run("replay_with_link", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s.check(t, writeReplayFiles(dir, p.source, good))
		writeCLIFile(t, filepath.Join(dir, "bad.c"), "this is not C\n")
		writeCLIFile(t, filepath.Join(dir, "bad.cpp"), "")
		hdr := testHeader{kind: expectRun, stdout: p.stdout}
		s.check(t, r.checkRuntime(run(dir, "--replay", "a.rec", "--link", "bad.c"), "a.chi", hdr))
		s.check(t, checkRefusal(r, run(dir, "--replay", "a.rec", "--link", "bad.cpp")))
		s.check(t, checkRefusal(r, run(dir, "--replay", "a.rec", "--link", "missing.c")))
	})
}

// TestReplayPrograms checks the expectations themselves: each place is where the
// name of the called function, clock_ns or main stands, and the records have the
// form of 18.2 or not, as the test means.
func TestReplayPrograms(t *testing.T) {
	t.Parallel()
	for _, p := range replayPrograms() {
		lines := strings.Split(p.source, "\n")
		at := func(place string) string {
			l, c, _ := strings.Cut(place, ":")
			line, _ := strconv.Atoi(l)
			column, _ := strconv.Atoi(c)
			if line < 1 || line > len(lines) || column < 1 || column > len(lines[line-1]) {
				t.Fatalf("%s: no place %q", p.name, place)
			}
			return lines[line-1][column-1:]
		}
		if p.mainPlace != "" && !strings.HasPrefix(at(p.mainPlace), "main() {") {
			t.Errorf("%s: main is not at %s", p.name, p.mainPlace)
		}
		for _, c := range p.calls {
			if !strings.HasPrefix(p.stdout, c.before) && p.stdout != "" {
				t.Errorf("%s: %q is not a start of the output", p.name, c.before)
			}
			if strings.HasPrefix(c.line, "clock ") {
				if !strings.HasPrefix(at(c.place), "clock_ns()") {
					t.Errorf("%s: no clock_ns() at %s", p.name, c.place)
				}
				continue
			}
			cName := strings.Fields(c.line)[1]
			if _, err := checkStopAtCall("stop[R0601] a.chi:"+c.place+": x\n", "a.chi", []byte(p.source), cName); err != nil {
				t.Errorf("%s: %s: %v", p.name, c.line, err)
			}
		}
		if p.link != "" {
			// Every C name that the record has is defined in the C file (15.8).
			c, err := os.ReadFile(filepath.Join("testdata", p.link))
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range p.calls {
				name := strings.Fields(call.line)[1]
				def := regexp.MustCompile(`(?m)^[a-z0-9_]+ ` + regexp.QuoteMeta(name) + `\([^)]*\)\s*\{`)
				if !def.Match(c) || !strings.Contains(p.source, "extern \""+name+"\"") {
					t.Errorf("%s: %s is not defined in %s or not declared", p.name, name, p.link)
				}
			}
		}
		head := recordHead([]byte(p.source))
		if err := checkRecordForm(head+p.whole(), []byte(p.source)); err != nil {
			t.Errorf("%s: %v", p.name, err)
		}
		seen := map[string]string{}
		for _, tc := range p.cases {
			if _, err := replayHeader(tc.stdout, tc.stop); err != nil {
				t.Errorf("%s/%s: %v", p.name, tc.name, err)
			}
			if other, ok := seen[tc.body]; ok {
				t.Errorf("%s: %s and %s have the same record", p.name, other, tc.name)
			}
			seen[tc.body] = tc.name
		}
	}
	// What 18.4 refuses is no record that the compiler writes, whatever the version.
	for _, v := range suiteVersions {
		for _, p := range replayPrograms() {
			for name, record := range refusedRecords(v, p) {
				if checkRecordFormFor(v, record, []byte(p.source)) == nil {
					t.Errorf("%s (%s): the refused record %s has the form of 18.2", p.name, v, name)
				}
			}
		}
	}
	p := fitProgram()
	if err := checkRecordForm(recordHead([]byte(p.source))+p.whole()+strings.Join(acceptedLines, "\n")+"\n", []byte(p.source)); err == nil {
		t.Error("checkRecordForm accepts clock lines that no call writes")
	}
}

// It changes suiteVersions, so it is not parallel.
func TestCompilerRecordVersion(t *testing.T) {
	saved := suiteVersions
	prev := currentVersion()
	suiteVersions = append(append([]string{}, saved...), laterVersionDir)
	defer func() { suiteVersions = saved }()

	allTests := []string{
		prev + "/18/record_example_valid.chi",
		laterVersionDir + "/18/record_example_valid.chi",
	}
	for _, tc := range []struct {
		name     string
		required map[string]bool
		want     string
	}{
		{"prev_only", map[string]bool{prev + "/18/record_example_valid.chi": true}, prev},
		{"prev_and_later", map[string]bool{prev + "/18/record_example_valid.chi": true, laterVersionDir + "/18/record_example_valid.chi": true}, laterVersionDir},
		{"none", map[string]bool{}, laterVersionDir},
	} {
		if got := compilerRecordVersion(allTests, tc.required); got != tc.want {
			t.Errorf("%s: compilerRecordVersion = %q, want %q", tc.name, got, tc.want)
		}
	}
	for i := 1; i < len(suiteVersions); i++ {
		if got, want := versionBefore(suiteVersions[i]), suiteVersions[i-1]; got != want {
			t.Errorf("versionBefore(%s) = %q, want %s", suiteVersions[i], got, want)
		}
	}
	if got := versionBefore(suiteVersions[0]); got != beforeFirstSuite {
		t.Errorf("versionBefore(%s) = %q, want %s", suiteVersions[0], got, beforeFirstSuite)
	}
}

// TestReplayChecks sees that checkReplay and checkRefusal refuse a wrong run.
func TestReplayChecks(t *testing.T) {
	t.Parallel()
	bin := makeReplayFake(t)
	for _, tc := range []struct{ name, exit, stdout, stderr, stop, wantErr string }{
		{"stop", "101", "1\n", "stop[R0601] a.chi:2:5: x\n", "R0601 2:5", ""},
		{"end", "0", "1\n", "", "", ""},
		{"exit_code", "0", "1\n", "stop[R0601] a.chi:2:5: x\n", "R0601 2:5", "exited with 0, want 101"},
		{"code", "101", "1\n", "stop[R0602] a.chi:2:5: x\n", "R0601 2:5", "does not start with"},
		{"column", "101", "1\n", "stop[R0601] a.chi:2:55: x\n", "R0601 2:5", "does not start with"},
		{"stdout", "101", "1\n2\n", "stop[R0601] a.chi:2:5: x\n", "R0601 2:5", "stdout mismatch"},
		{"stop_not_wanted", "101", "1\n", "stop[R0602] a.chi:2:5: x\n", "", "exited with 101, want 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner{env: []string{"FAKE_EXIT=" + tc.exit, "FAKE_OUT=" + tc.stdout, "FAKE_ERR=" + tc.stderr}}
			err := r.checkReplay(replayer{name: "fake", bin: bin}, t.TempDir(), "fn main() {}\n", "", "1\n", tc.stop)
			checkErrSubstr(t, err, tc.wantErr)
		})
	}
	var r testRunner
	crash := "panic: runtime error: invalid memory address\n\ngoroutine 1 [running]:\nmain.main()\n\t/tmp/main.go:10 +0x1\n"
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stderr: "usage error: invalid Chidoli record\n"}), "")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stderr: "usage error: cannot replay \"a.rec\": bad line\n"}), "")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stderr: crash}), "crash trace")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stderr: "panic: boom\n"}), "crash trace")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stderr: "fatal error: boom\n"}), "crash trace")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2}), "no message")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 101}), "exited with 101, want 2")
	checkErrSubstr(t, checkRefusal(r, execResult{exitCode: 2, stdout: "3\n", stderr: "usage\n"}), "no standard output")

	const baseStop = "stop[R0601] a.chi:11:11: line 1 does not fit this call\n"
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, "stop[R0601] a.chi:11:11: line 1 does not fit this call (this program is not the one that was recorded)\n"), "")
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, "stop[R0601] a.chi:11:11: line 1 does not fit this call (program differs from the recorded one)\n"), "")
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, "stop[R0601] a.chi:11:11: line 1 does not fit this call (the program was modified after the recording)\n"), "")
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, "stop[R0601] a.chi:11:11: line 1 does not fit this call (the executable differs from the recording)\n"), "")
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, baseStop), "18.4")
	for _, note := range []string{"the program has not changed", "the program is unchanged", "the program is no different from the recorded one", "the program does not differ", "the program never changed", "the program hasn't been modified"} {
		checkErrSubstr(t, checkHashMismatchMessage(baseStop, strings.TrimSuffix(baseStop, "\n")+" ("+note+")\n"), "18.4")
	}
	checkErrSubstr(t, checkHashMismatchMessage(baseStop, "stop[R0601] a.chi:11:11: line 1 does not fit this call (program is identical to the one recorded)\n"), "18.4")
}

// makeReplayFake writes a program that accepts only the arguments of a replay on
// the interpreter and ends as its environment says.
func makeReplayFake(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-replay")
	const script = "#!/bin/sh\n[ \"$*\" = 'a.chi --replay a.rec' ] && [ -f a.chi ] && [ -f a.rec ] || exit 99\n" +
		"printf %s \"$FAKE_OUT\"\nprintf %s \"$FAKE_ERR\" >&2\nexit \"$FAKE_EXIT\"\n"
	// See makeFakeBin for the lock.
	syscall.ForkLock.RLock()
	err := os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestModuleRecordChangeAndReplay checks rules 18.2, 18.4, and 23.14 on a
// real two-module program: recording writes the 23.14 multi-module hash,
// changing either the imported module or the main module updates that hash on a
// new recording, and replaying an incompatible call with the old record stops
// with R0601 and the 18.4 mismatch message on both compiler and interpreter.
func TestModuleRecordChangeAndReplay(t *testing.T) {
	s := setupCompilerReplay(t)
	r := s.runner
	r.interp = buildInterp(t)
	r.interpRecords = buildInterpRecords(t)

	const (
		mainOrig = "import helper\n\nfn main() {\n    print(helper.run(-3))\n}\n"
		extOrig  = "extern \"abs\" fn absolute(x: i32) -> i32\n\npub fn run(x: i32) -> i32 {\n    return absolute(x)\n}\n"
		// Changing helper.chi changes the argument passed to abs so replay with
		// the old record stops with R0601 at helper.chi:4:12.
		extChanged = "extern \"abs\" fn absolute(x: i32) -> i32\n\npub fn run(x: i32) -> i32 {\n    return absolute(x - 1)\n}\n"
		// Changing main.chi changes the argument passed to helper.run so replay
		// with the old record stops with R0601 at helper.chi:4:12.
		mainChanged = "import helper\n\nfn main() {\n    print(helper.run(-4))\n}\n"
	)

	modHead := func(mainSrc, extSrc string) string {
		mods := []programModule{
			{name: "", file: "main.chi", src: []byte(mainSrc)},
			{name: "helper", file: "helper.chi", src: []byte(extSrc)},
		}
		return recordHeadForModules(s.recordVersion, mods)
	}

	dir := t.TempDir()
	writeCLIFile(t, filepath.Join(dir, "main.chi"), mainOrig)
	writeCLIFile(t, filepath.Join(dir, "helper.chi"), extOrig)

	origHead := modHead(mainOrig, extOrig)
	origRec := origHead + "call abs -3 = 3\n"
	res := r.execCmd(dir, r.bin, "run", "main.chi", "--record", "orig.rec")
	origHdr := testHeader{kind: expectRun, stdout: "3\n"}
	s.check(t, r.checkRuntime(res, "main.chi", origHdr))
	gotOrig, err := os.ReadFile(filepath.Join(dir, "orig.rec"))
	s.check(t, err)
	if string(gotOrig) != origRec {
		t.Fatalf("orig.rec mismatch:\n%s", diffOutput(origRec, string(gotOrig)))
	}

	checkMismatchReplay := func(t *testing.T, workDir, mainSrc, extSrc, oldRec, wantRec string) {
		t.Helper()
		// 1. Recording after the change produces the new multi-module hash.
		recRes := r.execCmd(workDir, r.bin, "run", "main.chi", "--record", "new.rec")
		newHdr := testHeader{kind: expectRun, stdout: "4\n"}
		s.check(t, r.checkRuntime(recRes, "main.chi", newHdr))
		gotNew, err := os.ReadFile(filepath.Join(workDir, "new.rec"))
		s.check(t, err)
		if string(gotNew) != wantRec {
			t.Fatalf("new.rec mismatch:\n%s", diffOutput(wantRec, string(gotNew)))
		}

		// 2. Compare R0601 with matching hash vs old hash on both compiler and interpreter.
		// Write both records under the same name, one after the other, so only the content differs.
		newHead := modHead(mainSrc, extSrc)
		sameHashBadRec := newHead + "call abs -3 = 3\n"
		recPath := filepath.Join(workDir, "replay.rec")

		stopHdr := testHeader{
			kind:   expectStop,
			code:   "R0601",
			file:   "helper.chi",
			line:   4,
			column: 12,
		}
		for _, rp := range r.replayersFor(s.recordVersion) {
			writeCLIFile(t, recPath, sameHashBadRec)
			sameRes := r.replay(rp, workDir, "main.chi", "replay.rec")
			s.check(t, r.checkRuntime(sameRes, "main.chi", stopHdr))
			writeCLIFile(t, recPath, oldRec)
			oldRes := r.replay(rp, workDir, "main.chi", "replay.rec")
			s.check(t, r.checkRuntime(oldRes, "main.chi", stopHdr))
			if err := checkHashMismatchMessage(sameRes.stderr, oldRes.stderr); err != nil {
				t.Fatalf("%s: %v", rp.name, err)
			}
		}
	}

	t.Run("change_imported_module", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		writeCLIFile(t, filepath.Join(workDir, "main.chi"), mainOrig)
		writeCLIFile(t, filepath.Join(workDir, "helper.chi"), extChanged)
		wantRec := modHead(mainOrig, extChanged) + "call abs -4 = 4\n"
		checkMismatchReplay(t, workDir, mainOrig, extChanged, origRec, wantRec)
	})

	t.Run("change_main_module", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		writeCLIFile(t, filepath.Join(workDir, "main.chi"), mainChanged)
		writeCLIFile(t, filepath.Join(workDir, "helper.chi"), extOrig)
		wantRec := modHead(mainChanged, extOrig) + "call abs -4 = 4\n"
		checkMismatchReplay(t, workDir, mainChanged, extOrig, origRec, wantRec)
	})
}
