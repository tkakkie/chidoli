package gen

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeterminism(t *testing.T) {
	if !bytes.Equal(Program(1000), Program(1000)) {
		t.Fatal("Program(1000) is not deterministic")
	}
	if !bytes.Equal(LongFunction(300), LongFunction(300)) {
		t.Fatal("LongFunction(300) is not deterministic")
	}
	if !bytes.Equal(LateError(1000), LateError(1000)) {
		t.Fatal("LateError(1000) is not deterministic")
	}
}

func TestLineCountsAndLimits(t *testing.T) {
	for _, n := range []int{25, 100, 1000, 5000, 10000, 50000} {
		src := Program(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("Program(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("Program(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("Program(%d)", n), src)
		if n >= 100 {
			checkFuncLengths(t, fmt.Sprintf("Program(%d)", n), src, 20, 50)
		}
	}

	for _, n := range []int{300, 3000} {
		src := LongFunction(n)
		checkCanonicalLayout(t, fmt.Sprintf("LongFunction(%d)", n), src)
		maxLen := maxFuncLength(src)
		if maxLen != n {
			t.Errorf("LongFunction(%d): largest function has %d lines, want %d", n, maxLen, n)
		}
	}

	for _, n := range []int{4, 100, 1000, 10000} {
		src := LateError(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("LateError(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		checkCanonicalLayout(t, fmt.Sprintf("LateError(%d)", n), src)
	}

	checkCanonicalLayout(t, "AppendixA", AppendixA())
	checkCanonicalLayout(t, "AppendixB", AppendixB())
	checkCanonicalLayout(t, "AppendixC", AppendixC())
	checkCanonicalLayout(t, "AppendixD", AppendixD())
	checkCanonicalLayout(t, "AppendixE", AppendixE())
}

const (
	maxSourceBytes  = 4 * 1024 * 1024
	maxSourceTokens = 1_000_000
)

func checkSourceLimits(st Stats) error {
	if st.Bytes > maxSourceBytes {
		return fmt.Errorf("%d bytes exceeds 4 MiB limit", st.Bytes)
	}
	if st.Tokens > maxSourceTokens {
		return fmt.Errorf("%d tokens exceeds 1,000,000 limit", st.Tokens)
	}
	return nil
}

func TestSourceLimitsBoundary(t *testing.T) {
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes, Tokens: maxSourceTokens}); err != nil {
		t.Errorf("exact 4 MiB and 1,000,000 tokens rejected (12.6 allows both): %v", err)
	}
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes + 1, Tokens: maxSourceTokens}); err == nil {
		t.Error("4 MiB + 1 byte accepted, want error")
	}
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes, Tokens: maxSourceTokens + 1}); err == nil {
		t.Error("1,000,001 tokens accepted, want error")
	}
}

func TestAppendixBMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.2", "appendix-b-flocking-sample.md")
	blocks := fencedBlocks(t, specPath)
	if !bytes.Equal(AppendixB(), blocks[0]) {
		t.Fatalf("AppendixB() differs from first code block in %s", specPath)
	}
}

// TestAppendixCMatchesSpec checks that the sample of v0.0.3 and its C file
// are the two code blocks of Appendix C.
func TestAppendixCMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.3", "appendix-c-room-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixC(), blocks[0]) {
		t.Fatalf("AppendixC() differs from first code block in %s", specPath)
	}
	if !bytes.Equal(AppendixCLink(), blocks[1]) {
		t.Fatalf("AppendixCLink() differs from second code block in %s", specPath)
	}
}

// TestAppendixDMatchesSpec checks that the sample of v0.0.4 is the code block
// of Appendix D.
func TestAppendixDMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.4", "appendix-d-bodies-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixD(), blocks[0]) {
		t.Fatalf("AppendixD() differs from first code block in %s", specPath)
	}
}

// TestAppendixEMatchesSpec checks that the sample of v0.0.5 is the code block
// of Appendix E.
func TestAppendixEMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.5", "appendix-e-columns-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixE(), blocks[0]) {
		t.Fatalf("AppendixE() differs from first code block in %s", specPath)
	}
}

func TestLateError4KeepsTotalDecl(t *testing.T) {
	src := string(LateError(4))
	want := "fn main() {\n    var total: i64 = true\n    print(total)\n}\n"
	if src != want {
		t.Fatalf("LateError(4) =\n%s\nwant:\n%s", src, want)
	}
}

