package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type gateFixture map[string]string

func (f gateFixture) get(path string, list bool) ([]byte, error) {
	data, ok := f[path]
	if !ok {
		return nil, fmt.Errorf("fixture unavailable")
	}
	if list != strings.HasPrefix(data, "[") && !strings.HasPrefix(data, "!") {
		return nil, fmt.Errorf("wrong pagination for %s", path)
	}
	return []byte(strings.TrimPrefix(data, "!")), nil
}

const (
	inventory     = "issues?state=all&per_page=100"
	milestones    = "milestones?state=all&per_page=100"
	donePath      = "issues/1/comments"
	deferredPath  = "issues/5/comments"
	decisionPath  = "issues/comments/91"
	holeTimeline  = "issues/1/timeline"
	faultTimeline = "issues/3/timeline"
	reviewsPath   = "pulls/6/reviews"
	eventsPath    = "issues/6/events"
	decisionURL   = "https://github.com/a/b/issues/90#issuecomment-91"
)

func fixtureIssue(n int, v, label, state string, count int, extra string) string {
	labels := "[]"
	if label != "" {
		labels = fmt.Sprintf(`[{"name":%q}]`, label)
	}
	return fmt.Sprintf(`{"number":%d,"milestone":{"title":%q},"labels":%s,"state":%q,"comments":%d,%s}`, n, v, labels, state, count, extra)
}

func fixtureComment(id int, login, body string, day int) string {
	return fmt.Sprintf(`{"id":%d,"user":{"login":%q},"body":%q,"created_at":"2026-01-%02dT00:00:00Z","updated_at":"2026-01-%02dT00:00:00Z","issue_url":"https://api.github.com/repos/a/b/issues/90"}`, id, login, body, day, day)
}

func fixtureCross(n int) string {
	return fmt.Sprintf(`{"event":"cross-referenced","created_at":"2026-01-02T00:00:00Z","source":{"type":"issue","issue":{"number":%d,"repository_url":"https://api.github.com/repos/a/b"}}}`, n)
}

func fixturePull(n int, body string) string {
	return fmt.Sprintf(`{"number":%d,"state":"closed","merged":true,"merged_at":"2026-01-05T00:00:00Z","body":%q}`, n, body)
}

func newGateFixture() gateFixture {
	const marker = `"pull_request":{}`
	return gateFixture{
		milestones: `[{"title":"v1.9.0"},{"title":"v1.11.0"}][{"title":"v1.10.0"},{"title":"v2.0.0"}]`,
		inventory: "[" + strings.Join([]string{
			fixtureIssue(1, "v1.11.0", "hole-search", "closed", 1, `"closed_at":"2026-01-03T00:00:00Z"`),
			fixtureIssue(2, "v1.11.0", "codebase-review", "open", 0, `"created_at":"2026-01-04T00:00:00Z"`),
			fixtureIssue(3, "v1.11.0", "", "closed", 0, `"state_reason":"completed","created_at":"2026-01-01T00:00:00Z"`),
			fixtureIssue(4, "v1.11.0", "", "closed", 0, marker),
			fixtureIssue(5, "v1.9.0", "deferred", "closed", 1, `"body":"ignored"`),
			fixtureIssue(6, "v1.10.0", "acceptance", "closed", 0, marker),
			fixtureIssue(7, "v1.10.0", "", "closed", 0, marker),
			fixtureIssue(8, "v1.11.0", "", "closed", 0, marker),
		}, ",") + "]",
		donePath:            "[" + fixtureComment(11, "chidoli-agents[bot]", "Hole search done: #8\nPrograms tried: 1\nFaults: #3", 2) + "]",
		"issues/2/comments": "[]", "issues/3/comments": "[]",
		holeTimeline:      "[" + fixtureCross(3) + "]",
		faultTimeline:     "[" + fixtureCross(4) + "]",
		deferredPath:      "[" + fixtureComment(51, "app/chidoli-agents", "Deferred to: v1.11.0 (#6)\r\nReason", 6) + "]",
		"pulls/4":         fixturePull(4, "Fixes the fault of #3."),
		"pulls/6":         fixturePull(6, "#999\n## Deferred improvements for later\n- #5 v1.11.0\n## Other\n#999"),
		"pulls/7":         fixturePull(7, "## Deferred improvements\n| #5 | v1.11.0. |"),
		"pulls/8":         fixturePull(8, ""),
		reviewsPath:       `[][{"user":{"login":"owner"},"state":"APPROVED","submitted_at":"2026-01-02T00:00:00Z"}]`,
		eventsPath:        "[]",
		"pulls/7/reviews": `[][{"user":{"login":"owner"},"state":"APPROVED","submitted_at":"2026-01-02T00:00:00Z"}]`,
		"issues/7/events": "[]",
		decisionPath:      fixtureComment(91, "owner", "Defer #5 to v1.11.0", 4),
		"graphql/6":       `{"data":{"repository":{"pullRequest":{"number":6,"mergedAt":"2026-01-05T00:00:00Z","lastEditedAt":null}}}}`,
		"graphql/7":       `{"data":{"repository":{"pullRequest":{"number":7,"mergedAt":"2026-01-05T00:00:00Z","lastEditedAt":null}}}}`,
	}
}

func (f gateFixture) replace(path, old, new string) {
	if !strings.Contains(f[path], old) {
		panic("missing fixture text " + old)
	}
	f[path] = strings.Replace(f[path], old, new, 1)
}

func (f gateFixture) add(path, value string) {
	f[path] += "[" + value + "]"
}

func (f gateFixture) openPR(n int, draft bool) {
	f.replace(inventory, fixtureIssue(n, "v1.11.0", "", "closed", 0, `"pull_request":{}`), fixtureIssue(n, "v1.11.0", "", "open", 0, `"pull_request":{}`))
	f[fmt.Sprintf("pulls/%d", n)] = fmt.Sprintf(`{"number":%d,"state":"open","merged":false,"draft":%t}`, n, draft)
}

func (f gateFixture) extraDeferral(body string, day int) {
	f.replace(inventory, `"comments":1,"body"`, `"comments":2,"body"`)
	f.add(deferredPath, fixtureComment(52, "owner", body, day))
}

// output runs the gate and returns what it printed, whatever its status.
func (f gateFixture) output(accept bool) string {
	var out bytes.Buffer
	g := gate{src: f, out: &out, repo: "a/b", owner: "owner", version: "v1.11.0", acceptance: accept}
	g.run()
	return out.String()
}

// secondByComment adds a second record, to v2.0.0, decided by the
// maintainer's comment 91 on day 7 and recorded on day 8.
func (f gateFixture) secondByComment() {
	f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", 8)
	f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 7)
}

// secondByPR adds a second record, to v2.0.0, decided by pull request #7
// with the given rows: the maintainer approves it on day approve and, unless
// remove is "", removes needs-human on that day; it merges on day merge and
// the record is made on day record.
func (f gateFixture) secondByPR(rows, approve, remove, merge string, record int) {
	f["pulls/7"] = strings.Replace(fixturePull(7, "## Deferred improvements\n"+rows), "01-05", "01-"+merge, 1)
	f["graphql/7"] = strings.Replace(f["graphql/7"], "01-05", "01-"+merge, 1)
	f["pulls/7/reviews"] = `[{"user":{"login":"owner"},"state":"APPROVED","submitted_at":"2026-01-` + approve + `T00:00:00Z"}]`
	if remove != "" {
		f["issues/7/events"] = strings.Replace(removal, "01-04", "01-"+remove, 1)
	}
	f.extraDeferral("Deferred to: v2.0.0 (#7)", record)
}

// olderAcceptance makes #5's first record cite #10, the acceptance of
// v1.9.0, which deferred it to v1.10.0, instead of #6.
func (f gateFixture) olderAcceptance() {
	f.add(inventory, fixtureIssue(10, "v1.9.0", "acceptance", "closed", 0, `"pull_request":{}`))
	f["pulls/10"] = fixturePull(10, "## Deferred improvements\n- #5 v1.10.0")
	f["pulls/10/reviews"] = f["pulls/7/reviews"]
	f["issues/10/events"] = "[]"
	f["graphql/10"] = strings.Replace(f["graphql/7"], `"number":7`, `"number":10`, 1)
	f.replace(deferredPath, "v1.11.0 (#6)", "v1.10.0 (#10)")
}

