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
	"slices"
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
	if number, graph := strings.CutPrefix(path, "graphql/"); graph {
		owner, name, _ := strings.Cut(string(r), "/")
		const query = "query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){number mergedAt lastEditedAt}}}"
		args = append(args, "graphql", "-f", "query="+query, "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+number)
	} else {
		if list {
			args = append(args, "--paginate")
		}
		args = append(args, "repos/"+string(r)+"/"+path)
	}
	data, err := exec.Command("env", args...).Output()
	if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
		line, _, _ := strings.Cut(string(exit.Stderr), "\n")
		err = fmt.Errorf("%w: %s", err, strings.TrimSuffix(line, "\r"))
	}
	return data, err
}

type gate struct {
	src                  gateSource
	out                  io.Writer
	repo, owner, version string
	acceptance           bool
	failures             int
	accepted             int // the previous version's acceptance pull request
	offered              int // the open pull request that offers this version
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

func (u gateUser) app() bool {
	return u.Login == "chidoli-agents[bot]" || u.Login == "app/chidoli-agents"
}

type gateComment struct {
	ID       int64
	IssueURL string `json:"issue_url"`
	Body     string
	User     gateUser
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
}

func (c gateComment) app() bool { return c.User.app() }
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
	Number             int
	State, Title, Body string
	Merged             *bool
	MergedAt           time.Time `json:"merged_at"`
	User               gateUser
	Head, Base         gateBranch
	Labels             []gateLabel
	Milestone          *gateMilestone
}

type gateBranch struct {
	Ref  string
	Repo *struct {
		FullName string `json:"full_name"`
	}
}

// offers reports whether p is where the App offers version for acceptance:
// from a spec/ branch of repo to its main. The label and the milestone are
// read here again, as the list of issues is older.
func (p gatePull) offers(repo, version string) bool {
	return p.State == "open" && slices.Contains(p.Labels, gateLabel{"acceptance"}) &&
		p.Milestone != nil && p.Milestone.Title == version && p.User.app() && strings.HasPrefix(p.Head.Ref, "spec/") && p.Base.Ref == "main" &&
		p.Head.Repo != nil && p.Head.Repo.FullName == repo && p.Base.Repo != nil && p.Base.Repo.FullName == repo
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
	if i.Pull == nil || p.Number != n || p.State != i.State || p.Merged == nil || (*p.Merged && (p.State != "closed" || p.MergedAt.IsZero())) {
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
	var holes, reviews, acceptance, candidates, offers []int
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
			if g.acceptance && i.State == "open" && i.version == g.version && i.has("acceptance") {
				offers = append(offers, n)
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
		// A comment can record a re-deferral even after labels and milestones change.
		candidates = append(candidates, n)
	}
	g.offer(offers)
	g.search(holes, reviews)
	listed := g.previous(prev, acceptance)
	for n := range listed {
		i := g.issues[n]
		if i.Number == 0 || i.Pull != nil {
			g.fail("#%d listed in the %s acceptance is not an issue", n, prev)
		}
	}
	sort.Ints(candidates)
	for _, n := range candidates {
		g.deferred(g.issues[n], len(listed[n]) > 0)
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
	Created time.Time `json:"created_at"`
	Event   string
	Actor   gateUser
	Label   gateLabel
	Source  struct {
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

// Keep the earliest mention, even if later mentions arrive first.
func (g *gate) timeline(n int) map[int]time.Time {
	refs := map[int]time.Time{}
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
			if e.Created.IsZero() {
				g.fail("#%d has a cross-reference without a time", n)
			} else if old, ok := refs[i.Number]; !ok || e.Created.Before(old) {
				refs[i.Number] = e.Created
			}
		}
	}
	return refs
}

// names reports whether text refers to issue n of this repository as a
// whole token #n: not part of a longer word or number, nor qualified by
// another repository (owner/name#n).
func names(text string, n int) bool {
	return regexp.MustCompile(fmt.Sprintf(`(^|[^\pL\pN_./-])#%d(?:$|[^\pL\pN_.]|\.(?:$|[^\pN]))`, n)).MatchString(text)
}

var gateRepoName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)

var programsLine = regexp.MustCompile("^Programs tried: 0*[1-9][0-9]*$")
var faultsLine = regexp.MustCompile("^Faults: (none|#[1-9][0-9]*(, *#[1-9][0-9]*)*)$")

func (g *gate) faults(n int, body string) map[int]bool {
	var programs, faults []string
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), "Programs tried:"):
			programs = append(programs, line)
		case strings.HasPrefix(strings.TrimSpace(line), "Faults:"):
			faults = append(faults, line)
		}
	}
	if len(programs) != 1 || !programsLine.MatchString(programs[0]) {
		g.fail("#%d needs one valid Programs tried: line", n)
	}
	if len(faults) != 1 || !faultsLine.MatchString(faults[0]) {
		g.fail("#%d needs one valid Faults: line", n)
		return nil
	}
	return g.references(n, faults[0])
}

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
	refs := g.timeline(n)
	var faults map[int]bool
	if len(done) != 1 {
		g.fail("#%d has %d App done comments", n, len(done))
	} else {
		c := done[0]
		faults = g.faults(n, c.Body)
		for id := range g.references(n, c.Body) {
			if _, exists := refs[id]; !exists {
				refs[id] = time.Time{} // Mentioned only in the comment.
			}
		}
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
			if !r.Created.After(i.Closed) || !r.Created.After(c.Created) {
				g.fail("#%d codebase review opened before or at the end of the search for holes", r.Number)
			} else {
				g.ok("#%d codebase review followed the hole search", r.Number)
			}
		} else if len(reviews) == 0 && !g.acceptance {
			g.ok("no codebase review yet")
		}
	}
	for _, id := range g.links(n, refs) {
		if faults[id] {
			g.checkFault(g.issues[id], refs)
		} else if !refs[id].IsZero() && g.issues[id].Pull == nil {
			fmt.Fprintf(g.out, "WARN #%d mentions the hole search issue and is not listed as a fault\n", id)
		}
	}
}

