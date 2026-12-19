package main

import (
	"bytes"
	"fmt"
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
	reviewsPath   = "pulls/7/reviews"
	eventsPath    = "issues/7/events"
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
	return fmt.Sprintf(`{"event":"cross-referenced","source":{"type":"issue","issue":{"number":%d,"repository_url":"https://api.github.com/repos/a/b"}}}`, n)
}

func fixturePull(n int, body string) string {
	return fmt.Sprintf(`{"number":%d,"state":"closed","merged":true,"body":%q}`, n, body)
}

func newGateFixture() gateFixture {
	const marker = `"pull_request":{}`
	return gateFixture{
		milestones: `[{"title":"v1.9.0"},{"title":"v1.11.0"}][{"title":"v1.10.0"},{"title":"v2.0.0"}]`,
		inventory: "[" + strings.Join([]string{
			fixtureIssue(1, "v1.11.0", "hole-search", "closed", 1, `"closed_at":"2026-01-03T00:00:00Z"`),
			fixtureIssue(2, "v1.11.0", "codebase-review", "open", 0, `"created_at":"2026-01-04T00:00:00Z"`),
			fixtureIssue(3, "v1.11.0", "", "closed", 0, `"state_reason":"completed"`),
			fixtureIssue(4, "v1.11.0", "", "closed", 0, marker),
			fixtureIssue(5, "v1.9.0", "deferred", "closed", 1, `"body":"ignored"`),
			fixtureIssue(6, "v1.10.0", "acceptance", "closed", 0, marker),
			fixtureIssue(7, "v1.10.0", "", "closed", 0, marker),
			fixtureIssue(8, "v1.11.0", "", "closed", 0, marker),
		}, ",") + "]",
		donePath:            "[" + fixtureComment(11, "chidoli-agents[bot]", "Hole search done: #8", 2) + "]",
		"issues/2/comments": "[]", "issues/3/comments": "[]",
		holeTimeline:  "[" + fixtureCross(3) + "]",
		faultTimeline: "[" + fixtureCross(4) + "]",
		deferredPath:  "[" + fixtureComment(51, "app/chidoli-agents", "Deferred to: v1.11.0 (#7)\r\nReason", 3) + "]",
		"pulls/4":     fixturePull(4, ""),
		"pulls/6":     fixturePull(6, "#999\n## Deferred improvements for later\n#5\n## Other\n#999"),
		"pulls/7":     fixturePull(7, "Move #5 to v1.11.0."),
		"pulls/8":     fixturePull(8, ""),
		reviewsPath:   `[][{"user":{"login":"owner"},"state":"APPROVED"}]`,
		eventsPath:    "[]",
		decisionPath:  fixtureComment(91, "owner", "Move #5 to v1.11.0", 1),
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

func TestGateOrder(t *testing.T) {
	for _, accept := range []bool{false, true} {
		for _, day := range []string{"01", "02"} {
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
			if path == decisionPath {
				f.replace(deferredPath, "#7", decisionURL)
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
	const removal = `[{"event":"unlabeled","actor":{"login":"owner"},"label":{"name":"needs-human"}}]`
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"missing", deferredPath, "Deferred to:", "Other:", "has no Deferred to:"},
		{"malformed", deferredPath, "(#7)", "(#7) extra", "malformed"},
		{"edited", deferredPath, `"updated_at":"2026-01-03`, `"updated_at":"2026-01-04`, "deferral was edited"},
		{"stranger alone", deferredPath, "app/chidoli-agents", "else", "has no Deferred to:"},
		{"unmerged", "pulls/7", "true", "false", "no verified"},
		{"no approval", reviewsPath, "APPROVED", "COMMENTED", "no verified"},
		{"other reviewer", reviewsPath, "owner", "other", "no verified"},
		{"unknown review", reviewsPath, "APPROVED", "UNKNOWN", "unknown review"},
		{"wrong issue", "pulls/7", "#5", "#50", "no verified"},
		{"wrong version", "pulls/7", "v1.11.0", "v1.11.01", "no verified"},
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
		{"wrong id", `"id":91`, `"id":92`}, {"wrong issue", "#5", "#6"}, {"wrong version", "v1.11.0", "v1.10.0"},
		{"edited", `"updated_at":"2026-01-01`, `"updated_at":"2026-01-02`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture()
			f.replace(deferredPath, "#7", decisionURL)
			f.replace(decisionPath, tc.old, tc.new)
			f.check(t, false, 1, "no verified")
		})
	}
	t.Run("label removal", func(t *testing.T) {
		f := newGateFixture()
		f[reviewsPath] = "[]"
		f[eventsPath] = removal
		f.check(t, true, 0, "#5 deferred")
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
			f.replace("pulls/6", "#5", "None")
			f.check(t, false, 1, "lacks the deferred label")
		})
	}
	t.Run("label alone", func(t *testing.T) {
		f := newGateFixture()
		f.replace("pulls/6", "#5", "None")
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
	f.replace(deferredPath, "v1.11.0", "v1.10.0")
	f.replace("pulls/7", "v1.11.0", "v1.10.0")
	f.check(t, false, 1, "is open past the version")
	for _, tc := range []struct {
		day, status int
		want        string
	}{
		{1, 1, "still open"}, {3, 1, "simultaneous"}, {4, 0, "deferred to v2.0.0 (open)"},
	} {
		f := newGateFixture()
		f.replace(inventory, `"closed","comments":1,"body"`, `"open","comments":1,"body"`)
		f.extraDeferral("Deferred to: v2.0.0 ("+decisionURL+")", tc.day)
		f.replace(decisionPath, "v1.11.0", "v2.0.0")
		f.check(t, true, tc.status, tc.want)
	}
	for _, day := range []int{1, 4} {
		f := newGateFixture()
		f.extraDeferral("Deferred to: v2.0.0 (#7)", day)
		f.check(t, false, 1, "no verified")
	}
	for _, url := range []string{decisionURL, strings.Replace(decisionURL, "issues", "pull", 1)} {
		f := newGateFixture()
		f.replace(deferredPath, "#7", url)
		f.check(t, true, 0, "#5 deferred")
	}
}

func TestGateIncompleteRecords(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"no previous", milestones, "v1.9.0", "v3.0.0", "no previous milestone"},
		{"ambiguous previous", milestones, "v1.9.0", "v1.010.0", "ambiguous previous"},
		{"duplicate milestone", milestones, "v1.9.0", "v1.10.0", "duplicate milestone"},
		{"duplicate field", inventory, `"state":"closed"`, `"state":"open","state":"closed"`, "invalid page"},
		{"duplicate issue", inventory, `"number":2`, `"number":1`, "duplicate issue"},
		{"bad reason", inventory, "completed", "maybe", "unknown state reason"},
		{"truncated pull", "pulls/4", "}", "", "invalid response"},
		{"bad actor", reviewsPath, "owner", "", "without an author"},
		{"wrong repo", deferredPath, "#7", "https://github.com/a/other/issues/90#issuecomment-91", "no verified"},
		{"long version", "pulls/7", "v1.11.0", "v1.11.0.1", "no verified"},
		{"foreign issue", "pulls/7", "#5", "other/repo#5", "no verified"},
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
	f.check(t, false, 0, "#2 codebase review")
	f.check(t, true, 1, "codebase review opened before")
	f = newGateFixture()
	f.replace("pulls/6", "#5", "None")
	f.replace(inventory, "deferred", "other")
	f.replace(inventory, "v1.9.0", "v1.11.0")
	f.replace(inventory, "ignored", "Deferred to: v1.11.0 (#7)")
	f.replace(deferredPath, "Deferred to:", "Other:")
	f.check(t, true, 0, "0 failures")
}