func (f gateFixture) check(t *testing.T, accept bool, status int, want string) {
	t.Helper()
	var out bytes.Buffer
	g := gate{src: f, out: &out, repo: "a/b", owner: "owner", version: "v1.11.0", acceptance: accept}
	if got := g.run(); got != status || !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "version gate finished") {
		t.Fatalf("status %d, want %d and %q\n%s", got, status, want, out.String())
	}
}

func TestGateSearch(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"missing", inventory, "hole-search", "other", "0 hole search"},
		{"two", inventory, "codebase-review", "hole-search", "2 hole search"},
		{"open", inventory, "closed", "open", "not closed"},
		{"early closure", inventory, "01-03", "01-01", "not closed"},
		{"no comment", donePath, "Hole search done:", "other", "0 App done"},
		{"wrong author", donePath, "chidoli-agents[bot]", "owner", "0 App done"},
		{"edited", donePath, `"updated_at":"2026-01-02`, `"updated_at":"2026-01-03`, "edited"},
		{"fault open", inventory, `"closed","comments":0,"state_reason"`, `"open","comments":0,"state_reason"`, "not completed"},
		{"not planned", inventory, "completed", "not_planned", "not completed"},
		{"duplicate with fix", inventory, "completed", "duplicate", "not completed"},
		{"fix before fault", "pulls/4", "2026-01-05", "2025-06-01", "no merged fix"},
		{"fix at fault creation", inventory, "01-01", "01-05", "no merged fix"},
		{"missing fault time", inventory, `"created_at":"2026-01-01`, `"missing":"2026-01-01`, "no creation time"},
		{"late reference", faultTimeline, "01-02", "01-06", "no merged fix"},
		{"missing reference time", faultTimeline, "created_at", "missing", "without a time"},
		{"missing merge", "pulls/4", "merged_at", "missing", "inconsistent"},
		{"malformed merge", "pulls/4", "2026-01-05", "bad", "invalid response from pulls/4"},
		{"no fix", faultTimeline, fixtureCross(4), "", "no merged fix"},
		{"unmerged fix", "pulls/4", "true", "false", "no merged fix"},
		{"missing reference", donePath, "#8", "#999", "missing #999"},
		{"bad reference", holeTimeline, "repos/a/b", "repos/a", "invalid cross-reference"},
		{"unknown state", inventory, "closed", "unknown", "invalid or duplicate"},
		{"bad PR", "pulls/8", `,"merged":true`, "", "inconsistent"},
		{"missing milestone", milestones, "v1.11.0", "v1.12.0", "missing milestone"},
		{"lost comments", inventory, `"comments":1`, `"comments":2`, "count does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(tc.path, tc.old, tc.new)
			f.check(t, false, 1, tc.want)
		})
	}
	t.Run("two done", func(t *testing.T) {
		f := newGateFixture()
		f.add(donePath, fixtureComment(12, "app/chidoli-agents", "Hole search done:", 2))
		f.check(t, false, 1, "2 App done")
	})
	t.Run("reference at merge and later", func(t *testing.T) {
		f := newGateFixture()
		f.replace(faultTimeline, "01-02", "01-06")
		f.add(faultTimeline, strings.Replace(fixtureCross(4), "01-02", "01-05", 1))
		f.check(t, true, 0, "#3 has a merged fix")
	})
	for _, tc := range []struct {
		name  string
		n     int
		draft bool
	}{
		{"comment only", 8, false}, {"timeline only", 8, true}, {"open fix", 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			if tc.draft {
				f.replace(donePath, "#8", "")
				f.add(holeTimeline, fixtureCross(8))
			}
			f.openPR(tc.n, tc.draft)
			f.check(t, false, 1, fmt.Sprintf("#%d linked to", tc.n))
		})
	}
	// The audit's case: someone else's mention puts a merged pull request on
	// the fault's timeline, but the pull request does not name the fault.
	for _, tc := range []struct{ name, body string }{
		{"fix that does not name the fault", "An unrelated change."},
		{"fix that names a longer number", "Fixes #31."},
		{"fix that names the fault only after its digits", "Fixes 3."},
		{"fix that names it inside a word", "Fixes #3abc."},
		{"fix that names it with a suffix", "Fixes #3_x."},
		{"fix that names another repository's issue", "Fixes other/repo#3."},
		{"fix that names it before a letter", "Fixes #3\u00e9."},
		{"fix that names it after a letter", "Fixes \u03b1#3."},
		{"fix that names a decimal number", "Fixes #3.1."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace("pulls/4", "Fixes the fault of #3.", tc.body)
			f.check(t, false, 1, "#3 has no merged fix")
		})
	}
	for _, body := range []string{"Fixes #31 and #3.", "#3", "(#3)", "Fixes #3, #4", "Fixes #3.\\nNext line", "Fixes #3. Then"} {
		t.Run("fix that names the fault: "+body, func(t *testing.T) {
			f := newGateFixture()
			f.replace("pulls/4", "Fixes the fault of #3.", body)
			f.check(t, true, 0, "#3 has a merged fix")
		})
	}
	t.Run("fix named in the title", func(t *testing.T) {
		f := newGateFixture()
		f.replace("pulls/4", `"body":"Fixes the fault of #3."`, `"title":"Fix #3","body":""`)
		f.check(t, true, 0, "#3 has a merged fix")
	})
	t.Run("open alongside merged fix", func(t *testing.T) {
		f := newGateFixture()
		f.replace(donePath, "#8", "")
		f.add(faultTimeline, fixtureCross(8))
		f.openPR(8, false)
		f.check(t, false, 1, "#8 linked to #3 is open")
	})
	t.Run("external reference and closed PR", func(t *testing.T) {
		f := newGateFixture()
		f.add(holeTimeline, strings.Replace(fixtureCross(999), "a/b", "a/bb", 1))
		f.replace("pulls/8", "true", "false")
		f.check(t, false, 0, "closed without merge")
	})
}

// addOffer adds #n, an open pull request that offers v1.11.0, linked to the
// search for holes and to its fault.
func (f gateFixture) addOffer(n int) {
	f.add(inventory, fixtureIssue(n, "v1.11.0", "acceptance", "open", 0, `"pull_request":{}`))
	f[fmt.Sprintf("pulls/%d", n)] = fmt.Sprintf(`{"number":%d,"state":"open","merged":false,"draft":true,"body":"Names #1 and #3.","labels":[{"name":"role: spec"},{"name":"acceptance"}],"milestone":{"title":"v1.11.0"},"user":{"login":"chidoli-agents[bot]"},"head":{"ref":"spec/accept","repo":{"full_name":"a/b"}},"base":{"ref":"main","repo":{"full_name":"a/b"}}}`, n)
	f.add(holeTimeline, fixtureCross(n))
	f.add(faultTimeline, fixtureCross(n))
}

