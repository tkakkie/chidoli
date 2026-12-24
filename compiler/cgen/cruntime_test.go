package cgen

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"reflect"
	"strings"
	"testing"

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

func TestRuntimeBytes(t *testing.T) {
	const source = "\nfn main() {}\n"
	program, diagnostic := check.AnalyzeForTranslation(parse(t, source))
	if diagnostic != nil {
		t.Fatal(diagnostic)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
	// These hashes cover the C emitted before and after the program, respectively.
	for _, test := range []struct {
		name        string
		recording   Recording
		poolCount   int
		wantRuntime string
		wantEntry   string
	}{
		{"ordinary", Recording{}, 0,
			"a329710533b90c8cc2923e30843cd99b0d37b2422d1d0494d056695c6e849918",
			"13cbe4420b84d8136428187f3d1d666859c30ccc46d6a3e5de83dd9e4ec9c798"},
		{"record", Recording{Hash: hash}, 0,
			"50d91c98d3cfac4e438646fecb47920c1fb8f1d61b1465f131d16435e76bba7e",
			"3415f35d6798f042f0161991816be7de791bc2ffa6dfd6974be3ba56d498275e"},
		{"replay", Recording{Hash: hash, Replay: true}, 0,
			"50d91c98d3cfac4e438646fecb47920c1fb8f1d61b1465f131d16435e76bba7e",
			"aa2f6ed8300cc9d09dea87d07d46c762687760f97b7ea33de0213bd883504137"},
		{"pool", Recording{}, 1,
			"f4a5cf9cd456418c83229ad42dfad48a2b08783c39be93107bb639e48ea7ebf3",
			"609f67fa7240788a0467eaecd04f3499f1194611f5455a413d684d796552f40d"},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := generator{program: program, Recording: test.recording, poolCount: test.poolCount}
			g.prepareABI()
			runtime, entry := g.runtime()
			runtime = g.resources.String() + runtime
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(runtime))); got != test.wantRuntime {
				t.Errorf("runtime C SHA-256 = %s, want %s", got, test.wantRuntime)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(entry))); got != test.wantEntry {
				t.Errorf("entry C SHA-256 = %s, want %s", got, test.wantEntry)
			}
		})
	}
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
			"CHD_DEFINE_MAP(map, int64_t, int64_t, chd_map_integer_hash, CHD_MAP_EQUAL)\n"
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
