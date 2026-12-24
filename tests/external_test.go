package tests

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const (
	recordName       = "run.rec"
	cutRecordName    = "cut.rec"
	misfitRecordName = "misfit.rec"
	// misfitLine stands for the first call line in misfit.rec. No program declares
	// a function of that name (4.8), so the call that takes it stops (18.4).
	misfitLine = "call chd_not_recorded =\n"
)

// replayer is an implementation that replays records.
type replayer struct {
	name, bin string
	args      []string // what stands before the source file
}

// replayers gives the implementations that r replays records of the current
// version with: the compiler and, if there is one, the interpreter.
func (r testRunner) replayers() []replayer {
	return r.replayersFor(currentVersion())
}

// replayersFor gives the implementations that r replays records of
// recordVersion with: the compiler and, if there is one, the interpreter.
// For an older recordVersion, the interpreter is built once per test process
// with -ldflags "-X main.recordVersion=<recordVersion>".
func (r testRunner) replayersFor(recordVersion string) []replayer {
	comp := replayer{name: "compiler", bin: r.bin, args: []string{"run"}}
	if r.sanitize == sanitizeUBSan {
		comp.args = append(comp.args, "--sanitize")
	}
	all := []replayer{comp}
	if r.interp != "" {
		bin := r.interp
		if recordVersion != "" && recordVersion != currentVersion() {
			if r.interpForVersion != nil {
				bin = r.interpForVersion(recordVersion)
			} else {
				built, err := interpBinForVersion(recordVersion)
				if err != nil {
					panic(err)
				}
				bin = built
			}
		}
		all = append(all, replayer{name: "interpreter", bin: bin})
	}
	return all
}

// replay runs the program with the results of a record, without --virtual-clock (18.1).
func (r testRunner) replay(p replayer, workDir, source, record string) execResult {
	args := append(append([]string{}, p.args...), source, "--replay", record)
	return r.execCmd(workDir, p.bin, args...)
}

// recordRun runs the program on the compiler with --record into workDir/run.rec,
// and with the options in extra after the others.
func (r testRunner) recordRun(workDir, source string, extra ...string) execResult {
	args := []string{"run"}
	if r.sanitize == sanitizeUBSan {
		args = append(args, "--sanitize")
	}
	args = append(args, source, "--virtual-clock", "--record", recordName)
	return r.execCmd(workDir, r.bin, append(args, extra...)...)
}

// recordLineRe matches the lines that 18.2 of v0.0.5 writes after the first two,
// and recordLineV006Re those of v0.0.6 (18.2, 27.4). Every call of a conformance
// test returns (15.3), so no line lacks its end.
var recordLineRe, recordLineV006Re = func() (*regexp.Regexp, *regexp.Regexp) {
	const integer = `(?:0|-?[1-9][0-9]*)`
	const value = `(?:` + integer + `|true|false|nan|0x[0-9a-f]{8}|0x[0-9a-f]{16})`
	const hexBytes = `x(?:[0-9a-f]{2})*`
	const resID = `#[1-9][0-9]*`
	const v6Arg = `(?:` + value + `|` + hexBytes + `|` + resID + `)`
	const v6Res = `(?:` + value + `|` + resID + `|none)`
	v5 := regexp.MustCompile(`^(?:clock ` + integer + `|call [A-Za-z_][A-Za-z0-9_]{0,254}(?: ` + value + `)* =(?: ` + value + `)?)$`)
	v6 := regexp.MustCompile(`^(?:clock ` + integer + `|call [A-Za-z_][A-Za-z0-9_]{0,254}(?: ` + v6Arg + `)* =(?: ` + v6Res + `)?(?: ` + hexBytes + `)*)$`)
	return v5, v6
}()

// recordValuesFit reports whether every value of a line that matches recordLineRe
// or recordLineV006Re is one that 18.2 (or 27.4) writes: after clock an i64,
// otherwise an integer of some type, a resource number from 1 to 2^63 - 1, and
// no bits of a NaN. Because the line alone does not give the types, the NaN
// bits inside x... and the order of resource numbers are left to the replay on
// the interpreter.
func recordValuesFit(line string) bool {
	parts := strings.Fields(line)
	if parts[0] == "clock" {
		_, err := strconv.ParseInt(parts[1], 10, 64)
		return err == nil
	}
	for _, part := range parts[2:] {
		if digits, ok := strings.CutPrefix(part, "0x"); ok {
			bits, err := strconv.ParseUint(digits, 16, 64)
			if err != nil {
				return false
			}
			value := math.Float64frombits(bits)
			if len(digits) == 8 {
				value = float64(math.Float32frombits(uint32(bits)))
			}
			if math.IsNaN(value) {
				return false
			}
		} else if digits, ok := strings.CutPrefix(part, "#"); ok {
			n, err := strconv.ParseInt(digits, 10, 64)
			if err != nil || n < 1 {
				return false
			}
		} else if part[0] == '-' || part[0] >= '0' && part[0] <= '9' {
			_, signed := strconv.ParseInt(part, 10, 64)
			_, unsigned := strconv.ParseUint(part, 10, 64)
			if signed != nil && unsigned != nil {
				return false
			}
		}
	}
	return true
}

// recordHeadForModules gives the first two lines of a record of a program in
// 23.3 module order for the given record version (18.2, 23.14).
func recordHeadForModules(version string, modules []programModule) string {
	if version == "v0.0.5" || version == "v0.0.4" {
		sum := sha256.Sum256(modules[0].src)
		return fmt.Sprintf("chidoli-record %s\nprogram %x\n", version, sum)
	}
	var b strings.Builder
	for _, m := range modules {
		sum := sha256.Sum256(m.src)
		if m.name == "" {
			fmt.Fprintf(&b, "%x\n", sum)
		} else {
			fmt.Fprintf(&b, "%x %s\n", sum, m.name)
		}
	}
	total := sha256.Sum256([]byte(b.String()))
	return fmt.Sprintf("chidoli-record %s\nprogram %x\n", version, total)
}

// recordHeadFor gives the first two lines of a record of the source for the
// given record version (18.2, 23.14).
func recordHeadFor(version string, source []byte) string {
	return recordHeadForModules(version, []programModule{{src: source}})
}

// recordHead gives the first two lines of a record of the source for the
// current version (18.2).
func recordHead(source []byte) string {
	return recordHeadFor(currentVersion(), source)
}

// beforeFirstSuite is the version before the oldest one in suiteVersions.
const beforeFirstSuite = "v0.0.4"