func TestGateOffer(t *testing.T) {
	newOffer := func() gateFixture {
		f := newGateFixture()
		f.addOffer(20)
		return f
	}
	newOffer().check(t, true, 0, "ok   #20 linked to #1 offers v1.11.0\n")
	newOffer().check(t, true, 0, "ok   #20 linked to #3 offers v1.11.0\n")
	newOffer().check(t, false, 1, "FAIL #20 linked to #1 is open\n")
	for _, tc := range []struct{ name, path, old, new string }{
		{"author", "pulls/20", "chidoli-agents[bot]", "owner"},
		{"branch", "pulls/20", "spec/accept", "impl/accept"},
		{"longer prefix", "pulls/20", "spec/accept", "specimen/accept"},
		{"label gone since", "pulls/20", `{"name":"acceptance"}`, `{"name":"other"}`},
		{"version changed since", "pulls/20", `"milestone":{"title":"v1.11.0"}`, `"milestone":{"title":"v2.0.0"}`},
		{"version gone since", "pulls/20", `"milestone":{"title":"v1.11.0"}`, `"milestone":null`},
		{"fork", "pulls/20", `"ref":"spec/accept","repo":{"full_name":"a/b"}`, `"ref":"spec/accept","repo":{"full_name":"c/b"}`},
		{"deleted fork", "pulls/20", `"ref":"spec/accept","repo":{"full_name":"a/b"}`, `"ref":"spec/accept","repo":null`},
		{"base", "pulls/20", `"ref":"main"`, `"ref":"other"`},
		{"base repository", "pulls/20", `"ref":"main","repo":{"full_name":"a/b"}`, `"ref":"main","repo":{"full_name":"c/b"}`},
		{"label", inventory, `"title":"v1.11.0"},"labels":[{"name":"acceptance"}]`, `"title":"v1.11.0"},"labels":[{"name":"other"}]`},
		{"version", inventory, `"title":"v1.11.0"},"labels":[{"name":"acceptance"}]`, `"title":"v2.0.0"},"labels":[{"name":"acceptance"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOffer()
			f.replace(tc.path, tc.old, tc.new)
			f.check(t, true, 1, "FAIL #20 linked to #1 is open\n")
			f.check(t, true, 1, "FAIL #20 linked to #3 is open\n")
		})
	}
	t.Run("two", func(t *testing.T) {
		f := newOffer()
		f.addOffer(21)
		f.check(t, true, 1, "found 2 open acceptance pull requests for v1.11.0")
		f.check(t, true, 1, "FAIL #20 linked to #1 is open\n")
		f.check(t, true, 1, "FAIL #21 linked to #1 is open\n")
	})
	t.Run("two that are not linked", func(t *testing.T) {
		f := newOffer()
		f.addOffer(21)
		for _, n := range []int{20, 21} {
			f.replace(holeTimeline, "["+fixtureCross(n)+"]", "")
			f.replace(faultTimeline, "["+fixtureCross(n)+"]", "")
		}
		f.check(t, true, 1, "finished with 1 failures")
		f.check(t, true, 1, "FAIL found 2 open acceptance pull requests for v1.11.0\n")
		f.check(t, false, 0, "finished with 0 failures")
	})
	t.Run("another open pull request", func(t *testing.T) {
		f := newOffer()
		f.openPR(8, false)
		f.check(t, true, 1, "FAIL #8 linked to #1 is open\n")
	})
	t.Run("a fault still needs its merged fix", func(t *testing.T) {
		f := newOffer()
		f.replace(faultTimeline, fixtureCross(4), "")
		// Not linked to the search, whose pull requests never count as a fix.
		f.replace(holeTimeline, "["+fixtureCross(20)+"]", "")
		// Only "merged" says that it is not: its other data would do.
		f.replace("pulls/20", `"body":"Names #1 and #3."`, `"merged_at":"2026-01-05T00:00:00Z","body":"Fixes #3."`)
		f.check(t, true, 1, "#3 has no merged fix")
	})
	t.Run("unreadable", func(t *testing.T) {
		f := newOffer()
		delete(f, "pulls/20")
		f.check(t, true, 1, "cannot read pulls/20")
	})
}

func TestGateOrder(t *testing.T) {
	for _, accept := range []bool{false, true} {
		newGateFixture().check(t, accept, 0, "review followed")
		for _, day := range []string{"01", "02", "03"} {
			f := newGateFixture()
			f.replace(inventory, "01-04", "01-"+day)
			f.check(t, accept, 1, "codebase review opened before")
		}
		f := newGateFixture()
		f.add(inventory, fixtureIssue(10, "v1.11.0", "codebase-review", "open", 0, `"created_at":"2026-01-04T00:00:00Z"`))
		f["issues/10/comments"] = "[]"
		f.check(t, accept, 1, "2 codebase review")
	}
	f := newGateFixture()
	f.replace(inventory, "codebase-review", "other")
	f.check(t, false, 0, "no codebase review yet")
	f.check(t, true, 1, "0 codebase review")
}

func TestGateFetch(t *testing.T) {
	for path := range newGateFixture() {
		t.Run(path, func(t *testing.T) {
			f := newGateFixture()
			// Paths read only for a second record.
			switch path {
			case decisionPath:
				f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", 8)
				f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 7)
			case "pulls/7", "graphql/7", "pulls/7/reviews", "issues/7/events":
				f.extraDeferral("Deferred to: v2.0.0 (#7)", 8)
				f["pulls/7"] = fixturePull(7, "## Deferred improvements\n| #5 | v2.0.0 |")
			}
			delete(f, path)
			f.check(t, true, 1, "cannot read "+path)
		})
	}
	for _, bad := range []string{"", "null", "{}", "[", "[null]", "[]null", "[]{}", "[][", "[]garbage"} {
		f := newGateFixture()
		f[eventsPath] = "!" + bad
		f.check(t, false, 1, "FAIL")
	}
}

func TestGateUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"v1.2.3"}, {"v1.2", "--before-review"}, {"1.2.3", "--before-review"}, {"v1.2.3", "--other"}, {"v1.2.3", "--before-review", "extra"}} {
		if status, err := run(append([]string{"check-version"}, args...)); status != 2 || err == nil {
			t.Errorf("%v: %d %v", args, status, err)
		}
	}
}

func TestGateDeferrals(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"missing", deferredPath, "Deferred to:", "Other:", "has no Deferred to:"},
		{"malformed", deferredPath, "(#6)", "(#6) extra", "malformed"},
		{"edited", deferredPath, `"updated_at":"2026-01-06`, `"updated_at":"2026-01-07`, "deferral was edited"},
		{"stranger alone", deferredPath, "app/chidoli-agents", "else", "has no Deferred to:"},
		{"unmerged", "pulls/6", "true", "false", "0 merged acceptance"},
		{"no approval", reviewsPath, "APPROVED", "COMMENTED", "no verified"},
		{"late approval", reviewsPath, "01-02", "01-06", "no verified"},
		{"other reviewer", reviewsPath, "owner", "other", "no verified"},
		{"unknown review", reviewsPath, "APPROVED", "UNKNOWN", "unknown review"},
		{"wrong issue", "pulls/6", "#5", "#50", "no verified"},
		{"wrong version", "pulls/6", "v1.11.0", "v1.11.01", "no verified"},
		{"removed label", inventory, `"name":"deferred"`, `"name":"other"`, "lacks the deferred label"},
		{"no acceptance", inventory, "acceptance", "other", "0 merged acceptance"},
		{"unmerged acceptance", "pulls/6", "true", "false", "0 merged acceptance"},
		{"missing section", "pulls/6", "## Deferred", "### Deferred", "no Deferred improvements section"},
		{"duplicate section", "pulls/6", "## Other", "## Deferred improvements", "duplicate Deferred"},
		{"listed missing", "pulls/6", "#5", "#999", "not an issue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(tc.path, tc.old, tc.new)
			f.check(t, false, 1, tc.want)
		})
	}
	for _, tc := range []struct{ name, old, new string }{
		{"App decision", "owner", "chidoli-agents[bot]"}, {"wrong parent", "issues/90", "issues/900"},
		{"foreign reference", "Defer #5", "defer other/repo#5"}, {"letter prefix", "#5", "x#5"},
		{"wrong id", `"id":91`, `"id":92`}, {"wrong issue", "#5", "#6"}, {"wrong version", "v2.0.0", "v3.0.0"},
		{"edited", `"updated_at":"2026-01-07`, `"updated_at":"2026-01-08`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.secondByComment()
			f.replace(decisionPath, tc.old, tc.new)
			f.check(t, false, 1, "no verified")
		})
	}
	t.Run("wrong repo", func(t *testing.T) {
		f := newGateFixture()
		f.secondByComment()
		f.replace(deferredPath, "github.com/a/b/", "github.com/a/other/")
		f.check(t, true, 1, "no verified maintainer decision for v2.0.0")
	})
	t.Run("unmerged decision", func(t *testing.T) {
		f := newGateFixture()
		f.secondByPR("| #5 | v2.0.0 |", "07", "", "08", 9)
		f.check(t, true, 0, "#5 deferred to v2.0.0")
		f.replace("pulls/7", `"merged":true`, `"merged":false`)
		f.check(t, true, 1, "no verified maintainer decision for v2.0.0")
	})
	t.Run("label removal", func(t *testing.T) {
		f := newGateFixture()
		f[reviewsPath] = "[]"
		f[eventsPath] = removal
		f.check(t, true, 0, "#5 deferred")
		f.replace(eventsPath, "needs-human", "other")
		f.check(t, true, 1, "no verified")
		f[eventsPath] = removal
		f.replace(eventsPath, "owner", "other")
		f.check(t, true, 1, "no verified")
	})
	t.Run("two acceptances", func(t *testing.T) {
		f := newGateFixture()
		f.add(inventory, fixtureIssue(9, "v1.10.0", "acceptance", "closed", 0, `"pull_request":{}`))
		f["pulls/9"] = fixturePull(9, "")
		f.check(t, true, 1, "2 merged acceptance")
	})
	t.Run("stranger warned", func(t *testing.T) {
		f := newGateFixture()
		f.extraDeferral("Deferred to: invalid", 4)
		f.replace(deferredPath, "owner", "stranger")
		f.check(t, true, 0, "WARN #5")
	})
	t.Run("listed only without line", func(t *testing.T) {
		f := newGateFixture()
		f.replace(inventory, "deferred", "other")
		f.replace(deferredPath, "Deferred to:", "Other:")
		f.check(t, false, 1, "has no Deferred to:")
	})
	for _, v := range []string{"v1.10.0", "v1.11.0", "v2.0.0"} {
		t.Run("unlisted "+v, func(t *testing.T) {
			f := newGateFixture()
			f.replace(inventory, "v1.9.0", v)
			f.replace(inventory, "deferred", "other")
			f.replace("pulls/6", "- #5 v1.11.0", "None.")
			f.check(t, false, 1, "lacks the deferred label")
		})
	}
	for _, name := range []string{"older milestone", "no milestone"} {
		t.Run("unlisted re-deferral with "+name, func(t *testing.T) {
			f := newGateFixture()
			f.replace("pulls/6", "- #5 v1.11.0", "None.")
			f.olderAcceptance()
			f.extraDeferral("Deferred to: v1.11.0 ("+decisionURL+")", 8)
			f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v1.11.0", 7)
			if name == "no milestone" {
				f.replace(inventory, `{"title":"v1.9.0"}`, "null")
			}
			f.replace(inventory, `"state":"closed","comments":2`, `"state":"open","comments":2`)
			f.check(t, false, 0, "#5 deferred to v1.11.0 (open)")
			f.replace(inventory, `[{"name":"deferred"}]`, "[]")
			f.check(t, true, 1, "#5 deferred to v1.11.0 is still open")
			f.check(t, true, 1, "#5 lacks the deferred label")
		})
	}
	t.Run("label alone", func(t *testing.T) {
		f := newGateFixture()
		f.replace("pulls/6", "- #5 v1.11.0", "None.")
		f.replace(deferredPath, "Deferred to:", "Other:")
		f.check(t, false, 1, "has no Deferred to:")
	})
}

func TestGateHistory(t *testing.T) {
	f := newGateFixture()
	f.check(t, true, 0, "ok   #5 deferred to v1.11.0 (closed)")
	f.replace(inventory, `"closed","comments":1,"body"`, `"open","comments":1,"body"`)
	f.check(t, false, 0, "ok   #5 deferred to v1.11.0 (open)")
	f.check(t, true, 1, "still open")
	f.replace(inventory, "v1.9.0", "v2.0.0")
	f.replace("pulls/6", "- #5 v1.11.0", "None.")
	f.olderAcceptance()
	f.check(t, false, 1, "is open past the version")
	for _, tc := range []struct {
		day, status int
		want        string
	}{
		{1, 1, "recorded before its decision"}, {6, 1, "simultaneous"}, {7, 1, "recorded before its decision"}, {8, 0, "deferred to v2.0.0 (open)"},
	} {
		f := newGateFixture()
		f.replace(inventory, `"closed","comments":1,"body"`, `"open","comments":1,"body"`)
		f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", tc.day)
		f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 7)
		f.check(t, true, tc.status, tc.want)
	}
	for _, day := range []int{1, 4} {
		f := newGateFixture()
		f.extraDeferral("Deferred to: v2.0.0 (#7)", day)
		f.check(t, false, 1, "no verified")
	}
	for _, url := range []string{decisionURL, strings.Replace(decisionURL, "issues", "pull", 1)} {
		f := newGateFixture()
		f.secondByComment()
		f.replace(deferredPath, decisionURL, url)
		f.check(t, true, 0, "#5 deferred to v2.0.0")
		f = newGateFixture()
		f.replace(deferredPath, "(#6)", "("+url+")")
		f.check(t, true, 1, "first deferral does not cite an acceptance pull request")
	}
}

func TestGateIncompleteRecords(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"no previous", milestones, "v1.9.0", "v3.0.0", "no previous milestone"},
		{"ambiguous previous", milestones, "v1.9.0", "v1.010.0", "ambiguous previous"},
		{"duplicate milestone", milestones, "v1.9.0", "v1.10.0", "duplicate milestone"},
		{"duplicate field", inventory, `"state":"closed"`, `"state":"open","state":"closed"`, "invalid page"},
		{"duplicate field on second page", milestones, `"title":"v1.10.0"`, `"title":"v1.8.0","title":"v1.10.0"`, "invalid page"},
		{"duplicate issue", inventory, `"number":2`, `"number":1`, "duplicate issue"},
		{"bad reason", inventory, "completed", "maybe", "unknown state reason"},
		{"truncated pull", "pulls/4", "}", "", "invalid response"},
		{"bad actor", reviewsPath, "owner", "", "without an author"},
		{"first record by URL", deferredPath, "#6", "https://github.com/a/other/issues/90#issuecomment-91", "does not cite an acceptance"},
		{"long version", "pulls/6", "v1.11.0", "v1.11.0.1", "no verified"},
		{"foreign issue", "pulls/6", "- #5", "- other/repo#5", "no verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			if tc.name == "no previous" {
				f.replace(milestones, "v1.10.0", "v4.0.0")
			}
			f.replace(tc.path, tc.old, tc.new)
			f.check(t, false, 1, tc.want)
		})
	}
	f := newGateFixture()
	f.replace(inventory, "01-03", "01-02")
	f.replace(inventory, "01-04", "01-02")
	f.check(t, false, 1, "codebase review opened before")
	f.check(t, true, 1, "codebase review opened before")
	f = newGateFixture()
	f.replace("pulls/6", "- #5 v1.11.0", "None.")
	f.replace(inventory, "deferred", "other")
	f.replace(inventory, "v1.9.0", "v1.11.0")
	f.replace(inventory, "ignored", "Deferred to: v1.11.0 (#6)")
	f.replace(deferredPath, "Deferred to:", "Other:")
	f.check(t, true, 0, "0 failures")
}

const removal = `[{"event":"unlabeled","actor":{"login":"owner"},"label":{"name":"needs-human"},"created_at":"2026-01-04T00:00:00Z"}]`

func TestGateSearchRecords(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"missing count", donePath, "Programs tried:", "Count:", "Programs tried:"},
		{"zero", donePath, "tried: 1", "tried: 0", "Programs tried:"},
		{"fraction", donePath, "tried: 1", "tried: 1.5", "Programs tried:"},
		{"two counts", donePath, "tried: 1", `tried: 2\nPrograms tried: 1`, "Programs tried:"},
		{"missing faults", donePath, "Faults:", "Found:", "Faults:"},
		{"two lists", donePath, "Faults:", `Faults: none\nFaults:`, "Faults:"},
		{"indented second list", donePath, "Faults:", `Faults: none\n  Faults:`, "Faults:"},
		{"bad separator", donePath, "#3", "#3 #2", "Faults:"},
		{"trailing text", donePath, "#3", "#3 fixed", "Faults:"},
		{"zero id", donePath, "#3", "#0", "Faults:"},
		{"PR as fault", donePath, "#3", "#3, #8", "#8 listed as a fault"},
		{"missing fault", donePath, "#3", "#999", "missing #999"},
		{"search fix by comment", donePath, "#8", "#8 #4", "no merged fix"},
		{"search fix by timeline", holeTimeline, fixtureCross(3), fixtureCross(4), "no merged fix"},
		{"wrong source", holeTimeline, `"type":"issue"`, `"type":"commit"`, "invalid cross-reference"},
		{"conflicting repos", holeTimeline, `"repository_url"`, `"repository":{"full_name":"a/c"},"repository_url"`, "inconsistent cross-reference"},
		{"missing labels", inventory, `"labels":[]`, `"labels":null`, "invalid or duplicate issue record #3"},
		{"unknown milestone", inventory, "v1.9.0", "v1.8.0", "invalid or duplicate issue record #5"},
		{"ambiguous current", milestones, "v2.0.0", "v1.011.0", "ambiguous milestone"},
		{"state mismatch", inventory, fixtureIssue(8, "v1.11.0", "", "closed", 0, `"pull_request":{}`), fixtureIssue(8, "v1.11.0", "", "open", 0, `"pull_request":{}`), "inconsistent pull request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(tc.path, tc.old, tc.new)
			f.check(t, true, 1, tc.want)
		})
	}
	for _, tc := range []struct {
		id, status int
		want       string
	}{
		{11, 1, "invalid or duplicate comment"}, {12, 0, "0 failures"},
	} {
		f := newGateFixture()
		f.replace(inventory, `"comments":1`, `"comments":2`)
		f.add(donePath, fixtureComment(tc.id, "other", "Extra", 2))
		f.check(t, true, tc.status, tc.want)
		if tc.status == 0 {
			f.replace(donePath, fixtureComment(tc.id, "other", "Extra", 2),
				strings.Replace(fixtureComment(tc.id, "other", "Extra", 2), `"updated_at":"2026-01-02`, `"updated_at":"2026-01-01`, 1))
			f.check(t, true, 1, "invalid or duplicate comment")
		}
	}
	f := newGateFixture()
	f.replace(donePath, "#3", "none")
	f.replace(inventory, "completed", "not_planned")
	delete(f, faultTimeline)
	f.check(t, true, 0, "WARN #3 mentions the hole search issue and is not listed as a fault\n")
	f = newGateFixture()
	f.replace(donePath, "#3", "#3, #9")
	f.add(inventory, fixtureIssue(9, "v1.11.0", "", "closed", 0, `"state_reason":"completed","created_at":"2026-01-01T00:00:00Z"`))
	f["issues/9/comments"] = "[]"
	f["issues/9/timeline"] = f[faultTimeline]
	f.check(t, false, 1, "#9 has no merged fix")
	f.replace("pulls/4", "#3.", "#3 and #9.")
	f.check(t, true, 0, "#9 has a merged fix")
	f.add(holeTimeline, fixtureCross(8))
	f.add(faultTimeline, fixtureCross(8))
	f.check(t, true, 0, "#3 has a merged fix")
}

func TestGateDismissal(t *testing.T) {
	for _, tc := range []struct {
		name, author, body string
		day, status        int
	}{
		{"maintainer", "owner", "Not a fault because...", 3, 0},
		{"App", "app/chidoli-agents", "Not a fault", 2, 1},
		{"edited", "owner", "Not a fault", 2, 1},
		{"late", "owner", "Not a fault", 4, 1},
		{"case", "owner", "not a fault", 2, 1},
		{"second line", "owner", "Reason\nNot a fault", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(inventory, `"comments":0,"state_reason":"completed"`, `"comments":1,"state_reason":"not_planned","closed_at":"2026-01-03T00:00:00Z"`)
			delete(f, faultTimeline)
			const path = "issues/3/comments"
			f.add(path, fixtureComment(31, tc.author, tc.body, tc.day))
			if tc.name == "edited" {
				f.replace(path, `"updated_at":"2026-01-02`, `"updated_at":"2026-01-03`)
			}
			f.check(t, true, tc.status, []string{"dismissed", "lacks a valid"}[tc.status])
		})
	}
}

func TestGateSections(t *testing.T) {
	for _, tc := range []struct {
		body   string
		listed []int // nil when the section fails
	}{
		{"", nil}, {" \n", nil}, {"See #5", nil}, {"None", nil}, {" None.", nil}, {"None.", []int{}},
		{"None.x", nil}, {"| Issue | Version |\n|---|---|\n| #5 | later |", []int{5}},
		{"| #5 and #342 | later |", nil}, {"| other | #5 |", nil}, {"- see #5", nil}, {"* #5x", nil},
		{"See #342\n| #5 | #342 |", []int{5}}, {"#5 | #342", []int{5}}, {"* #5 and #342", []int{5}}, {"- #5\r\nSee #342", []int{5}},
		{"- #5\n- #9", []int{5, 9}},
	} {
		t.Run(tc.body, func(t *testing.T) {
			var out bytes.Buffer
			g := gate{out: &out}
			_, listed := g.section(gatePull{Number: 6, Body: "## Deferred improvements\n" + tc.body + "\n## Next\n- #342"})
			var got []int
			for n := range listed {
				got = append(got, n)
			}
			sort.Ints(got)
			if (tc.listed == nil) != (g.failures > 0) || tc.listed != nil && fmt.Sprint(got) != fmt.Sprint(tc.listed) {
				t.Fatalf("listed %v, failures %d, want %v\n%s", got, g.failures, tc.listed, out.String())
			}
		})
	}
	for _, item := range []string{"- [ ] #9", "+ #9", "1. #9", "| #9, #10 |", "-#9", "  * see #9"} {
		t.Run(item, func(t *testing.T) {
			f := newGateFixture()
			f["pulls/6"] = fixturePull(6, "## Deferred improvements\n- #5\n"+item)
			f.add(inventory, fixtureIssue(9, "v1.11.0", "", "open", 0, `"state_reason":""`))
			f["issues/9/comments"] = "[]"
			f.check(t, true, 1, "unrecognized item")
		})
	}
	for _, body := range []string{"- #5 v1.11.0", "## Deferred improvements\nSee #5 v1.11.0\n- #3", "## Deferred improvements\n- #5\n## Other\nv1.11.0"} {
		f := newGateFixture()
		f["pulls/6"] = fixturePull(6, body)
		f.check(t, true, 1, "no verified")
	}
}

func TestGateDecisionComment(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
	}{
		{"Defer #351 to v0.0.4", 0}, {"Defer #351 to v0.0.4\r\n", 0}, {"Defer #352 to v0.0.4\n\nDefer #351 to v0.0.4", 0},
		// Only exact decision lines and blank lines.
		{"DEFER #351 to v0.0.4", 1}, {"Defer #351 to v0.0.4.", 1}, {"  Defer #351 to v0.0.4", 1}, {"Defer #351 to v0.0.4 ", 1},
		{"Yes.\nDefer #351 to v0.0.4", 1}, {"    Defer #351 to v0.0.4", 1}, {"```\nDefer #351 to v0.0.4\n```", 1},
		// Not affirmative.
		{"Do not carry out the following instruction:\nDefer #351 to v0.0.4", 1}, {"> Defer #351 to v0.0.4", 1},
		{"Do not defer #351 to v0.0.4", 1}, {"Don't defer #351 to v0.0.4.", 1}, {"Defer #351 to v0.0.4?", 1},
		{"Defer #351 to v0.0.4\nNo: keep #351 in v0.0.3", 1}, {"Defer #351 to v0.0.4\nDefer #351 to v0.0.4", 1},
		{"#351 Deferred to v0.0.4", 1}, {"Deferral of #351 to v0.0.4", 1}, {"undeferred #351 v0.0.4", 1}, {"#351: yes", 1},
		// The issue and the version do not correspond.
		{"Defer #351 to v0.0.5", 1}, {"Defer #352 to v0.0.4", 1}, {"Defer #351, #352 to v0.0.4", 1},
		{"Defer #351 to v0.0.4\nDefer #351 to v0.0.5", 1},
		{"Defer #351 to v0.0.4 and #352 to v0.0.5", 1}, {"Defer #351 to v0.0.4 or v0.0.5", 1},
		{"Defer #3510 to v0.0.4", 1}, {"Defer #351 to v0.0.40", 1}, {"Defer #351 to v0.0.4.1", 1}, {"Defer #351 to v0.0.4a", 1},
		{"defer #351 v0.0.4", 1}, {"defer\n#351 v0.0.4", 1}, {"defer #351\nv0.0.4", 1},
	} {
		// The versions of the table, moved to those of the fixture.
		body := strings.NewReplacer("v0.0.40", "v2.0.00", "v0.0.4", "v2.0.0", "v0.0.5", "v3.0.0", "v0.0.3", "v1.11.0").Replace(tc.body)
		f := newGateFixture()
		f.replace(inventory, `"number":5`, `"number":351`)
		f.replace(inventory, `"comments":1,"body"`, `"comments":2,"body"`)
		f.replace("pulls/6", "#5", "#351")
		f["issues/351/comments"] = "[" + fixtureComment(51, "app/chidoli-agents", "Deferred to: v1.11.0 (#6)", 6) + "," +
			fixtureComment(52, "owner", "Deferred to: v2.0.0 ("+decisionURL+")", 8) + "]"
		f[decisionPath] = fixtureComment(91, "owner", body, 7)
		f.check(t, true, tc.status, []string{"#351 deferred to v2.0.0", "no verified"}[tc.status])
	}
}

func TestGateNewDecision(t *testing.T) {
	for _, tc := range []struct{ day, status int }{
		{5, 1}, {6, 1}, {7, 0},
	} {
		f := newGateFixture()
		f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", 9)
		f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", tc.day)
		f.check(t, true, tc.status, []string{"deferred to v2.0.0", "not after the previous"}[tc.status])
	}
	f := newGateFixture()
	f.extraDeferral("Deferred to: v2.0.0 (#6)", 8)
	f.replace("pulls/6", "- #5 v1.11.0", "- #5 v1.11.0\\n- #5 v2.0.0")
	f.check(t, true, 1, "reuses a decision")
	f = newGateFixture()
	f.secondByComment()
	f.replace(inventory, `"comments":2,"body"`, `"comments":3,"body"`)
	f.add(deferredPath, fixtureComment(53, "owner", "Deferred to: v3.0.0 ("+strings.Replace(decisionURL, "issues", "pull", 1)+")", 9))
	f.check(t, true, 1, "reuses a decision")

	// The later record arrives on the first page, the earlier on the second.
	for _, tc := range []struct{ day, status int }{{5, 1}, {7, 0}} {
		f = newGateFixture()
		first := f[deferredPath]
		f.secondByComment()
		f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", tc.day)
		f[deferredPath] = strings.TrimPrefix(f[deferredPath], first) + first
		f.check(t, true, tc.status, []string{"#5 deferred to v2.0.0", "not after the previous"}[tc.status])
	}
}

func TestGateEdits(t *testing.T) {
	for _, tc := range []struct {
		path, day string
		status    int
	}{
		{"graphql/6", "02", 0}, {"graphql/6", "03", 1},
	} {
		f := newGateFixture()
		f.replace(tc.path, "null", `"2026-01-`+tc.day+`T00:00:00Z"`)
		f.check(t, true, tc.status, []string{"0 failures", "body was edited after the decision"}[tc.status])
		if tc.day == "03" {
			f[eventsPath] = removal
			f.check(t, true, 0, "0 failures")
		}
	}
	// The acceptance pull request alone: it decides no record here.
	for _, tc := range []struct {
		day    string
		status int
	}{{"05", 0}, {"06", 1}} {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace("pulls/6", "- #5 v1.11.0", "None.")
		f.replace("graphql/6", "null", `"2026-01-`+tc.day+`T00:00:00Z"`)
		f.check(t, true, tc.status, []string{"0 failures", "#6 body was edited after the merge"}[tc.status])
	}
	for _, tc := range []struct{ old, new string }{
		{`,"lastEditedAt":null`, ""}, {"null", `"bad"`}, {`"data"`, `"errors":[{}],"data"`}, {`"number":6`, `"number":7`}, {"mergedAt", "missing"},
	} {
		f := newGateFixture()
		f.replace("graphql/6", tc.old, tc.new)
		f.check(t, true, 1, "invalid GraphQL")
	}
	for _, path := range []string{reviewsPath, eventsPath} {
		f := newGateFixture()
		f[eventsPath] = removal
		f[path] = strings.ReplaceAll(strings.ReplaceAll(f[path], "submitted_at", "missing"), "created_at", "missing")
		f.check(t, true, 1, "without a time")
	}
}

func TestGateCommands(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	write("gh", "#!/bin/sh\necho first >&2\necho second >&2\nexit 1\n")
	var out bytes.Buffer
	g := gate{src: githubRepo("a/b"), out: &out, version: "v1.11.0"}
	if g.run() != 1 || !strings.Contains(out.String(), "FAIL cannot read "+milestones+" (exit status 1: first)\n") || strings.Contains(out.String(), "second") {
		t.Fatal(out.String())
	}
	write("gh", "#!/bin/sh\n[ \"$1 $2\" = 'api graphql' ] || exit 1\necho '"+newGateFixture()["graphql/6"]+"'\n")
	g.failures = 0
	g.editTimes(6)
	if g.failures != 0 {
		t.Fatal(out.String())
	}

	wrapper, err := os.ReadFile("../check-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("check-version.sh", string(wrapper))
	for _, tc := range []struct{ build, status int }{{1, 2}, {2, 2}, {0, 0}, {0, 1}, {0, 2}} {
		write("build-tool.sh", fmt.Sprintf("#!/bin/sh\necho \"$0.tool\"\nexit %d\n", tc.build))
		write("build-tool.sh.tool", fmt.Sprintf("#!/bin/sh\nexit %d\n", tc.status))
		cmd := exec.Command(filepath.Join(dir, "check-version.sh"), "v1.11.0", "--before-review")
		if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.status {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

func TestGateDecisionRows(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"other row", "| #5 | v1.11.0 |\n| #6 | v2.0.0 |", 1},
		{"other item", "- #5 v1.11.0\n- #6 v2.0.0", 1},
		{"prose", "For v2.0.0\n- #5", 1},
		{"own item", "* #5 for v2.0.0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(inventory, `"closed","comments":1,"body"`, `"open","comments":1,"body"`)
			f.secondByPR(tc.body, "07", "", "08", 9)
			f.check(t, true, tc.status, []string{"#5 deferred to v2.0.0 (open)", "no verified"}[tc.status])
		})
	}
	t.Run("issue on two rows", func(t *testing.T) {
		f := newGateFixture()
		f["pulls/6"] = fixturePull(6, "## Deferred improvements\n| #5 | v1.11.0 |\n| #5 | v1.11.0 |")
		f.check(t, true, 1, "no verified")
	})
}

func TestGateDecisionCutoff(t *testing.T) {
	t.Run("approval before merge then late removal", func(t *testing.T) {
		f := newGateFixture()
		f.replace(reviewsPath, "01-02T00:00:00", "01-04T23:59:59")
		f[eventsPath] = removal
		f.replace(eventsPath, "01-04", "01-06")
		f.check(t, true, 0, "#5 deferred to v1.11.0")
		f[reviewsPath] = "[]"
		f.check(t, true, 1, "no verified")
	})
	// The approval (day 5) comes before the first record (day 6); the
	// removal (day 9) after it.
	for _, tc := range []struct {
		name, merge, want string
		status            int
	}{
		{"approval at merge, removal after", "05", "no verified", 1},
		{"removal at merge", "09", "not after the previous", 1},
		{"removal before merge", "10", "#5 deferred to v2.0.0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.secondByPR("| #5 | v2.0.0 |", "05", "09", tc.merge, 11)
			f.check(t, true, tc.status, tc.want)
		})
	}
	t.Run("third decision between first and second lines", func(t *testing.T) {
		f := newGateFixture()
		f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", 8)
		f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 7)
		f.replace(inventory, `"comments":2,"body"`, `"comments":3,"body"`)
		url := strings.Replace(decisionURL, "-91", "-92", 1)
		f.add(deferredPath, fixtureComment(53, "owner", "Deferred to: v3.0.0 ("+url+")", 9))
		f["issues/comments/92"] = fixtureComment(92, "owner", "Defer #5 to v3.0.0", 7)
		f.check(t, true, 1, "not after the previous")
	})
}

