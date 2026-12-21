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
			"c979cf88346cd487d9a65d26facbb53361d4bf32ed0a646e8674b524c78cfa92",
			"5cfc6dbf1e9d62d34afdf43bbf52f39a021f6e09fde669257a7dc23bab89edca"},
		{"record", Recording{Hash: hash}, 0,
			"a23bf8f8e66dc32085187c509620c1656e9168b38f7c43c71ade9b55484f725f",
			"2154ae36479d5e8d48c2b5f7f14b989328054765260e8272a993b1f92be224f2"},
		{"replay", Recording{Hash: hash, Replay: true}, 0,
			"d6b54a424135c595efa5d7bbb7c372ba183215396865901d9a993c9b11405726",
			"d89c379190c1216afa0c1972a87705caeee214bdc8f1a8f6aa1af6920842de4e"},
		{"pool", Recording{}, 1,
			"a0c25bf60f6c248abaf2cd02992ba907b15fc0e81561ceb70c424798fcf401b4",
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