// fencedBlocks returns the contents of the fenced code blocks of a
// specification file, each ending with a newline.
func fencedBlocks(t *testing.T, path string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var blocks [][]byte
	start := -1
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "```") {
			continue
		}
		if start == -1 {
			start = i + 1
			continue
		}
		blocks = append(blocks, []byte(strings.Join(lines[start:i], "\n")+"\n"))
		start = -1
	}
	if len(blocks) == 0 {
		t.Fatalf("%s: no fenced code block found", path)
	}
	return blocks
}

func checkCanonicalLayout(t *testing.T, name string, src []byte) {
	t.Helper()
	if len(src) == 0 || src[len(src)-1] != '\n' {
		t.Errorf("%s: file must end with LF", name)
		return
	}
	if len(src) >= 2 && src[len(src)-2] == '\n' {
		t.Errorf("%s: file ends with multiple newlines", name)
	}
	if bytes.Contains(src, []byte{'\r'}) {
		t.Errorf("%s: contains CR", name)
	}

	lines := strings.Split(string(src[:len(src)-1]), "\n")
	depth := 0
	prevTopKind := ""
	blankRun := 0

	for i, line := range lines {
		lineNo := i + 1
		if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") {
			t.Errorf("%s:%d: trailing whitespace", name, lineNo)
			return
		}
		if strings.Contains(line, "\t") {
			t.Errorf("%s:%d: contains tab", name, lineNo)
			return
		}
		if line == "" {
			blankRun++
			if blankRun > 1 {
				t.Errorf("%s:%d: consecutive blank lines", name, lineNo)
				return
			}
			continue
		}

		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)

		effectiveDepth := depth
		if strings.HasPrefix(trimmed, "}") {
			effectiveDepth--
		}
		if indent != effectiveDepth*4 {
			t.Errorf("%s:%d: indent %d, want %d (%q)", name, lineNo, indent, effectiveDepth*4, line)
			return
		}

		if depth == 0 {
			kind := topDeclKind(trimmed)
			if prevTopKind != "" {
				if prevTopKind == "let" && kind == "let" {
					// Zero or one blank line allowed between consecutive global lets.
				} else if prevTopKind == "comment" {
					// Top-level comments attach directly to the following line.
				} else if blankRun != 1 {
					t.Errorf("%s:%d: want 1 blank line before top-level decl, got %d", name, lineNo, blankRun)
					return
				}
			}
			prevTopKind = kind
		}
		blankRun = 0

		// Update block depth.
		if strings.HasPrefix(trimmed, "}") {
			depth--
		}
		if strings.HasSuffix(trimmed, "{") && !strings.HasSuffix(trimmed, "{}") {
			depth++
		}
	}
	if depth != 0 {
		t.Errorf("%s: unbalanced braces (final depth %d)", name, depth)
	}
}

func topDeclKind(trimmed string) string {
	switch {
	case strings.HasPrefix(trimmed, "fn "):
		return "fn"
	case strings.HasPrefix(trimmed, "struct "):
		return "struct"
	case strings.HasPrefix(trimmed, "let "):
		return "let"
	case strings.HasPrefix(trimmed, "//"):
		return "comment"
	default:
		return "other"
	}
}

func funcLengths(src []byte) []int {
	var lens []int
	inFn := false
	count := 0
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "fn ") {
			inFn = true
			count = 1
			if strings.HasSuffix(line, "{}") {
				lens = append(lens, count)
				inFn = false
			}
			continue
		}
		if inFn {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "//") {
				count++
			}
			if line == "}" {
				lens = append(lens, count)
				inFn = false
			}
		}
	}
	return lens
}

func checkFuncLengths(t *testing.T, name string, src []byte, minL, maxL int) {
	t.Helper()
	for i, n := range funcLengths(src) {
		if n < minL || n > maxL {
			t.Errorf("%s: function #%d has %d lines, want %d..%d", name, i, n, minL, maxL)
		}
	}
}

func maxFuncLength(src []byte) int {
	best := 0
	for _, n := range funcLengths(src) {
		if n > best {
			best = n
		}
	}
	return best
}

func buildCompiler(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..")
	bin := filepath.Join(t.TempDir(), "chidoli")
	cmd := exec.Command("go", "build", "-o", bin, "./compiler/cmd/chidoli")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build compiler: %v\n%s", err, out)
	}
	return bin
}

