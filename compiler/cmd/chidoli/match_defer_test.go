package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestMatchDeferExits(t *testing.T) {
	for _, arms := range []int{2, 200} {
		for _, defers := range []int{1, 2} {
			for _, nested := range []bool{false, true} {
				for _, exit := range []string{"return", "return value", "break", "continue", "propagate"} {
					name := fmt.Sprintf("%d-arms/%d-outer-defers/nested=%t/%s", arms, defers, nested, exit)
					t.Run(name, func(t *testing.T) {
						source, want := matchDeferProgram(arms, defers, nested, exit)
						path := filepath.Join(t.TempDir(), "out.c")
						runProgram(t, source, want, "", "--no-cache", "--emit-c", path)
						code, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						checkMatchDeferJumps(t, string(code), arms, nested)
					})
				}
			}
		}
	}
}

func matchDeferProgram(arms, defers int, nested bool, exit string) (string, string) {
	var src strings.Builder
	depth := 0
	line := func(code string) { fmt.Fprintln(&src, strings.Repeat("    ", depth)+code) }
	open := func(code string) { line(code + " {"); depth++ }
	close := func() { depth--; line("}") }
	open("union Big")
	for i := range arms {
		line(fmt.Sprintf("C%d", i))
	}
	close()
	line("")
	open("fn clean(value: mut i64)")
	line("print(3)")
	line("value = 99")
	close()
	line("")
	header, jump := "fn probe(b: Big)", exit
	switch exit {
	case "return value":
		header += " -> i64"
	case "propagate":
		header += " -> Option[i64]"
		jump = "let ignored = missing?"
	}
	open(header)
	if exit == "propagate" {
		line("let missing: Option[i64] = None")
	}
	loop := exit == "break" || exit == "continue"
	if loop {
		open("for i in 0..2")
	}
	line("var value = 7")
	line("defer print(1)")
	if defers == 2 {
		open("arena scratch(64)")
		line("defer print(2)")
	}
	if nested {
		line("let wrapper = Some(b)")
		open("match wrapper")
		open("Some(inner)")
		open("match inner")
	} else {
		open("match b")
	}
	arm := func(pattern string, ownDefer bool) {
		open(pattern)
		if ownDefer {
			line("defer clean(mut value)")
		}
		line(jump)
		close()
	}
	for i := range arms {
		arm(fmt.Sprintf("Big.C%d", i), i%2 == 1)
	}
	close()
	if nested {
		close()
		arm("None", true)
		close()
	}
	if defers == 2 {
		close()
	}
	if loop {
		close()
		line("print(4)")
	}
	if exit == "propagate" {
		line("return Some(99)")
	}
	close()
	line("")
	open("fn main()")
	var want string
	for _, i := range []int{0, arms - 1} {
		call := fmt.Sprintf("probe(Big.C%d)", i)
		var cleanup string
		if i != 0 {
			cleanup += "3\n"
		}
		if defers == 2 {
			cleanup += "2\n"
		}
		cleanup += "1\n"
		want += cleanup
		switch exit {
		case "return", "break", "continue":
			line(call)
			if exit == "continue" {
				want += cleanup
			}
			if loop {
				want += "4\n"
			}
		case "return value":
			line("print(" + call + ")")
			want += "7\n"
		case "propagate":
			open("match " + call)
			open("None")
			line("print(5)")
			close()
			open("Some(found)")
			line("print(found)")
			close()
			close()
			want += "5\n"
		}
	}
	close()
	return src.String(), want
}

func checkMatchDeferJumps(t *testing.T, code string, arms int, nested bool) {
	t.Helper()
	// Rule 14.5 emits the dispatch jump followed by the normal exit
	// label. Each arm closes with a jump back to that exit label.
	headers := regexp.MustCompile(`\bgoto chdt_\w+; (chdt_\w+): goto chdt_\w+;(?: (chdt_M\w+): goto (chdt_\w+);)?`)
	matches := headers.FindAllStringSubmatch(code, -1)
	wantMatches := 1
	if nested {
		wantMatches++
	}
	if len(matches) < wantMatches {
		t.Fatalf("found %d match headers, want at least %d", len(matches), wantMatches)
	}
	limits := map[string]int{matches[0][1]: 3}
	wantEnds := map[string]int{matches[0][1]: arms}
	if nested {
		wantEnds[matches[0][1]] = 2
		wantEnds[matches[1][1]] = arms
		// The three jumps open from the outer match and two from
		// the inner match remain open across the inner arms.
		limits[matches[1][1]] = 5
	}

	tokens := regexp.MustCompile(`\b(chdt_\w+):|\bgoto (chdt_\w+);( })?`)
	seen := make(map[string]bool)
	pending := make(map[string]int)
	open := 0
	ends := make(map[string]int)
	for _, token := range tokens.FindAllStringSubmatch(code, -1) {
		if label := token[1]; label != "" {
			seen[label] = true
			open -= pending[label]
			delete(pending, label)
			continue
		}
		target := token[2]
		if !seen[target] {
			open++
			pending[target]++
		}
		if limit, arm := limits[target]; arm && token[3] != "" {
			ends[target]++
			if open > limit {
				t.Fatalf("arm %d ending at %s has %d forward jumps open, want at most %d under rule 14.15", ends[target], target, open, limit)
			}
		}
	}
	for _, match := range matches[:wantMatches] {
		label := match[1]
		if ends[label] != wantEnds[label] {
			t.Errorf("found %d arm ends at %s, want %d", ends[label], label, wantEnds[label])
		}
		if match[2] == "" {
			t.Errorf("match with normal exit %s is missing its shared defer exit", label)
		}
	}
	if nested && matches[1][3] != matches[0][2] {
		t.Errorf("inner shared defer exit jumps to %q, want outer shared defer exit %q", matches[1][3], matches[0][2])
	}
}
