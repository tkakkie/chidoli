package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
)

func runCLIWithBuffers(args []string) (code int, stdout, stderr string) {
	var out, errBuf bytes.Buffer
	opts := interp.RunOptions{
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
	}
	code = runCLIWithOpts(args, opts, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestCLIModulesStopsAndReplay(t *testing.T) {
	tmp := t.TempDir()
	files := map[string]string{
		"game/main.chi":        "import score\n\nfn main() {\n    print(score.total(3, 4))\n}\n",
		"game/score.chi":       "pub fn total(a: i64, b: i64) -> i64 {\n    return a + b\n}\n",
		"game/fail.chi":        "pub fn boom(d: i64) -> i64 {\n    return 10 / d\n}\n",
		"game/stop_main.chi":   "import fail\n\nfn main() {\n    print(fail.boom(0))\n}\n",
		"game/a.chi":           "pub extern \"abs\" fn absolute(x: i32) -> i32\n",
		"game/b.chi":           "pub extern \"abs\" fn size_of(n: i32) -> i32\n",
		"game/ext_main.chi":    "import a\nimport b\n\nfn main() {\n    print(a.absolute(-3))\n    print(b.size_of(-4))\n}\n",
		"game/missing.chi":     "import nope\n\nfn main() {}\n",
		"game/dirmod_main.chi": "import dirmod\n\nfn main() {}\n",
	}
	for name, content := range files {
		p := filepath.Join(tmp, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(tmp, "game/dirmod.chi"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(tmp)

	// Basic multi-module run.
	code, out, errOut := runCLIWithBuffers([]string{"game/main.chi"})
	if code != 0 || out != "7\n" || errOut != "" {
		t.Fatalf("main.chi: code=%d out=%q err=%q", code, out, errOut)
	}

	// Stop inside imported module prints exact directory part as given.
	code, _, errOut = runCLIWithBuffers([]string{"game/stop_main.chi"})
	if code != 101 || !strings.HasPrefix(errOut, "stop[R0102] game/fail.chi:2:15: ") {
		t.Fatalf("stop_main.chi: code=%d err=%q", code, errOut)
	}

	// Missing module exits 1; directory entry exits 2.
	code, _, errOut = runCLIWithBuffers([]string{"game/missing.chi"})
	if code != 1 || !strings.Contains(errOut, "E3008") {
		t.Fatalf("missing.chi: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCLIWithBuffers([]string{"game/dirmod_main.chi"})
	if code != 2 || !strings.Contains(errOut, "usage error") {
		t.Fatalf("dirmod_main.chi: code=%d err=%q", code, errOut)
	}

	// --record is unsupported by the interpreter and exits 2 without modifying any module.
	code, _, errOut = runCLIWithBuffers([]string{"game/main.chi", "--record", "game/score.chi"})
	if code != 2 || !strings.Contains(errOut, "usage error") {
		t.Fatalf("--record: code=%d err=%q", code, errOut)
	}
	gotScore, err := os.ReadFile("game/score.chi")
	if err != nil || string(gotScore) != files["game/score.chi"] {
		t.Fatalf("game/score.chi was modified or unreadable: err=%v", err)
	}

	// Multi-module replay with matching 23.14 hash.
	hashLine := fmt.Sprintf("%x\n%x a\n%x b\n",
		sha256.Sum256([]byte(files["game/ext_main.chi"])),
		sha256.Sum256([]byte(files["game/a.chi"])),
		sha256.Sum256([]byte(files["game/b.chi"])),
	)
	progHash := fmt.Sprintf("%x", sha256.Sum256([]byte(hashLine)))
	okRec := filepath.Join(tmp, "ok.rec")
	if err := os.WriteFile(okRec, []byte("chidoli-record v0.1.0\nprogram "+progHash+"\ncall abs -3 = 3\ncall abs -4 = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLIWithBuffers([]string{"game/ext_main.chi", "--replay", okRec})
	if code != 0 || out != "3\n4\n" || errOut != "" {
		t.Fatalf("replay ok: code=%d out=%q err=%q", code, out, errOut)
	}

	// Replay with extra line stops with R0602 at main in game/ext_main.chi:4:4.
	leftRec := filepath.Join(tmp, "left.rec")
	if err := os.WriteFile(leftRec, []byte("chidoli-record v0.1.0\nprogram "+progHash+"\ncall abs -3 = 3\ncall abs -4 = 4\nclock 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLIWithBuffers([]string{"game/ext_main.chi", "--replay", leftRec})
	if code != 101 || out != "3\n4\n" || !strings.HasPrefix(errOut, "stop[R0602] game/ext_main.chi:4:4: ") {
		t.Fatalf("replay left: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(errOut, "not the one") {
		t.Fatalf("matching hash should not say other program: %q", errOut)
	}
}
