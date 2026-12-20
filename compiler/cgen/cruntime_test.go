package cgen

import (
	"crypto/sha256"
	"fmt"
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
	// These hashes cover both runtime pieces from before the C was embedded.
	for _, test := range []struct {
		name      string
		recording Recording
		want      string
	}{
		{"ordinary", Recording{}, "e72b3f48b1b6c620c955ce1fb0117b736f7780ba91962f2c67957236ebb77014"},
		{"record", Recording{Hash: hash}, "0380a13298349aad4eb2eaf2b3a800235a0705ae786f436cd70a184dcb5d402b"},
		{"replay", Recording{Hash: hash, Replay: true}, "e407c5ac5bab74c9a1085e4ec586449cd796ebd89717879836911168f0453df2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := generator{program: program, Recording: test.recording}
			runtime, entry := g.runtime()
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(runtime+entry))); got != test.want {
				t.Errorf("runtime C SHA-256 = %s, want %s", got, test.want)
			}
		})
	}
}