// offer finds the one open pull request that offers this version. It names
// the search for holes and cannot be merged before the check, so links does
// not count it as open work. Only --before-acceptance looks for it.
func (g *gate) offer(open []int) {
	var found []int
	for _, n := range open {
		if g.pull(n).offers(g.repo, g.version) {
			found = append(found, n)
		}
	}
	if len(found) > 1 {
		g.fail("found %d open acceptance pull requests for %s", len(found), g.version)
	} else if len(found) == 1 {
		g.offered = found[0]
	}
}

// Check every linked pull request and return the known items in number order.
func (g *gate) links(parent int, refs map[int]time.Time) []int {
	var ids []int
	for n := range refs {
		if g.issues[n].Number == 0 {
			g.fail("#%d references missing #%d", parent, n)
			continue
		}
		ids = append(ids, n)
	}
	sort.Ints(ids)
	for _, n := range ids {
		i := g.issues[n]
		if i.Pull != nil {
			p := g.pull(n)
			if p.State == "open" && n == g.offered {
				g.ok("#%d linked to #%d offers %s", n, parent, g.version)
			} else if p.State == "open" {
				g.fail("#%d linked to #%d is open", n, parent)
			} else if p.merged() {
				g.ok("#%d linked to #%d merged", n, parent)
			} else if p.State == "closed" {
				g.ok("#%d linked to #%d closed without merge", n, parent)
			}
		}
	}
	return ids
}

func (g *gate) checkFault(i gateIssue, search map[int]time.Time) {
	n := i.Number
	if i.Pull != nil {
		g.fail("#%d listed as a fault is a pull request", n)
		return
	}
	if i.State == "closed" && i.Reason == "not_planned" {
		for _, c := range g.discussion(n) {
			if c.User.Login == g.owner && c.Created.Equal(c.Updated) && !c.Created.After(i.Closed) && strings.HasPrefix(c.Body, "Not a fault") {
				g.ok("#%d dismissed by the maintainer", n)
				return
			}
		}
		g.fail("#%d fault is not completed and lacks a valid Not a fault comment", n)
		return
	}
	if i.State != "closed" || i.Reason != "completed" {
		g.fail("#%d fault is not completed", n)
		return
	}
	if i.Created.IsZero() {
		g.fail("#%d fault has no creation time", n)
		return
	}
	fixes := g.timeline(n)
	for _, id := range g.links(n, fixes) {
		p := g.pulls[id]
		// A mention by anyone puts a pull request on the fault's timeline;
		// only one whose own title or description names the fault counts.
		if _, linked := search[id]; !linked && p.merged() && p.MergedAt.After(i.Created) && !fixes[id].After(p.MergedAt) && names(p.Title+"\n"+p.Body, n) {
			g.ok("#%d has a merged fix", n)
			return
		}
	}
	g.fail("#%d has no merged fix", n)
}

