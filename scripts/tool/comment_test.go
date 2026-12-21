package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const goodTally = "Tally: tier M, round 1, codex gpt-6.3-astra: 1 blocking, 2 non-blocking, 0 nit; fixed 1, issue 1, won't fix 1"

func TestTallyForms(t *testing.T) {
	const sums = ": 1 blocking, 2 non-blocking, 3 nit; fixed 4, issue 1, won't fix 1"
	for _, line := range []string{
		goodTally,
		"Tally: tier D, round 2, antigravity gemini-4-carbon-medium" + sums,
		"Tally: tier H, round 1, claude-code session opus-5.5" + sums,
		"Tally: tier H, extra review, claude-code subagent opus-5.5 high" + sums + "; alone 0",
		"Tally: tier H, round 2, claude-code subagent opus-5.5 high" + sums + "; alone 6",
		"Tally: decision review, round 3, codex gpt-6.3-astra" + sums,
		"Tally: tier M, copilot: 12 comments; fixed 10, issue 2, won't fix 0",
		"Tally: tier M, copilot: 0 comments; fixed 0, issue 0, won't fix 0",
		"Tally: decision review, round 100, codex m: 10000 blocking, 0 non-blocking, 0 nit; fixed 10000, issue 0, won't fix 0",
	} {
		first := strings.Replace(goodTally, "tier M", "decision review", 1)
		body := "Answers.\n\n```text\n" + first + "\n```\n" + line
		if err := checkBody(body, true); err != nil {
			t.Errorf("%q: %v", line, err)
		}
		if checkBody(body, false) == nil {
			t.Errorf("%q is accepted in another comment", line)
		}
	}
}

func TestTallyRefused(t *testing.T) {
	const codex = "Tally: tier M, round 1, codex gpt-6.3-astra: "
	for _, c := range []struct{ line, reason string }{
		// The answers do not add up, by one in each place.
		{codex + "2 blocking, 2 non-blocking, 0 nit; fixed 1, issue 1, won't fix 1", "4 findings but 3"},
		{codex + "1 blocking, 1 non-blocking, 0 nit; fixed 1, issue 1, won't fix 1", "2 findings but 3"},
		{codex + "1 blocking, 2 non-blocking, 1 nit; fixed 1, issue 1, won't fix 1", "4 findings but 3"},
		{codex + "1 blocking, 2 non-blocking, 0 nit; fixed 2, issue 1, won't fix 1", "3 findings but 4"},
		{codex + "1 blocking, 2 non-blocking, 0 nit; fixed 1, issue 0, won't fix 1", "3 findings but 2"},
		{codex + "1 blocking, 2 non-blocking, 0 nit; fixed 1, issue 1, won't fix 2", "3 findings but 4"},
		{"Tally: decision review, round 1, codex gpt-6.3-astra: 1 blocking, 0 non-blocking, 0 nit; fixed 0, issue 0, won't fix 0", "1 findings but 0"},
		{"Tally: tier M, copilot: 2 comments; fixed 1, issue 0, won't fix 0", "2 findings but 1"},
		{"Tally: tier M, copilot: 1 comments; fixed 1, issue 1, won't fix 0", "1 findings but 2"},
		// Other forms.
		{strings.Replace(goodTally, "tier M", "tier X", 1), "forms"},
		{strings.Replace(goodTally, "tier M, ", "", 1), "forms"},
		{strings.Replace(goodTally, "round 1", "round 3", 1), "forms"},
		{strings.Replace(goodTally, "round 1, ", "", 1), "forms"},
		{strings.Replace(goodTally, "tier M", "decision review", 1) + ".", "forms"},
		{"Tally: decision review, round 0, codex m: 0 blocking, 0 non-blocking, 0 nit; fixed 0, issue 0, won't fix 0", "forms"},
		{strings.Replace(goodTally, "codex", "claude", 1), "forms"},
		{strings.Replace(goodTally, "codex", "Codex", 1), "forms"},
		{strings.Replace(goodTally, " gpt-6.3-astra", "", 1), "forms"},
		{strings.Replace(goodTally, "0 nit", "0 nits", 1), "forms"},
		{strings.Replace(goodTally, ", 0 nit", "", 1), "forms"},
		{strings.Replace(goodTally, "fixed 1", "fixed 01", 1), "forms"},
		{strings.Replace(goodTally, "won't", "won\u2019t", 1), "forms"},
		{strings.Split(goodTally, ";")[0], "forms"},
		{"Tally: tier M, copilot: 4294967296 comments; fixed 4294967296, issue 0, won't fix 0", "out of range"},
		{"Tally: decision review, round 1, codex m: 4294967295 blocking, 1 non-blocking, 0 nit; fixed 0, issue 0, won't fix 0", "4294967296 findings but 0"},
		{goodTally + "\n" + strings.Replace(goodTally, "tier M", "tier X", 1), "forms"}, // after a good one
		{"Tally: tier M, round 1, copilot: 0 comments; fixed 0, issue 0, won't fix 0", "forms"},
		{"Tally:", "forms"},
		{goodTally + " ", "forms"},
		{" " + goodTally, "forms"},
		{"> " + goodTally, "forms"},
		{"- `" + goodTally + "`", "forms"},
		{"**Tally**: 3 findings", "forms"},
		{"\ufeff" + goodTally, "forms"},
		{"\u200b\u00a0" + goodTally, "forms"},
		{strings.Replace(goodTally, "Tally", "TALLY", 1), "forms"},
		{strings.Replace(goodTally, "Tally:", "Tally :", 1), "forms"},
		{strings.Replace(goodTally, "Tally:", "Tally\uff1a", 1), "forms"},
		{goodTally + "\r", "line feed"},
		{"x\r" + goodTally, "line feed"},
		{"x\u2028" + goodTally, "line feed"},
		{goodTally + "\xff", "UTF-8"},
		{goodTally + "\x00", "UTF-8"},
	} {
		err := checkBody("Answers.\n"+c.line, true)
		if err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%q: %v, want %q", c.line, err, c.reason)
		}
		if checkBody("Answers.\n"+c.line, false) == nil {
			t.Errorf("%q is accepted in another comment", c.line)
		}
	}
}

