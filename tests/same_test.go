package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// knownSameProgramPair records two programs in the same version whose text
// (apart from comments and the test header) is identical.
type knownSameProgramPair struct {
	version string
	a       string
	b       string
	reason  string
}

var knownSameProgramPairs = []knownSameProgramPair{
	// Both test E1001 using an illegal byte placed inside a // comment on line 4.
	{version: "v0.0.7", a: "02/control_char.chi", b: "02/invalid_utf8.chi", reason: "different illegal byte (control char vs invalid UTF-8) inside a comment"},
	{version: "v0.1.0", a: "02/control_char.chi", b: "02/invalid_utf8.chi", reason: "different illegal byte (control char vs invalid UTF-8) inside a comment"},
	// The four duplicate pairs kept as-is (programs under tests/v*/ are not removed).
	{version: "v0.0.7", a: "06/call_void_as_value.chi", b: "07/call_stmt_void_fn_as_value_let.chi", reason: "known duplicate covering void call as value under rules 6 and 7"},
	{version: "v0.1.0", a: "06/call_void_as_value.chi", b: "07/call_stmt_void_fn_as_value_let.chi", reason: "known duplicate covering void call as value under rules 6 and 7"},
	{version: "v0.0.7", a: "07/assign_let_with_init.chi", b: "08/immut_let_with_init.chi", reason: "known duplicate covering assignment to let under rules 7 and 8"},
	{version: "v0.1.0", a: "07/assign_let_with_init.chi", b: "08/immut_let_with_init.chi", reason: "known duplicate covering assignment to let under rules 7 and 8"},
	{version: "v0.0.7", a: "07/assign_let_with_init_compound.chi", b: "08/immut_let_compound_assign_init.chi", reason: "known duplicate covering compound assignment to let under rules 7 and 8"},
	{version: "v0.1.0", a: "07/assign_let_with_init_compound.chi", b: "08/immut_let_compound_assign_init.chi", reason: "known duplicate covering compound assignment to let under rules 7 and 8"},
	{version: "v0.0.7", a: "07/assign_loop_var_compound.chi", b: "08/immut_loop_var.chi", reason: "known duplicate covering compound assignment to loop variable under rules 7 and 8"},
	{version: "v0.1.0", a: "07/assign_loop_var_compound.chi", b: "08/immut_loop_var.chi", reason: "known duplicate covering compound assignment to loop variable under rules 7 and 8"},
	{version: "v0.1.0", a: "02/disallowed_single_quote.chi", b: "31/not_closed_e1009.chi", reason: "same unclosed byte literal test kept under both rules 2.10 and 31.1"},
}

// stripCommentsAndBlankLines removes // line comments, /* */ block comments
// (respecting string and byte literals), trims trailing spaces on each line,
// and drops blank lines.
func stripCommentsAndBlankLines(src []byte) string {
	var out bytes.Buffer
	n := len(src)
	i := 0
	for i < n {
		c := src[i]
		// String literal
		if c == '"' {
			out.WriteByte(c)
			i++
			for i < n {
				ch := src[i]
				out.WriteByte(ch)
				i++
				if ch == '\\' && i < n {
					out.WriteByte(src[i])
					i++
				} else if ch == '"' {
					break
				}
			}
			continue
		}
		// Byte literal
		if c == '\'' {
			out.WriteByte(c)
			i++
			for i < n {
				ch := src[i]
				out.WriteByte(ch)
				i++
				if ch == '\\' && i < n {
					out.WriteByte(src[i])
					i++
				} else if ch == '\'' {
					break
				}
			}
			continue
		}
		// Line comment
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			depth := 1
			for i < n && depth > 0 {
				if src[i] == '/' && i+1 < n && src[i+1] == '*' {
					depth++
					i += 2
				} else if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					depth--
					i += 2
				} else {
					if src[i] == '\n' {
						out.WriteByte('\n')
					}
					i++
				}
			}
			continue
		}
		out.WriteByte(c)
		i++
	}

	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		trimmed := strings.TrimRight(line, " \t")
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}

// normalizedProgram returns the comment-free normalized text of a test program.
// For a multi-module test (ending in /main.chi), all .chi files in its
// directory are included in sorted order so distinct helper modules are not
// collapsed together.
func normalizedProgram(tc string) (string, error) {
	if !strings.HasSuffix(tc, "/main.chi") {
		raw, err := os.ReadFile(filepath.FromSlash(tc))
		if err != nil {
			return "", err
		}
		return stripCommentsAndBlankLines(raw), nil
	}
	dir := filepath.Dir(filepath.FromSlash(tc))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".chi") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		b.WriteString("--- ")
		b.WriteString(name)
		b.WriteByte('\n')
		b.WriteString(stripCommentsAndBlankLines(raw))
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// TestSameProgramPairs finds two single-file programs in one version with equal
// text apart from comments and the test header, checking them against
// knownSameProgramPairs.
func TestSameProgramPairs(t *testing.T) {
	t.Parallel()

	type pairKey struct{ version, a, b string }
	known := make(map[pairKey]string, len(knownSameProgramPairs))
	for _, kp := range knownSameProgramPairs {
		if kp.reason == "" {
			t.Fatalf("known pair %s %s / %s has empty reason", kp.version, kp.a, kp.b)
		}
		a, b := kp.a, kp.b
		if a > b {
			a, b = b, a
		}
		key := pairKey{kp.version, a, b}
		if _, dup := known[key]; dup {
			t.Fatalf("duplicate entry in knownSameProgramPairs: %+v", key)
		}
		known[key] = kp.reason
	}

	seen := make(map[pairKey]bool)
	for _, ver := range suiteVersions {
		tests, err := discoverTests(ver)
		if err != nil {
			t.Fatalf("discoverTests(%s): %v", ver, err)
		}
		byNorm := make(map[string][]string)
		for _, tc := range tests {
			norm, err := normalizedProgram(tc)
			if err != nil {
				t.Fatalf("reading %s: %v", tc, err)
			}
			if norm == "" {
				continue
			}
			rel := strings.TrimPrefix(tc, ver+"/")
			byNorm[norm] = append(byNorm[norm], rel)
		}
		var unexpected []string
		for _, paths := range byNorm {
			if len(paths) < 2 {
				continue
			}
			slices.Sort(paths)
			for i := 0; i < len(paths); i++ {
				for j := i + 1; j < len(paths); j++ {
					key := pairKey{ver, paths[i], paths[j]}
					seen[key] = true
					if _, ok := known[key]; !ok {
						unexpected = append(unexpected, fmt.Sprintf("%s: %s == %s", ver, paths[i], paths[j]))
					}
				}
			}
		}
		sort.Strings(unexpected)
		for _, u := range unexpected {
			t.Errorf("unexpected duplicate program pair: %s", u)
		}
	}

	var stale []string
	for key := range known {
		if !seen[key] {
			stale = append(stale, fmt.Sprintf("%s: %s == %s", key.version, key.a, key.b))
		}
	}
	sort.Strings(stale)
	for _, s := range stale {
		t.Errorf("stale knownSameProgramPairs entry: %s", s)
	}
}