func (g *gate) previous(prev string, ids []int) map[int][]string {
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
	g.accepted = p.Number
	before := g.failures
	mergedAt, edited := g.editTimes(p.Number)
	if edited.After(mergedAt) {
		g.fail("#%d body was edited after the merge", p.Number)
	}
	_, listed := g.section(p)
	if before == g.failures {
		g.ok("#%d accepted %s", p.Number, prev)
	}
	return listed
}

func (g *gate) editTimes(n int) (time.Time, time.Time) {
	var response struct {
		Errors json.RawMessage
		Data   struct {
			Repository struct {
				PullRequest struct {
					Number       int
					MergedAt     time.Time
					LastEditedAt json.RawMessage
				}
			}
		}
	}
	if !g.read(fmt.Sprintf("graphql/%d", n), &response) {
		return time.Time{}, time.Time{}
	}
	p := response.Data.Repository.PullRequest
	var edited time.Time
	if response.Errors != nil || p.Number != n || p.MergedAt.IsZero() ||
		(string(p.LastEditedAt) != "null" && (json.Unmarshal(p.LastEditedAt, &edited) != nil || edited.IsZero())) {
		g.fail("#%d has invalid GraphQL edit data", n)
		return time.Time{}, time.Time{}
	}
	return p.MergedAt, edited
}

const gateTokenEnd = `(?:$|[^\pL\pN.]|\.(?:$|[^\pN]))`

var listedIssue = regexp.MustCompile(`^[ \t]*(?:\|?[ \t]*#[1-9][0-9]*[ \t]*\||[-*][ \t]+#[1-9][0-9]*` + gateTokenEnd + `)`)

var itemStart = regexp.MustCompile(`^[ \t]*(?:[|*+-]|[0-9]+\.)`)

func (g *gate) section(p gatePull) (string, map[int][]string) {
	var section []string
	listed := map[int][]string{}
	found, inside, none := false, false, false
	for _, line := range strings.Split(strings.ReplaceAll(p.Body, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			inside = strings.HasPrefix(line, "## Deferred improvements")
			if inside && found {
				g.fail("#%d has duplicate Deferred improvements sections", p.Number)
				return "", nil
			}
			found = found || inside
		} else if inside {
			section = append(section, line)
			none = none || line == "None."
			if first := listedIssue.FindString(line); first != "" {
				for id := range g.references(p.Number, first) {
					listed[id] = append(listed[id], line)
				}
			} else if itemStart.MatchString(line) && gateRef.MatchString(line) {
				g.fail("#%d has an unrecognized item in Deferred improvements", p.Number)
			}
		}
	}
	if !found || len(listed) == 0 && !none {
		g.fail("#%d has no Deferred improvements section listing issues or None.", p.Number)
	}
	return strings.Join(section, "\n"), listed
}

var deferralLine = regexp.MustCompile(`^Deferred to: (v[0-9]+\.[0-9]+\.[0-9]+) \((#[1-9][0-9]*|https://github\.com/([^/]+/[^/]+)/(?:issues|pull)/([1-9][0-9]*)#issuecomment-([1-9][0-9]*))\)$`)

