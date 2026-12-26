package interp

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const testHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// testHead is the first two lines of a record of some other program.
const testHead = "chidoli-record v0.1.0\nprogram " + testHash + "\n"

// OpenRecord checks the record at path (18.4) for a run of the program with
// the source src.
func OpenRecord(path string, src []byte) (*Record, error) {
	rec, err := OpenRecordVersion(path, DefaultRecordVersion)
	if err != nil {
		return nil, err
	}
	rec.SetProgramHash(recordProgramHash(src))
	return rec, nil
}

// checkRecord reads r to its end, checks it as 18.4 says for
// DefaultRecordVersion, and returns its hash.
func checkRecord(r io.Reader) (hash string, err error) {
	return checkRecordVersion(r, DefaultRecordVersion)
}

// next is the state after one more part.
func (s lineState) next(part string, isXHex bool) lineState {
	return s.nextBytes([]byte(part), isXHex)
}

// recordOf puts the two first lines for src before the lines in body.
func recordOf(src, body string) string {
	return fmt.Sprintf("chidoli-record v0.1.0\nprogram %x\n%s", recordProgramHash([]byte(src)), body)
}

func openRecord(t testing.TB, src, record string) (*Record, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.rec")
	if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
	return OpenRecord(path, []byte(src))
}

// replaySrc replays record and returns the output and the stop, which is nil
// if main returned.
func replaySrc(t testing.TB, src, record string) (string, *StopError) {
	t.Helper()
	rec, err := openRecord(t, src, record)
	if err != nil {
		t.Fatalf("record refused: %v\n%s", err, record)
	}
	defer rec.Close()
	var out strings.Builder
	stop := Run(mustCheck(t, src), RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	return out.String(), stop
}

// place writes a stop as "R0601 6:11", and no stop as "".
func place(stop *StopError) string {
	if stop == nil {
		return ""
	}
	if stop.Code == "" {
		return fmt.Sprintf("%+v", *stop)
	}
	return fmt.Sprintf("%s %d:%d", stop.Code, stop.Pos.Line, stop.Pos.Col)
}

type replayCase struct {
	name, src, body string
	out, stop       string
}

func runReplayCases(t *testing.T, cases []replayCase) {
	t.Helper()
	for _, tc := range cases {
		out, stop := replaySrc(t, tc.src, recordOf(tc.src, tc.body))
		if out != tc.out || place(stop) != tc.stop {
			t.Errorf("%s: output %q, stop %q, want %q, %q", tc.name, out, place(stop), tc.out, tc.stop)
		}
	}
}

// TestRecordHead checks the first two lines (18.2, 18.4).
func TestRecordHead(t *testing.T) {
	t.Parallel()
	for _, record := range []string{testHead, testHead + "clock 1\n", testHead + "x"} {
		if _, err := checkRecord(strings.NewReader(record)); err != nil {
			t.Errorf("%q refused: %v", record, err)
		}
	}
	for name, record := range map[string]string{
		"empty":                 "",
		"first line only":       "chidoli-record v0.1.0\n",
		"incomplete first line": "chidoli-record v0.1.0",
		"incomplete hash line":  strings.TrimSuffix(testHead, "\n"),
		"incomplete hash":       testHead[:len(testHead)-2],
		"v0.0.6":                strings.Replace(testHead, "v0.1.0", "v0.0.6", 1),
		"v0.0.7":                strings.Replace(testHead, "v0.1.0", "v0.0.7", 1),
		"v0.1.1":                strings.Replace(testHead, "v0.1.0", "v0.1.1", 1),
		"v0.1.00":               strings.Replace(testHead, "v0.1.0", "v0.1.00", 1),
		"no version":            strings.Replace(testHead, " v0.1.0", "", 1),
		"short hash":            strings.Replace(testHead, "f\n", "\n", 1),
		"short hash and line":   strings.Replace(testHead, "f\n", "\n", 1) + "clock 1\n",
		"long hash":             strings.Replace(testHead, "f\n", "f0\n", 1),
		"long hash at the end":  testHead[:len(testHead)-1] + "0",
		"upper-case hash":       strings.Replace(testHead, "abcdef", "abcdeF", 1),
		"letter in hash":        strings.Replace(testHead, "abcdef", "abcdeg", 1),
		"no hash":               "chidoli-record v0.1.0\nprogram \n" + strings.Repeat("clock 1\n", 20),
		"two spaces":            strings.Replace(testHead, "program ", "program  ", 1),
		"tab":                   strings.Replace(testHead, "program ", "program\t", 1),
		"space at end":          strings.Replace(testHead, "f\n", "f \n", 1),
		"CRLF":                  strings.ReplaceAll(testHead, "\n", "\r\n"),
		"empty line first":      "\n" + testHead,
		"byte order mark":       "\xEF\xBB\xBF" + testHead,
		"other order":           "program " + testHash + "\nchidoli-record v0.1.0\n",
		"no program line":       "chidoli-record v0.1.0\nclock 1\n" + strings.Repeat("clock 1\n", 20),
	} {
		if _, err := checkRecord(strings.NewReader(record)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Both v0.0.7 and v0.1.0 accept their own version, reject the other, and use the 23.14 hash.
	src := []byte(exampleSrc)
	rawHash := fmt.Sprintf("%x", sha256.Sum256(src))
	progHash := fmt.Sprintf("%x", sha256.Sum256([]byte(rawHash+"\n")))
	for _, ver := range []string{"v0.0.7", "v0.1.0"} {
		otherVer := "v0.1.0"
		if ver == "v0.1.0" {
			otherVer = "v0.0.7"
		}
		if _, err := checkRecordVersion(strings.NewReader(recordPrefix(ver)+testHash+"\n"), ver); err != nil {
			t.Errorf("checkRecordVersion(%s) refused its own head: %v", ver, err)
		}
		if _, err := checkRecordVersion(strings.NewReader(recordPrefix(otherVer)+testHash+"\n"), ver); err == nil {
			t.Errorf("checkRecordVersion(%s) accepted %s head", ver, otherVer)
		}
		for _, tc := range []struct {
			name, hash string
			wantOther  bool
		}{
			{ver + " with 23.14 hash", progHash, false},
			{ver + " with raw hash", rawHash, true},
		} {
			path := filepath.Join(t.TempDir(), "h.rec")
			data := recordPrefix(ver) + tc.hash + "\n"
			if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
			rec, err := OpenRecordVersion(path, ver)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			rec.SetProgramHash(recordProgramHash(src))
			got := rec.otherProgram
			rec.Close()
			if got != tc.wantOther {
				t.Errorf("%s: otherProgram = %v, want %v", tc.name, got, tc.wantOther)
			}
		}
	}
	for _, badVer := range []string{"", "v0.0.6", "v0.1.1", "v0.1.00"} {
		wantErr := fmt.Sprintf("invalid record version %q", badVer)
		data := recordPrefix(badVer) + testHash + "\n"
		if _, err := checkRecordVersion(strings.NewReader(data), badVer); err == nil || err.Error() != wantErr {
			t.Errorf("checkRecordVersion(%q): got err=%v, want %q", badVer, err, wantErr)
		}
		path := filepath.Join(t.TempDir(), "x.rec")
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenRecordVersion(path, badVer); err == nil || err.Error() != wantErr {
			t.Errorf("OpenRecordVersion(%q): got err=%v, want %q", badVer, err, wantErr)
		}
		missing := filepath.Join(t.TempDir(), "missing.rec")
		if _, err := OpenRecordVersion(missing, badVer); err == nil || err.Error() != wantErr {
			t.Errorf("OpenRecordVersion(missing, %q): got err=%v, want %q", badVer, err, wantErr)
		}
	}
}

// TestRecordLines checks the forms of later lines and of values (18.2, 18.4, 27.4).
func TestRecordLines(t *testing.T) {
	t.Parallel()
	name255 := strings.Repeat("n", 255)
	longEvenHex := "x" + strings.Repeat("0123456789abcdef", 200)
	longOddHex := longEvenHex + "0"
	values := map[string]bool{
		"0": true, "1": true, "-1": true, "10": true, "true": true, "false": true, "nan": true,
		"-9223372036854775808": true, "-9223372036854775809": false,
		"9223372036854775807": true, "9223372036854775808": true,
		"18446744073709551615": true, "18446744073709551616": false,
		"99999999999999999999999999": false,
		"-0":                         false, "+1": false, "+0": false, "00": false, "01": false, "-01": false, "-": false, "--1": false,
		"1_000": false, "1.0": false, "1e3": false, "0b1": false, "1,": false, "\u0661": false,
		"True": false, "TRUE": false, "t": false, "truee": false, "tru": false,
		"NaN": false, "-nan": false, "inf": false, "-inf": false, "Infinity": false,
		// Zero, infinity and NaN in both sizes and signs.
		"0x00000000": true, "0x80000000": true, "0x00000001": true, "0x007fffff": true,
		"0x7f7fffff": true, "0x7f800000": true, "0xff800000": true,
		"0x7f800001": false, "0x7fc00000": false, "0x7fffffff": false, "0xff800001": false, "0xffffffff": false,
		"0x0000000000000000": true, "0x8000000000000000": true, "0x0000000000000001": true,
		"0x7fefffffffffffff": true, "0x7ff0000000000000": true, "0xfff0000000000000": true,
		"0x7ff0000000000001": false, "0x7ff8000000000000": false, "0xfff0000000000001": false, "0xffffffffffffffff": false,
		"0x": false, "0x0": false, "0x0000000": false, "0x000000000": false, "0x000000000000000": false, "0x00000000000000000": false,
		"0X00000000": false, "0x3F800000": false, "0x3g800000": false, "3f800000": false, "-0x00000000": false, "0x-0000001": false,
		"0x0x000000": false, "0x+0000000": false, "0x1_000000": false,
		// Resource handles, none, and x-words (27.4).
		"none": true, "#1": true, "#42": true, "#9223372036854775807": true,
		"x": true, "x00": true, "x0123456789abcdef": true, longEvenHex: true,
		"None": false, "NONE": false, "none1": false,
		"#": false, "#0": false, "#01": false, "#-1": false, "#+1": false,
		"#9223372036854775808": false, "#18446744073709551615": false, "#1_0": false, "#a": false,
		"#" + strings.Repeat("1", 300): false,
		"x0":                           false, "x000": false, "x0A": false, "x0g": false, "X": false, "X00": false,
		"x-00": false, "x_00": false, longOddHex: false,
		"=": false, "abs": false, "": false, "\"a\"": false, "1\x00": false, "1\r": false, "\v1": false, "1\t": false, "\u00a01": false,
	}
	lines := map[string]bool{
		"":        false,
		" ":       false,
		"clock":   false,
		"clock ":  false,
		"clock 1": true,
		// 18.4: this is no i64, but nothing looks at that before the call.
		"clock true": true, "clock 18446744073709551615": true, "clock nan": true,
		"clock 1 2": false, "clock = 1": false, "clock =": false, "clock  1": false, "clock 1 ": false, " clock 1": false,
		"clock\t1": false, "Clock 1": false, "clocks 1": false, "clock1": false,
		"clock none 1": false,
		"call":         false, "call ": false, "call f": false, "call f ": false, "call f 1": false,
		"call f =": true, "call f = 1": true, "call f 1 =": true, "call f 1 = 2": true, "call f 1 true nan 0x00000000 = 2": true,
		"call main -3 = 3": true, "call abs -03 = 3": false, // 18.4
		"call __f = 1": true, "call chd_f = 1": true, "call _ =": true, "call _A9z = 1": true, "call clock =": true, "call true =": true,
		"call x =":  true, // x is a valid C name
		"call f = ": false, "call f = 1 ": false, "call f = =": false, "call f 1 = 2 = 3": false,
		"call f = 1  2": false, "call f = 1 2 ": false, "call f = 1 x0": false, "call f = 1 #0": false, "call f = 1 None": false,
		"call f  =": false, "call  f =": false, "call f =  1": false, "call f 1  2 =": false, " call f =": false, "call f =1": false, "call f= 1": false,
		"call = 1": false, "call = =": false, "call 1 = 1": false, "call 9f =": false, "call f-g =": false, "call f.g =": false, "call \u00e9 =": false,
		"call f\x00 =": false, "call f 1\t2 =": false, "call f =\r": false,
		"call " + name255 + " = 1":                                      true,
		"call " + name255 + "n = 1":                                     false,
		"call " + name255 + strings.Repeat("n", 1000) + " = 1":          false,
		"call " + longEvenHex + " = 1":                                  false, // too long as a C name
		"call f" + strings.Repeat(" 18446744073709551615", 5000) + " =": true,  // more than a function can have
		"call f " + strings.Repeat("0", 5000) + " =":                    false,
		"call f = 1" + strings.Repeat("0", 5000):                        false,
		"program " + testHash:                                           false,
		"chidoli-record " + DefaultRecordVersion:                        false,
		"# comment":                                                     false,
		"return 1":                                                      false,
		// Multiple values after `=`, x-words, resource handles and none (18.4, 27.4).
		"call f = 1 2":                          true,
		"call f = 1 2 3":                        true,
		"call f =" + strings.Repeat(" 1", 5000): true,
		"call f x =":                            true,
		"call f #1 x00 = 2 x4543":               true,
		"call f none #1 x x00 = none #9223372036854775807 x": true,
	}
	for v, ok := range values {
		lines["clock "+v] = ok
		lines["call f "+v+" ="] = ok
		lines["call f = "+v] = ok
		lines["call f 1 "+v+" 2 = 3"] = ok
		lines["call f = 3 "+v] = ok
	}
	for line, ok := range lines {
		for _, body := range []string{line + "\n", "clock 1\n" + line + "\ncall f =\n", line + "\nrest"} {
			if err := checkBody(body); (err == nil) != ok {
				t.Errorf("%.80q: error %v, want accepted %v", body, err, ok)
			}
		}
		// What an incomplete line holds is not checked.
		if err := checkBody("clock 1\n" + line); err != nil {
			t.Errorf("incomplete %.80q: %v", line, err)
		}
	}
}

func checkBody(body string) error {
	_, err := checkRecord(strings.NewReader(testHead + body))
	return err
}

// exampleSrc and exampleBody are the example of 18.5.
const exampleSrc = `extern "abs" fn absolute(x: i32) -> i32

extern "sqrt" fn root(x: f64) -> f64

fn main() {
    print(absolute(-3))
    print(root(2.25))
}
`

const exampleBody = "call abs -3 = 3\ncall sqrt 0x4002000000000000 = 0x3ff8000000000000\n"

// TestReplayExample is the example of 18.5 with what it says about it.
func TestReplayExample(t *testing.T) {
	t.Parallel()
	runReplayCases(t, []replayCase{
		{"as recorded", exampleSrc, exampleBody, "3\n1.5\n", ""},
		{"another argument", strings.Replace(exampleSrc, "-3", "-4", 1), exampleBody, "", "R0601 6:11"},
		{"a call less", strings.Replace(exampleSrc, "    print(root(2.25))\n", "", 1), exampleBody, "3\n", "R0602 5:4"},
		// The results are those of the record, not of the functions.
		{"other results", exampleSrc, "call abs -3 = -7\ncall sqrt 0x4002000000000000 = 0xbff8000000000000\n", "-7\n-1.5\n", ""},
	})
}

// replayMixedSrc calls clock_ns, a function without a result and one with two
// parameters; each is preceded by output.
const replayMixedSrc = `extern "f2" fn two(a: i32, b: bool) -> u8

extern "done" fn done()

fn main() {
    print(1)
    let t = clock_ns()
    print(t)
    let r = two(5, true)
    print(r)
    done()
    print(4)
}
`

// TestReplayMismatch changes a record in each way of 15.8 (18.4, 11.2).
func TestReplayMismatch(t *testing.T) {
	t.Parallel()
	const clock, two, done = "clock 2\n", "call f2 5 true = 3\n", "call done =\n"
	const atClock, atTwo, atDone, atMain = "R0601 7:13", "R0601 9:13", "R0601 11:5", "R0602 5:4"
	var cases []replayCase
	add := func(name, body, out, stop string) {
		cases = append(cases, replayCase{name, replayMixedSrc, body, out, stop})
	}
	add("fits", clock+two+done, "1\n2\n3\n4\n", "")
	// No line left.
	add("empty", "", "1\n", atClock)
	add("ends after clock", clock, "1\n2\n", atTwo)
	add("ends after two", clock+two, "1\n2\n3\n", atDone)
	// Lines left.
	add("clock left", clock+two+done+clock, "1\n2\n3\n4\n", atMain)
	add("call left", clock+two+done+done+done, "1\n2\n3\n4\n", atMain)
	add("incomplete line left", clock+two+done+"call do", "1\n2\n3\n4\n", atMain)
	add("one byte left", clock+two+done+"\x00", "1\n2\n3\n4\n", atMain)
	// Another kind of line.
	add("call for clock", two+two+done, "1\n", atClock)
	add("clock for call", clock+"clock 3\n"+done, "1\n2\n", atTwo)
	add("clock for done", clock+two+clock, "1\n2\n3\n", atDone)
	add("call named clock", "call clock = 2\n"+two+done, "1\n", atClock)
	add("order", two+clock+done, "1\n", atClock)
	// Another value of clock_ns.
	for v, ok := range map[string]bool{
		"9223372036854775807": true, "-9223372036854775808": true, "0": true,
		"9223372036854775808": false, "18446744073709551615": false, "true": false, "nan": false,
		"0x00000000": false, "0x0000000000000002": false,
		"none": false, "#1": false, "x": false, "x00": false,
	} {
		out, stop := "1\n", atClock
		if ok {
			out, stop = "1\n"+v+"\n3\n4\n", ""
		}
		add("clock "+v, "clock "+v+"\n"+two+done, out, stop)
	}
	// Another name, argument, number of arguments, or result.
	for _, line := range []string{
		"call f 5 true = 3", "call f22 5 true = 3", "call F2 5 true = 3", "call two 5 true = 3", "call done =", "call done 5 true = 3",
		"call f2 6 true = 3", "call f2 -5 true = 3", "call f2 55 true = 3", "call f2 5 false = 3", "call f2 true 5 = 3", "call f2 5 1 = 3",
		"call f2 0x00000005 true = 3",
		"call f2 = 3", "call f2 5 = 3", "call f2 5 true true = 3", "call f2 5 5 true = 3",
		"call f2 5 true = 256", "call f2 5 true = -1", "call f2 5 true = true", "call f2 5 true = nan", "call f2 5 true = 0x00000003",
		"call f2 5 true = 3 3", "call f2 5 true = none", "call f2 5 true = #1", "call f2 5 true = x", "call f2 5 true = x00",
		"call f2 5 true = x" + strings.Repeat("00", 5000),
		"call f2 5 true =",
	} {
		add(line, clock+line+"\n"+done, "1\n2\n", atTwo)
	}
	add("result at the limit", clock+"call f2 5 true = 255\n"+done, "1\n2\n255\n4\n", "")
	for _, line := range []string{"call done = 0", "call done = true", "call done = none", "call done = #1", "call done = x", "call done = 1 2", "call done 1 =", "call don =", "call done1 ="} {
		add(line, clock+two+line+"\n", "1\n2\n3\n", atDone)
	}
	// A line that is longer than any that fits a call.
	add("long line", clock+"call f2 5 true"+strings.Repeat(" 1", 10000)+" = 3\n"+done, "1\n2\n", atTwo)
	// An incomplete line, also one that would fit with its LF.
	for i := range len("clock 2") {
		add(fmt.Sprintf("clock cut at %d", i), clock[:i+1], "1\n", atClock)
	}
	for i := range len(two) - 1 {
		add(fmt.Sprintf("two cut at %d", i), clock+two[:i+1], "1\n2\n", atTwo)
	}
	for i := range len(done) - 1 {
		add(fmt.Sprintf("done cut at %d", i), clock+two+done[:i+1], "1\n2\n3\n", atDone)
	}
	add("incomplete and long", clock+strings.Repeat("\xff ", 10000), "1\n2\n", atTwo)
	runReplayCases(t, cases)
}

// TestReplayOrder checks when a line is taken: after the arguments (18.4), by
// the calls in the order in which they run, and what is left only when main
// returns from its first call (12.1).
func TestReplayOrder(t *testing.T) {
	t.Parallel()
	const decls = `extern "get" fn ask(x: i64) -> i64

extern "put" fn say(x: i64)

`
	cases := []replayCase{
		{"nested", "fn main() {\n    print(ask(ask(1) + ask(2)))\n}\n", "call get 1 = 10\ncall get 2 = 20\ncall get 30 = 5\n", "5\n", ""},
		{"inner call first", "fn main() {\n    print(ask(ask(1)))\n}\n", "call get 2 = 1\n", "", "R0601 6:15"},
		{"outer call", "fn main() {\n    print(ask(ask(1)))\n}\n", "call get 1 = 1\ncall get 2 = 1\n", "", "R0601 6:11"},
		{"stop in an argument", "fn main() {\n    say(1 / 0)\n}\n", "", "", "R0102 6:11"},
		{"clock as argument", "fn main() {\n    say(clock_ns())\n}\n", "clock -5\ncall put -5 =\n", "", ""},
		{"defer", "fn main() {\n    defer say(1)\n    defer say(ask(2))\n    print(clock_ns())\n}\n", "clock 3\ncall get 2 = 7\ncall put 7 =\ncall put 1 =\n", "3\n", ""},
		{"defer stops", "fn main() {\n    defer say(1)\n    print(8)\n}\n", "call put 2 =\n", "8\n", "R0601 6:11"},
		{"stop keeps its code", "fn main() {\n    print(ask(1))\n    print(1 / ask(2))\n    say(3)\n}\n", "call get 1 = 4\ncall get 2 = 0\ncall put 3 =\n", "4\n", "R0102 7:13"},
		{"assert with lines left", "fn main() {\n    assert(ask(1) == 2)\n}\n", "call get 1 = 4\nclock 1\n", "", "R0301 6:5"},
		{"later main", "fn main() {\n    if ask(1) == 1 {\n        main()\n    }\n    print(clock_ns())\n}\n", "call get 1 = 1\ncall get 1 = 0\nclock 5\nclock 6\n", "5\n6\n", ""},
		{"return in main", "fn main() {\n    print(1)\n    if ask(1) == 1 {\n        return\n    }\n    say(1)\n}\n", "call get 1 = 1\ncall put 1 =\n", "1\n", "R0602 5:4"},
		{"loop", "fn main() {\n    for i in 0..3 {\n        say(i)\n    }\n}\n", "call put 0 =\ncall put 1 =\ncall put 2 =\n", "", ""},
		{"loop one short", "fn main() {\n    for i in 0..3 {\n        say(i)\n    }\n}\n", "call put 0 =\ncall put 1 =\n", "", "R0601 7:9"},
		{"declared, not called", "fn main() {\n    print(1)\n}\n", "", "1\n", ""},
	}
	// A stop runs no registered call (7.12), also one of the replay.
	cases = append(cases,
		replayCase{"misfit with calls registered", "fn main() {\n    defer print(99)\n    defer say(1)\n    print(clock_ns())\n}\n", "call put 1 =\ncall put 1 =\n", "", "R0601 8:11"},
		replayCase{"misfit in a registered call", "fn main() {\n    defer print(99)\n    defer say(1)\n    print(8)\n}\n", "call put 2 =\n", "8\n", "R0601 7:11"},
	)
	for i := range cases {
		cases[i].src = decls + cases[i].src
	}
	// Two arguments that each take a line, from left to right (10.9).
	const pair = "extern \"pair\" fn pair(a: i64, b: i64)\n\nfn main() {\n    pair(clock_ns(), clock_ns())\n}\n"
	cases = append(cases,
		replayCase{"two clocks", pair, "clock 1\nclock 2\ncall pair 1 2 =\n", "", ""},
		replayCase{"two clocks, other order", pair, "clock 1\nclock 2\ncall pair 2 1 =\n", "", "R0601 4:5"},
	)
	// Programs that take nothing from outside.
	const plain = "fn main() {\n    print(1)\n}\n"
	cases = append(cases,
		replayCase{"nothing from outside", plain, "", "1\n", ""},
		replayCase{"nothing from outside, a line left", plain, "call f =\n", "1\n", "R0602 1:4"},
		replayCase{"nothing from outside, an incomplete line left", plain, "x", "1\n", "R0602 1:4"},
		replayCase{"nothing from outside, a stop", "fn main() {\n    assert(false)\n}\n", "clock 1\n", "", "R0301 2:5"},
	)
	runReplayCases(t, cases)
}

// TestReplayValues passes values of every type from a result to an argument,
// which compares every bit but those of a NaN, and prints them (18.2).
func TestReplayValues(t *testing.T) {
	t.Parallel()
	type value struct{ text, printed string }
	same := func(texts ...string) (vs []value) {
		for _, s := range texts {
			vs = append(vs, value{s, s})
		}
		return vs
	}
	for typ, tc := range map[string]struct {
		good []value
		bad  []string // values of the record that are none of the type
	}{
		"i8":   {same("-128", "-127", "-1", "0", "1", "127"), []string{"-129", "128", "255", "true", "nan", "0x00000000"}},
		"i16":  {same("-32768", "-1", "0", "32767"), []string{"-32769", "32768", "65535"}},
		"i32":  {same("-2147483648", "-1", "0", "2147483647"), []string{"-2147483649", "2147483648", "4294967295", "0x00000000"}},
		"i64":  {same("-9223372036854775808", "-1", "0", "9223372036854775807"), []string{"9223372036854775808", "18446744073709551615", "0x0000000000000000", "false"}},
		"u8":   {same("0", "1", "254", "255"), []string{"-1", "256", "true", "nan"}},
		"u16":  {same("0", "65535"), []string{"-1", "65536"}},
		"u32":  {same("0", "4294967295"), []string{"-1", "4294967296"}},
		"u64":  {same("0", "9223372036854775808", "18446744073709551615"), []string{"-1", "-9223372036854775808", "0x0000000000000000"}},
		"bool": {same("true", "false"), []string{"0", "1", "nan"}},
		"f32": {[]value{
			{"nan", "nan"}, {"0x7f800000", "inf"}, {"0xff800000", "-inf"}, {"0x00000000", "0"}, {"0x80000000", "-0"},
			{"0x00000001", "1.40129846e-45"}, {"0x80000001", "-1.40129846e-45"}, {"0x007fffff", "1.17549421e-38"},
			{"0x00800000", "1.17549435e-38"}, {"0x7f7fffff", "3.40282347e+38"}, {"0x3dcccccd", "0.100000001"}, {"0xbf800000", "-1"},
		}, []string{"0", "1", "true", "0x3ff0000000000000", "0x0000000000000000"}},
		"f64": {[]value{
			{"nan", "nan"}, {"0x7ff0000000000000", "inf"}, {"0xfff0000000000000", "-inf"}, {"0x0000000000000000", "0"}, {"0x8000000000000000", "-0"},
			{"0x0000000000000001", "4.9406564584124654e-324"}, {"0x800fffffffffffff", "-2.2250738585072009e-308"},
			{"0x7fefffffffffffff", "1.7976931348623157e+308"}, {"0x3fb999999999999a", "0.10000000000000001"},
		}, []string{"0", "1", "false", "0x3f800000", "0x00000000"}},
	} {
		src := fmt.Sprintf(`extern "get" fn ask() -> %[1]s

extern "put" fn say(x: %[1]s)

fn main() {
    let x = ask()
    print(x)
    let kept = [x, x]
    say(kept[1])
}
`, typ)
		for _, v := range tc.good {
			out, stop := replaySrc(t, src, recordOf(src, "call get = "+v.text+"\ncall put "+v.text+" =\n"))
			if out != v.printed+"\n" || stop != nil {
				t.Errorf("%s %s: output %q, stop %q", typ, v.text, out, place(stop))
			}
		}
		for _, text := range tc.bad {
			if out, stop := replaySrc(t, src, recordOf(src, "call get = "+text+"\n")); out != "" || place(stop) != "R0601 6:13" {
				t.Errorf("%s %s: output %q, stop %q, want R0601", typ, text, out, place(stop))
			}
		}
	}
}

// TestReplayFloatArguments checks when arguments are the same (18.4): every NaN
// equals every other, whatever made it, and -0.0 differs from 0.0.
func TestReplayFloatArguments(t *testing.T) {
	t.Parallel()
	const src = `extern "put" fn say(x: %s)

fn main() {
    let zero: %s = 0.0
    say(%s)
}
`
	for _, tc := range []struct {
		arg, f32, f64 string
		fits          bool
	}{
		{"zero / zero", "nan", "nan", true},
		{"-(zero / zero)", "nan", "nan", true},
		{"zero", "nan", "nan", false},
		{"zero", "0x00000000", "0x0000000000000000", true},
		{"-zero", "0x80000000", "0x8000000000000000", true},
		{"-zero", "0x00000000", "0x0000000000000000", false},
		{"zero", "0x80000000", "0x8000000000000000", false},
		{"zero / zero", "0x7f800000", "0x7ff0000000000000", false},
		{"1.0 / zero", "0x7f800000", "0x7ff0000000000000", true},
		{"1.0", "0x3f800000", "0x3ff0000000000000", true},
		{"1.0", "0x3f800001", "0x3ff0000000000001", false},
		{"1.0", "0x3ff0000000000000", "0x3f800000", false}, // the other type
		{"1.0", "1", "1", false},
	} {
		for typ, text := range map[string]string{"f32": tc.f32, "f64": tc.f64} {
			want := "R0601 5:5"
			if tc.fits {
				want = ""
			}
			s := fmt.Sprintf(src, typ, typ, tc.arg)
			if _, stop := replaySrc(t, s, recordOf(s, "call put "+text+" =\n")); place(stop) != want {
				t.Errorf("%s %s against %s: stop %q, want %q", typ, tc.arg, text, place(stop), want)
			}
		}
	}
	// No bits of a NaN reach a record, whatever they are.
	for _, bits := range []uint64{0x7f800001, 0x7fc00000, 0xffc00000, 0xffffffff} {
		if got := formatRecorded(TypeF32, Value{u: bits}); got != "nan" {
			t.Errorf("f32 %#x is written %s", bits, got)
		}
	}
	for _, bits := range []uint64{0x7ff0000000000001, 0x7ff8000000000000, 0xfff8000000000000, math.MaxUint64} {
		if got := formatRecorded(TypeF64, Value{u: bits}); got != "nan" {
			t.Errorf("f64 %#x is written %s", bits, got)
		}
	}
}

// TestReplayLongestLine replays the longest line that fits a call: a name of
// 255 characters (4.8), 127 parameters (12.6) and the longest values.
func TestReplayLongestLine(t *testing.T) {
	t.Parallel()
	const least = "-9223372036854775808"
	name := strings.Repeat("n", 255)
	params := make([]string, 127)
	for i := range params {
		params[i] = fmt.Sprintf("p%d: i64", i)
	}
	src := fmt.Sprintf("extern \"%s\" fn f(%s) -> i64\n\nfn main() {\n    let x: i64 = %s\n    print(f(%s))\n}\n",
		name, strings.Join(params, ", "), least, strings.Join(strings.Split(strings.Repeat("x", 127), ""), ", "))
	line := "call " + name + strings.Repeat(" "+least, 127) + " = " + least + "\n"
	runReplayCases(t, []replayCase{
		{"fits", src, line, least + "\n", ""},
		{"last argument differs", src, strings.Replace(line, "8 =", "7 =", 1), "", "R0601 5:11"},
		{"one argument more", src, strings.Replace(line, " =", " 1 =", 1), "", "R0601 5:11"},
	})
}

// TestReplayOtherProgram checks that a wrong hash is no error, and that the
// message of R0601 and R0602, and of no other stop, speaks of it (18.4).
func TestReplayOtherProgram(t *testing.T) {
	t.Parallel()
	const note = "not the one that was recorded"
	for _, tc := range []struct{ name, src, body, stop string }{
		{"fits", exampleSrc, exampleBody, ""},
		{"no line", exampleSrc, "", "R0601 6:11"},
		{"misfit", exampleSrc, "clock 1\n", "R0601 6:11"},
		{"left", exampleSrc, exampleBody + "clock 1\n", "R0602 5:4"},
		{"other stop", "fn main() {\n    assert(false)\n}\n", "", "R0301 2:5"},
	} {
		for _, other := range []bool{false, true} {
			record := recordOf(tc.src, tc.body)
			if other {
				record = testHead + tc.body
			}
			_, stop := replaySrc(t, tc.src, record)
			if place(stop) != tc.stop {
				t.Errorf("%s, other program %v: stop %q, want %q", tc.name, other, place(stop), tc.stop)
				continue
			}
			want := other && strings.HasPrefix(tc.stop, "R060")
			if stop != nil && (strings.Contains(stop.Msg, note) != want || strings.Contains(stop.Msg, "\n")) {
				t.Errorf("%s, other program %v: message %q", tc.name, other, stop.Msg)
			}
		}
	}
	// The hash is that of the bytes of the file, a final comment included.
	rec, err := openRecord(t, exampleSrc+"// x\n", recordOf(exampleSrc, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	if !rec.otherProgram {
		t.Error("a changed comment gives the same hash")
	}
}

// TestReplayUsesCopy checks that a run does not depend on the file after the
// check (18.1), that the copy is whole, and that none is left behind.
func TestReplayUsesCopy(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	path := filepath.Join(t.TempDir(), "a.rec")
	const incomplete = "call abs"
	if err := os.WriteFile(path, []byte(recordOf(exampleSrc, exampleBody+incomplete)), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecord(path, []byte(exampleSrc))
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	if err := os.WriteFile(path, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	stop := Run(mustCheck(t, exampleSrc), RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	if out.String() != "3\n1.5\n" || place(stop) != "R0602 5:4" {
		t.Errorf("output %q, stop %q", out.String(), place(stop))
	}
	if _, err := openRecord(t, exampleSrc, "no record"); err == nil {
		t.Error("no record: accepted")
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("left in the temporary directory: %v, %v", left, err)
	}
}

// TestReplayUnreadableCopy checks the stop if the copy cannot be read (19.5).
func TestReplayUnreadableCopy(t *testing.T) {
	t.Parallel()
	for _, src := range []string{exampleSrc, "fn main() {}\n"} {
		rec, err := openRecord(t, src, recordOf(src, ""))
		if err != nil {
			t.Fatal(err)
		}
		rec.Close()
		if stop := Run(mustCheck(t, src), RunOptions{Replay: rec}); stop == nil || !stop.IsReadErr || stop.Code != "" {
			t.Errorf("stop %s, want a read error", place(stop))
		}
	}
}

// TestRecordKindsFailLoudly: a type that no external function has is a bug.
func TestRecordKindsFailLoudly(t *testing.T) {
	t.Parallel()
	for _, typ := range []*Type{TypeStr, TypeArena, NewArrayType(TypeI32, 2), NewOptionType(TypeI32), NewDistinctType("D", TypeI32)} {
		mustPanic(t, "format", func() { formatRecorded(typ, Value{}) })
		mustPanic(t, "parse", func() { parseRecorded(typ, "1") })
	}
	mustPanic(t, "state", func() { lineState(-1).next("1", false) })
}

// bigRecord gives head and then piece again and again up to size bytes, and
// calls at with the number of bytes given so far.
type bigRecord struct {
	head, piece string
	n, size     int
	at          func(n int)
}

func (b *bigRecord) Read(p []byte) (int, error) {
	b.at(b.n)
	if b.n >= b.size {
		return 0, io.EOF
	}
	for i := range p {
		if b.n < len(b.head) {
			p[i] = b.head[b.n]
		} else {
			p[i] = b.piece[(b.n-len(b.head))%len(b.piece)]
		}
		b.n++
	}
	return len(p), nil
}

// TestRecordMemory checks that the memory for a record does not grow with its
// size (12.6): many lines, one line of many values, and one endless part.
func TestRecordMemory(t *testing.T) {
	useStandardGC(t)
	const size = 24 << 20
	for name, b := range map[string]*bigRecord{
		"lines":      {head: testHead, piece: "call abs -3 = 3\n"},
		"values":     {head: testHead + "call f", piece: " 0x3f800000"},
		"xhex_lines": {head: testHead, piece: "call f = x" + strings.Repeat("00", 512) + "\n"},
		"xhex_word":  {head: testHead + "call f = x", piece: "00"},
		"part":       {head: testHead, piece: "x"},
	} {
		var first, most uint64
		next := 1 << 20
		b.size, b.at = size, func(n int) {
			if n < next {
				return
			}
			next += 4 << 20
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if first == 0 {
				first = m.HeapAlloc
			}
			most = max(most, m.HeapAlloc)
		}
		if _, err := checkRecord(b); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if first == 0 || most > first+1<<20 {
			t.Errorf("%s: the heap grew from %d to %d bytes", name, first, most)
		}
	}
}

// TestOpenRecordMemory checks the same for the check and the copy together
// (18.1). A long incomplete line of one part needs no memory at all for what it
// holds, so the sum of all requests tells, whatever the collector does.
func TestOpenRecordMemory(t *testing.T) {
	const size = 8 << 20
	path := filepath.Join(t.TempDir(), "a.rec")
	if err := os.WriteFile(path, []byte(testHead), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil { // the rest is zero bytes
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rec, err := OpenRecord(path, nil)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	if info, err := rec.file.Stat(); err != nil || info.Size() != size {
		t.Errorf("the copy is not whole: %v, %v", info, err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("OpenRecord asked for %d bytes for a record of %d", got, size)
	}
}

// TestReplayManyLines replays many calls, with the memory of a few.
func TestReplayManyLines(t *testing.T) {
	useStandardGC(t)
	const calls = 200000
	src := fmt.Sprintf("extern \"get\" fn ask(x: i64) -> i64\n\nfn main() {\n    var sum: i64 = 0\n    for i in 0..%d {\n        sum += ask(i)\n    }\n    print(sum)\n}\n", calls)
	var body strings.Builder
	for i := range calls {
		fmt.Fprintf(&body, "call get %d = %d\n", i, i%7)
	}
	var sum int
	for i := range calls {
		sum += i % 7
	}
	rec, err := openRecord(t, src, recordOf(src, body.String()))
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	cp := mustCheck(t, src)
	var before, after runtime.MemStats
	var out string
	runtime.GC()
	runtime.ReadMemStats(&before)
	stop := Run(cp, RunOptions{Replay: rec, WriteLine: func(b []byte) error {
		out = string(b)
		runtime.GC()
		runtime.ReadMemStats(&after)
		return nil
	}})
	if stop != nil || out != strconv.Itoa(sum)+"\n" {
		t.Fatalf("output %q, stop %q, want %d", out, place(stop), sum)
	}
	if after.HeapAlloc > before.HeapAlloc+1<<20 {
		t.Errorf("the heap grew from %d to %d bytes", before.HeapAlloc, after.HeapAlloc)
	}
}

// The record of 18.2, 18.4 and 27.4 once more, as a pattern, for FuzzRecord.
// What it takes for a value is checked by wantValue.
var (
	valuePat  = `(?:true|false|nan|none|#[1-9][0-9]*|x(?:[0-9a-f]{2})*|0|-?[1-9][0-9]*|0x[0-9a-f]{8}|0x[0-9a-f]{16})`
	recordPat = regexp.MustCompile(`\Achidoli-record v0\.1\.0\nprogram [0-9a-f]{64}\n(?:(?:clock ` + valuePat +
		`|call [A-Za-z_][A-Za-z0-9_]{0,254}(?: ` + valuePat + `)* =(?: ` + valuePat + `)*)\n)*[^\n]*\z`)
	numberPat = regexp.MustCompile(`[ ](-?[0-9][0-9a-fx]*|#[1-9][0-9]*)`)
)

// wantValue checks the range of a number that valuePat takes.
func wantValue(s string) bool {
	if digits, ok := strings.CutPrefix(s, "#"); ok {
		n, err := strconv.ParseInt(digits, 10, 64)
		return err == nil && n >= 1
	}
	if digits, ok := strings.CutPrefix(s, "0x"); ok {
		u, err := strconv.ParseUint(digits, 16, 64)
		if err != nil {
			return false
		}
		if len(digits) == 8 {
			return u&0x7fffffff <= 0x7f800000
		}
		return u&0x7fffffffffffffff <= 0x7ff0000000000000
	}
	n, ok := new(big.Int).SetString(s, 10)
	least := new(big.Int).Lsh(big.NewInt(-1), 63)
	limit := new(big.Int).Lsh(big.NewInt(1), 64)
	return ok && n.Cmp(least) >= 0 && n.Cmp(limit) < 0
}

func wantRecord(record string) bool {
	if !recordPat.MatchString(record) {
		return false
	}
	lines := strings.SplitAfter(record, "\n")
	// Without the first two lines and the incomplete one.
	for _, line := range lines[2 : len(lines)-1] {
		for _, m := range numberPat.FindAllStringSubmatch(line, -1) {
			if !wantValue(m[1]) {
				return false
			}
		}
	}
	return true
}

// FuzzRecord checks that the reader accepts exactly the records of 18.2, and
// that a replay of an accepted one gives the output and stop of 18.4.
func FuzzRecord(f *testing.F) {
	for _, body := range []string{
		"", "clock 2\ncall f2 5 true = 3\ncall done =\n", "clock 2\ncall f2 5 true = 3\ncall done =\nclock", "clock 2\ncall f2 5 true",
		"clock -0\n", "clock 18446744073709551616\n", "clock -9223372036854775809\n", "call f = 0x7f800001\n", "call f 0xfff0000000000000 nan = false\n",
		"call f = 1 2\n", "call f = none #1 x x00\n", "clock none\n", "clock #0\n", "clock #9223372036854775807\n", "clock #9223372036854775808\n", "clock x0\n", "call f  =\n", "call 1 =\n", "\n", "clock 1\r\n", "call f 1\n", "clock 1\nprogram " + testHash + "\n",
		// Replays that end in each way of 18.4.
		"clock -9223372036854775808\ncall f2 5 true = 255\ncall done =\n", "clock 9223372036854775808\n", "clock 0x0000000000000002\n",
		"clock 2\ncall f2 5 true = 256\n", "clock 2\ncall f2 5 true = -1\n", "clock 2\ncall f2 5 true =\n", "clock 2\ncall f2 5 false = 3\n",
		"clock 2\ncall f2 5 true = 3\ncall done = 0\n", "clock 2\ncall f2 5 true = 3\ncall done =\nclock 2\n", "clock 2\ncall f2 5 true = 3\ncall done =",
	} {
		f.Add(testHead + body)
	}
	f.Add("")
	f.Add("chidoli-record v0.0.7\nprogram " + testHash + "\n")
	cp := mustCheck(f, replayMixedSrc)
	f.Fuzz(func(t *testing.T, record string) {
		hash, err := checkRecord(strings.NewReader(record))
		if want := wantRecord(record); (err == nil) != want {
			t.Fatalf("error %v, want accepted %v: %q", err, want, record)
		}
		if err != nil {
			return
		}
		rec, err := newRecord(strings.NewReader(record), hash, DefaultRecordVersion)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		stop := Run(cp, RunOptions{Replay: rec, WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		}})
		wantOut, wantStop := replayMixedOracle(record)
		if out.String() != wantOut || place(stop) != wantStop {
			t.Fatalf("output %q, stop %q, want %q, %q: %q", out.String(), place(stop), wantOut, wantStop, record)
		}
	})
}

// replayMixedOracle gives what a replay of record, which passed the check of
// 18.4, gives for replayMixedSrc: the output and the stop (18.4).
func replayMixedOracle(record string) (out, stop string) {
	_, rest, _ := strings.Cut(record, "\n")
	_, rest, _ = strings.Cut(rest, "\n")
	// next takes the next line; it is false if there is none or the line is
	// incomplete.
	next := func() (string, bool) {
		line, after, complete := strings.Cut(rest, "\n")
		rest = after
		return line, complete
	}
	out = "1\n"
	line, ok := next()
	value, isClock := strings.CutPrefix(line, "clock ")
	if _, err := strconv.ParseInt(value, 10, 64); !ok || !isClock || err != nil {
		return out, "R0601 7:13"
	}
	out += value + "\n"
	line, ok = next()
	value, isTwo := strings.CutPrefix(line, "call f2 5 true = ")
	if _, err := strconv.ParseUint(value, 10, 8); !ok || !isTwo || err != nil {
		return out, "R0601 9:13"
	}
	out += value + "\n"
	if line, ok = next(); !ok || line != "call done =" {
		return out, "R0601 11:5"
	}
	out += "4\n"
	if rest != "" {
		return out, "R0602 5:4"
	}
	return out, ""
}