// A pull request decides a deferral only by the maintainer's last
// affirmative action before the merge, not withdrawn by a later one.
func TestGateAffirmativeApproval(t *testing.T) {
	const (
		approve = `{"user":{"login":"owner"},"state":"APPROVED","submitted_at":"2026-01-02T00:00:00Z"}`
		request = `{"user":{"login":"owner"},"state":"CHANGES_REQUESTED","submitted_at":"2026-01-03T00:00:00Z"}`
		restore = `{"event":"labeled","actor":{"login":"chidoli-agents[bot]"},"label":{"name":"needs-human"},"created_at":"2026-01-03T00:00:00Z"}`
		remove  = `{"event":"unlabeled","actor":{"login":"owner"},"label":{"name":"needs-human"},"created_at":"2026-01-04T00:00:00Z"}`
	)
	for _, tc := range []struct {
		name, reviews, events string
		status                int
	}{
		{"approval", "[" + approve + "]", "[]", 0},
		{"changes requested after approval", "[" + approve + "," + request + "]", "[]", 1},
		{"changes requested after merge", "[" + approve + "," + strings.Replace(request, "01-03", "01-06", 1) + "]", "[]", 0},
		{"approval after changes requested", "[" + strings.Replace(request, "01-03", "01-01", 1) + "," + approve + "]", "[]", 0},
		{"label returned after approval", "[" + approve + "]", "[" + restore + "]", 1},
		{"label returned after merge", "[" + approve + "]", "[" + strings.Replace(restore, "01-03", "01-06", 1) + "]", 0},
		{"removal after label returned", "[]", "[" + restore + "," + remove + "]", 0},
		{"label returned after removal", "[]", "[" + remove + "," + strings.Replace(restore, "01-03T00", "01-04T12", 1) + "]", 1},
		{"removal then changes requested", "[" + strings.Replace(request, "01-03T00", "01-04T12", 1) + "]", "[" + remove + "]", 1},
		{"approval at the merge", "[" + strings.Replace(approve, "01-02", "01-05", 1) + "]", "[]", 1},
		{"approval just before the merge", "[" + strings.Replace(approve, "01-02T00:00:00", "01-04T23:59:59", 1) + "]", "[]", 0},
		{"removal at the merge", "[]", "[" + strings.Replace(remove, "01-04", "01-05", 1) + "]", 1},
		{"removal of another label", "[]", "[" + strings.Replace(remove, "needs-human", "ready-for-human", 1) + "]", 1},
		{"dismissed approval", "[" + strings.Replace(approve, "APPROVED", "DISMISSED", 1) + "]", "[]", 1},
		{"approval by another user", "[" + strings.Replace(approve, `"owner"`, `"other"`, 1) + "]", "[]", 1},
		{"changes requested by another user", "[" + approve + "," + strings.Replace(request, `"owner"`, `"other"`, 1) + "]", "[]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f[reviewsPath] = tc.reviews
			f[eventsPath] = tc.events
			f.check(t, true, tc.status, []string{"#5 deferred to v1.11.0", "no verified"}[tc.status])
		})
	}
	f := newGateFixture()
	f[eventsPath] = `[{"event":"labeled","actor":{"login":""},"label":{"name":"needs-human"},"created_at":"2026-01-03T00:00:00Z"}]`
	f.check(t, true, 1, "incomplete label event")
}

