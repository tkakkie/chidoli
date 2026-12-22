package cgen

import (
	"crypto/sha256"
	"embed"
	"fmt"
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
			"34f36b23d6422075984f2e63f144bcf99336596e09468cf4b18b1e160a6e4cea",
			"2154ae36479d5e8d48c2b5f7f14b989328054765260e8272a993b1f92be224f2"},
		{"replay", Recording{Hash: hash, Replay: true}, 0,
			"3c4c8ffc54b2f8787aaa4d4f430e1dc6b766e90354581d9ae1c1b6fec8a7bfcd",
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