func TestTallyAlone(t *testing.T) {
	const (
		one      = "Tally: tier H, round 1, codex m: 1 blocking, 1 non-blocking, 0 nit; fixed 2, issue 0, won't fix 0"
		two      = "Tally: tier H, round 1, claude-code session m: 0 blocking, 0 non-blocking, 0 nit; fixed 0, issue 0, won't fix 0"
		later    = "Tally: tier H, round 2, codex m: 0 blocking, 0 non-blocking, 1 nit; fixed 1, issue 0, won't fix 0"
		extra    = "Tally: tier H, extra review, codex m: 1 blocking, 0 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0"
		decision = "Tally: decision review, round 1, codex m: 1 blocking, 0 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0"
		copilot  = "Tally: tier H, copilot: 1 comments; fixed 1, issue 0, won't fix 0"
	)
	for _, c := range []struct {
		lines  []string
		reason string // "" if accepted
	}{
		{[]string{one}, ""},
		{[]string{one + "; alone 2"}, ""}, // the other reviewer is in another comment
		{[]string{one, later, decision, copilot}, ""},
		{[]string{one, decision, decision, copilot, copilot}, ""},
		{[]string{one + "; alone 0", two + "; alone 0", later}, ""},
		{[]string{extra + "; alone 1"}, ""},
		{[]string{one + "; alone 1", later, extra + "; alone 0"}, ""},
		{[]string{one, two + "; alone 0"}, "line 2: a Tally: line of an extra review"},
		{[]string{one + "; alone 1", two}, "line 3: a Tally: line of an extra review"},
		{[]string{one, later, two}, "line 2: a Tally: line of an extra review"},
		{[]string{one + "; alone 0", two + "; alone 0", one}, "line 4: a Tally: line of an extra review"},
		{[]string{later, later + "; alone 0"}, "line 2: a Tally: line of an extra review"},
		{[]string{extra}, "line 2: a Tally: line of an extra review"},
		{[]string{strings.Replace(one, "fixed 2", "fixed 1", 1) + "; alone 1"}, "2 findings but 1 answers"},
		{[]string{one + "; alone 3"}, "2 findings but 3 alone"},
		{[]string{two + "; alone 1"}, "0 findings but 1 alone"},
		{[]string{one + "; alone 4294967296"}, "out of range"},
		{[]string{one + "; alone"}, "forms"},
		{[]string{one + "; alone 01"}, "forms"},
		{[]string{one + "; alone 1."}, "forms"},
		{[]string{one + ", alone 1"}, "forms"},
		{[]string{decision + "; alone 1"}, "forms"},
		{[]string{copilot + "; alone 1"}, "forms"},
	} {
		err := checkBody("Answers.\n"+strings.Join(c.lines, "\n"), true)
		if c.reason == "" && err != nil || c.reason != "" && (err == nil || !strings.Contains(err.Error(), c.reason)) {
			t.Errorf("%q: %v, want %q", c.lines, err, c.reason)
		}
	}
}

