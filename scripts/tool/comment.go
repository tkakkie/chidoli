package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

// ghArgs checks the arguments of a gh command for scripts/as-app.sh and
// prints those to run, each followed by a NUL. A command that writes a
// comment must have a form listed here, with a body that can be read. Each
// file it names is read once, checked and copied into dir, and the
// arguments printed name the copy, so what is posted is what was checked.
// A body may hold Tally: lines only if tally is set, and then only in the
// forms below. Anything else is printed as it came.

const (
	count      = `(0|[1-9][0-9]*)`
	reviewer   = `(?:codex|claude-code session|claude-code subagent|antigravity) [a-z0-9][a-z0-9.-]*(?: high)?`
	answers    = `; fixed ` + count + `, issue ` + count + `, won't fix ` + count
	alone      = `(?:; alone ` + count + `)?$`
	tallyForms = `
  Tally: tier <D|M|H>, <round 1|round 2|extra review>, <reviewer> <model>[ high]: <n> blocking, <n> non-blocking, <n> nit; fixed <n>, issue <n>, won't fix <n>[; alone <n>]
  Tally: decision review, round <n>, <reviewer> <model>[ high]: <the same, without alone>
  Tally: tier <D|M|H>, copilot: <n> comments; fixed <n>, issue <n>, won't fix <n>
where <reviewer> is codex, claude-code session, claude-code subagent or antigravity`
	maxBody = 1 << 20
)

var (
	findings     = reviewer + `: ` + count + ` blocking, ` + count + ` non-blocking, ` + count + ` nit` + answers
	reviewTally  = regexp.MustCompile(`^Tally: tier [DMH], (round [12]|extra review), ` + findings + alone)
	decideTally  = regexp.MustCompile(`^Tally: decision review, round [1-9][0-9]*, ` + findings + `$`)
	copilotTally = regexp.MustCompile(`^Tally: tier [DMH], copilot: ` + count + ` comments` + answers + `$`)
	// A line meant as a Tally: line, whatever its case, quoting or invisible
	// characters.
	tallyLike = regexp.MustCompile("(?i)^[\\s\\p{Z}\\p{C}>*+_#~|`0-9.()-]*tally[\\s\\p{Z}\\p{C}*_`]*[:\uff1a]")
	otherEnds = regexp.MustCompile("[\r\v\f\u0085\u2028\u2029]")
	word      = regexp.MustCompile(`^[a-z][a-z-]*$`)
	// The GraphQL mutations that write a comment or a review; not
	// resolveReviewThread or minimizeComment.
	// What gh fills in, from the checkout, in an endpoint and in the value of
	// --field, but not in a file or in --raw-field.
	filledIn        = regexp.MustCompile("\\{(?:owner|repo|branch)\\}|:(?:owner|repo|branch)\\b")
	filledName      = regexp.MustCompile("\\{branch\\}|:branch\\b")
	plainField      = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")
	commentMutation = regexp.MustCompile(`(?i)\b(?:add|create|update|submit|dismiss)\w*(?:comment|review|thread|reply)`)
)

// The flags of each command that can write a comment, as "<short> <long>",
// with "=" if it takes a value. A flag not listed is refused.
var commentFlags = map[string][]string{
	"pr comment":    {"b body=", "F body-file=", "R repo="},
	"issue comment": {"b body=", "F body-file=", "R repo="},
	"pr review":     {"b body=", "F body-file=", "R repo=", "a approve", "c comment", "r request-changes"},
	"pr close":      {"c comment=", "R repo=", "d delete-branch"},
	"pr reopen":     {"c comment=", "R repo="},
	"issue close":   {"c comment=", "R repo=", "r reason=", " duplicate-of="},
	"issue reopen":  {"c comment=", "R repo="},
}

var apiFlags = []string{"F field=", "f raw-field=", "X method=", "H header=", "q jq=", "t template=", "p preview=",
	" cache=", " hostname=", " input=", "i include", " paginate", " silent", " slurp", " verbose", " allow-escape-sequences"}

func printGhArgs(args []string) (int, error) {
	if len(args) < 3 || args[1] != "tally" && args[1] != "plain" {
		return 2, errors.New("usage: gh-args <directory> tally|plain <gh arguments...>")
	}
	out, err := ghArgs(args[0], args[1] == "tally", args[2:])
	if err != nil {
		return 2, fmt.Errorf("nothing was posted: %w", err)
	}
	if _, err := os.Stdout.WriteString(strings.Join(out, "\x00") + "\x00"); err != nil {
		return 2, err
	}
	return 0, nil
}

