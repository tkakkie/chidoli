package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyBack(t *testing.T) {
	from, to, outside := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	secret := filepath.Join(outside, "secret")
	write(secret, "secret")
	write(filepath.Join(from, "token"), "new token")
	write(filepath.Join(to, "token"), "old token")
	write(filepath.Join(from, "settings"), "not on the list")
	write(filepath.Join(to, "log"), "old log")
	if err := os.Symlink(secret, filepath.Join(from, "log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(from, "history"), 0o700); err != nil {
		t.Fatal(err)
	}
	big, err := os.Create(filepath.Join(from, "big"))
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(copyBackLimit + 1); err != nil {
		t.Fatal(err)
	}
	big.Close()

	status, err := copyBack([]string{from, to, `^(token|log|history|settings2|big)$`})
	if err != nil || status != 1 { // big is refused
		t.Fatalf("status %d, error %v; want 1 for the file over the limit", status, err)
	}
	if got := read(filepath.Join(to, "token")); got != "new token" {
		t.Errorf("token %q, want the new one", got)
	}
	if got := read(filepath.Join(to, "log")); got != "old log" {
		t.Errorf("log %q: a link was followed", got)
	}
	for _, name := range []string{"settings", "history", "big", ".token.chidoli-copy", ".big.chidoli-copy"} {
		if _, err := os.Lstat(filepath.Join(to, name)); err == nil {
			t.Errorf("%s was copied or left behind", name)
		}
	}
	if info, err := os.Lstat(filepath.Join(to, "token")); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("token is not a regular file: %v", err)
	}
}

// A file that became a link after the listing is refused when it is opened.
func TestCopyOneRefusesALink(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(from, "token")); err != nil {
		t.Fatal(err)
	}
	err := copyOne(filepath.Join(from, "token"), to, "token")
	if err == nil {
		t.Fatal("a link was copied")
	}
	if _, err := os.Lstat(filepath.Join(to, "token")); err == nil {
		t.Error("the link's target was written")
	}
	entries, _ := os.ReadDir(to)
	if len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestCopyBackUsage(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{dir, dir}, {dir, dir, "("}, {dir, filepath.Join(dir, "missing"), "x"}} {
		if status, err := copyBack(args); status != 2 || err == nil {
			t.Errorf("%s: status %d, want 2", strings.Join(args, " "), status)
		}
	}
}
