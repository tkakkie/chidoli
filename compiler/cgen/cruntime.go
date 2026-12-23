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
				trace += "static bool chd_more;\n"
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
	}
	if g.mapCount != 0 {
		maps = cMap
	}
	if g.columnSliceCount != 0 {
		columns = cColumns
	}
	return preamble + trace + mode + handles + pools + maps + columns, cStart + finish + cReturn + main + cSignals + begin + cStack
}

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

func fillRuntimePlaceholder(source, placeholder, value string) string {
	if count := strings.Count(source, placeholder); count != 1 {
		panic(fmt.Sprintf("runtime placeholder %s occurs %d times, want 1", placeholder, count))
	}
	return strings.Replace(source, placeholder, value, 1)
}