// versionBefore returns the record version immediately before version in
// suiteVersions, or beforeFirstSuite for the oldest one, for building a record of an
// older version that 18.4 refuses.
func versionBefore(version string) string {
	for i, v := range suiteVersions {
		if v == version {
			if i > 0 {
				return suiteVersions[i-1]
			}
			return beforeFirstSuite
		}
	}
	return beforeFirstSuite
}

// checkRecordForm checks that the compiler wrote the record of the source for
// the current version as 18.2 says.
func checkRecordForm(record string, source []byte) error {
	return checkRecordFormFor(currentVersion(), record, source)
}

// checkRecordFormFor checks that the compiler wrote the record of the source
// for the given record version as 18.2 says.
func checkRecordFormFor(version, record string, source []byte) error {
	return checkRecordFormForModules(version, record, []programModule{{src: source}})
}

// checkRecordFormForModules checks that the compiler wrote the record of a
// program (in 23.3 module order) for the given record version as 18.2, 23.14,
// and (from v0.0.6 on) 27.4 say.
func checkRecordFormForModules(version, record string, modules []programModule) error {
	head := recordHeadForModules(version, modules)
	body, ok := strings.CutPrefix(record, head)
	if !ok {
		return fmt.Errorf("the record does not begin with %q (18.2): %q", head, firstLines(record, 2))
	}
	if body == "" {
		return nil
	}
	if !strings.HasSuffix(body, "\n") {
		return errors.New("the record ends with an incomplete line, but every call returned (18.3)")
	}
	lineRe := recordLineV006Re
	if version == "v0.0.5" || version == "v0.0.4" {
		lineRe = recordLineRe
	}
	for i, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if !lineRe.MatchString(line) || !recordValuesFit(line) {
			return fmt.Errorf("line %d of the record has no form of 18.2: %q", i+3, line)
		}
	}
	return nil
}

// cutBeforeFirstCall gives the record without its first call line and what
// follows, and the name in C on that line. If there is none, name is empty.
func cutBeforeFirstCall(record string) (cut, name string) {
	before, after, found := strings.Cut(record, "\ncall ")
	if !found {
		return record, ""
	}
	name, _, _ = strings.Cut(after, " ")
	return before + "\n", name
}