// The issue, the version and the decision must correspond exactly.
func TestGateDecisionVersion(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		status    int
	}{
		{"own version", "| #5 | v1.11.0 |", 0},
		{"other version", "| #5 | v2.0.0 |", 1},
		{"two versions", "| #5 | v1.11.0 or v2.0.0 |", 1},
		{"no version", "| #5 | later |", 1},
		{"longer version", "| #5 | v1.11.0.1 |", 1},
		{"version in another row", "| #5 | later |\n| #6 | v1.11.0 |", 1},
		{"two issues on the row", "| #5 | #6 | v1.11.0 |", 1},
		{"two issues in the item", "- #5 and #6 for v1.11.0", 1},
		{"one item", "- #5 for v1.11.0.", 0},
		{"versions with a space", "| #5 | v1.11.0 v2.0.0 |", 1},
		{"versions with a comma", "| #5 | v1.11.0,v2.0.0 |", 1},
		{"versions with a slash", "| #5 | v1.11.0/v2.0.0 |", 1},
		{"version in a word", "| #5 | v1.11.0 (dev2.0.0) |", 1},
		{"short version", "| #5 | v1.11.0 or v2 |", 1},
		{"version only in a word", "| #5 | dev1.11.0 |", 1},
		{"version with a letter", "| #5 | v1.11.0a |", 1},
		{"version before a period", "| #5 | v1.11.0. |", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f["pulls/6"] = fixturePull(6, "## Deferred improvements\n"+tc.row)
			f.check(t, true, tc.status, []string{"#5 deferred to v1.11.0", "no verified"}[tc.status])
		})
	}
	for _, tc := range []struct {
		name, version string
		status        int
	}{
		{"later", "v2.0.0", 0}, {"same", "v1.11.0", 1}, {"earlier", "v1.10.0", 1},
	} {
		t.Run("re-deferral to "+tc.name+" version", func(t *testing.T) {
			f := newGateFixture()
			f.replace(inventory, `"closed","comments":1,"body"`, `"open","comments":1,"body"`)
			f.extraDeferral("Deferred to: "+tc.version+" ("+decisionURL+")", 8)
			f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to "+tc.version, 7)
			f.check(t, false, tc.status, []string{"#5 deferred to " + tc.version, "does not move past v1.11.0"}[tc.status])
		})
	}
}

