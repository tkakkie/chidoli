package cgen

import (
	"embed"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

func TestArenaRegionPadding(t *testing.T) {
	// Each open arena costs at least 24 stack bytes and loses at most
	// MaxAlignment-1 bytes when rounding up its base (14.13).
	const needed = (check.StackBudget / 24) * (check.MaxAlignment - 1)
	_, size, _ := strings.Cut(cPreamble, "#define CHD_REGION_SIZE ")
	var mib int64
	if _, err := fmt.Sscanf(size, "(CHD_ARENA_BUDGET + (INT64_C(%d) << 20))", &mib); err != nil {
		t.Fatal("cannot read CHD_REGION_SIZE padding")
	}
	if mib<<20 < needed {
		t.Errorf("CHD_REGION_SIZE reserves %d MiB for alignment, need %d bytes", mib, needed)
	}
}

// 14.7–14.9, 18.2–18.4, 20.4, 21.8, 23.15, 25.6, 26.7 and 27.2–27.5.
func TestRuntimeParts(t *testing.T) {
	const ordinary = "start.c return.c main.c signals.c stack.c"
	const record = "start.c return.c trace_main.c signals.c record_begin.c stack.c"
	const replay = "start.c replay_finish.c return.c trace_main.c signals.c replay_begin.c stack.c"
	const scalar = "extern \"step\" fn step(x: i64) -> i64\n\n"
	const resource = "resource File\n\n" +
		"extern \"open_file\" fn open_file() -> Option[File]\n\n" +
		"extern \"close_file\" fn close_file(file: move File, bytes: mut []u8) -> i64\n\n"
	const arena = "fn main() {\n    arena work(64) {\n        "
	const endArena = "\n    }\n}\n"
	lines, files := runtimePartLines(t)
	allocators := map[string]string{"pool": "chd_pool_alloc", "map": "chd_map_alloc"}
	for _, tc := range []struct {
		name, source, before, after string
	}{
		{"ordinary", "", "", ordinary},
		{"record", "", "", "trace.c record.c " + record},
		{"replay", "", "", "trace.c replay.c " + replay},
		{"handle", "fn keep(h: Handle[u8]) {}\n\n", "handle.c", ordinary},
		{"pool", arena + "let p: Pool[u8] = alloc_pool(mut work, 1)" + endArena, "handle.c pool.c", "pool.c " + ordinary},
		{"map", arena + "let m: Map[u8, i64] = alloc_map(mut work, 1)" + endArena, "map.c", "map.c " + ordinary},
		{"columns", "struct Row {\n    x: u8\n}\n\nfn keep(rows: ref soa []Row) {}\n\n", "columns.c", ordinary},
		{"modules", "import support\n\n", "", ordinary},
		{"external", scalar, "", ordinary},
		{"resource", resource, "", ordinary},
		{"record_external", scalar, "abi_trace.c", "trace.c record.c " + record},
		{"replay_external", scalar, "abi_trace.c", "trace.c replay.c " + replay},
		{"record_resource", resource, "abi_trace.c resource_bytes.c", "trace.c record.c resource_bytes.c resource_record.c " + record},
		{"replay_resource", resource, "abi_trace.c resource_bytes.c resource_replay_decls.c",
			"trace.c replay.c replay_more.c replay.c resource_bytes.c resource_replay.c " + replay},
	} {
		wantBefore := strings.Fields("preamble.c abi.c " + tc.before)
		wantAfter := strings.Fields("preamble.c " + tc.after)
		for _, file := range slices.Concat(wantBefore, wantAfter) {
			delete(files, file)
		}
		t.Run(tc.name, func(t *testing.T) {
			const path = "main.chi"
			source := tc.source
			if !strings.Contains(source, "fn main(") {
				source += "fn main() {}\n"
			}
			tree := parse(t, source)
			if tc.name == "modules" {
				// Supply the metadata for the imported, empty module.
				tree.Modules = []ast.Module{{Path: path, Lines: 4}, {Name: "support", Path: "support.chi", Lines: 1}}
				tree.Imports = map[*ast.Import]ast.ImportTarget{tree.Decls[0].(*ast.Import): {File: 1}}
			}
			trace := Recording{Replay: strings.HasPrefix(tc.name, "replay")}
			if trace.Replay || strings.HasPrefix(tc.name, "record") {
				trace.Hash = strings.Repeat("a", 64)
			}
			var out strings.Builder
			if _, diagnostic, err := trace.Translate(tree, path, false, nil, &out); diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			before, after, ok := strings.Cut(out.String(), "void chdu_main(void) {")
			if !ok {
				t.Fatal("missing generated main body")
			}
			gotBefore, gotAfter := runtimePartNames(before, lines), runtimePartNames(after, lines)
			if !slices.Equal(gotBefore, wantBefore) || !slices.Equal(gotAfter, wantAfter) {
				t.Errorf("got  before %v, after %v\nwant before %v, after %v", gotBefore, gotAfter, wantBefore, wantAfter)
			}
			if name := allocators[tc.name]; name != "" {
				body := regexp.MustCompile(`(?m)^static void \*?` + name + `\([^;{}]*\)\s*\{`)
				early := len(body.FindAllStringIndex(before, -1))
				late := len(body.FindAllStringIndex(after, -1))
				if early != 0 || late != 1 {
					t.Errorf("%s bodies before/after chdu_main = %d/%d, want 0/1", name, early, late)
				}
			}
		})
	}
	if len(files) != 0 {
		t.Errorf("runtime files missing from expectations: %v", slices.Sorted(maps.Keys(files)))
	}
}

type runtimePartLine struct {
	file   string
	number int
}

func runtimePartLines(t *testing.T) (map[string]runtimePartLine, map[string]bool) {
	t.Helper()
	entries, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	lines, files := make(map[string]runtimePartLine), make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		files[name] = true
		data, err := runtimeFiles.ReadFile("runtime/" + name)
		if err != nil {
			t.Fatal(err)
		}
		source := string(data)
		// Prefer top-level lines in full sections. Statement fragments
		// start indented, so use indented lines to identify those files.
		fragment := strings.HasPrefix(strings.TrimLeft(source, "\n"), " ")
		for i, line := range strings.Split(source, "\n") {
			if !strings.ContainsAny(line, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") ||
				strings.HasPrefix(line, "#line ") || strings.HasPrefix(line, "#include ") {
				continue
			}
			if _, exists := lines[line]; exists || (!fragment && strings.HasPrefix(line, " ")) {
				lines[line] = runtimePartLine{}
			} else {
				lines[line] = runtimePartLine{name, i}
			}
		}
	}
	return lines, files
}

func runtimePartNames(code string, lines map[string]runtimePartLine) []string {
	// replay_finish.c has only one line. Match its fixed text around the
	// position placeholder, whose value is checked by the replay tests.
	finish := strings.TrimSuffix(cReplayFinish, "\n")
	prefix, suffix, _ := strings.Cut(finish, "CHD_MAIN_POSITION")
	var names []string
	var last runtimePartLine
	for line := range strings.SplitSeq(code, "\n") {
		if strings.HasPrefix(line, prefix) && strings.HasSuffix(line, suffix) {
			line = finish
		}
		part := lines[line]
		if part.file == "" {
			continue
		}
		// Starting the same file again must count even in adjacent copies.
		if part.file != last.file || part.number <= last.number {
			names = append(names, part.file)
		}
		last = part
	}
	return names
}

//go:embed runtime/*.c
var runtimeFiles embed.FS

func TestRuntimeClockInline(t *testing.T) {
	for _, line := range strings.Split(cPreamble, "\n") {
		if line == "static inline int64_t chd_clock_ns(void) {" {
			return
		}
	}
	t.Error("chd_clock_ns must be declared static inline")
}

// This compares the filters of lines with the expressions alone.
// TestStackRuntimeSymbols asks the C compiler which names there are.
func TestRuntimeSymbols(t *testing.T) {
	checkSymbols := func(t *testing.T, part string, required ...string) {
		t.Helper()
		got := generator{runtimeSymbols: make(map[string]bool)}
		got.collectRuntimeSymbols(part)
		want := generator{
			runtimeSymbols: make(map[string]bool),
			runtimeMacros:  make(map[string]runtimeMacro),
		}
		// Scan with the original expressions, without the line prefilters.
		var macro string
		for line := range strings.Lines(part) {
			line = strings.TrimSuffix(line, "\n")
			if macro != "" {
				trimmed := strings.TrimSpace(line)
				if match := runtimeFunction.FindStringSubmatch(trimmed); match != nil && strings.HasPrefix(trimmed, "static ") {
					def := want.runtimeMacros[macro]
					def.names = append(def.names, match[1])
					want.runtimeMacros[macro] = def
				}
				if !strings.HasSuffix(line, "\\") {
					macro = ""
				}
			} else if head := runtimeMacroHead.FindStringSubmatch(line); head != nil {
				macro = head[1]
				want.runtimeMacros[macro] = runtimeMacro{params: strings.Split(head[2], ",")}
			} else if call := runtimeMacroCall.FindStringSubmatch(line); call != nil {
				want.runtimeMacroSymbols(call[1], strings.Split(call[2], ","))
			} else if match := runtimeFunction.FindStringSubmatch(line); match != nil {
				want.runtimeSymbols[match[1]] = true
			}
		}
		if !reflect.DeepEqual(got.runtimeSymbols, want.runtimeSymbols) {
			t.Errorf("runtime symbols = %v, want %v", got.runtimeSymbols, want.runtimeSymbols)
		}
		if !reflect.DeepEqual(got.runtimeMacros, want.runtimeMacros) {
			t.Errorf("runtime macros = %v, want %v", got.runtimeMacros, want.runtimeMacros)
		}
		for _, name := range required {
			if !got.runtimeSymbols[name] {
				t.Errorf("runtime symbol %s is missing", name)
			}
		}
	}
	files, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			contents, err := runtimeFiles.ReadFile("runtime/" + file.Name())
			if err != nil {
				t.Fatal(err)
			}
			checkSymbols(t, string(contents))
		})
	}
	t.Run("inline sections", func(t *testing.T) {
		checkSymbols(t, cABIPool+cABIMap+cABIEnd+"static void chd_init_globals(void) {\n")
	})
	t.Run("static inline functions", func(t *testing.T) {
		part := cPreamble + cPool + cMap + "CHD_DEFINE_POOL(pool, int64_t, int64_t)\n" +
			"CHD_DEFINE_MAP(map, int64_t, int64_t, CHD_MAP_INTEGER_HOME, CHD_MAP_EQUAL)\n"
		checkSymbols(t, part, "chd_clock_ns", "chd_pool_take", "pool_insert", "map_get", "map_clear")
	})
}

func TestRuntimeLineEndings(t *testing.T) {
	files, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		path := "runtime/" + file.Name()
		contents, err := runtimeFiles.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(string(contents), '\r') {
			t.Errorf("%s contains a carriage return", path)
		}
	}
}