var (
	externDeclRe = regexp.MustCompile(`(?m)^(?:pub )?extern "((?:[^"\\]|\\.)*)" fn ([a-z0-9_]+)\(`)
	callStartRe  = regexp.MustCompile(`^([a-z0-9_]+)\(`)
	modPrefixRe  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])([a-z][a-z0-9_]*)\.$`)
)

// decodeEscapes gives the value of the text of a valid string literal (2.14),
// which is the name in C that 4.8 compares.
func decodeEscapes(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			b.WriteByte(text[i])
			continue
		}
		i++
		switch text[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'u':
			digits, _, _ := strings.Cut(text[i+1:], "}") // "{" and the digits
			code, _ := strconv.ParseUint(strings.TrimPrefix(digits, "{"), 16, 32)
			b.WriteRune(rune(code))
			i += len(digits) + 1
		default: // \\ and \"
			b.WriteByte(text[i])
		}
	}
	return b.String()
}

// checkStopAtCall checks that stderr is one stop line with R0601 (18.4) at a call
// of the external function that has the given name in C, and gives its place.
func checkStopAtCall(stderr, baseName string, source []byte, cName string) (string, error) {
	return checkStopAtCallInModules(stderr, []programModule{{file: baseName, src: source}}, cName)
}

// checkStopAtCallInModules checks that stderr is one stop line with R0601 (18.4)
// at a call (in any module of modules, local or module-qualified) of the external
// function that has the given name in C, and returns its place ("line:col" for the
// main module, or "<file>:line:col" for another module).
func checkStopAtCallInModules(stderr string, modules []programModule, cName string) (string, error) {
	const head = "stop[R0601] "
	first := firstLine(stderr)
	if !strings.HasPrefix(first, head) {
		return "", fmt.Errorf("stderr first line does not start with %q", head+modules[0].file+":")
	}
	rest := strings.TrimPrefix(first, head)
	parts := strings.SplitN(rest, ":", 4)
	if len(parts) != 4 {
		return "", errors.New("the stop line has no line and column (13.2)")
	}
	file, lineStr, colStr := parts[0], parts[1], parts[2]
	var mod *programModule
	for i := range modules {
		if modules[i].file == file {
			mod = &modules[i]
			break
		}
	}
	if mod == nil {
		return "", fmt.Errorf("stderr first line does not start with %q", head+modules[0].file+":")
	}
	if err := checkStopDiagnostic(stderr, fmt.Sprintf("%s%s:%s:%s:", head, file, lineStr, colStr)); err != nil {
		return "", err
	}
	line, err1 := strconv.Atoi(lineStr)
	column, err2 := strconv.Atoi(colStr)
	lines := strings.Split(string(mod.src), "\n")
	if err1 != nil || err2 != nil || line < 1 || line > len(lines) || column < 1 || column > len(lines[line-1]) {
		return "", errors.New("the stop line has no place in the file")
	}
	text := lines[line-1]
	called := callStartRe.FindStringSubmatch(text[column-1:])
	if called == nil || strings.HasSuffix(text[:column-1], "fn ") {
		return "", fmt.Errorf("no call begins at %d:%d", line, column)
	}
	declSrc := mod.src
	if m := modPrefixRe.FindStringSubmatch(text[:column-1]); m != nil {
		targetName := m[1]
		declSrc = nil
		for i := range modules {
			if modules[i].name == targetName {
				declSrc = modules[i].src
				break
			}
		}
	}
	if declSrc != nil {
		for _, decl := range externDeclRe.FindAllStringSubmatch(string(declSrc), -1) {
			if decodeEscapes(decl[1]) == cName && decl[2] == called[1] {
				place := lineStr + ":" + colStr
				if mod.name != "" {
					place = mod.file + ":" + place
				}
				return place, nil
			}
		}
	}
	return "", fmt.Errorf("the call of %s at %d:%d is not one of the external function %q", called[1], line, column, cName)
}

// checkReachedCall checks a run of the interpreter without --replay that comes to a
// call of an external function (12.5): exit code 2, a message, and as standard output
// what the program prints before the call.
func (r testRunner) checkReachedCall(res execResult, hdr testHeader) error {
	if err := r.checkExecOK(res, 2, "run up to the first external call", nil); err != nil {
		return err
	}
	if res.stderr == "" {
		return errors.New(formatFailure("the interpreter wrote no message at the external call (12.5)", res, nil))
	}
	return checkOutputStart(res, hdr)
}

// checkOutputStart checks that a run that ended early printed the first lines of
// the expected output, whole ones, and nothing else.
func checkOutputStart(res execResult, hdr testHeader) error {
	if !strings.HasPrefix(hdr.stdout, res.stdout) || (res.stdout != "" && !strings.HasSuffix(res.stdout, "\n")) {
		return errors.New(formatFailure("stdout is not a start of the expected output", res, &hdr.stdout))
	}
	return nil
}

// firstExternCall is where the first call of an external function that a test makes
// stands, line:column of its name, and what the test prints before it (15.3). Both
// come from the specification, not from a run: the record cut off before its first
// call line stops every replay there (18.4).
type firstExternCall struct{ place, stdout string }

// firstExternCalls gives the first external call of every test whose run calls one.
// A later call of the same function stops the replays of the record cut off and of
// the record whose first call line does not fit alike, so only this tells it apart.
// Keys without a version prefix apply to every version in suiteVersions that has
// the file; version-prefixed keys override them for one version.
var firstExternCalls = map[string]firstExternCall{
	"10/extern_arguments_left_to_right_valid.chi": {"30:11", "2\n3\n0.5\n"},
	"10/extern_f32_valid.chi":                     {"25:11", ""},
	"10/extern_f64_valid.chi":                     {"25:11", ""},
	"10/extern_i32_valid.chi":                     {"24:11", ""},
	"10/extern_i64_valid.chi":                     {"17:11", ""},
	"10/extern_in_defer_valid.chi":                {"28:16", ""},
	"10/extern_in_expressions_valid.chi":          {"46:28", ""},
	"10/extern_in_loops_valid.chi":                {"13:9", ""},
	"10/extern_many_calls_valid.chi":              {"14:16", ""},
	"10/extern_mixed_types_valid.chi":             {"22:11", ""},
	"10/extern_name_escape_valid.chi":             {"9:11", ""},
	"10/extern_names_valid.chi":                   {"11:11", ""},
	"10/extern_no_parameters_valid.chi":           {"12:11", ""},
	"10/extern_no_result_valid.chi":               {"14:5", "1\n"},
	"10/extern_no_stack_cost_valid.chi":           {"14:11", ""},
	"10/extern_u32_u16_valid.chi":                 {"20:11", ""},
	"10/extern_with_clock_valid.chi":              {"18:11", "0\n"},
	"10/stop_extern_argument_in_defer.chi":        {"21:11", ""},
	"10/stop_extern_in_defer_not_run.chi":         {"13:11", ""},
	"10/stop_extern_index_after_calls.chi":        {"12:18", ""},
	"10/stop_extern_result_overflow.chi":          {"10:11", ""},
	"10/stop_extern_second_argument.chi":          {"13:17", "1\n"},
	"18/record_after_inner_main_valid.chi":        {"16:11", ""},
	"18/record_call_as_main_returns_valid.chi":    {"13:17", "1\n"},
	"18/record_clock_before_call_valid.chi":       {"16:11", "0\n1000\n"},
	"18/record_example_valid.chi":                 {"12:11", ""},
	"18/record_f32_values_valid.chi":              {"26:11", ""},
	"18/record_f64_values_valid.chi":              {"27:11", ""},
	"18/record_soa_clock_valid.chi":               {"24:23", ""},
	"18/record_soa_stop_oob_after_clock.chi":      {"18:15", ""},
	"18/stop_record_after_calls.chi":              {"17:48", ""},
	"v0.0.6/23/extern_same_c_name_run/main.chi":   {"11:13", ""},
	"v0.0.6/27/call_frexp_mut_i32_run.chi":        {"15:14", ""},
	"v0.0.6/27/call_modf_mut_f64_run.chi":         {"17:17", ""},
}

// firstCall gives the first external call of the test at relPath.
func (r testRunner) firstCall(relPath string) (firstExternCall, bool) {
	table := r.firstCalls
	if table == nil {
		table = firstExternCalls
	}
	if c, ok := table[relPath]; ok {
		return c, true
	}
	c, ok := table[versionRelativePath(relPath)]
	return c, ok
}

// runExternInterp runs a test that declares external functions on the interpreter
// alone (15.3). A test of firstExternCalls calls one: the run ends there with exit
// code 2 and exactly the output before it. Any other test calls none and is run as
// every other; runExternReplays sees from the record that it calls none.
func (r testRunner) runExternInterp(workDir, relPath string, hdr testHeader) error {
	baseName := filepath.Base(relPath)
	res := r.execCmd(workDir, r.bin, baseName, "--virtual-clock")
	want, ok := r.firstCall(relPath)
	if !ok {
		if err := r.checkRuntime(res, baseName, hdr); err != nil {
			return fmt.Errorf("no external call in firstExternCalls: %w", err)
		}
		return nil
	}
	if err := r.checkReachedCall(res, hdr); err != nil {
		return err
	}
	if res.stdout != want.stdout {
		return errors.New(formatFailure("stdout differs from the output before the first external call", res, &want.stdout))
	}
	return nil
}

// runExternReplays does what 15.3 asks for, beyond the run of every test, for a
// test that declares external functions.
func (r testRunner) runExternReplays(workDir, relPath string, modules []programModule, hdr testHeader) error {
	baseName := modules[0].file
	if err := r.checkRuntime(r.recordRun(workDir, baseName), baseName, hdr); err != nil {
		return fmt.Errorf("compiler with --record: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(workDir, recordName))
	if err != nil {
		return fmt.Errorf("compiler with --record: %w", err)
	}
	ver := versionOf(relPath)
	if err := checkRecordFormForModules(ver, string(raw), modules); err != nil {
		return err
	}
	replayers := r.replayersFor(ver)
	for _, p := range replayers {
		if err := r.checkRuntime(r.replay(p, workDir, baseName, recordName), baseName, hdr); err != nil {
			return fmt.Errorf("%s with --replay: %w", p.name, err)
		}
	}

	var plain execResult
	if r.interp != "" {
		plain = r.execCmd(workDir, r.interp, baseName, "--virtual-clock")
	}
	cut, cName := cutBeforeFirstCall(string(raw))
	want, wantCall := r.firstCall(relPath)
	if cName == "" && wantCall {
		return fmt.Errorf("the record has no call line, but the run calls an external function first at %s (15.3, 18.2)", want.place)
	}
	if cName == "" {
		if r.interp == "" {
			return nil
		}
		if err := r.checkRuntime(plain, baseName, hdr); err != nil {
			return fmt.Errorf("interpreter without --replay, no external call in the record: %w", err)
		}
		return nil
	}

	if err := os.WriteFile(filepath.Join(workDir, cutRecordName), []byte(cut), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, misfitRecordName), []byte(cut+misfitLine), 0o644); err != nil {
		return err
	}
	var firstPlace, firstOut string
	for i, p := range replayers {
		res := r.replay(p, workDir, baseName, cutRecordName)
		fail := func(err error) error {
			return fmt.Errorf("%s with the record cut off before its first call: %w", p.name, err)
		}
		if err := r.checkExecOK(res, 101, "run", nil); err != nil {
			return fail(err)
		}
		place, err := checkStopAtCallInModules(res.stderr, modules, cName)
		if err != nil {
			return fail(errors.New(formatFailure(err.Error(), res, nil)))
		}
		if err := checkOutputStart(res, hdr); err != nil {
			return fail(err)
		}
		// A call of that name can come later too: the first one is where the line
		// that stands for it does not fit (18.4).
		misfit := r.replay(p, workDir, baseName, misfitRecordName)
		if err := r.checkExecOK(misfit, 101, "run with a first call line that does not fit", nil); err != nil {
			return fail(err)
		}
		if first, _ := checkStopAtCallInModules(misfit.stderr, modules, cName); first != place {
			return fail(errors.New(formatFailure(fmt.Sprintf("it stops at %s, not at the first call, where a line that does not fit stops it", place), misfit, nil)))
		}
		if misfit.stdout != res.stdout {
			return fail(errors.New(formatFailure("stdout differs from that of the replay where the first call line does not fit", misfit, &res.stdout)))
		}
		if i == 0 {
			firstPlace, firstOut = place, res.stdout
		} else if place != firstPlace {
			return fail(fmt.Errorf("it stops at %s, the compiler at %s", place, firstPlace))
		} else if res.stdout != firstOut {
			return fail(errors.New(formatFailure("stdout differs from the compiler's", res, &firstOut)))
		}
	}
	// Both replays above can agree on the same later call; the first one is known.
	if !wantCall {
		return fmt.Errorf("%s calls %s, but firstExternCalls gives no first external call for it (15.3)", relPath, cName)
	}
	if firstPlace != want.place || firstOut != want.stdout {
		return fmt.Errorf("the replays of the record cut off stop at %s after %q, but the first external call is at %s after %q (15.3)",
			firstPlace, firstOut, want.place, want.stdout)
	}
	if r.interp == "" {
		return nil
	}
	if err := r.checkReachedCall(plain, hdr); err != nil {
		return fmt.Errorf("interpreter without --replay: %w", err)
	}
	if plain.stdout != firstOut {
		return errors.New(formatFailure("interpreter without --replay: stdout differs from that of the record cut off", plain, &firstOut))
	}
	return nil
}

// The sources of the fake implementations below. The second one calls no
// external function.
const (
	fakeCallSource = "// rule: 10.9\n// expect: run\n// stdout:\n// 0\n// 3\n// end\n" +
		"extern \"abs\" fn absolute(x: i32) -> i32\n\nextern \"labs\" fn other(x: i32)\n\n" +
		"fn main() {\n    print(clock_ns())\n    print(absolute(-3))\n    other(absolute(-4))\n}\n"
	fakeNoCallSource = "// rule: 10.9\n// expect: run\n// stdout:\n// 0\n// end\n" +
		"extern \"abs\" fn absolute(x: i32) -> i32\n\nfn main() {\n    print(clock_ns())\n}\n"
)

// TestExternHelperProcess is no test: it stands in for the compiler and the
// interpreter in TestRunnerExternal, with the one fault that CHIDOLI_FAKE_FAULT
// names, or none. It knows the two sources above and refuses arguments that 15.3
// does not ask for.
func TestExternHelperProcess(t *testing.T) {
	fault := os.Getenv("CHIDOLI_FAKE_FAULT")
	if os.Getenv("CHIDOLI_FAKE_HELPER") != "extern" {
		return
	}
	// The later version of TestRunnerExternalLaterVersion, which this process does not
	// get from its parent.
	if later := os.Getenv("CHIDOLI_FAKE_LATER_VERSION"); later != "" {
		suiteVersions = append(suiteVersions, later)
	}
	recordVersion := os.Getenv("CHIDOLI_FAKE_RECORD_VERSION")
	if recordVersion == "" {
		recordVersion = currentVersion()
	}
	_, args, _ := strings.Cut(strings.Join(os.Args, " "), " -- ")
	end := func(code int, stdout, stderr string) {
		fmt.Fprint(os.Stdout, stdout)
		fmt.Fprint(os.Stderr, stderr)
		os.Exit(code)
	}
	source, err := os.ReadFile("sample.chi")
	if err != nil {
		end(3, "", err.Error())
	}
	calls := string(source) == fakeCallSource
	fullOut, lines := "0\n", "clock 0\n"
	if calls {
		fullOut, lines = "0\n3\n", "clock 0\ncall abs -3 = 3\n"
	}
	is := func(name string) bool { return fault == name }
	impl, rest, _ := strings.Cut(args, " ")
	rest = strings.TrimPrefix(rest, "run --sanitize ")
	rest = strings.TrimPrefix(rest, "run ")
	if strings.HasPrefix(rest, "--record-version") {
		end(2, "", "usage error: unknown option --record-version\n")
	}
	if implVer, ok := strings.CutPrefix(impl, "interpreter:"); ok {
		impl = "interpreter"
		if strings.HasPrefix(rest, "sample.chi --replay ") && implVer != recordVersion {
			end(2, "", fmt.Sprintf("usage error: interpreter built for %s refused record of %s\n", implVer, recordVersion))
		}
	} else if impl == "interpreter" && strings.HasPrefix(rest, "sample.chi --replay ") && recordVersion != currentVersion() {
		end(2, "", fmt.Sprintf("usage error: interpreter built for %s refused record of %s\n", currentVersion(), recordVersion))
	}
	switch rest {
	case "sample.chi --virtual-clock --record run.rec":
		record := recordHeadFor(recordVersion, source) + lines
		switch fault {
		case "record_hash":
			record = recordHeadFor(recordVersion, []byte("other")) + lines
		case "record_incomplete":
			record = strings.TrimSuffix(record, "\n")
		case "record_form":
			record += "clock +1\n"
		case "record_v006_line":
			record = recordHeadFor(recordVersion, source) + "clock 0\ncall abs 0x4018000000000000 x00000000 = 0x3fe8000000000000 x03000000\n"
		case "record_v006_odd_hex":
			record = recordHeadFor(recordVersion, source) + "clock 0\ncall abs 0x4018000000000000 x0000000 = 0x3fe8000000000000 x03000000\n"
		case "record_no_call":
			record = recordHeadFor(recordVersion, source) + "clock 0\n"
		case "record_version_before":
			record = strings.Replace(record, recordVersion, versionBefore(recordVersion), 1)
		}
		if !is("record_missing") {
			if err := os.WriteFile("run.rec", []byte(record), 0o644); err != nil {
				end(3, "", err.Error())
			}
		}
		if is("record_exit") {
			end(1, fullOut, "")
		}
		if is("record_stdout") {
			end(0, fullOut+"1\n", "")
		}
		end(0, fullOut, "")
	case "sample.chi --replay run.rec":
		if is(impl + "_replay_stdout") {
			end(0, "0\n", "")
		}
		if is(impl + "_replay_stops") {
			end(101, fullOut, "stop[R0602] sample.chi:11:4: lines left\n")
		}
		end(0, fullOut, "")
	case "sample.chi --replay cut.rec":
		if cut, err := os.ReadFile("cut.rec"); err != nil || string(cut) != recordHeadFor(recordVersion, source)+"clock 0\n" {
			end(3, "", "the record is not cut off before its first call")
		}
		stop := "stop[R0601] sample.chi:13:11: no line left\n"
		switch {
		case is(impl + "_cut_goes_on"):
			end(0, fullOut, "")
		case is(impl + "_cut_code"):
			stop = strings.Replace(stop, "R0601", "R0602", 1)
		case is(impl+"_cut_place") || is("cut_place"):
			stop = strings.Replace(stop, "13:11", "12:11", 1)
		case is(impl + "_cut_declaration"):
			stop = strings.Replace(stop, "13:11", "7:17", 1)
		case is("cut_other_function"):
			stop = strings.Replace(stop, "13:11", "14:5", 1)
		case is("cut_later_call") || is("later_call_both"):
			stop = strings.Replace(stop, "13:11", "14:11", 1)
		case is("no_output_both"):
			end(101, "", stop)
		case is("cut_no_message"):
			stop = strings.Replace(stop, " no line left", "", 1)
		case is(impl + "_cut_stdout"):
			end(101, "", stop)
		case is("cut_stdout"):
			end(101, "0\n4\n", stop)
		}
		end(101, "0\n", stop)
	case "sample.chi --replay misfit.rec":
		if misfit, err := os.ReadFile("misfit.rec"); err != nil || string(misfit) != recordHeadFor(recordVersion, source)+"clock 0\n"+misfitLine {
			end(3, "", "the first call line is not replaced")
		}
		if is("misfit_stdout") || is("no_output_both") {
			end(101, "", "stop[R0601] sample.chi:13:11: does not fit\n")
		}
		if is("later_call_both") {
			end(101, "0\n", "stop[R0601] sample.chi:14:11: does not fit\n")
		}
		end(101, "0\n", "stop[R0601] sample.chi:13:11: does not fit\n")
	case "sample.chi --virtual-clock":
		if calls && !is("plain_goes_on") {
			switch fault {
			case "plain_exit":
				end(1, "0\n", "external call\n")
			case "plain_silent":
				end(2, "0\n", "")
			case "plain_stdout", "no_output_both":
				end(2, "", "external call\n")
			case "plain_more_stdout":
				end(2, "0\n5\n", "external call\n")
			}
			end(2, "0\n", "external call\n")
		}
		if is("plain_ends_early") {
			end(2, "0\n", "external call\n")
		}
		end(0, fullOut, "")
	case "build sample.chi --virtual-clock", "build sample.chi --virtual-clock --sanitize":
		self, err := os.Executable()
		if err != nil {
			end(3, "", err.Error())
		}
		script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestExternHelperProcess$ -- exe started\n",
			strings.ReplaceAll(self, "'", `'\''`))
		if err := os.WriteFile("sample", []byte(script), 0o755); err != nil {
			end(3, "", err.Error())
		}
		end(0, "", "")
	case "started":
		if is("exe_stdout") {
			end(0, "", "")
		}
		end(0, fullOut, "")
	}
	end(3, "", fmt.Sprintf("unexpected arguments %q", args))
}

// makeExternFake writes an executable that calls TestExternHelperProcess as impl.
func makeExternFake(t *testing.T, impl string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-"+impl)
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestExternHelperProcess$ -- %s \"$@\"\n",
		strings.ReplaceAll(self, "'", `'\''`), impl)
	// See makeFakeBin for the lock.
	syscall.ForkLock.RLock()
	err = os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestRunnerExternal checks that the runner accepts implementations that do what
// 15.3 says and sees each fault of one that does not.
func TestRunnerExternal(t *testing.T) {
	t.Parallel()
	compiler, interpreter := makeExternFake(t, "compiler"), makeExternFake(t, "interpreter")

	const (
		onCompiler = 1 << iota // the fault shows in the test of the compiler
		onInterp               // in that of the interpreter alone
		noCall                 // with the source that calls nothing
	)
	cases := []struct {
		fault, wantErr string
		where          int
	}{
		{"", "", onCompiler | onInterp},
		{"", "", onCompiler | onInterp | noCall},
		{"exe_stdout", "stdout mismatch", onCompiler},
		{"record_exit", "compiler with --record", onCompiler},
		{"record_stdout", "compiler with --record", onCompiler},
		{"record_missing", "compiler with --record", onCompiler},
		{"record_hash", "does not begin with", onCompiler},
		{"record_incomplete", "incomplete line", onCompiler},
		{"record_form", "no form of 18.2", onCompiler},
		{"record_v006_line", "", onCompiler},
		{"record_v006_odd_hex", "no form of 18.2", onCompiler},
		{"record_no_call", "the record has no call line", onCompiler},
		{"compiler_replay_stdout", "compiler with --replay", onCompiler},
		{"compiler_replay_stops", "compiler with --replay", onCompiler},
		{"interpreter_replay_stdout", "interpreter with --replay", onCompiler},
		{"interpreter_replay_stops", "interpreter with --replay", onCompiler | noCall},
		{"compiler_cut_goes_on", "exited with 0, want 101", onCompiler},
		{"interpreter_cut_goes_on", "exited with 0, want 101", onCompiler},
		{"compiler_cut_code", "does not start with", onCompiler},
		{"interpreter_cut_code", "does not start with", onCompiler},
		{"compiler_cut_place", "is not one of the external function", onCompiler},
		{"interpreter_cut_place", "is not one of the external function", onCompiler},
		{"cut_place", "is not one of the external function", onCompiler},
		{"cut_other_function", "is not one of the external function", onCompiler},
		{"cut_later_call", "not at the first call", onCompiler},
		{"later_call_both", "the first external call is at 13:11", onCompiler},
		{"no_output_both", "the first external call is at 13:11", onCompiler},
		{"misfit_stdout", "where the first call line does not fit", onCompiler},
		{"cut_no_message", "no space and message", onCompiler},
		{"compiler_cut_declaration", "no call begins", onCompiler},
		{"compiler_cut_stdout", "stdout differs", onCompiler},
		{"interpreter_cut_stdout", "stdout differs", onCompiler},
		{"cut_stdout", "not a start of the expected output", onCompiler},
		{"plain_exit", "exited with 1", onCompiler | onInterp},
		{"plain_silent", "no message", onCompiler | onInterp},
		{"plain_stdout", "stdout differs", onCompiler | onInterp},
		{"plain_more_stdout", "not a start of the expected output", onCompiler | onInterp},
		{"plain_goes_on", "exited with 0, want 2", onCompiler | onInterp},
		{"plain_ends_early", "no external call in the record", onCompiler | noCall},
		{"plain_ends_early", "no external call in firstExternCalls", onInterp | noCall},
	}
	for _, tc := range cases {
		source := []byte(fakeCallSource)
		if tc.where&noCall != 0 {
			source = []byte(fakeNoCallSource)
		}
		// The source that calls nothing has no first call.
		firstCalls := fakeFirstCalls
		if tc.where&noCall != 0 {
			firstCalls = map[string]firstExternCall{}
		}
		hdr, issues := parseTestHeader(source)
		if len(issues) > 0 {
			t.Fatal(issues)
		}
		name := fmt.Sprintf("%s_%d", tc.fault, tc.where)
		cur := currentVersion()
		env := []string{"CHIDOLI_FAKE_HELPER=extern", "CHIDOLI_FAKE_FAULT=" + tc.fault}
		if tc.where&onCompiler != 0 {
			for mode, sanitize := range map[string]sanitizeMode{"plain": sanitizeNone, "sanitize": sanitizeUBSan} {
				if sanitize != sanitizeNone && tc.fault != "" {
					continue
				}
				t.Run("compiler/"+mode+"/"+name, func(t *testing.T) {
					t.Parallel()
					r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, sanitize: sanitize, env: env, firstCalls: firstCalls}
					checkErrSubstr(t, r.runTest(t.TempDir(), cur+"/10/sample.chi", source, hdr), tc.wantErr)
				})
			}
		}
		if tc.where&onInterp != 0 {
			t.Run("interp/"+name, func(t *testing.T) {
				t.Parallel()
				r := testRunner{kind: implInterp, bin: interpreter, env: env, firstCalls: firstCalls}
				checkErrSubstr(t, r.runTest(t.TempDir(), cur+"/10/sample.chi", source, hdr), tc.wantErr)
			})
		}
	}

	// Without an interpreter the compiler is still tested alone.
	cur := currentVersion()
	hdr, _ := parseTestHeader([]byte(fakeCallSource))
	for fault, wantErr := range map[string]string{
		"": "", "compiler_cut_place": "is not one of the external function", "later_call_both": "the first external call is at",
		"record_no_call": "the record has no call line",
	} {
		env := []string{"CHIDOLI_FAKE_HELPER=extern", "CHIDOLI_FAKE_FAULT=" + fault}
		r := testRunner{kind: implCompiler, bin: compiler, env: env, firstCalls: fakeFirstCalls}
		checkErrSubstr(t, r.runTest(t.TempDir(), cur+"/10/sample.chi", []byte(fakeCallSource), hdr), wantErr)
	}

	// A test that calls an external function and has no first call given fails.
	env := []string{"CHIDOLI_FAKE_HELPER=extern", "CHIDOLI_FAKE_FAULT="}
	r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, env: env, firstCalls: map[string]firstExternCall{}}
	checkErrSubstr(t, r.runTest(t.TempDir(), cur+"/10/sample.chi", []byte(fakeCallSource), hdr), "gives no first external call")

	// A test of v0.0.5 refuses a call line with v0.0.6 words (27.4) or multiple values after '='.
	v5Env := []string{"CHIDOLI_FAKE_HELPER=extern", "CHIDOLI_FAKE_FAULT=record_v006_line", "CHIDOLI_FAKE_RECORD_VERSION=v0.0.5"}
	v5Runner := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, env: v5Env, firstCalls: fakeFirstCalls}
	checkErrSubstr(t, v5Runner.runTest(t.TempDir(), "v0.0.5/10/sample.chi", []byte(fakeCallSource), hdr), "no form of 18.2")
}

// fakeFirstCalls gives the first external call of fakeCallSource.
var fakeFirstCalls = map[string]firstExternCall{
	"10/sample.chi": {"13:11", "0\n"},
}

// laterVersionDir is a version after all others, which has external functions and
// records of its own.
const laterVersionDir = "v0.9.0"

// TestRunnerExternalLaterVersion checks that what the runner does for external
// functions comes from suiteVersions, not from the version of today: with a later
// version added, its tests take the path of 15.3 and its records begin with its own
// version (18.2). It changes suiteVersions, so it is not parallel: no parallel test
// runs before it ends.
func TestRunnerExternalLaterVersion(t *testing.T) {
	saved := suiteVersions
	prev := currentVersion()
	suiteVersions = append(append([]string{}, saved...), laterVersionDir)
	defer func() { suiteVersions = saved }()

	const wantHead = "chidoli-record v0.9.0\nprogram 6afcfe322b9592605c1f0939d7d0c427809ca840e429ce094adb49edafb30e5e\n"
	if got := recordHead([]byte("fn main() {}\n")); got != wantHead {
		t.Errorf("recordHead = %q, want %q", got, wantHead)
	}

	compiler, interpreter := makeExternFake(t, "compiler"), makeExternFake(t, "interpreter")
	prevInterp := makeExternFake(t, "interpreter:"+prev)
	olderInterp := makeExternFake(t, "interpreter:"+versionBefore(prev))
	interpByVer := func(ver string) string {
		if ver == prev {
			return prevInterp
		}
		return olderInterp
	}

	// For an older record version, replayersFor selects the version-specific
	// interpreter binary and passes no --record-version flag.
	for _, tc := range []struct {
		record  string
		wantBin string
	}{{prev, prevInterp}, {laterVersionDir, interpreter}} {
		all := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, interpForVersion: interpByVer}.replayersFor(tc.record)
		rp := all[len(all)-1]
		if rp.bin != tc.wantBin || len(rp.args) != 0 {
			t.Errorf("records of %s: replayer = (%q, %q), want (%q, nil)", tc.record, rp.bin, rp.args, tc.wantBin)
		}
	}

	hdr, _ := parseTestHeader([]byte(fakeCallSource))
	for _, tc := range []struct{ fault, wantErr string }{
		{"", ""},
		// Only the replays of 15.3 see these.
		{"later_call_both", "the first external call is at 13:11"},
		{"cut_later_call", "not at the first call"},
		{"record_version_before", "does not begin with"},
		{"compiler_replay_stdout", "compiler with --replay"},
		{"interpreter_replay_stdout", "interpreter with --replay"},
	} {
		env := []string{
			"CHIDOLI_FAKE_HELPER=extern",
			"CHIDOLI_FAKE_FAULT=" + tc.fault,
			"CHIDOLI_FAKE_LATER_VERSION=" + laterVersionDir,
		}
		r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, interpForVersion: interpByVer, env: env, firstCalls: fakeFirstCalls}
		err := r.runTest(t.TempDir(), laterVersionDir+"/10/sample.chi", []byte(fakeCallSource), hdr)
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("compiler, %s, fault %q: got error %v, want %q", laterVersionDir, tc.fault, err, tc.wantErr)
		}
	}
	// A test of the previous version replays with success when the helper uses that
	// version, which checks that runExternReplays selects the older-version interpreter binary.
	{
		env := []string{
			"CHIDOLI_FAKE_HELPER=extern",
			"CHIDOLI_FAKE_FAULT=",
			"CHIDOLI_FAKE_LATER_VERSION=" + laterVersionDir,
			"CHIDOLI_FAKE_RECORD_VERSION=" + prev,
		}
		r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, interpForVersion: interpByVer, env: env, firstCalls: fakeFirstCalls}
		if err := r.runTest(t.TempDir(), prev+"/10/sample.chi", []byte(fakeCallSource), hdr); err != nil {
			t.Errorf("compiler, previous version %s: unexpected error: %v", prev, err)
		}
	}
	// The fake interpreter built for the wrong version refuses a record of prev.
	{
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sample.chi"), []byte(fakeCallSource), 0o644); err != nil {
			t.Fatal(err)
		}
		env := []string{
			"CHIDOLI_FAKE_HELPER=extern",
			"CHIDOLI_FAKE_FAULT=",
			"CHIDOLI_FAKE_LATER_VERSION=" + laterVersionDir,
			"CHIDOLI_FAKE_RECORD_VERSION=" + prev,
		}
		r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, interpForVersion: interpByVer, env: env, firstCalls: fakeFirstCalls}
		curRes := r.replay(r.replayers()[1], dir, "sample.chi", recordName)
		if curRes.exitCode != 2 || !strings.Contains(curRes.stderr, "refused record of "+prev) {
			t.Errorf("current interp on %s record: exit=%d stderr=%q, want exit 2", prev, curRes.exitCode, curRes.stderr)
		}
		wrong := r.replay(r.replayersFor(versionBefore(prev))[1], dir, "sample.chi", recordName)
		if wrong.exitCode != 2 || !strings.Contains(wrong.stderr, "refused record of "+prev) {
			t.Errorf("older interp on %s record: exit=%d stderr=%q, want exit 2", prev, wrong.exitCode, wrong.stderr)
		}
	}
	// A test of the earlier version rejects a record whose header names the later version.
	{
		if got := versionOf(prev + "/10/sample.chi"); got != prev {
			t.Errorf("versionOf gives %q for a test of %s", got, prev)
		}
		env := []string{
			"CHIDOLI_FAKE_HELPER=extern",
			"CHIDOLI_FAKE_FAULT=",
			"CHIDOLI_FAKE_LATER_VERSION=" + laterVersionDir,
		}
		r := testRunner{kind: implCompiler, bin: compiler, interp: interpreter, env: env, firstCalls: fakeFirstCalls}
		checkErrSubstr(t, r.runTest(t.TempDir(), prev+"/10/sample.chi", []byte(fakeCallSource), hdr), "does not begin with")
	}
	// The interpreter alone accepts the end at the first external call only there,
	// and only with the output before it.
	for _, tc := range []struct{ fault, wantErr string }{{"", ""}, {"plain_stdout", "stdout differs"}} {
		env := []string{"CHIDOLI_FAKE_HELPER=extern", "CHIDOLI_FAKE_FAULT=" + tc.fault, "CHIDOLI_FAKE_LATER_VERSION=" + laterVersionDir}
		r := testRunner{kind: implInterp, bin: interpreter, env: env, firstCalls: fakeFirstCalls}
		for _, dir := range []string{laterVersionDir, prev} {
			err := r.runTest(t.TempDir(), dir+"/10/sample.chi", []byte(fakeCallSource), hdr)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("interpreter, %s, fault %q: got error %v, want %q", dir, tc.fault, err, tc.wantErr)
			}
		}
	}
}

// TestFirstExternCalls checks every entry of firstExternCalls against its test: a
// run or stop test, a call of one of its external functions at the place, and a
// start of its expected output before it.
func TestFirstExternCalls(t *testing.T) {
	t.Parallel()
	checkOne := func(relPath string, want firstExternCall) {
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			return
		}
		modules, err := loadProgramModules(relPath, raw)
		if err != nil {
			t.Errorf("%s: %v", relPath, err)
			return
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 || hdr.kind == expectCompileError || !programDeclaresExtern(modules) {
			t.Errorf("%s: not a run or stop test that declares external functions", relPath)
			return
		}
		stopLoc := modules[0].file + ":" + want.place
		if strings.Count(want.place, ":") == 2 {
			stopLoc = want.place
		}
		found := false
		for _, m := range modules {
			for _, decl := range externDeclRe.FindAllStringSubmatch(string(m.src), -1) {
				place, err := checkStopAtCallInModules(fmt.Sprintf("stop[R0601] %s: no line left\n", stopLoc), modules, decodeEscapes(decl[1]))
				found = found || err == nil && place == want.place
			}
		}
		if !found {
			t.Errorf("%s: no external call begins at %s", relPath, want.place)
		}
		if err := checkOutputStart(execResult{stdout: want.stdout}, hdr); err != nil {
			t.Errorf("%s: %q is no start of the expected output: %v", relPath, want.stdout, err)
		}
	}
	for key, want := range firstExternCalls {
		if versionOf(key) != "" {
			checkOne(key, want)
			continue
		}
		matched := 0
		for _, v := range suiteVersions {
			relPath := v + "/" + key
			if _, ok := firstExternCalls[relPath]; ok {
				continue
			}
			if _, err := os.Stat(relPath); err != nil {
				continue
			}
			matched++
			checkOne(relPath, want)
		}
		if matched == 0 {
			t.Errorf("%s: matches no test in suiteVersions", key)
		}
	}
}

func TestRecordHelpers(t *testing.T) {
	t.Parallel()
	source := []byte("fn main() {}\n")
	head := recordHead(source)
	longest := strings.Repeat("a", 255)

	for _, good := range []string{
		"", "clock 0\n", "clock -9223372036854775808\n", "call f =\n", "call _f1 = true\n",
		"call f 1 -1 nan 0x00000000 0x0123456789abcdef false = 18446744073709551615\n",
		"call " + longest + " =\n",
		// At the limits of 18.2; the neighbors beyond them are refused below.
		"clock 9223372036854775807\n", "call f = 9223372036854775807\n", "call f = 9223372036854775808\n",
		"call f 18446744073709551615 =\n", "call f -9223372036854775808 = -9223372036854775808\n",
		"call f 0x7f7fffff = 0x7f800000\n", "call f 0xff7fffff = 0xff800000\n", "call f 0x7fefffffffffffff = 0x7ff0000000000000\n",
		"call f 0xffefffffffffffff = 0xfff0000000000000\n", "call f 0x000000007fc00000 =\n",
		// v0.0.6 words and multiple out-values after '=' (18.2, 27.4).
		"call frexp 0x4018000000000000 x00000000 = 0x3fe8000000000000 x03000000\n",
		"call f x = x\n", "call level_open x61 = #1\n", "call level_read #1 x0000 = 2 x4543\n",
		"call f = #9223372036854775807\n", "call f = none\n",
		"call f x0123456789abcdef #1 = #2 xff\n",
	} {
		if err := checkRecordForm(head+good, source); err != nil {
			t.Errorf("checkRecordForm refused %q: %v", good, err)
		}
	}
	for _, bad := range []string{
		"clock 0", "\n", "clock\n", "clock 00\n", "clock -0\n", "clock +1\n", "clock true\n", "clock 0 \n", "clock  0\n", "clock 0\r\n",
		"call f\n", "call f = \n", "call f 1= 1\n", "call f 01 =\n", "call 1f =\n", "call f\t1 =\n",
		"call f 0x0 =\n", "call f 0xABCDEF01 =\n", "call f = -nan\n", "call " + longest + "a =\n", "other\n",
		"clock 9223372036854775808\n", "clock -9223372036854775809\n", "clock 18446744073709551615\n",
		"call f = 18446744073709551616\n", "call f 18446744073709551616 =\n", "call f = -9223372036854775809\n", "call f -9223372036854775809 =\n",
		"call f = 0x7f800001\n", "call f = 0x7fc00000\n", "call f 0x7fffffff =\n", "call f = 0xff800001\n", "call f = 0xffffffff\n",
		"call f = 0x7ff0000000000001\n", "call f = 0x7ff8000000000000\n", "call f 0x7fffffffffffffff =\n", "call f = 0xfff0000000000001\n", "call f = 0xffffffffffffffff\n",
		// Nearest wrong neighbors for v0.0.6 words (27.4).
		"call f x0 =\n", "call f = x0\n", "call f x000 =\n", "call f xAB =\n", "call f = xAB\n",
		"call frexp 0x4018000000000000 x0000000 = 0x3fe8000000000000 x03000000\n",
		"call f #0 =\n", "call f = #0\n", "call f #01 =\n", "call f = #01\n",
		"call f #9223372036854775808 =\n", "call f = #9223372036854775808\n",
		"call f # =\n", "call f #-1 =\n", "call f None =\n", "call f = None\n",
		"call f = 1 2\n", "call f x0123456789abcdef #1 none = #2 xff 0\n",
		"call f none =\n", "call f = #1 #2\n", "call f = x00 3\n",
	} {
		if err := checkRecordForm(head+bad, source); err == nil {
			t.Errorf("checkRecordForm accepted %q", bad)
		}
	}
	// v0.0.5 records refuse v0.0.6 words (27.4) and multiple values after '='.
	headV5 := recordHeadFor("v0.0.5", source)
	for _, good := range []string{
		"", "clock 0\n", "call f =\n", "call f 1 = 2\n",
	} {
		if err := checkRecordFormFor("v0.0.5", headV5+good, source); err != nil {
			t.Errorf("checkRecordFormFor(v0.0.5) refused %q: %v", good, err)
		}
	}
	for _, bad := range []string{
		"call f = 1 2\n", "call f x =\n", "call f x00 =\n", "call f = x00\n",
		"call f #1 =\n", "call f = #1\n", "call f none =\n", "call f = none\n",
		"call frexp 0x4018000000000000 x00000000 = 0x3fe8000000000000 x03000000\n",
	} {
		if err := checkRecordFormFor("v0.0.5", headV5+bad, source); err == nil {
			t.Errorf("checkRecordFormFor(v0.0.5) accepted %q", bad)
		}
	}
	if err := checkRecordForm(head, []byte("fn main() { }\n")); err == nil {
		t.Error("checkRecordForm accepted the hash of another program")
	}

	// 4.8 compares the value of the string, so escapes are decoded.
	if got, want := decodeEscapes(`a\\b\"c\n\t\u{61}\u{1F600}d`), "a\\b\"c\n\ta\U0001F600d"; got != want {
		t.Errorf("decodeEscapes = %q, want %q", got, want)
	}
	escaped := []byte("extern \"\\u{61}b\\u{73}\" fn absolute(x: i32) -> i32\n\nfn main() {\n    print(absolute(-3))\n}\n")
	if place, err := checkStopAtCall("stop[R0601] e.chi:4:11: no line left\n", "e.chi", escaped, "abs"); err != nil || place != "4:11" {
		t.Errorf("checkStopAtCall with an escape in the name in C = (%q, %v), want 4:11", place, err)
	}

	for _, tc := range []struct{ body, wantCut, wantName string }{
		{"", "", ""},
		{"clock 0\n", "clock 0\n", ""},
		{"call abs -3 = 3\nclock 0\n", "", "abs"},
		{"clock 0\nclock 1000\ncall f =\ncall g =\n", "clock 0\nclock 1000\n", "f"},
	} {
		cut, name := cutBeforeFirstCall(head + tc.body)
		if cut != head+tc.wantCut || name != tc.wantName {
			t.Errorf("cutBeforeFirstCall(%q) = (%q, %q), want (%q, %q)", tc.body, cut, name, head+tc.wantCut, tc.wantName)
		}
	}
}