// A record comes after its decision: after the maintainer's comment, or
// after the merge of the pull request that decides it.
func TestGateChronology(t *testing.T) {
	for _, tc := range []struct {
		day, status int
	}{
		{2, 1}, {5, 1}, {6, 0},
	} {
		t.Run(fmt.Sprintf("record on day %d of a pull request merged on day 5", tc.day), func(t *testing.T) {
			f := newGateFixture()
			f.replace(deferredPath, "01-06", fmt.Sprintf("01-%02d", tc.day))
			f.replace(deferredPath, "01-06", fmt.Sprintf("01-%02d", tc.day))
			f.check(t, true, tc.status, []string{"#5 deferred to v1.11.0", "recorded before its decision"}[tc.status])
		})
	}
	for _, tc := range []struct {
		day, status int
	}{
		{6, 1}, {7, 1}, {8, 0},
	} {
		t.Run(fmt.Sprintf("record on day %d of a comment on day 7", tc.day), func(t *testing.T) {
			f := newGateFixture()
			f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", tc.day)
			f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 7)
			f.check(t, true, tc.status, []string{"#5 deferred to v2.0.0", "recorded before its decision"}[tc.status])
		})
	}
	t.Run("decision before the previous record", func(t *testing.T) {
		f := newGateFixture()
		f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", 8)
		f[decisionPath] = fixtureComment(91, "owner", "Defer #5 to v2.0.0", 5)
		f.check(t, true, 1, "not after the previous deferral")
	})
}