func (g *gate) deferred(i gateIssue, listed bool) {
	n := i.Number
	before := g.failures
	var current string
	var latest time.Time
	citesAccepted := false
	seen := map[string]bool{}
	comments := g.discussion(n)
	sort.SliceStable(comments, func(a, b int) bool { return comments[a].Created.Before(comments[b].Created) })
	for _, c := range comments {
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
		if c.Created.Equal(latest) {
			g.fail("#%d has simultaneous deferrals", n)
		}
		key := m[2]
		if m[5] != "" {
			key = m[5] // Comment ids have no leading #.
		}
		if seen[key] {
			g.fail("#%d reuses a decision", n)
		}
		seen[key] = true
		if current != "" && versionOrder(m[1], current) <= 0 {
			g.fail("#%d deferral to %s does not move past %s", n, m[1], current)
		}
		if when, made := g.decision(n, m, current == ""); when.IsZero() {
			g.fail("#%d has no verified maintainer decision for %s", n, m[1])
		} else {
			if !when.After(latest) {
				g.fail("#%d decision is not after the previous deferral", n)
			}
			if !c.Created.After(made) {
				g.fail("#%d deferral to %s was recorded before its decision was complete", n, m[1])
			}
		}
		if current == "" {
			g.first(n, m)
		}
		if m[2] == fmt.Sprintf("#%d", g.accepted) {
			citesAccepted = true
		}
		latest, current = c.Created, m[1]
	}
	if current == "" {
		if listed || i.has("deferred") {
			g.fail("#%d has no Deferred to: line", n)
		}
		return
	}
	if listed && !citesAccepted {
		g.fail("#%d is listed in #%d but no Deferred to: line cites it", n, g.accepted)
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

// first checks the first Deferred to: line of issue n: it cites a merged
// acceptance pull request that lists the issue, and defers it to the version
// that follows the one that pull request accepted.
func (g *gate) first(n int, m []string) {
	pr, err := strconv.Atoi(strings.TrimPrefix(m[2], "#"))
	if m[3] != "" || err != nil {
		g.fail("#%d first deferral does not cite an acceptance pull request", n)
		return
	}
	i := g.issues[pr]
	if i.Pull == nil || !i.has("acceptance") || !g.pull(pr).merged() {
		g.fail("#%d first deferral cites #%d, not a merged acceptance pull request", n, pr)
		return
	}
	if _, listed := g.section(g.pull(pr)); len(listed[n]) == 0 {
		g.fail("#%d first deferral cites #%d, which does not list it", n, pr)
		return
	}
	if i.version == "" {
		g.fail("#%d first deferral cites #%d, which has no milestone", n, pr)
		return
	}
	next := ""
	for v := range g.milestoneTitles {
		if versionOrder(v, i.version) > 0 && (next == "" || versionOrder(v, next) < 0) {
			next = v
		}
	}
	same := 0
	for v := range g.milestoneTitles {
		if next != "" && versionOrder(v, next) == 0 {
			same++
		}
	}
	if same > 1 {
		g.fail("ambiguous milestone after %s", i.version)
	} else if m[1] != next {
		g.fail("#%d first deferral to %s does not follow %s, accepted by #%d", n, m[1], i.version, pr)
	}
}

// A maintainer's comment decides deferrals only when every line of it is
// blank or exactly of this form, and exactly one line names the issue.
var decisionLine = regexp.MustCompile(`^Defer #([1-9][0-9]*) to (v[0-9]+\.[0-9]+\.[0-9]+)$`)

// Anything that starts like a version; versions checks its boundaries.
var versionLike = regexp.MustCompile(`v[0-9]+(?:\.[0-9]+)*`)

var versionStart = regexp.MustCompile(`[\pL\pN_/]$`)
var versionEnd = regexp.MustCompile(`^` + gateTokenEnd)

// The transition for #389 (docs/codebase-review.md, "Transition"): the
// acceptance pull request of v0.0.3 names v0.0.4 once for its section, not on
// each row. Only a first deferral citing that pull request, to that version,
// may rely on it; every other pull request names the version on the row.
var gateTransition = struct {
	repo    string
	pull    int
	version string
}{"tkakkie/chidoli", 389, "v0.0.4"}

// versions returns every mention of a version in text, in order. A mention
// that is not exactly a version standing alone (such as "v1.2", "v1.2.3.4" or
// "dev1.2.3") is returned as "?" + itself, so that it never equals a version.
func versions(text string) []string {
	var found []string
	for _, line := range strings.Split(text, "\n") {
		for _, at := range versionLike.FindAllStringIndex(line, -1) {
			v := line[at[0]:at[1]]
			if versionStart.MatchString(line[:at[0]]) || !gateVersion.MatchString(v) || !versionEnd.MatchString(line[at[1]:]) {
				v = "?" + v
			}
			found = append(found, v)
		}
	}
	return found
}

// prose returns the lines of a section that are not list items or table
// rows, with or without a leading pipe.
func prose(section string) string {
	var lines []string
	for _, line := range strings.Split(section, "\n") {
		if !itemStart.MatchString(line) && !listedIssue.MatchString(line) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// decision returns when the maintainer decided the deferral that m records,
// and the time after which its record may be made; zero when it is not decided.
func (g *gate) decision(n int, m []string, first bool) (time.Time, time.Time) {
	if m[3] != "" {
		var c gateComment
		id, err := strconv.ParseInt(m[5], 10, 64)
		if err != nil || m[3] != g.repo || !g.read("issues/comments/"+m[5], &c) || !c.valid() || c.ID != id ||
			c.IssueURL != "https://api.github.com/repos/"+g.repo+"/issues/"+m[4] || c.User.Login != g.owner || !c.Created.Equal(c.Updated) {
			return time.Time{}, time.Time{}
		}
		decided := 0
		for _, line := range strings.Split(strings.ReplaceAll(c.Body, "\r\n", "\n"), "\n") {
			if line == "" {
				continue
			}
			d := decisionLine.FindStringSubmatch(line)
			if d == nil {
				g.fail("#%d decision %s has a line other than \"Defer #<n> to <version>\"", n, m[5])
				return time.Time{}, time.Time{}
			}
			if d[1] == strconv.Itoa(n) {
				decided++
				if d[2] != m[1] {
					decided++ // a decision for another version never counts
				}
			}
		}
		if decided != 1 {
			return time.Time{}, time.Time{}
		}
		return c.Created, c.Created
	}
	pr, err := strconv.Atoi(m[2][1:])
	if err != nil {
		return time.Time{}, time.Time{}
	}
	p := g.pull(pr)
	if !p.merged() {
		return time.Time{}, time.Time{}
	}
	section, listed := g.section(p)
	if len(listed[n]) != 1 {
		return time.Time{}, time.Time{}
	}
	row := listed[n][0]
	if refs := g.references(pr, row); len(refs) != 1 || !refs[n] {
		return time.Time{}, time.Time{}
	}
	named := versions(row)
	if first && g.repo == gateTransition.repo && pr == gateTransition.pull && m[1] == gateTransition.version {
		// The rows of #389 name no version of their own: titles may mention one.
		named = versions(prose(section))
	}
	if len(named) != 1 || named[0] != m[1] {
		return time.Time{}, time.Time{}
	}
	mergedAt, edited := g.editTimes(pr)
	when := g.approved(pr, mergedAt)
	if !when.IsZero() && edited.After(when) {
		g.fail("#%d body was edited after the decision", pr)
		return time.Time{}, time.Time{}
	}
	return when, mergedAt
}

// approved returns the time of the maintainer's last affirmative action on
// pull request n before its merge: an approval, or their removal of
// needs-human. It does not count when a later change request of theirs, or a
// later return of needs-human, withdrew it before the merge.
func (g *gate) approved(n int, mergedAt time.Time) time.Time {
	var approve, request, remove, restore time.Time
	latest := func(t *time.Time, at time.Time) {
		if at.IsZero() {
			g.fail("#%d has a maintainer action without a time", n)
		} else if at.Before(mergedAt) && at.After(*t) {
			*t = at
		}
	}
	type review struct {
		Submitted time.Time `json:"submitted_at"`
		State     string
		User      gateUser
	}
	for _, r := range gateList[review](g, fmt.Sprintf("pulls/%d/reviews", n)) {
		if r.User.Login == "" {
			g.fail("#%d has a review without an author", n)
		}
		switch r.State {
		case "APPROVED":
			if r.User.Login == g.owner {
				latest(&approve, r.Submitted)
			}
		case "CHANGES_REQUESTED":
			if r.User.Login == g.owner {
				latest(&request, r.Submitted)
			}
		case "COMMENTED", "DISMISSED", "PENDING":
		default:
			g.fail("#%d has an unknown review state", n)
		}
	}
	for _, e := range gateList[gateEvent](g, fmt.Sprintf("issues/%d/events", n)) {
		if e.Event == "" {
			g.fail("#%d has an invalid issue event", n)
		}
		if e.Event == "unlabeled" || e.Event == "labeled" {
			if e.Actor.Login == "" || e.Label.Name == "" {
				g.fail("#%d has an incomplete label event", n)
			}
			if e.Label.Name != "needs-human" {
				continue
			}
			if e.Event == "labeled" {
				latest(&restore, e.Created)
			} else if e.Actor.Login == g.owner {
				latest(&remove, e.Created)
			}
		}
	}
	var decided time.Time
	for _, t := range []time.Time{approve, remove} {
		if t.After(request) && t.After(restore) && t.After(decided) {
			decided = t
		}
	}
	return decided
}
