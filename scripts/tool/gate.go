package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type gateSource interface {
	get(path string, list bool) ([]byte, error)
}

type githubRepo string

func (r githubRepo) get(path string, list bool) ([]byte, error) {
	args := []string{"-u", "GH_TOKEN", "-u", "GITHUB_TOKEN", "gh", "api"}
	if list {
		args = append(args, "--paginate")
	}
	return exec.Command("env", append(args, "repos/"+string(r)+"/"+path)...).Output()
}

type gate struct {
	src                  gateSource
	out                  io.Writer
	repo, owner, version string
	acceptance           bool
	failures             int
	issues               map[int]gateIssue
	comments             map[int][]gateComment
	pulls                map[int]gatePull
	milestoneTitles      map[string]bool
}

var gateVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

func checkVersion(args []string) (int, error) {
	if len(args) != 2 || !gateVersion.MatchString(args[0]) || (args[1] != "--before-review" && args[1] != "--before-acceptance") {
		return 2, errors.New("usage: check-version <version> --before-review|--before-acceptance")
	}
	repo, owner := os.Getenv("CHIDOLI_REPO"), os.Getenv("CHIDOLI_MAINTAINER")
	if repo == "" {
		repo = "tkakkie/chidoli"
	}
	if owner == "" {
		owner = "tkakkie"
	}
	g := gate{src: githubRepo(repo), out: os.Stdout, repo: repo, owner: owner, version: args[0], acceptance: args[1] == "--before-acceptance"}
	return g.run(), nil
}

// Compare decimal components without a machine word size limit.
func versionOrder(a, b string) int {
	x, y := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i, v := range x {
		p, q := strings.TrimLeft(v, "0"), strings.TrimLeft(y[i], "0")
		if len(p) != len(q) {
			return len(p) - len(q)
		}
		if p != q {
			return strings.Compare(p, q)
		}
	}
	return 0
}

func (g *gate) fail(f string, a ...any) {
	g.failures++
	fmt.Fprintf(g.out, "FAIL "+f+"\n", a...)
}
func (g *gate) ok(f string, a ...any) { fmt.Fprintf(g.out, "ok   "+f+"\n", a...) }

