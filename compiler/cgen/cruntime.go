package cgen

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
)

//go:embed runtime/preamble.c
var cPreamble string

// Arguments have already been evaluated. At most one wrapper uses this
// storage, and 127 values of at most 20 bytes plus separators and a
// 255-byte symbol fit. Replay formats exactly the same prefix.
//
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

// The ordinary run emits the preamble before the program and start, return,
// main, signals and stack setup after it. Recording and replay add the trace
// header, shared helpers and mode-specific helpers after the preamble. Both use
// the argument-taking main and initialize tracing after signals. Replay also
// checks for unused lines before the thread returns.
func (g *generator) runtime() (string, string) {
	preamble, main := cPreamble, cMain
	var trace, mode, finish, begin string
	if g.Hash != "" {
		header := RecordHeader + "program " + g.Hash + "\n"
		trace = strings.Replace(cTrace, "CHD_RECORD_HEADER", cString(header), 1)
		main = cTraceMain
		if g.Replay {
			mode, begin = cReplay, cReplayBegin
			at := g.program.Decl("main").(*ast.Function).Name.Position
			position := fmt.Sprintf("%d, %d", at.Line, at.Column)
			finish = strings.Replace(cReplayFinish, "CHD_MAIN_POSITION", position, 1)
		} else {
			mode, begin = cRecord, cRecordBegin
			preamble = strings.Replace(preamble, "chd_fd == STDOUT_FILENO", "chd_fd != STDERR_FILENO", 1)
		}
	}
	return preamble + trace + mode, cStart + finish + cReturn + main + cSignals + begin + cStack
}
