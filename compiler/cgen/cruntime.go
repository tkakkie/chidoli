package cgen

import (
	_ "embed"
	"fmt"
	"io"
	"strings"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

//go:embed runtime/preamble.c
var cPreambleTemplate string

var cPreamble = fillRuntimePlaceholder(cPreambleTemplate, "CHD_ALIGNMENT_MASK", fmt.Sprint(check.MaxAlignment-1), 2)

// The feature macros occupy the lines before the preamble's first include.
var cFeatureMacros = cPreamble[:strings.Index(cPreamble, "#include ")]

//go:embed runtime/abi.c
var cABIPrologue string

//go:embed runtime/abi_trace.c
var cABITrace string

//go:embed runtime/trace.c
var cTrace string

//go:embed runtime/record.c
var cRecord string

//go:embed runtime/replay.c
var cReplay string

//go:embed runtime/resource_record.c
var cResourceRecord string

//go:embed runtime/resource_replay.c
var cResourceReplay string

//go:embed runtime/resource_bytes.c
var cResourceBytes string

//go:embed runtime/start.c
var cStart string

//go:embed runtime/replay_finish.c
var cReplayFinish string

//go:embed runtime/return.c
var cReturn string

//go:embed runtime/main.c
var cMain string

//go:embed runtime/trace_main.c
var cTraceMain string

//go:embed runtime/signals.c
var cSignals string

//go:embed runtime/record_begin.c
var cRecordBegin string

//go:embed runtime/replay_begin.c
var cReplayBegin string

//go:embed runtime/stack.c
var cStack string

//go:embed runtime/handle.c
var cHandle string

//go:embed runtime/pool.c
var cPoolTemplate string

var cPool = fillRuntimePlaceholder(cPoolTemplate, "CHD_MAX_ALIGNMENT", fmt.Sprint(check.MaxAlignment), 2)

//go:embed runtime/map.c
var cMap string

//go:embed runtime/columns.c
var cColumns string

// The program uses the runtime declarations before the system headers (27.5).
// Recording and replay add the trace header, shared helpers and mode-specific
// helpers after the preamble. Both use the argument-taking main and initialize
// tracing after signals. Replay also checks for unused lines before the thread
// returns. The preamble exits on a failed write to any descriptor except stderr
// with --record. Ordinary runs and --replay exit only on a failed write to
// stdout.
func (g *generator) runtime() (string, string) {
	writeFails, main := "chd_fd == STDOUT_FILENO", cMain
	var trace, mode, finish, begin string
	if g.Hash != "" {
		header := RecordHeader + "program " + g.Hash + "\n"
		trace = fillRuntimePlaceholder(cTrace, "CHD_RECORD_HEADER", cString(header), 1)
		main = cTraceMain
		if g.Replay {
			more := ""
			if g.traceResources {
				more = `if (chd_more && c == ' ') {
            if (ungetc(c, chd_record) == EOF) _Exit(103);
            chd_text[i] = 0;
            return chd_text;
        }
        `
			}
			mode, begin = fillRuntimePlaceholder(cReplay, "/* CHD_MORE_RESULTS */", more, 1), cReplayBegin
			at := g.program.Main().Name.Position
			position := fmt.Sprintf("%d, %d", g.stopLine(at), at.Column)
			finish = fillRuntimePlaceholder(cReplayFinish, "CHD_MAIN_POSITION", position, 1)
		} else {
			mode, begin = cRecord, cRecordBegin
			writeFails = "chd_fd != STDERR_FILENO"
		}
	}
	if g.traceResources {
		mode += cResourceBytes
		if g.Replay {
			mode += cResourceReplay
		} else {
			mode += cResourceRecord
		}
	}
	preamble := fillRuntimePlaceholder(cPreamble, "CHD_WRITE_FAILS", writeFails, 1)
	path := "chd_write(STDERR_FILENO, chd_path, sizeof chd_path - 1);"
	if len(g.stopBase) != 0 {
		path = `unsigned int chd_file = sizeof chd_files / sizeof chd_files[0] - 1;
    while (chd_line <= chd_files[chd_file].base && chd_file != 0) --chd_file;
    const char *chd_source = chd_files[chd_file].path;
    chd_line -= chd_files[chd_file].base;
    chd_write(STDERR_FILENO, chd_source, strlen(chd_source));`
	}
	preamble = fillRuntimePlaceholder(preamble, "CHD_STOP_PATH", path, 1)
	var handles, pools, maps, columns string
	if g.hasHandle || g.poolCount != 0 {
		handles = cHandle
	}
	if g.columnSliceCount != 0 {
		columns = cColumns
	}
	entry := cStart + finish + cReturn + main + cSignals + begin + cStack
	// The ABI has already emitted the feature macros. Keep their line slots
	// so cABIEnd still maps the runtime to the same lines.
	preamble = strings.Repeat("\n", strings.Count(cFeatureMacros, "\n")) +
		preamble[len(cFeatureMacros):]
	var poolRuntime, mapRuntime string
	if g.poolCount != 0 {
		start := strings.Index(cPool, "static uint32_t chd_pools_made;")
		end := strings.Index(cPool, "// Instantiate the typed header")
		poolRuntime = cPool[start:end]
		pools = cPool[:start] + cABIPool + cPool[end:]
	}
	if g.mapCount != 0 {
		start := strings.Index(cMap, "static void chd_map_alloc(")
		end := strings.Index(cMap, "static inline uint32_t chd_map_mix")
		mapRuntime = cMap[start:end]
		maps = cMap[:start] + cABIMap + cMap[end:]
	}
	var earlyTrace, layouts string
	if g.Hash != "" {
		earlyTrace = "static int64_t chd_trace_clock(int, int);\n"
		if len(g.program.Externals()) != 0 {
			earlyTrace += fillRuntimePlaceholder(cABITrace, "CHD_ABI_REPLAY", fmt.Sprint(g.Replay), 1)
			trace += "\nstatic void chd_literal(const char *s) { chd_add(\"%s\", s); }\n"
		}
		if g.traceResources {
			start := strings.Index(mode, "typedef struct chd__value_layout")
			end := strings.Index(mode, "static bool chd_float_leaf")
			layouts = strings.ReplaceAll(mode[start:end], "size_t", "uint64_t")
			mode = mode[:start] + mode[end:]
			if g.Replay {
				layouts += `static bool chd_more;
static inline uint64_t chd_opened(void);
static void chd_put_resource(uint64_t, bool);
static void chd_save_outputs(void);
static void chd_rewind_outputs(void);
static void chd_read_value(void *, const chd_value_layout *, bool);
`
			} else {
				layouts += "static void chd_opened(const void *);\nstatic void chd_put_resource(const void *, bool);\n"
			}
			layouts += "static void chd_put_value(const void *, const chd_value_layout *);\n"
		}
	}
	return cABIPrologue + earlyTrace + layouts + handles + pools + maps + columns,
		cABIEnd + preamble + trace + mode + poolRuntime + mapRuntime + entry
}

const cABIPool = `
static void *chd_pool_alloc(chd_arena *, int64_t, int64_t, chd_slot **, uint32_t *, int, int);
static inline uint32_t chd_pool_take(chd_slot *, uint32_t, uint32_t *, uint32_t *, uint32_t, int, int);
static inline uint32_t chd_pool_find(const chd_slot *, uint32_t, uint32_t, chd_handle);
static inline void chd_pool_release(chd_slot *, uint32_t *, uint32_t, uint32_t, uint32_t);
`

const cABIMap = `
static void chd_map_alloc(chd_arena *, int64_t, int64_t, int64_t, int64_t, int64_t,
                          uint32_t **, void **, void **, int, int);
`

const cABIEnd = "\n#line 1 \"<chidoli runtime>\"\n"

func (g *generator) sourcePaths(mainPath string) {
	n := max(1, len(g.tree.Modules))
	g.paths = make([]string, n)
	if n > 1 {
		g.stopBase = make([]int32, n)
	}
	var base int32
	for i := range n {
		g.paths[i] = cString(g.tree.SourcePath(lexer.Position{File: lexer.FileIndex(i)}, mainPath))
		if n > 1 {
			g.stopBase[i] = base
			base += g.tree.Modules[i].Lines
		}
	}
}

func (g *generator) pathAt(file lexer.FileIndex) string {
	if int(file) >= len(g.paths) {
		return g.paths[0]
	}
	return g.paths[file]
}

// The runtime decodes a program-wide line using a table of disjoint
// source line ranges. The lexer byte limit keeps the sum within int.
func (g *generator) stopLine(at lexer.Position) int32 {
	if len(g.stopBase) != 0 {
		return g.stopBase[at.File] + at.Line
	}
	return at.Line
}

func (g *generator) writeSourceTable(out io.Writer) error {
	if len(g.stopBase) == 0 {
		return nil
	}
	var text strings.Builder
	text.WriteString("static const struct { int base; const char *path; } chd_files[] = {\n")
	for i, base := range g.stopBase {
		path := g.paths[i]
		if i == 0 {
			path = "chd_path"
		}
		fmt.Fprintf(&text, "    {%d, %s},\n", base, path)
	}
	text.WriteString("};\n")
	_, err := io.WriteString(out, text.String())
	return err
}

func fillRuntimePlaceholder(source, placeholder, value string, want int) string {
	if count := strings.Count(source, placeholder); count != want {
		panic(fmt.Sprintf("runtime placeholder %s occurs %d times, want %d", placeholder, count, want))
	}
	return strings.Replace(source, placeholder, value, want)
}