// encoding/json otherwise lets a second field silently replace the first.
// Check one value at a time so a bad later page also invalidates the list.
func uniqueFields(d *json.Decoder) error {
	t, err := d.Token()
	if err != nil {
		return err
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		if t == json.Delim('{') {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[strings.ToLower(name)] {
				return errors.New("invalid or duplicate field")
			}
			seen[strings.ToLower(name)] = true
		}
		if err := uniqueFields(d); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

// A successful command is required even if it returned some complete pages.
// Decode through EOF, accepting both joined arrays and successive arrays.
func gateList[T any](g *gate, path string) []T {
	data, err := g.src.get(path, true)
	if err != nil {
		g.fail("cannot read %s (%v)", path, err)
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	fields := json.NewDecoder(bytes.NewReader(data))
	var all []T
	for pages := 0; ; pages++ {
		var page []T
		err = d.Decode(&page)
		if err == io.EOF && pages > 0 {
			return all
		}
		if err != nil || page == nil || pages == 0 && !utf8.Valid(data) || uniqueFields(fields) != nil {
			g.fail("invalid page from %s", path)
			return nil
		}
		all = append(all, page...)
	}
}

func (g *gate) read(path string, dest any) bool {
	b, err := g.src.get(path, false)
	if err != nil {
		g.fail("cannot read %s (%v)", path, err)
		return false
	}
	if !utf8.Valid(b) || json.Unmarshal(b, dest) != nil || uniqueFields(json.NewDecoder(bytes.NewReader(b))) != nil {
		g.fail("invalid response from %s", path)
		return false
	}
	return true
}

type gateLabel struct{ Name string }
type gateIssue struct {
	Number    int
	State     string
	Reason    string    `json:"state_reason"`
	Created   time.Time `json:"created_at"`
	Closed    time.Time `json:"closed_at"`
	Labels    []gateLabel
	Milestone json.RawMessage
	Pull      json.RawMessage `json:"pull_request"`
	Comments  *int
	version   string
}

func (i gateIssue) has(name string) bool {
	for _, l := range i.Labels {
		if l.Name == name {
			return true
		}
	}
	return false
}

type gateUser struct{ Login string }
type gateComment struct {
	ID       int64
	IssueURL string `json:"issue_url"`
	Body     string
	User     gateUser
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
}

func (c gateComment) app() bool {
	return c.User.Login == "chidoli-agents[bot]" || c.User.Login == "app/chidoli-agents"
}
func (c gateComment) valid() bool {
	return c.ID > 0 && c.User.Login != "" && c.Body != "" && !c.Created.IsZero() && !c.Updated.Before(c.Created)
}

func (g *gate) discussion(n int) []gateComment {
	if cs, ok := g.comments[n]; ok {
		return cs
	}
	cs := gateList[gateComment](g, fmt.Sprintf("issues/%d/comments", n))
	seen := map[int64]bool{}
	for _, c := range cs {
		if !c.valid() || seen[c.ID] {
			g.fail("#%d has an invalid or duplicate comment", n)
		}
		seen[c.ID] = true
	}
	if count := g.issues[n].Comments; count == nil || len(cs) != *count {
		g.fail("#%d comment count does not match", n)
	}
	g.comments[n] = cs
	return cs
}

type gatePull struct {
	Number      int
	State, Body string
	Merged      *bool
}

func (g *gate) pull(n int) gatePull {
	if p, ok := g.pulls[n]; ok {
		return p
	}
	var p gatePull
	if !g.read(fmt.Sprintf("pulls/%d", n), &p) {
		return gatePull{}
	}
	i := g.issues[n]
	if i.Pull == nil || p.Number != n || p.State != i.State || p.Merged == nil || (*p.Merged && p.State != "closed") {
		g.fail("#%d has inconsistent pull request data", n)
		return gatePull{}
	}
	g.pulls[n] = p
	return p
}

func (p gatePull) merged() bool { return p.Merged != nil && *p.Merged }

func (g *gate) run() int {
	g.issues = map[int]gateIssue{}
	g.comments = map[int][]gateComment{}
	g.pulls = map[int]gatePull{}
	previous := g.milestones()
	if g.failures == 0 {
		g.inspect(previous)
	}
	fmt.Fprintf(g.out, "%s version gate finished with %d failures\n", g.version, g.failures)
	if g.failures != 0 {
		return 1
	}
	return 0
}

type gateMilestone struct{ Title string }

func (g *gate) milestones() string {
	var prev string
	seen := map[string]bool{}
	g.milestoneTitles = seen
	for _, m := range gateList[gateMilestone](g, "milestones?state=all&per_page=100") {
		v := m.Title
		if !gateVersion.MatchString(v) || seen[v] {
			g.fail("invalid or duplicate milestone")
			continue
		}
		seen[v] = true
		if v != g.version && versionOrder(v, g.version) == 0 {
			g.fail("ambiguous milestone for %s", g.version)
		}
		if versionOrder(v, g.version) < 0 && (prev == "" || versionOrder(v, prev) > 0) {
			prev = v
		}
	}
	if !seen[g.version] {
		g.fail("missing milestone for %s", g.version)
	}
	if prev == "" {
		g.fail("no previous milestone for %s", g.version)
	} else {
		for v := range seen {
			if v != prev && versionOrder(v, prev) == 0 {
				g.fail("ambiguous previous milestone for %s", g.version)
			}
		}
	}
	return prev
}

func (g *gate) inspect(prev string) {
	var holes, reviews, acceptance, candidates []int
	// One inventory includes closed items, unlabeled issues and pull requests.
	for _, i := range gateList[gateIssue](g, "issues?state=all&per_page=100") {
		n := i.Number
		var m gateMilestone
		if n <= 0 || g.issues[n].Number != 0 || i.Labels == nil || (i.State != "open" && i.State != "closed") ||
			(string(i.Milestone) != "null" && (json.Unmarshal(i.Milestone, &m) != nil || !g.milestoneTitles[m.Title])) {
			g.fail("invalid or duplicate issue record #%d", n)
			continue
		}
		switch i.Reason {
		case "", "completed", "not_planned", "reopened", "duplicate":
		default:
			g.fail("#%d has an unknown state reason", n)
		}
		for _, l := range i.Labels {
			if l.Name == "" {
				g.fail("#%d has an invalid label", n)
			}
		}
		i.version = m.Title
		g.issues[n] = i
		if i.Pull != nil {
			if i.Pull[0] != '{' {
				g.fail("#%d has an invalid pull request marker", n)
			}
			if i.version == prev && i.has("acceptance") {
				acceptance = append(acceptance, n)
			}
			continue
		}
		if i.version == g.version {
			if i.has("hole-search") {
				holes = append(holes, n)
			}
			if i.has("codebase-review") {
				reviews = append(reviews, n)
			}
		}
		if i.has("deferred") || i.version != "" && versionOrder(i.version, prev) >= 0 {
			candidates = append(candidates, n)
		}
	}
	g.search(holes, reviews)
	listed := g.previous(prev, acceptance)
	for n := range listed {
		i := g.issues[n]
		if i.Number == 0 || i.Pull != nil {
			g.fail("#%d listed in %s acceptance is not an issue", n)
			continue
		}
		candidates = append(candidates, n)
	}
	sort.Ints(candidates)
	for j, n := range candidates {
		if j == 0 || candidates[j-1] != n {
			g.deferred(g.issues[n], listed[n])
		}
	}
}

var gateRef = regexp.MustCompile(`#[0-9]+`)

func (g *gate) references(n int, body string) map[int]bool {
	refs := map[int]bool{}
	for _, s := range gateRef.FindAllString(body, -1) {
		id, err := strconv.Atoi(s[1:])
		if err != nil || id <= 0 {
			g.fail("#%d has an invalid issue reference", n)
			continue
		}
		refs[id] = true
	}
	return refs
}

type gateEvent struct {
	Event  string
	Actor  gateUser
	Label  gateLabel
	Source struct {
		Type  string
		Issue struct {
			Number        int
			RepositoryURL string `json:"repository_url"`
			Repository    struct {
				Full string `json:"full_name"`
			}
		}
	}
}

func (g *gate) timeline(n int, refs map[int]bool) {
	for _, e := range gateList[gateEvent](g, fmt.Sprintf("issues/%d/timeline", n)) {
		if e.Event == "" {
			g.fail("#%d has an invalid timeline event", n)
		}
		if e.Event != "cross-referenced" {
			continue
		}
		i := e.Source.Issue
		repo := i.Repository.Full
		if i.RepositoryURL != "" {
			const base = "https://api.github.com/repos/"
			if !strings.HasPrefix(i.RepositoryURL, base) || repo != "" && !strings.EqualFold(base+repo, i.RepositoryURL) {
				g.fail("#%d has an inconsistent cross-reference", n)
				continue
			}
			repo = strings.TrimPrefix(i.RepositoryURL, base)
		}
		if e.Source.Type != "issue" || i.Number <= 0 || !gateRepoName.MatchString(repo) {
			g.fail("#%d has an invalid cross-reference", n)
			continue
		}
		if strings.EqualFold(repo, g.repo) {
			refs[i.Number] = true
		}
	}
}

var gateRepoName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)

func (g *gate) search(holes, reviews []int) {
	if len(reviews) > 1 || g.acceptance && len(reviews) == 0 {
		g.fail("found %d codebase review issues", len(reviews))
	}
	if len(holes) != 1 {
		g.fail("found %d hole search issues", len(holes))
		return
	}
	n := holes[0]
	i := g.issues[n]
	var done []gateComment
	for _, c := range g.discussion(n) {
		if c.app() && strings.HasPrefix(c.Body, "Hole search done:") {
			done = append(done, c)
		}
	}
	refs := map[int]bool{}
	if len(done) != 1 {
		g.fail("#%d has %d App done comments", n, len(done))
	} else {
		c := done[0]
		refs = g.references(n, c.Body)
		if !c.Created.Equal(c.Updated) {
			g.fail("#%d done comment was edited", n)
		}
		if i.State != "closed" || i.Closed.Before(c.Created) {
			g.fail("#%d was not closed at or after the done comment", n)
		} else {
			g.ok("#%d hole search closed", n)
		}
		if len(reviews) == 1 {
			r := g.issues[reviews[0]]
			if r.Created.Before(i.Closed) || r.Created.Before(c.Created) || g.acceptance && r.Created.Equal(c.Created) {
				g.fail("#%d codebase review opened before the search for holes ended", r.Number)
			} else {
				g.ok("#%d codebase review followed the hole search", r.Number)
			}
		} else if len(reviews) == 0 && !g.acceptance {
			g.ok("no codebase review yet")
		}
	}
	g.timeline(n, refs)
	g.links(n, refs, false)
}

// Only the first level may name faults. At the second level only fixes count.
func (g *gate) links(parent int, refs map[int]bool, fault bool) {
	merged := false
	var ids []int
	for n := range refs {
		ids = append(ids, n)
	}
	sort.Ints(ids)
	for _, n := range ids {
		i, ok := g.issues[n]
		if !ok {
			g.fail("#%d references missing #%d", parent, n)
			continue
		}
		if i.Pull != nil {
			p := g.pull(n)
			if p.State == "open" {
				g.fail("#%d linked to #%d is open", n, parent)
			} else if p.merged() {
				merged = true
				g.ok("#%d linked to #%d merged", n, parent)
			} else if p.State == "closed" {
				g.ok("#%d linked to #%d closed without merge", n, parent)
			}
		} else if !fault {
			if i.State != "closed" || i.Reason != "completed" {
				g.fail("#%d fault is not completed", n)
			}
			fixes := map[int]bool{}
			g.timeline(n, fixes)
			g.links(n, fixes, true)
		}
	}
	if fault {
		if !merged {
			g.fail("#%d has no merged fix", parent)
		} else {
			g.ok("#%d has a merged fix", parent)
		}
	}
}

func (g *gate) previous(prev string, ids []int) map[int]bool {
	var merged []gatePull
	for _, n := range ids {
		if p := g.pull(n); p.merged() {
			merged = append(merged, p)
		}
	}
	if len(merged) != 1 {
		g.fail("found %d merged acceptance pull requests for %s", len(merged), prev)
		return nil
	}
	p := merged[0]
	var section []string
	found, inside := false, false
	for _, line := range strings.Split(p.Body, "\n") {
		if strings.HasPrefix(line, "## ") {
			inside = strings.HasPrefix(line, "## Deferred improvements")
			if inside && found {
				g.fail("#%d has duplicate Deferred improvements sections", p.Number)
				return nil
			}
			found = found || inside
		} else if inside {
			section = append(section, line)
		}
	}
	body := strings.Join(section, "\n")
	if !found || strings.TrimSpace(body) == "" {
		g.fail("#%d has no Deferred improvements section with content", p.Number)
		return nil
	}
	g.ok("#%d accepted %s", p.Number, prev)
	return g.references(p.Number, body)
}

var deferralLine = regexp.MustCompile(`^Deferred to: (v[0-9]+\.[0-9]+\.[0-9]+) \((#[1-9][0-9]*|https://github\.com/([^/]+/[^/]+)/(?:issues|pull)/([1-9][0-9]*)#issuecomment-([1-9][0-9]*))\)$`)

func (g *gate) deferred(i gateIssue, listed bool) {
	n := i.Number
	before := g.failures
	var current string
	var latest time.Time
	dates := map[time.Time]bool{}
	for _, c := range g.discussion(n) {
		if !strings.HasPrefix(c.Body, "Deferred to:") {
			continue
		}
		if !c.app() && c.User.Login != g.owner {
			fmt.Fprintf(g.out, "WARN #%d ignored Deferred to: line by another user\n", n)
			continue
		}
		line, _, _ := strings.Cut(c.Body, "\n")
		m := deferralLine.FindStringSubmatch(strings.TrimSuffix(line, "\r"))
		if m == nil {
			g.fail("#%d has a malformed Deferred to: line", n)
			continue
		}
		if !c.Created.Equal(c.Updated) {
			g.fail("#%d deferral was edited", n)
		}
		if dates[c.Created.UTC()] {
			g.fail("#%d has simultaneous deferrals", n)
		}
		dates[c.Created.UTC()] = true
		if !g.decision(n, m) {
			g.fail("#%d has no verified maintainer decision for %s", n, m[1])
		}
		if c.Created.After(latest) {
			latest, current = c.Created, m[1]
		}
	}
	if current == "" {
		if listed || i.has("deferred") {
			g.fail("#%d has no Deferred to: line", n)
		}
		return
	}
	if !i.has("deferred") {
		g.fail("#%d lacks the deferred label", n)
	}
	order := versionOrder(current, g.version)
	if i.State == "open" && order < 0 {
		g.fail("#%d is open past the version it was deferred to", n)
	}
	if i.State == "open" && order == 0 && g.acceptance {
		g.fail("#%d deferred to %s is still open", n, current)
	}
	if before == g.failures {
		g.ok("#%d deferred to %s (%s)", n, current, i.State)
	}
}

func (g *gate) decision(n int, m []string) bool {
	var body string
	if m[3] != "" {
		var c gateComment
		id, err := strconv.ParseInt(m[5], 10, 64)
		if err != nil || m[3] != g.repo || !g.read("issues/comments/"+m[5], &c) || !c.valid() || c.ID != id ||
			c.IssueURL != "https://api.github.com/repos/"+g.repo+"/issues/"+m[4] || c.User.Login != g.owner || !c.Created.Equal(c.Updated) {
			return false
		}
		body = c.Body
	} else {
		pr, err := strconv.Atoi(m[2][1:])
		if err != nil {
			return false
		}
		p := g.pull(pr)
		if !p.merged() || !g.approved(pr) {
			return false
		}
		body = p.Body
	}
	issue := regexp.MustCompile(fmt.Sprintf(`(^|[^[:alnum:]_/])#%d\b`, n))
	version := regexp.MustCompile(`\b` + regexp.QuoteMeta(m[1]) + `\b($|[^.+-]|\.(?:$|[^0-9]))`)
	return issue.MatchString(body) && version.MatchString(body)
}

func (g *gate) approved(n int) bool {
	approved := false
	type review struct {
		State string
		User  gateUser
	}
	for _, r := range gateList[review](g, fmt.Sprintf("pulls/%d/reviews", n)) {
		if r.User.Login == "" {
			g.fail("#%d has a review without an author", n)
		}
		switch r.State {
		case "APPROVED":
			if r.User.Login == g.owner {
				approved = true
			}
		case "CHANGES_REQUESTED", "COMMENTED", "DISMISSED", "PENDING":
		default:
			g.fail("#%d has an unknown review state", n)
		}
	}
	for _, e := range gateList[gateEvent](g, fmt.Sprintf("issues/%d/events", n)) {
		if e.Event == "" {
			g.fail("#%d has an invalid issue event", n)
		}
		if e.Event == "unlabeled" {
			if e.Actor.Login == "" || e.Label.Name == "" {
				g.fail("#%d has an incomplete label removal", n)
			}
			if e.Actor.Login == g.owner && e.Label.Name == "needs-human" {
				approved = true
			}
		}
	}
	return approved
}