// The transition for #389 holds only for a first deferral that cites the
// named pull request, to the named version, and only in that repository.
func TestGateTransition(t *testing.T) {
	if gateTransition.repo != "tkakkie/chidoli" || gateTransition.pull != 389 || gateTransition.version != "v0.0.4" {
		t.Fatalf("the transition must stay limited to #389 and v0.0.4: %+v", gateTransition)
	}
	saved := gateTransition
	defer func() { gateTransition = saved }()
	setup := func(section string) gateFixture {
		f := newGateFixture()
		f["pulls/6"] = fixturePull(6, "## Deferred improvements\n"+section)
		f["pulls/6/reviews"] = "[]"
		f["issues/6/events"] = removal
		return f
	}
	for _, tc := range []struct {
		name, repo, version, section string
		pull, status                 int
	}{
		{"named pull request", "a/b", "v1.11.0", "Deferred to v1.11.0.\n| #5 | x |", 6, 0},
		{"other pull request", "a/b", "v1.11.0", "Deferred to v1.11.0.\n| #5 | x |", 389, 1},
		{"other repository", "c/d", "v1.11.0", "Deferred to v1.11.0.\n| #5 | x |", 6, 1},
		{"other version", "a/b", "v2.0.0", "Deferred to v1.11.0.\n| #5 | x |", 6, 1},
		{"two versions in the section", "a/b", "v1.11.0", "Deferred to v1.11.0, not v2.0.0.\n| #5 | x |", 6, 1},
		{"row text ignored", "a/b", "v1.11.0", "Deferred to v1.11.0.\n| #5 | copies of v1.9.0 in v1.10.0 |", 6, 0},
		{"version only on another row", "a/b", "v1.11.0", "Deferred later.\n| #5 | x |\n| #6 | v1.11.0 |", 6, 1},
		{"version only on another row without a pipe", "a/b", "v1.11.0", "Deferred later.\n#5 | x |\n#6 | v1.11.0 |", 6, 1},
		{"version twice in the prose", "a/b", "v1.11.0", "Deferred to v1.11.0.\nSee v1.11.0.\n| #5 | x |", 6, 1},
		{"no version", "a/b", "v1.11.0", "Deferred later.\n| #5 | x |", 6, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateTransition.repo, gateTransition.pull, gateTransition.version = tc.repo, tc.pull, tc.version
			f := setup(tc.section)
			f.check(t, true, tc.status, []string{"#5 deferred to v1.11.0", "no verified"}[tc.status])
		})
	}
	// The transition is set to #7, which decides only the second record:
	// only the row can make that record pass.
	for _, tc := range []struct {
		row    string
		status int
	}{
		{"| #5 | x |", 1}, {"| #5 | v2.0.0 |", 0},
	} {
		t.Run("second deferral with row "+tc.row, func(t *testing.T) {
			gateTransition.repo, gateTransition.pull, gateTransition.version = "a/b", 7, "v2.0.0"
			f := newGateFixture()
			f.secondByPR("Deferred to v2.0.0.\n"+tc.row, "07", "", "08", 9)
			f.replace(inventory, `"closed","comments":2,"body"`, `"open","comments":2,"body"`)
			f.check(t, false, tc.status, []string{"#5 deferred to v2.0.0 (open)", "no verified maintainer decision for v2.0.0"}[tc.status])
		})
	}
}