func TestNoTally(t *testing.T) {
	for _, body := range []string{"", "Fixed.\r\nThanks.", "The Tally: line is missing.", "Tallying: no", "Totally: no", "Fixed 3, issue 0."} {
		for _, tally := range []bool{true, false} {
			if err := checkBody(body, tally); err != nil {
				t.Errorf("%q: %v", body, err)
			}
		}
	}
}

// ghFiles makes a folder with a plain text, one with a Tally: line and other
// kinds of file, goes there and returns another folder, for the copies.
func ghFiles(t *testing.T) (copies string) {
	t.Helper()
	files, copies := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		"plain": "Fixed.\n", "tally": goodTally + "\n", "big": strings.Repeat("x", maxBody+1),
		"query": "mutation{addComment(input:{})}",
	} {
		if err := os.WriteFile(filepath.Join(files, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("tally", filepath.Join(files, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(files, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(files)
	return copies
}

const replies = "repos/o/r/pulls/7/comments/9/replies"

func TestGhArgs(t *testing.T) {
	copies := ghFiles(t)
	copied := copies + "/body1"
	for _, c := range []struct{ args, want []string }{
		{[]string{"pr", "comment", "7", "--body", "x\ny"}, []string{"pr", "comment", "7", "--body=x\ny"}},
		{[]string{"issue", "comment", "-bx", "7", "-R", "o/r"}, []string{"issue", "comment", "7", "--body=x", "--repo=o/r"}},
		{[]string{"pr", "comment", "7", "-F=plain"}, []string{"pr", "comment", "7", "--body-file=" + copied}},
		{[]string{"pr", "comment", "7", "--body-file", "plain"}, []string{"pr", "comment", "7", "--body-file=" + copied}},
		{[]string{"pr", "review", "7", "-cb", "x"}, []string{"pr", "review", "7", "--comment=true", "--body=x"}},
		{[]string{"pr", "review", "7", "--approve"}, []string{"pr", "review", "7", "--approve=true"}},
		{[]string{"pr", "close", "7", "-dc", "x"}, []string{"pr", "close", "7", "--delete-branch=true", "--comment=x"}},
		{[]string{"issue", "close", "7", "--reason", "not planned"}, []string{"issue", "close", "7", "--reason=not planned"}},
		{[]string{"api", replies, "-f", "body=@plain"}, []string{"api", replies, "--raw-field=body=@plain"}},
		{[]string{"api", replies, "-f", "body={branch} :repo"}, []string{"api", replies, "--raw-field=body={branch} :repo"}},
		{[]string{"api", replies, "-F", "body={id} at 10:30"}, []string{"api", replies, "--field=body={id} at 10:30"}},
		{[]string{"api", "repos/{owner}/{repo}/issues/7/comments", "-f", "body=x"}, []string{"api", "repos/{owner}/{repo}/issues/7/comments", "--raw-field=body=x"}},
		{[]string{"api", "graphql", "-F", "number=7", "-f", "_x1=y"}, []string{"api", "graphql", "--field=number=7", "--raw-field=_x1=y"}},
		{[]string{"api", "-X", "PATCH", "repos/o/r/issues/comments/9", "-Fbody=@plain", "--jq", ".id"},
			[]string{"api", "repos/o/r/issues/comments/9", "--method=PATCH", "--field=body=@" + copied, "--jq=.id"}},
	} {
		got, err := ghArgs(copies, false, c.args)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, %v", c.args, got, err)
		}
	}
	// What was checked stays, whatever happens to the file.
	if err := os.WriteFile("plain", []byte(goodTally), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(copied); err != nil || string(text) != "Fixed.\n" {
		t.Errorf("the copy: %q, %v", text, err)
	}
	// Writes that are no comments, and reads, stay as they are.
	for _, args := range [][]string{
		{"pr"},
		{"pr", "create", "--body-file", "-", "--title", ""},
		{"pr", "edit", "7", "--body-file", "tally"},
		{"pr", "merge", "7", "--auto", "--squash"},
		{"issue", "create", "-b", goodTally},
		{"api", "-X", "PATCH", "repos/o/r/issues/7", "--input", "-"},
		{"api", "-XDELETE", "repos/o/r/issues/7/labels/needs%20human"},
		{"api", "-X", "DELETE", "repos/o/r/issues/comments/9"},
		{"api", "-X", "DELETE", "repos/o/r/issues/7/labels/%7Bbranch%7D"},
		{"api", "--paginate", "repos/o/r/issues/7/comments?per_page=100", "--jq", ".[]"},
		{"api", "-X", "get", "repos/o/r/issues/7/comments", "-f", "since=x"},
		{"api", "repos/o/r/branches/{branch}"},
		{"api", "-X", "PATCH", "repos/o/r/issues/7", "-F", "title={branch}"},
	} {
		if got, err := ghArgs(copies, false, args); err != nil || !slices.Equal(got, args) {
			t.Errorf("%q: %q, %v", args, got, err)
		}
	}
	for _, query := range []string{
		`mutation{resolveReviewThread(input:{threadId:"x"}){thread{isResolved}}}`,
		`mutation{minimizeComment(input:{subjectId:"x",classifier:OUTDATED}){minimizedComment{isMinimized}}}`,
		`{repository(owner:"o",name:"r"){pullRequest(number:7){reviewThreads(first:9){nodes{isResolved}}}}}`,
	} {
		got, err := ghArgs(copies, false, []string{"api", "graphql", "-f", "query=" + query})
		if err != nil || !slices.Equal(got, []string{"api", "graphql", "--raw-field=query=" + query}) {
			t.Errorf("%q: %q, %v", query, got, err)
		}
	}
	if _, err := ghArgs(copies, true, []string{"api", "repos/o/r/issues/7/comments", "-F", "body=@tally"}); err != nil {
		t.Error(err)
	}
}

func TestGhArgsRefused(t *testing.T) {
	copies := ghFiles(t)
	const only = "posted only with"
	for _, c := range []struct {
		reason string
		args   []string
	}{
		// A Tally: line in each listed form.
		{only, []string{"pr", "comment", "7", "--body", goodTally}},
		{only, []string{"pr", "comment", "7", "--body=" + goodTally}},
		{only, []string{"issue", "comment", "7", "-b" + goodTally}},
		{only, []string{"issue", "comment", "7", "-b=" + goodTally}},
		{only, []string{"pr", "comment", "7", "--body-file", "tally"}},
		{only, []string{"pr", "comment", "7", "-Ftally"}},
		{only, []string{"pr", "comment", "7", "-F", "link"}},
		{only, []string{"pr", "review", "7", "-cb", goodTally}},
		{only, []string{"pr", "review", "7", "-c", "-F", "tally"}},
		{only, []string{"pr", "close", "7", "--comment", goodTally}},
		{only, []string{"pr", "reopen", "7", "-c", goodTally}},
		{only, []string{"issue", "close", "7", "-c", goodTally}},
		{only, []string{"issue", "reopen", "7", "-c" + goodTally}},
		{only, []string{"api", replies, "-f", "body=" + goodTally}},
		{only, []string{"api", replies, "-F", "body=@tally"}},
		{only, []string{"api", replies, "--field=body=@link"}},
		{only, []string{"api", replies, "-f", "body=x", "--raw-field", "body=" + goodTally}},
		{only, []string{"api", "-X", "PATCH", "repos/o/r/issues/comments/9", "-f", "body=" + goodTally}},
		{only, []string{"api", "https://api.github.com/repos/o/r/issues/7/Comments", "-f", "body=" + goodTally}},
		{only, []string{"api", "repos/o/r/issues/7/c%6fmments", "-f", "body=" + goodTally}},
		{only, []string{"api", "repos/o/r/pulls/7/reviews", "-f", "event=COMMENT", "-f", "comments[][body]=" + goodTally}},
		{only, []string{"api", "repos/o/r/commits/abc/comments", "-f", "body=" + goodTally}},
		// Bodies that cannot be read, or not as gh would.
		{"standard input", []string{"pr", "comment", "7", "--body-file", "-"}},
		{"standard input", []string{"api", replies, "-F", "body=@-"}},
		{"regular", []string{"pr", "comment", "7", "-F", "pipe"}},
		{"regular", []string{"pr", "comment", "7", "-F", "."}},
		{"no such file", []string{"pr", "comment", "7", "-F", "gone"}},
		{"bytes", []string{"pr", "comment", "7", "-F", "big"}},
		{"--input", []string{"api", replies, "--input", "plain"}},
		{"--input", []string{"api", "graphql", "--input", "query"}},
		{"query", []string{"api", replies + "?body=x", "-f", "a=b"}},
		{"one body", []string{"pr", "comment", "7"}},
		{"one body", []string{"pr", "comment", "7", "-b", "x", "-b", "y"}},
		{"one body", []string{"pr", "comment", "7", "-b", "x", "-F", "plain"}},
		{"not a listed", []string{"api", "graphql", "-f", "query=mutation{addComment(input:{body:\"x\"})}"}},
		{"not a listed", []string{"api", "/graphql", "-f", "query=mutation{addPullRequestReviewThreadReply(input:$i)}"}},
		{"not a listed", []string{"api", "graphql", "-F", "query=@query"}},
		// What gh would put together or fill in after the check.
		{"plain field", []string{"api", "graphql", "-f", "query[]=mutation{addCom", "-f", "query[]=ment(input:{})}"}},
		{"plain field", []string{"api", "graphql", "-F", "query[a]=x"}},
		{"plain field", []string{"api", "graphql", "-f", "=x"}},
		{"fill in", []string{"api", "graphql", "-F", "query=mutation{add{branch}(input:{})}"}},
		{"fill in", []string{"api", "graphql", "-F", "query=mutation{add:branch(input:{})}"}},
		{"fill in", []string{"api", replies, "-F", "body={branch}: tier M"}},
		{"fill in", []string{"api", replies, "-F", "body=x {owner}"}},
		{"fill in", []string{"api", replies, "--field=body=:repo"}},
		{"placeholder", []string{"api", "repos/o/r/issues/7/{branch}", "-f", "body=" + goodTally}},
		{"placeholder", []string{"api", "repos/o/r/issues/7/:branch", "-f", "body=" + goodTally}},
		{"not a listed", []string{"discussion", "comment", "7", "-b", "x"}},
		{"query", []string{"api", "graphql?query=mutation{addComment(input:{})}", "-X", "POST"}},
		{"query", []string{"api", "graphql?query=mutation{addComment(input:{})}", "-f", "a=b"}},
		{"one body", []string{"pr", "review", "7", "--comment"}},
		{"one body", []string{"pr", "review", "7", "-r"}},
		{"takes no value", []string{"pr", "review", "7", "--comment=" + goodTally}},
		{"takes no value", []string{"pr", "review", "7", "-c=" + goodTally}},
		// Flags that are not listed.
		{"listed flag", []string{"pr", "comment", "7", "--editor"}},
		{"listed flag", []string{"pr", "comment", "7", "-web"}},
		{"listed flag", []string{"pr", "comment", "7", "--edit-last", "-b", "x"}},
		{"listed flag", []string{"issue", "comment", "7", "--attach", "plain"}},
		{"listed flag", []string{"issue", "comment", "7", "--bod", "x"}},
		{"listed flag", []string{"issue", "comment", "-b", "x", "--", "7"}},
		{"needs a value", []string{"issue", "comment", "7", "-b"}},
		{"listed flag", []string{"api", replies, "--new", "x"}},
		{"one endpoint", []string{"api", "user", replies, "-f", "body=x"}},
		// A command hidden from the check.
		{"must come first", []string{"-R", "o/r", "pr", "comment", "7", "-b", "x"}},
		{"must come first", []string{"", "pr", "comment", "7", "-b", "x"}},
		{"must follow", []string{"pr", "-R", "o/r", "comment", "7", "-b", "x"}},
		{"must follow", []string{"issue", "", "comment", "7", "-b", "x"}},
	} {
		got, err := ghArgs(copies, false, c.args)
		if err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%q: %q, %v, want %q", c.args, got, err, c.reason)
		}
	}
}