func ghArgs(dir string, tally bool, args []string) ([]string, error) {
	// gh would also find the command behind flags or empty arguments.
	if !word.MatchString(args[0]) {
		return nil, fmt.Errorf("the command must come first, not %q", args[0])
	}
	b := bodies{dir: dir, tally: tally}
	switch args[0] {
	case "api":
		return b.api(args)
	case "pr", "issue", "discussion":
		if len(args) == 1 {
			return args, nil
		}
		if !word.MatchString(args[1]) {
			return nil, fmt.Errorf("the subcommand must follow %q, not %q", args[0], args[1])
		}
		name := args[0] + " " + args[1]
		if name == "discussion comment" {
			return nil, errors.New("gh discussion comment is not a listed way to comment")
		}
		if known, ok := commentFlags[name]; ok {
			return b.command(name, known, args[2:])
		}
	}
	return args, nil
}

// bodies checks the texts of one command and keeps copies of its files.
type bodies struct {
	dir   string
	tally bool
	n     int
}

func (b *bodies) command(name string, known, args []string) ([]string, error) {
	flags, targets, err := parseFlags(known, args)
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w", name, err)
	}
	texts, needed := 0, strings.HasSuffix(name, " comment")
	for i, f := range flags {
		switch {
		case f.name == "body-file":
			if _, flags[i].value, err = b.read(f.value, true); err != nil {
				return nil, err
			}
		case f.name == "body" || f.name == "comment" && f.takesValue:
			if err := checkBody(f.value, b.tally); err != nil {
				return nil, err
			}
		default:
			// A review that comments or asks for changes has a text.
			needed = needed || f.name == "comment" || f.name == "request-changes"
			continue
		}
		texts++
	}
	if texts > 1 || texts == 0 && needed {
		return nil, fmt.Errorf("gh %s needs one body, as an argument or a file; it has %d", name, texts)
	}
	return rebuild(strings.Fields(name), targets, flags), nil
}

func (b *bodies) api(args []string) ([]string, error) {
	flags, targets, err := parseFlags(apiFlags, args[1:])
	if err != nil {
		return nil, fmt.Errorf("gh api: %w", err)
	}
	if len(targets) != 1 {
		return nil, fmt.Errorf("gh api needs one endpoint; it has %d", len(targets))
	}
	method, given, input, fields := "GET", false, false, false
	for _, f := range flags {
		switch f.name {
		case "method":
			method, given = strings.ToUpper(f.value), true
		case "input":
			input = true
		case "field", "raw-field":
			fields = true
		}
	}
	if !given && (input || fields) {
		method = "POST"
	}
	endpoint, query := targets[0], false
	if i := strings.IndexAny(endpoint, "?#"); i >= 0 {
		endpoint, query = endpoint[:i], true
	}
	// Before the escapes are read: gh fills in the endpoint as it is given.
	if method != "GET" && method != "HEAD" && filledName.MatchString(endpoint) {
		return nil, errors.New("gh api: the endpoint of a write must not name the branch by a placeholder; write it out")
	}
	if endpoint, err = url.PathUnescape(endpoint); err != nil {
		return nil, err
	}
	graphql, comment := false, false
	for _, part := range strings.Split(endpoint, "/") {
		switch strings.ToLower(part) {
		case "graphql":
			graphql = true
		case "comments", "reviews", "replies":
			comment = method != "GET" && method != "HEAD" && method != "DELETE"
		}
	}
	if !graphql && !comment {
		return args, nil
	}
	if input {
		return nil, errors.New("gh api --input: the body cannot be checked; give it as a field")
	}
	if query {
		return nil, errors.New("gh api: the endpoint of a comment or of GraphQL takes no query")
	}
	for i, f := range flags {
		if f.name != "field" && f.name != "raw-field" {
			continue
		}
		key, value, _ := strings.Cut(f.value, "=")
		// gh builds a value from parts under names such as query[].
		if graphql && !plainField.MatchString(key) {
			return nil, fmt.Errorf("gh api graphql: %q is not a plain field name", key)
		}
		if path, isFile := strings.CutPrefix(value, "@"); isFile && f.name == "field" {
			var copied string
			if value, copied, err = b.read(path, comment); err != nil {
				return nil, err
			}
			flags[i].value = key + "=@" + copied
		} else if f.name == "field" && filledIn.MatchString(value) {
			return nil, fmt.Errorf("gh api: gh would fill in a placeholder in the field %q; use --raw-field", key)
		} else if comment {
			if err := checkBody(value, b.tally); err != nil {
				return nil, err
			}
		}
		if graphql && key == "query" && commentMutation.MatchString(value) {
			return nil, errors.New("gh api graphql is not a listed way to write a comment or a review")
		}
	}
	return rebuild(args[:1], targets, flags), nil
}

// read reads a file once and copies what it read. "-" is standard input.
func (b *bodies) read(path string, check bool) (text, copied string, err error) {
	if path == "-" {
		return "", "", errors.New("a body from standard input cannot be checked; give a file")
	}
	// Not to wait for a writer if it is a pipe.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return "", "", err
	} else if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBody+1))
	if err != nil {
		return "", "", err
	}
	if len(data) > maxBody {
		return "", "", fmt.Errorf("%s is over %d bytes", path, maxBody)
	}
	if check {
		if err := checkBody(string(data), b.tally); err != nil {
			return "", "", fmt.Errorf("%s: %w", path, err)
		}
	}
	b.n++
	copied = filepath.Join(b.dir, "body"+strconv.Itoa(b.n))
	return string(data), copied, os.WriteFile(copied, data, 0o600)
}