func TestCompilerAcceptsAndRejectsWorkloads(t *testing.T) {
	bin := buildCompiler(t)
	tmp := t.TempDir()

	valid := []struct {
		name string
		src  []byte
	}{
		{"appendix_a.chi", AppendixA()},
		{"appendix_b.chi", AppendixB()},
		{"p1k.chi", Program(1000)},
		{"p5k.chi", Program(5000)},
		{"p10k.chi", Program(10000)},
		{"lf300.chi", LongFunction(300)},
		{"lf3000.chi", LongFunction(3000)},
	}

	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			srcPath := filepath.Join(tmp, tc.name)
			exePath := filepath.Join(tmp, strings.TrimSuffix(tc.name, ".chi"))
			if err := os.WriteFile(srcPath, tc.src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "build", tc.name, "-o", exePath)
			cmd.Dir = tmp
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli build %s failed: %v\n%s", tc.name, err, out)
			}
			runCmd := exec.Command(exePath)
			out, err := runCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("running %s failed: %v\n%s", tc.name, err, out)
			}
			if len(bytes.TrimSpace(out)) == 0 {
				t.Fatalf("running %s produced empty stdout", tc.name)
			}
		})
	}

	t.Run("appendix_c.chi", func(t *testing.T) {
		for name, src := range map[string][]byte{"appendix_c.chi": AppendixC(), "appendix_c_link.c": AppendixCLink()} {
			if err := os.WriteFile(filepath.Join(tmp, name), src, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		exePath := filepath.Join(tmp, "appendix_c")
		cmd := exec.Command(bin, "build", "appendix_c.chi", "-o", exePath, "--link", "appendix_c_link.c")
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_c.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_c failed: %v\n%s", err, out)
		}
		// The output that Appendix C gives.
		want := "room read\n8\n200\nroom read\na door without a number\nroom read\n120\n"
		if string(out) != want {
			t.Fatalf("appendix_c printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_d.chi", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(tmp, "appendix_d.chi"), AppendixD(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(tmp, "appendix_d")
		cmd := exec.Command(bin, "build", "appendix_d.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_d.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_d failed: %v\n%s", err, out)
		}
		// The output that Appendix D gives.
		want := "0\n0\n1\n1\n1\n0\n2\nthe ship is gone\n"
		if string(out) != want {
			t.Fatalf("appendix_d printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_e.chi", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(tmp, "appendix_e.chi"), AppendixE(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(tmp, "appendix_e")
		cmd := exec.Command(bin, "build", "appendix_e.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_e.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_e failed: %v\n%s", err, out)
		}
		// The output that Appendix E gives.
		want := "true\n1.125\ntrue\n1.875\n0.375\n2\n"
		if string(out) != want {
			t.Fatalf("appendix_e printed %q, want %q", out, want)
		}
	})

	for _, tc := range []struct {
		n      int
		needle string
	}{
		{4, "var total: i64 = true"},
		{1000, "let bad_val: i32 = true"},
		{10000, "let bad_val: i32 = true"},
	} {
		t.Run(fmt.Sprintf("late_error_%d", tc.n), func(t *testing.T) {
			src := LateError(tc.n)
			wantLine := findLine(src, tc.needle)
			if wantLine == 0 {
				t.Fatalf("could not locate injected error line %q", tc.needle)
			}
			name := fmt.Sprintf("late_%d.chi", tc.n)
			if err := os.WriteFile(filepath.Join(tmp, name), src, 0o644); err != nil {
				t.Fatal(err)
			}
			exePath := filepath.Join(tmp, fmt.Sprintf("late_%d", tc.n))
			cmd := exec.Command(bin, "build", name, "-o", exePath)
			cmd.Dir = tmp
			out, err := cmd.CombinedOutput()
			exitErr, ok := err.(*exec.ExitError)
			if !ok || exitErr.ExitCode() != 1 {
				t.Fatalf("expected exit code 1, got err=%v\n%s", err, out)
			}
			wantPrefix := fmt.Sprintf("error[E4001] %s:%d:", name, wantLine)
			if !strings.HasPrefix(string(out), wantPrefix) {
				t.Fatalf("stderr = %q, want prefix %q", string(out), wantPrefix)
			}
			if got := strings.Count(string(out), "error["); got != 1 {
				t.Fatalf("expected 1 error, got %d:\n%s", got, out)
			}
		})
	}
}

func findLine(src []byte, needle string) int {
	for i, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	return 0
}
