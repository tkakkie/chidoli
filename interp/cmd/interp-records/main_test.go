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

func TestInterpRecordsVersion(t *testing.T) {
	// 18.2: interp-records takes the expected record version as its first
	// argument and replays records of that version.
	dir := t.TempDir()
	src := "extern \"c_fn\" fn c_fn(a: i64) -> i64\nfn main() {\n    print(clock_ns())\n    print(c_fn(2))\n}\n"
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.chi", src)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	recBody := "program " + hash + "\nclock 1\ncall c_fn 2 = 3\n"
	write("a.rec", "chidoli-record v0.1.0\n"+recBody)
	write("old.rec", "chidoli-record v0.0.7\n"+recBody)
	write("v6.rec", "chidoli-record v0.0.6\n"+recBody)
	write("next.rec", "chidoli-record v0.1.1\n"+recBody)

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(wd) }()

	const usage = "usage error: "
	cases := []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{[]string{"v0.0.7", "a.chi", "--replay", "old.rec"}, 0, "1\n3\n", ""},
		{[]string{"v0.0.7", "--replay", "old.rec", "a.chi"}, 0, "1\n3\n", ""},
		{[]string{"v0.1.0", "a.chi", "--replay", "a.rec"}, 0, "1\n3\n", ""},
		{[]string{"v0.0.7", "a.chi", "--replay", "a.rec"}, 2, "", usage},
		{[]string{"v0.1.0", "a.chi", "--replay", "old.rec"}, 2, "", usage},
		{[]string{"v0.0.6", "a.chi", "--replay", "v6.rec"}, 2, "", usage},
		{[]string{"v0.1.1", "a.chi", "--replay", "next.rec"}, 2, "", usage},
		{nil, 2, "", usage},
		{[]string{""}, 2, "", usage},
		{[]string{"", "a.chi"}, 2, "", usage},
		{[]string{"", "a.chi", "--replay", "a.rec"}, 2, "", usage},
		{[]string{"v0.0.7"}, 2, "", usage},
		{[]string{"v0.0.7", "a.chi", "--replay", "old.rec", "--record-version", "v0.0.7"}, 2, "", usage},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		code := run(tc.args, interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		if code != tc.code || stdout.String() != tc.stdout || !strings.HasPrefix(stderr.String(), tc.stderr) || (tc.stderr == "") != (stderr.Len() == 0) {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q, want %d, %q, %q", tc.args, code, stdout.String(), stderr.String(), tc.code, tc.stdout, tc.stderr)
		}
	}
}
