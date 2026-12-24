package cgen

import (
	_ "embed"
	"fmt"
	"io"
	"strings"

	"github.com/tkakkie/chidoli/compiler/lexer"
)

//go:embed runtime/preamble.c
var cPreamble string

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
var cPool string

//go:embed runtime/map.c
var cMap string

//go:embed runtime/columns.c
var cColumns string

// The ordinary run emits the preamble before the program and start, return,
// main, signals and stack setup after it. Recording and replay add the trace
// header, shared helpers and mode-specific helpers after the preamble. Both use
// the argument-taking main and initialize tracing after signals. Replay also
// checks for unused lines before the thread returns. The preamble exits on a
// failed write to any descriptor except stderr with --record. Ordinary runs
// and --replay exit only on a failed write to stdout.
func (g *generator) runtime() (string, string) {
	writeFails, main := "chd_fd == STDOUT_FILENO", cMain
	var trace, mode, finish, begin string
	if g.Hash != "" {
		header := RecordHeader + "program " + g.Hash + "\n"
		trace = fillRuntimePlaceholder(cTrace, "CHD_RECORD_HEADER", cString(header))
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
			mode, begin = fillRuntimePlaceholder(cReplay, "/* CHD_MORE_RESULTS */", more), cReplayBegin
			at := g.program.Main().Name.Position
			position := fmt.Sprintf("%d, %d", g.stopLine(at), at.Column)
			finish = fillRuntimePlaceholder(cReplayFinish, "CHD_MAIN_POSITION", position)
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
	preamble := fillRuntimePlaceholder(cPreamble, "CHD_WRITE_FAILS", writeFails)
	path := "chd_write(STDERR_FILENO, chd_path, sizeof chd_path - 1);"
	if len(g.stopBase) != 0 {
		path = `unsigned int chd_file = sizeof chd_files / sizeof chd_files[0] - 1;
    while (chd_line <= chd_files[chd_file].base && chd_file != 0) --chd_file;
    const char *chd_source = chd_files[chd_file].path;
    chd_line -= chd_files[chd_file].base;
    chd_write(STDERR_FILENO, chd_source, strlen(chd_source));`
	}
	preamble = fillRuntimePlaceholder(preamble, "CHD_STOP_PATH", path)
	var handles, pools, maps, columns string
	if g.hasHandle || g.poolCount != 0 {
		handles = cHandle
	}
	if g.poolCount != 0 {
		pools = cPool
		if g.nativePool {
			_, macro, _ := strings.Cut(cPool, "#define CHD_DEFINE_POOL")
			pools += "#define CHD_DEFINE_ARRAY_POOL" + strings.NewReplacer(
				"(P, T)", "(P, T, W)",
				"p->rows[p->len++] = *value;", "*(W *)&p->rows[p->len++] = *(const W *)value;",
				"*out = p->rows[row];", "*(W *)out = *(const W *)&p->rows[row];",
				"p->rows[row] = *value;", "*(W *)&p->rows[row] = *(const W *)value;",
				"p->rows[row] = p->rows[last];", "*(W *)&p->rows[row] = *(const W *)&p->rows[last];",
			).Replace(macro)
		}
	}
	if g.mapCount != 0 {
		maps = cMap
	}
	if g.columnSliceCount != 0 {
		columns = cColumns
	}
	entry := cStart + finish + cReturn + main + cSignals + begin + cStack
	if g.abi.seen != nil {
		return g.splitRuntime(preamble, trace, mode, handles, pools, maps, columns, entry)
	}
	return preamble + trace + mode + handles + pools + maps + columns, entry
}

// The generated program, including member accesses, precedes system headers
// other than the two allowed by 27.5. Only runtime interfaces and the macros
// that instantiate typed containers have to precede the program.
func (g *generator) splitRuntime(preamble, trace, mode, handles, pools, maps, columns, entry string) (string, string) {
	vectorStart := strings.Index(preamble, "typedef struct chd_vec2")
	typeStart := strings.Index(preamble, "typedef struct { const uint8_t *p;")
	typeEnd := strings.Index(preamble, "static uint8_t *chd_region;")
	types := preamble[typeStart:typeEnd]
	// The ABI has already emitted the feature macros. Keep their line slots
	// so cABIEnd still maps the runtime to the same lines.
	preamble = strings.Repeat("\n", strings.Count(cFeatureMacros, "\n")) +
		preamble[len(cFeatureMacros):vectorStart] + preamble[typeEnd:]
	var poolRuntime, mapRuntime string
	if pools != "" {
		start := strings.Index(pools, "static uint32_t chd_pools_made;")
		end := strings.Index(pools, "// Instantiate the typed header")
		poolRuntime = pools[start:end]
		pools = pools[:start] + cABIPool + pools[end:]
	}
	if maps != "" {
		start := strings.Index(maps, "static void chd_map_alloc(")
		end := strings.Index(maps, "static inline uint32_t chd_map_mix")
		mapRuntime = maps[start:end]
		mapTypes := strings.NewReplacer("memcpy(", "__builtin_memcpy(", "memset(", "__builtin_memset(").Replace(maps[end:])
		maps = maps[:start] + cABIMap + mapTypes
	}
	var earlyTrace, layouts string
	if g.Hash != "" {
		earlyTrace = fillRuntimePlaceholder(cABITrace, "CHD_ABI_REPLAY", fmt.Sprint(g.Replay))
		trace += "\nstatic void chd_literal(const char *s) { chd_add(\"%s\", s); }\n"
		if g.traceResources {
			start := strings.Index(mode, "typedef struct chd__value_layout")
			end := strings.Index(mode, "static bool chd_float_leaf")
			layouts = strings.ReplaceAll(mode[start:end], "size_t", "uint64_t")
			mode = mode[:start] + mode[end:]
			if g.Replay {
				layouts += `static bool chd_more;
static uint64_t chd_opened(void);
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
	return types + cABIPrologue + earlyTrace + layouts + handles + pools + maps + columns,
		cABIEnd + preamble + trace + mode + poolRuntime + mapRuntime + entry
}

const cABIPool = `
static void *chd_pool_alloc(chd_arena *, int64_t, int64_t, chd_slot **, uint32_t *, int, int);
static uint32_t chd_pool_take(chd_slot *, uint32_t, uint32_t *, uint32_t *, uint32_t, int, int);
static uint32_t chd_pool_find(const chd_slot *, uint32_t, uint32_t, chd_handle);
static void chd_pool_release(chd_slot *, uint32_t *, uint32_t, uint32_t, uint32_t);
`

const cABIMap = `
static void chd_map_alloc(chd_arena *, int64_t, int64_t, int64_t, int64_t, int64_t,
                          uint32_t **, void **, void **, int, int);
`

const cABIEnd = "\n#line 1 \"<chidoli runtime>\"\n"

type sourcePath struct {
	runtime, directive string
}

func (g *generator) sourcePaths(mainPath string) {
	n := max(1, len(g.tree.Modules))
	g.paths = make([]sourcePath, n)
	if n > 1 {
		g.stopBase = make([]int32, n)
	}
	var base int32
	for i := range n {
		path := g.tree.SourcePath(lexer.Position{File: lexer.FileIndex(i)}, mainPath)
		literal := cString(path)
		g.paths[i] = sourcePath{literal, literal}
		// GCC writes the decoded #line name verbatim into tab-separated
		// stack reports. Keep the original bytes for run-time diagnostics.
		if strings.ContainsAny(path, "\t\n\r") {
			g.paths[i].directive = cString(strings.NewReplacer("\t", "\\t", "\n", "\\n", "\r", "\\r").Replace(path))
		}
		if n > 1 {
			g.stopBase[i] = base
			base += g.tree.Modules[i].Lines
		}
	}
}

func (g *generator) pathAt(file lexer.FileIndex) string {
	if int(file) >= len(g.paths) {
		file = 0
	}
	return g.paths[file].directive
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
		path := g.paths[i].runtime
		if i == 0 {
			path = "chd_path"
		}
		fmt.Fprintf(&text, "    {%d, %s},\n", base, path)
	}
	text.WriteString("};\n")
	_, err := io.WriteString(out, text.String())
	return err
}

func fillRuntimePlaceholder(source, placeholder, value string) string {
	if count := strings.Count(source, placeholder); count != 1 {
		panic(fmt.Sprintf("runtime placeholder %s occurs %d times, want 1", placeholder, count))
	}
	return strings.Replace(source, placeholder, value, 1)
}