// checkBody refuses a Tally: line, or, if tally is set, one that has none of
// the forms or whose answers do not add up, or that lacks its "alone": every
// extra review has it, and every line of a round with more than one in body.
// It cannot tell that a line is missing, or that a round has reviewers in
// another comment.
func checkBody(body string, tally bool) error {
	if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return errors.New("the text is not UTF-8")
	}
	others := otherEnds.MatchString(body)
	rounds := map[string]int{} // review lines of each round
	var single []tallyLine     // those without "alone"
	for i, line := range strings.Split(otherEnds.ReplaceAllString(body, "\n"), "\n") {
		if !tallyLike.MatchString(line) {
			continue
		}
		if !tally {
			return fmt.Errorf("a Tally: line is posted only with scripts/as-app.sh <lock-token> -- comment <number> <file>: %q", line)
		}
		if others {
			return errors.New("a text with a Tally: line must end its lines with a line feed alone")
		}
		round, alone, err := checkTally(line)
		if err != nil {
			return fmt.Errorf("line %d: %w", i+1, err)
		}
		if round != "" {
			rounds[round]++
			if !alone {
				single = append(single, tallyLine{i + 1, round})
			}
		}
	}
	for _, l := range single {
		if l.round == "extra review" || rounds[l.round] > 1 {
			return fmt.Errorf(`line %d: a Tally: line of an extra review, or of a round with more than one reviewer, ends with "; alone <n>", the findings that no other reviewer had`, l.number)
		}
	}
	return nil
}

type tallyLine struct {
	number int
	round  string
}

// checkTally checks one line. It returns the round of a review ("" for a
// decision review and for Copilot) and whether the line has "alone".
func checkTally(line string) (round string, alone bool, err error) {
	numbers := []string(nil)
	only := ""
	if m := reviewTally.FindStringSubmatch(line); m != nil {
		round, numbers, only = m[1], m[2:len(m)-1], m[len(m)-1]
	} else if m := decideTally.FindStringSubmatch(line); m != nil {
		numbers = m[1:]
	} else if m := copilotTally.FindStringSubmatch(line); m != nil {
		numbers = m[1:]
	} else {
		return "", false, fmt.Errorf("%q has none of the forms of a Tally: line:%s", line, tallyForms)
	}
	var found, answered uint64
	for i, s := range numbers {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return "", false, err
		}
		if i < len(numbers)-3 { // the last three are the answers
			found += n
		} else {
			answered += n
		}
	}
	if found != answered {
		return "", false, fmt.Errorf("%q has %d findings but %d answers", line, found, answered)
	}
	if only == "" {
		return round, false, nil
	}
	n, err := strconv.ParseUint(only, 10, 32)
	if err != nil {
		return "", false, err
	}
	if n > found {
		return "", false, fmt.Errorf("%q has %d findings but %d alone", line, found, n)
	}
	return round, true, nil
}

type flagUse struct {
	name, value string
	takesValue  bool
}

// parseFlags reads arguments as gh does: --name value, --name=value, -n
// value, -nvalue, -n=value and short flags in one word, among the targets.
func parseFlags(known, args []string) (flags []flagUse, targets []string, err error) {
	takesValue, long := map[string]bool{}, map[string]string{}
	for _, k := range known {
		short, name, _ := strings.Cut(k, " ")
		name, takes := strings.CutSuffix(name, "=")
		takesValue[name], long[short] = takes, name
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			targets = append(targets, a)
			continue
		}
		var name, value string
		var has bool
		rest := ""
		if strings.HasPrefix(a, "--") {
			name, value, has = strings.Cut(a[2:], "=")
		} else {
			rest = a[1:]
		}
		for first := true; first || rest != ""; first = false {
			if rest != "" {
				name, rest = long[rest[:1]], rest[1:]
				if len(rest) > 1 && rest[0] == '=' {
					value, has, rest = rest[1:], true, ""
				} else if takesValue[name] && rest != "" {
					value, has, rest = rest, true, ""
				}
			}
			takes, ok := takesValue[name]
			if !ok || name == "" {
				return nil, nil, fmt.Errorf("%q is not a listed flag", a)
			}
			if has && !takes {
				return nil, nil, fmt.Errorf("%q takes no value", a)
			}
			if !has && takes {
				if i++; i == len(args) {
					return nil, nil, fmt.Errorf("%q needs a value", a)
				}
				value = args[i]
			} else if !has {
				value = "true"
			}
			flags = append(flags, flagUse{name, value, takes})
		}
	}
	return flags, targets, nil
}

// rebuild writes each flag in one way, so that gh reads what was checked.
func rebuild(words, targets []string, flags []flagUse) []string {
	out := append(append([]string{}, words...), targets...)
	for _, f := range flags {
		out = append(out, "--"+f.name+"="+f.value)
	}
	return out
}
