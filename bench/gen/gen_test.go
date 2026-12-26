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
	a, b := Modules(1000), Modules(1000)
	if len(a) != len(b) {
		t.Fatalf("Modules(1000) file count %d != %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Name != b[i].Name || !bytes.Equal(a[i].Src, b[i].Src) {
			t.Fatalf("Modules(1000) file %d is not deterministic", i)
		}
	}
	if !bytes.Equal(Lanes(1000), Lanes(1000)) {
		t.Fatal("Lanes(1000) is not deterministic")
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
	for _, f := range AppendixF() {
		checkCanonicalLayout(t, "AppendixF/"+f.Name, f.Src)
	}
	checkCanonicalLayout(t, "AppendixG", AppendixG())
	for _, f := range AppendixH() {
		checkCanonicalLayout(t, "AppendixH/"+f.Name, f.Src)
	}

	for _, n := range []int{200, 1000} {
		src := Lanes(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("Lanes(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("Lanes(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("Lanes(%d)", n), src)
		checkFuncLengths(t, fmt.Sprintf("Lanes(%d)", n), src, 10, 50)
	}

	for _, n := range []int{200, 10000} {
		files := Modules(n)
		st := MeasureFiles(files)
		if st.Lines != n {
			t.Errorf("Modules(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		for _, f := range files {
			if err := checkSourceLimits(Measure(f.Src)); err != nil {
				t.Errorf("Modules(%d)/%s: %v", n, f.Name, err)
			}
			checkCanonicalLayout(t, fmt.Sprintf("Modules(%d)/%s", n, f.Name), f.Src)
		}
	}
}

func TestMeasureStringTokens(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"string with space", `print("no level")`, 4},
		{"empty string", `print("")`, 4},
		{"string with comment slashes", `print("a // b")`, 4},
		{"escaped quote inside string", `print("a \"b\" c")`, 4},
		{"escaped backslash before closing quote", "print(\"a\\\\\")\nlet x = 1\n", 8},
		{"string with slashes followed by real comment", "let s = \"http://x\" // comment\n", 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Measure([]byte(tc.src)).Tokens; got != tc.want {
				t.Fatalf("Measure(%q).Tokens = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

// TestMeasureNoallocToken checks 29.1: @noalloc is one token, while
// @ noalloc and @noallocs are not the mark.
func TestMeasureNoallocToken(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"mark alone", "@noalloc\n", 1},
		{"mark at EOF", "@noalloc", 1},
		{"mark before fn", "@noalloc\nfn f() {}\n", 7},
		{"mark with trailing comment", "@noalloc // ok\nfn f() {}\n", 7},
		{"space after at-sign is not the mark", "@ noalloc\n", 2},
		{"letter after noalloc is not the mark", "@noallocs\n", 2},
		{"digit after noalloc is not the mark", "@noalloc0\n", 2},
		{"underscore after noalloc is not the mark", "@noalloc_x\n", 2},
		{"plain identifier noalloc", "let noalloc = 1\n", 4},
		{"mark inside a string", "\"a @noalloc b\"\n", 1},
		{"mark inside a comment", "// @noalloc\n", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Measure([]byte(tc.src)).Tokens; got != tc.want {
				t.Fatalf("Measure(%q).Tokens = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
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

// TestAppendixFMatchesSpec checks that the sample of v0.0.6 and its C file are
// the four code blocks of Appendix F (level.chi, pools.chi, main.chi, level.c).
func TestAppendixFMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.6", "appendix-f-level-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 4 {
		t.Fatalf("%s: %d code blocks, want 4", specPath, len(blocks))
	}
	files := AppendixF()
	if len(files) != 3 {
		t.Fatalf("AppendixF() returned %d files, want 3", len(files))
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	for i, name := range []string{"level.chi", "pools.chi", "main.chi"} {
		if !bytes.Equal(byName[name], blocks[i]) {
			t.Fatalf("AppendixF() %s differs from code block %d in %s", name, i, specPath)
		}
	}
	if !bytes.Equal(AppendixFLink(), blocks[3]) {
		t.Fatalf("AppendixFLink() differs from fourth code block in %s", specPath)
	}
}

// TestAppendixGMatchesSpec checks that the sample of v0.0.7 is the code block
// of Appendix G.
func TestAppendixGMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.7", "appendix-g-lanes-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixG(), blocks[0]) {
		t.Fatalf("AppendixG() differs from first code block in %s", specPath)
	}
}

// TestAppendixHMatchesSpec checks that the sample of v0.1.0 and its C file are
// the code blocks of Appendices H (level.chi, game.chi) and I (draw.chi,
// main.chi, screen.c).
func TestAppendixHMatchesSpec(t *testing.T) {
	specH := filepath.Join("..", "..", "spec", "v0.1.0", "appendix-h-game-sample.md")
	blocksH := fencedBlocks(t, specH)
	if len(blocksH) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specH, len(blocksH))
	}
	specI := filepath.Join("..", "..", "spec", "v0.1.0", "appendix-i-game-sample-screen.md")
	blocksI := fencedBlocks(t, specI)
	if len(blocksI) != 3 {
		t.Fatalf("%s: %d code blocks, want 3", specI, len(blocksI))
	}
	files := AppendixH()
	if len(files) != 4 {
		t.Fatalf("AppendixH() returned %d files, want 4", len(files))
	}
	if files[0].Name != "main.chi" {
		t.Fatalf("AppendixH()[0].Name = %q, want main.chi", files[0].Name)
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	wantFiles := []struct {
		name  string
		spec  string
		block []byte
	}{
		{"level.chi", specH, blocksH[0]},
		{"game.chi", specH, blocksH[1]},
		{"draw.chi", specI, blocksI[0]},
		{"main.chi", specI, blocksI[1]},
	}
	for _, tc := range wantFiles {
		if !bytes.Equal(byName[tc.name], tc.block) {
			t.Fatalf("AppendixH() %s differs from %s", tc.name, tc.spec)
		}
	}
	if !bytes.Equal(AppendixHLink(), blocksI[2]) {
		t.Fatalf("AppendixHLink() differs from third code block in %s", specI)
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
		if strings.HasPrefix(trimmed, "}") || strings.HasPrefix(trimmed, "]") {
			effectiveDepth--
		}
		if i > 0 && strings.HasSuffix(lines[i-1], " or") {
			effectiveDepth++
		}
		if indent != effectiveDepth*4 {
			t.Errorf("%s:%d: indent %d, want %d (%q)", name, lineNo, indent, effectiveDepth*4, line)
			return
		}

		if depth == 0 {
			kind := topDeclKind(trimmed)
			if prevTopKind != "" {
				if (prevTopKind == "let" && kind == "let") || (prevTopKind == "import" && kind == "import") {
					// Zero or one blank line allowed between consecutive global lets or imports (16.2).
				} else if prevTopKind == "comment" {
					// Top-level comments attach directly to the following line.
				} else if prevTopKind == "mark" {
					// A @noalloc mark stands directly before its declaration (16.2, 29.1).
					if blankRun != 0 {
						t.Errorf("%s:%d: want 0 blank lines after @noalloc, got %d", name, lineNo, blankRun)
						return
					}
				} else if blankRun != 1 {
					t.Errorf("%s:%d: want 1 blank line before top-level decl, got %d", name, lineNo, blankRun)
					return
				}
			}
			prevTopKind = kind
		}
		blankRun = 0

		// Update block depth.
		if strings.HasPrefix(trimmed, "}") || strings.HasPrefix(trimmed, "]") {
			depth--
		}
		if (strings.HasSuffix(trimmed, "{") && !strings.HasSuffix(trimmed, "{}")) || strings.HasSuffix(trimmed, "[") {
			depth++
		}
	}
	if depth != 0 {
		t.Errorf("%s: unbalanced braces (final depth %d)", name, depth)
	}
}

func topDeclKind(trimmed string) string {
	switch {
	case strings.HasPrefix(trimmed, "import "):
		return "import"
	case strings.HasPrefix(trimmed, "fn "), strings.HasPrefix(trimmed, "pub fn "):
		return "fn"
	case strings.HasPrefix(trimmed, "struct "), strings.HasPrefix(trimmed, "pub struct "):
		return "struct"
	case strings.HasPrefix(trimmed, "let "), strings.HasPrefix(trimmed, "pub let "):
		return "let"
	case strings.HasPrefix(trimmed, "//"):
		return "comment"
	case trimmed == "@noalloc":
		return "mark"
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
		want string
	}{
		{"appendix_a.chi", AppendixA(), "799.200378\n"},
		{"appendix_b.chi", AppendixB(), "mean velocity at the start\n-0.0299999993\n0\nmean velocity after 100 steps\n-0.0358538516\n0.0204267167\n"},
		{"p1k.chi", Program(1000), "24269\n"},
		{"p5k.chi", Program(5000), "138090\n"},
		{"p10k.chi", Program(10000), "284697\n"},
		{"lf300.chi", LongFunction(300), "9406\n"},
		{"lf3000.chi", LongFunction(3000), "94609\n"},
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
			if string(out) != tc.want {
				t.Fatalf("%s printed %q, want %q", tc.name, out, tc.want)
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

	t.Run("appendix_f", func(t *testing.T) {
		appFDir := filepath.Join(tmp, "appf")
		if err := os.MkdirAll(appFDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range AppendixF() {
			p := filepath.Join(appFDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appFDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(appFDir, "level.c"), AppendixFLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(appFDir, "appendix_f")
		cmd := exec.Command(bin, "build", "main.chi", "-o", exePath, "--link", "level.c")
		cmd.Dir = appFDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendix F failed: %v\n%s", err, out)
		}
		// Without level.txt, Appendix F prints "no level".
		runNoFile := exec.Command(exePath)
		runNoFile.Dir = appFDir
		out, err := runNoFile.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_f (no level.txt) failed: %v\n%s", err, out)
		}
		if string(out) != "no level\n" {
			t.Fatalf("appendix_f (no level.txt) printed %q, want %q", out, "no level\n")
		}
		// With level.txt containing "E.C.E\n", Appendix F prints 1, 0, 4, 2.
		if err := os.WriteFile(filepath.Join(appFDir, "level.txt"), []byte("E.C.E\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runWithFile := exec.Command(exePath)
		runWithFile.Dir = appFDir
		out, err = runWithFile.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_f (with level.txt) failed: %v\n%s", err, out)
		}
		if want := "1\n0\n4\n2\n"; string(out) != want {
			t.Fatalf("appendix_f (with level.txt) printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_g.chi", func(t *testing.T) {
		p := filepath.Join(tmp, "appendix_g.chi")
		if err := os.WriteFile(p, AppendixG(), 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "appendix_g.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check appendix_g.chi failed: %v\n%s", err, out)
		}
		chkCmd := exec.Command(bin, "check", "appendix_g.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check appendix_g.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "appendix_g")
		cmd := exec.Command(bin, "build", "appendix_g.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_g.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_g failed: %v\n%s", err, out)
		}
		// The output that Appendix G gives.
		want := "129\n129\n8\n8\n11\n11\ntrue\n"
		if string(out) != want {
			t.Fatalf("appendix_g printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_h", func(t *testing.T) {
		appHDir := filepath.Join(tmp, "apph")
		if err := os.MkdirAll(appHDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range AppendixH() {
			p := filepath.Join(appHDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appHDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(appHDir, "screen.c"), AppendixHLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(appHDir, "appendix_h")
		cmd := exec.Command(bin, "build", "main.chi", "-o", exePath, "--link", "screen.c")
		cmd.Dir = appHDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendices H and I failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_h failed: %v\n%s", err, out)
		}
		// The output that Appendix H gives.
		want := "4\n321\n50\n0\n27\n3458353707\n"
		if string(out) != want {
			t.Fatalf("appendix_h printed %q, want %q", out, want)
		}
	})

	t.Run("lanes_1k.chi", func(t *testing.T) {
		src := Lanes(1000)
		p := filepath.Join(tmp, "lanes_1k.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "lanes_1k.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check lanes_1k.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified lanes_1k.chi (err=%v)", err)
		}
		chkCmd := exec.Command(bin, "check", "lanes_1k.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check lanes_1k.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "lanes_1k")
		cmd := exec.Command(bin, "build", "lanes_1k.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build lanes_1k.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running lanes_1k failed: %v\n%s", err, out)
		}
		// The compiler and the interpreter gave the same; floats are the same on
		// every target (22.1, 28.2).
		if want := "5580\n191.28125\n"; string(out) != want {
			t.Fatalf("lanes_1k printed %q, want %q", out, want)
		}
	})

	t.Run("modules_10k", func(t *testing.T) {
		modDir := filepath.Join(tmp, "mod10k")
		if err := os.MkdirAll(modDir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := Modules(10000)
		for _, f := range files {
			p := filepath.Join(modDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = modDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(modDir, "vault.c"), ModulesLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(modDir, "mod10k")
		cmd := exec.Command(bin, "build", files[0].Name, "-o", exePath, "--link", "vault.c")
		cmd.Dir = modDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Modules(10000) failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running mod10k failed: %v\n%s", err, out)
		}
		if want := "152537\n"; string(out) != want {
			t.Fatalf("mod10k printed %q, want %q", out, want)
		}
	})

	for _, n := range []int{4, 1000, 10000} {
		t.Run(fmt.Sprintf("late_error_%d", n), func(t *testing.T) {
			src := LateError(n)
			wantLine := LateErrorLine(src)
			if wantLine == 0 {
				t.Fatalf("LateErrorLine returned 0 for LateError(%d)", n)
			}
			name := fmt.Sprintf("late_%d.chi", n)
			if err := os.WriteFile(filepath.Join(tmp, name), src, 0o644); err != nil {
				t.Fatal(err)
			}
			exePath := filepath.Join(tmp, fmt.Sprintf("late_%d", n))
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