// The first record of an issue cites the merged acceptance pull request that
// lists it, and defers it to the version after the one that pull request
// accepted; an issue the previous acceptance lists has a record citing it.
func TestGateFirstRecord(t *testing.T) {
	t.Run("acceptance pull request", func(t *testing.T) {
		newGateFixture().check(t, true, 0, "#5 deferred to v1.11.0")
	})
	t.Run("comment", func(t *testing.T) {
		f := newGateFixture()
		f.replace(deferredPath, "(#6)", "("+decisionURL+")")
		f.check(t, true, 1, "first deferral does not cite an acceptance pull request")
	})
	t.Run("pull request without the label", func(t *testing.T) {
		f := newGateFixture()
		f.replace(deferredPath, "(#6)", "(#7)")
		f.check(t, true, 1, "first deferral cites #7, not a merged acceptance pull request")
	})
	t.Run("unmerged acceptance", func(t *testing.T) {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace("pulls/10", "true", "false")
		f.check(t, true, 1, "first deferral cites #10, not a merged acceptance pull request")
	})
	t.Run("acceptance not listing the issue", func(t *testing.T) {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace("pulls/10", "- #5 v1.10.0", "None.")
		f.check(t, true, 1, "first deferral cites #10, which does not list it")
	})
	t.Run("version after the next", func(t *testing.T) {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace("pulls/10", "v1.10.0", "v1.11.0")
		f.replace(deferredPath, "v1.10.0 (#10)", "v1.11.0 (#10)")
		f.check(t, true, 1, "first deferral to v1.11.0 does not follow v1.9.0, accepted by #10")
	})
	for _, v := range []string{"v1.9.0", "v1.8.0", "v1.10.1"} {
		t.Run("version "+v+" instead of v1.10.0", func(t *testing.T) {
			f := newGateFixture()
			f.olderAcceptance()
			f.replace("pulls/6", "- #5 v1.11.0", "None.")
			f.check(t, true, 0, "#5 deferred to v1.10.0")
			f.replace("pulls/10", "v1.10.0", v)
			f.replace(deferredPath, "v1.10.0 (#10)", v+" (#10)")
			f.check(t, true, 1, "first deferral to "+v+" does not follow v1.9.0, accepted by #10")
		})
	}
	t.Run("ambiguous next milestone", func(t *testing.T) {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace("pulls/6", "- #5 v1.11.0", "None.")
		// #10 accepted v1.8.0; both v1.9.0 and v1.09.0 follow it.
		f.replace(milestones, `{"title":"v1.9.0"}`, `{"title":"v1.9.0"},{"title":"v1.8.0"}`)
		f.replace(inventory, `{"number":10,"milestone":{"title":"v1.9.0"}`, `{"number":10,"milestone":{"title":"v1.8.0"}`)
		f.replace("pulls/10", "v1.10.0", "v1.9.0")
		f.replace(deferredPath, "v1.10.0 (#10)", "v1.9.0 (#10)")
		f.check(t, true, 0, "#5 deferred to v1.9.0")
		f.replace(milestones, `{"title":"v1.8.0"}`, `{"title":"v1.8.0"},{"title":"v1.09.0"}`)
		f.check(t, true, 1, "ambiguous milestone after v1.8.0")
	})
	t.Run("acceptance without a milestone", func(t *testing.T) {
		f := newGateFixture()
		f.olderAcceptance()
		f.replace(inventory, `{"number":10,"milestone":{"title":"v1.9.0"}`, `{"number":10,"milestone":null`)
		f.check(t, true, 1, "first deferral cites #10, which has no milestone")
	})
	// #5 was first deferred by #10 (v1.9.0) to v1.10.0; the acceptance of
	// v1.10.0 (#6) lists it again, so a record must cite #6.
	for _, cite := range []bool{false, true} {
		t.Run(fmt.Sprintf("listed again, record citing it %t", cite), func(t *testing.T) {
			f := newGateFixture()
			f.olderAcceptance()
			f["pulls/10"] = strings.Replace(f["pulls/10"], "2026-01-05", "2025-12-30", 1)
			f["graphql/10"] = strings.Replace(f["graphql/10"], "2026-01-05", "2025-12-30", 1)
			f["pulls/10/reviews"] = strings.Replace(f["pulls/10/reviews"], "2026-01-02", "2025-12-29", 1)
			f[deferredPath] = strings.ReplaceAll(f[deferredPath], "2026-01-06T00", "2026-01-01T12")
			want := "is listed in #6 but no Deferred to: line cites it"
			if cite {
				f.extraDeferral("Deferred to: v1.11.0 (#6)", 6)
				f.replace(deferredPath, `"login":"owner"`, `"login":"app/chidoli-agents"`)
				want = "#5 deferred to v1.11.0"
			}
			f.check(t, true, map[bool]int{false: 1, true: 0}[cite], want)
		})
	}
}
