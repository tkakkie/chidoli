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

func (g *generator) runtime() (string, string) {
	if g.Hash == "" {
		return cRuntime, cEntry
	}
	header := RecordHeader + "program " + g.Hash + "\n"
	common := fmt.Sprintf("static const char chd_header[] = %s;\n", cString(header)) + cTrace
	if g.Replay {
		at := g.program.Decl("main").(*ast.Function).Name.Position
		finish := fmt.Sprintf("    if (chd_next() != EOF) chd_mismatch(\"R0602\", %d, %d, \"unused record lines\");\n", at.Line, at.Column)
		return cRuntime + common + cReplay, cStart + finish + cReturn + "int main(int argc, char **argv) {" + cSignals +
			"    if (argc != 2) _Exit(103);\n    chd_begin(argv[1]);\n" + cStackSetup
	}
	return cWriteStart + "chd_fd != STDERR_FILENO" + cWriteEnd + common + cRecord,
		cStart + cReturn + "int main(int argc, char **argv) {" + cSignals +
			"    if (argc != 2) _Exit(103);\n    (void)argv;\n    chd_begin();\n" + cStackSetup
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

// Arguments have already been evaluated. At most one wrapper uses this
// storage, and 127 values of at most 20 bytes plus separators and a
// 255-byte symbol fit. Replay formats exactly the same prefix.
const cTrace = `
static char chd_text[4096];
static size_t chd_len;
#define chd_add(...) do { \
    int n = snprintf(chd_text + chd_len, sizeof chd_text - chd_len, __VA_ARGS__); \
    if (n < 0 || (size_t)n >= sizeof chd_text - chd_len) _Exit(103); \
    chd_len += (size_t)n; \
} while (0)
static void chd_put_bool(bool v) { chd_add(" %s", v ? "true" : "false"); }
#define CHD_PUT_INT(bits) \
static void chd_put_i##bits(int##bits##_t v) { chd_add(" %" PRId64, (int64_t)v); } \
static void chd_put_u##bits(uint##bits##_t v) { chd_add(" %" PRIu64, (uint64_t)v); }
CHD_PUT_INT(8)
CHD_PUT_INT(16)
CHD_PUT_INT(32)
CHD_PUT_INT(64)
static void chd_put_f32(float v) {
    uint32_t bits;
    memcpy(&bits, &v, sizeof bits);
    if (isnan(v)) chd_add(" nan");
    else chd_add(" 0x%08" PRIx32, bits);
}
static void chd_put_f64(double v) {
    uint64_t bits;
    memcpy(&bits, &v, sizeof bits);
    if (isnan(v)) chd_add(" nan");
    else chd_add(" 0x%016" PRIx64, bits);
}
`

const cRecord = `
#include <fcntl.h>
#include <sys/stat.h>
// First extra file passed by execute in compiler/cmd/chidoli/build.go.
enum { chd_record = 3 };
static void chd_begin(void) {
    int chd_flags = fcntl(chd_record, F_GETFL);
    if (chd_flags < 0) _Exit(103);
    int chd_access = chd_flags & O_ACCMODE;
    if (chd_access != O_WRONLY && chd_access != O_RDWR) _Exit(103);
    struct stat chd_stat;
    if (fstat(chd_record, &chd_stat) < 0 || !S_ISREG(chd_stat.st_mode)) _Exit(103);
    if (fcntl(chd_record, F_SETFD, FD_CLOEXEC) < 0) _Exit(103);
    chd_write(chd_record, chd_header, sizeof chd_header - 1);
}
static void chd_part(void) {
    chd_write(chd_record, chd_text, chd_len);
    chd_len = 0;
}
static int64_t chd_trace_clock(int line, int column) {
    (void)line; (void)column;
    int64_t v = chd_clock_ns();
    chd_add("clock %" PRId64 "\n", v);
    chd_part();
    return v;
}
`

const cReplay = `
static FILE *chd_record;
static bool chd_changed;
static int chd_line, chd_column;
static void chd_location(int line, int column) {
    chd_line = line;
    chd_column = column;
}
static int chd_next(void) {
    int c = fgetc(chd_record);
    if (c == EOF && ferror(chd_record)) _Exit(103);
    return c;
}
static void chd_begin(const char *path) {
    chd_record = fopen(path, "rb");
    if (!chd_record) _Exit(103);
    for (size_t i = 0; i < sizeof chd_header - 1; ++i) {
        int c = chd_next();
        if (c == EOF) _Exit(103);
        if (c != chd_header[i]) chd_changed = true;
    }
}
static _Noreturn void chd_mismatch(const char *code, int line, int column, const char *message) {
    chd_stop(code, line, column, chd_changed ? "program is not the one that was recorded" : message);
}
static _Noreturn void chd_bad_call(void) {
    chd_mismatch("R0601", chd_line, chd_column, "call differs from record");
}
static void chd_part(void) {
    for (size_t i = 0; i < chd_len; ++i)
        if (chd_next() != chd_text[i]) chd_bad_call();
    chd_len = 0;
}
// Only complete lines have been validated. Require LF before decoding.
static const char *chd_value(void) {
    if (chd_next() != ' ') chd_bad_call();
    for (size_t i = 0; i <= 20; ++i) {
        int c = chd_next();
        if (c == EOF) chd_bad_call();
        if (c == '\n') { chd_text[i] = 0; return chd_text; }
        chd_text[i] = (char)c;
    }
    chd_bad_call();
}
static bool chd_get_bool(void) {
    const char *s = chd_value();
    if (!strcmp(s, "true")) return true;
    if (!strcmp(s, "false")) return false;
    chd_bad_call();
}
#define CHD_GET_INT(bits) \
static int##bits##_t chd_get_i##bits(void) { \
    const char *s = chd_value(); char *end; errno = 0; \
    intmax_t v = strtoimax(s, &end, 10); \
    if (errno || *end || v < INT##bits##_MIN || v > INT##bits##_MAX) chd_bad_call(); \
    return (int##bits##_t)v; \
} \
static uint##bits##_t chd_get_u##bits(void) { \
    const char *s = chd_value(); char *end; errno = 0; \
    uintmax_t v = strtoumax(s, &end, 10); \
    if (errno || *s == '-' || *end || v > UINT##bits##_MAX) chd_bad_call(); \
    return (uint##bits##_t)v; \
}
CHD_GET_INT(8)
CHD_GET_INT(16)
CHD_GET_INT(32)
CHD_GET_INT(64)
#define CHD_GET_FLOAT(bits, type) \
static type chd_get_f##bits(void) { \
    const char *s = chd_value(); \
    if (!strcmp(s, "nan")) return NAN; \
    if (s[1] != 'x' || strlen(s) != 2 + bits/4) chd_bad_call(); \
    uint##bits##_t u = (uint##bits##_t)strtoumax(s, NULL, 16); \
    type v; memcpy(&v, &u, sizeof v); return v; \
}
CHD_GET_FLOAT(32, float)
CHD_GET_FLOAT(64, double)
static int64_t chd_trace_clock(int line, int column) {
    chd_location(line, column);
    chd_add("clock");
    chd_part();
    return chd_get_i64();
}
`
