package cgen

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
)

//go:embed runtime/preamble.c
var cPreamble string

//go:embed runtime/trace.c
var cTrace string

//go:embed runtime/record.c
var cRecord string

//go:embed runtime/replay.c
var cReplay string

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
			mode, begin = cReplay, cReplayBegin
			at := g.program.Decl("main").(*ast.Function).Name.Position
			position := fmt.Sprintf("%d, %d", at.Line, at.Column)
			finish = fillRuntimePlaceholder(cReplayFinish, "CHD_MAIN_POSITION", position)
		} else {
			mode, begin = cRecord, cRecordBegin
			writeFails = "chd_fd != STDERR_FILENO"
		}
	}
	preamble := fillRuntimePlaceholder(cPreamble, "CHD_WRITE_FAILS", writeFails)
	var handles, pools, columns string
	if g.hasHandle || g.poolCount != 0 {
		handles = cHandle
	}
	if g.poolCount != 0 {
		pools = cPool
	}
	if g.columnSliceCount != 0 {
		columns = cColumns
	}
	return preamble + trace + mode + handles + pools + columns, cStart + finish + cReturn + main + cSignals + begin + cStack
}

func fillRuntimePlaceholder(source, placeholder, value string) string {
	if count := strings.Count(source, placeholder); count != 1 {
		panic(fmt.Sprintf("runtime placeholder %s occurs %d times, want 1", placeholder, count))
	}
	return strings.Replace(source, placeholder, value, 1)
}
