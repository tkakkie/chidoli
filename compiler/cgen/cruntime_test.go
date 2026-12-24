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
			"1cad882a2a279abbcdc553432e94818157f4a52e7cd679c04a4a0441ad908309",
			"5cfc6dbf1e9d62d34afdf43bbf52f39a021f6e09fde669257a7dc23bab89edca"},
		{"record", Recording{Hash: hash}, 0,
			"388103c0a91a523afee2cf500a77b6b3b970f30c4879532de702941aa7581ddc",
			"2154ae36479d5e8d48c2b5f7f14b989328054765260e8272a993b1f92be224f2"},
		{"replay", Recording{Hash: hash, Replay: true}, 0,
			"12a917f763ceaf02503c4c97932c679f1e2b973c7b97ac2db69e6d44b90c4d39",
			"d89c379190c1216afa0c1972a87705caeee214bdc8f1a8f6aa1af6920842de4e"},
		{"pool", Recording{}, 1,
			"ab6554cb87838a0ca1a1e3c212705d093e4d34da7f2ea56a64d97a41bae29d43",
			"5cfc6dbf1e9d62d34afdf43bbf52f39a021f6e09fde669257a7dc23bab89edca"},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := generator{program: program, Recording: test.recording, poolCount: test.poolCount}
			runtime, entry := g.runtime()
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

func TestRuntimeSymbols(t *testing.T) {
	checkSymbols := func(t *testing.T, part string) {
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
