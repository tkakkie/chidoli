package tests

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fmtSectionEntryFor(version string) string {
	return version + "/16/"
}

func versionRelativePath(relPath string) string {
	if _, rest, ok := strings.Cut(relPath, "/"); ok {
		return rest
	}
	return relPath
}

var fmtPairNameRe = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*$`)

// nonCanonicalConformanceTests lists the run, stop, and later-phase tests
// (relative to their version directory) that intentionally do not use the
// canonical layout of 16.2. line is the one fmt --check names (16.4).
// Keep this slice sorted by path. An entry may exist in only one version: it
// applies to the versions that have the file (and must exist in at least one).
var nonCanonicalConformanceTests = []struct {
	path   string
	line   int
	reason string
}{
	{"02/crlf_line_endings.chi", 1, "rule 16.2 Line endings (CRLF instead of LF)"},
	{"02/no_final_newline.chi", 8, "rule 16.2 Line endings (missing final newline)"},
	{"03/empty_blocks_and_else_if.chi", 17, "rule 16.2 Block braces ({ } instead of {}); line 19: rule 16.2 Blank lines (blank line before })"},
	{"03/match_arm_empty_forms_valid.chi", 17, "rule 16.2 Block braces ({ } instead of {}, the point of the test); line 18: rule 16.2 Block braces ({ and } on two lines for a body with nothing in it)"},
	{"03/union_empty_space_braces.chi", 3, "rule 16.2 Block braces (union Empty { } instead of {}, the point of the test)"},
	{"06/literal_range_valid.chi", 18, "rule 16.2 Spaces (a space after a unary -, the point of the test)"},
}

// nonCanonicalEntryExists reports whether a file of nonCanonicalConformanceTests
// (relative to its version directory) exists in at least one version.
func nonCanonicalEntryExists(path string) bool {
	for _, v := range suiteVersions {
		if _, err := os.Stat(filepath.Join(v, path)); err == nil {
			return true
		}
	}
	return false
}

const maxIdentLimit = 255 // 12.6 identifier length limit

// fmtExtraModuleErrors lists phase 1-3 errors in non-main modules of
// multi-module tests that `build` does not report because an earlier module
// already has a phase 1-3 error (23.3), but `chidoli fmt` on that file alone
// does (15.5, 23.14). Keys are file paths relative to the version directory
// (e.g. "23/foo/b.chi").
var fmtExtraModuleErrors = map[string]expectedError{
	"23/order_phase3_bfs_b_before_c_e2001/c.chi": {code: "E2001", line: 1, column: 7},
	"23/order_phase3_first_module_e2001/b.chi":   {code: "E2001", line: 1, column: 7},
	"23/order_phase3_first_module_e2001/c.chi":   {code: "E2001", line: 1, column: 7},
}

// The name stands in the line of the keyword (3.23).
var e9001ImportRe = regexp.MustCompile(`^[ \t]*import[ \t]+([A-Za-z_]\w*)`)

func anchorLine(src []byte, line, col int) (string, error) {
	if line < 1 || col < 1 {
		return "", fmt.Errorf("invalid anchor line %d column %d", line, col)
	}
	lines := strings.Split(string(src), "\n")
	if line > len(lines) {
		return "", fmt.Errorf("anchor line %d column %d out of range", line, col)
	}
	text := strings.TrimSuffix(lines[line-1], "\r")
	if col > len(text) {
		return "", fmt.Errorf("anchor line %d column %d out of range", line, col)
	}
	return text, nil
}

func isSwizzleName(name string) bool {
	if len(name) < 2 || len(name) > 4 {
		return false
	}
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case 'x', 'y', 'z', 'w':
		default:
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func hasTargetFollow(s string) bool {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return false
	}
	if s[0] == ',' || s[0] == ')' {
		return true
	}
	for _, op := range []string{"<<=", ">>=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^="} {
		if strings.HasPrefix(s, op) {
			return true
		}
	}
	return s[0] == '=' && (len(s) == 1 || s[1] != '=')
}

func lineColByteOffset(src []byte, line, col int) (int, error) {
	if _, err := anchorLine(src, line, col); err != nil {
		return 0, err
	}
	off := 0
	for cur := 1; cur < line && off < len(src); off++ {
		if src[off] == '\n' {
			cur++
		}
	}
	return off + col - 1, nil
}

func precededByMove(src []byte, startOff int) bool {
	if startOff > 0 && isWordByte(src[startOff-1]) {
		return false
	}
	prefix := src[:startOff]
	lastWasMove := false
	for i := 0; i < startOff; {
		b := prefix[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			i++
			continue
		}
		if end, ok := skipChidoliLiteralOrComment(prefix, i); ok {
			if b != '/' {
				lastWasMove = false
			}
			i = end
			continue
		}
		if isWordByte(b) {
			start := i
			for i < startOff && isWordByte(prefix[i]) {
				i++
			}
			lastWasMove = string(prefix[start:i]) == "move"
			continue
		}
		lastWasMove = false
		i++
	}
	return lastWasMove
}

// isPhase5E5008 reports whether the E5008 error at 1-based (line, col) in src
// is a phase 5 .len, swizzle, or lane error (3.7, 3.14, 13.3, 22.6, 28.3)
// rather than a phase 3 shape error (including `move`, which requires a name
// alone, 26.2). A well-formed path with at least one index step in the chain
// itself is treated as phase 5. Without types, this function cannot tell a lane
// from an element, so a wrong E5008 at a valid target such as `a[0] = 1` counts
// as phase 5; other tests must catch that.
func isPhase5E5008(src []byte, line, col int) (bool, error) {
	startOff, err := lineColByteOffset(src, line, col)
	if err != nil {
		return false, err
	}
	if precededByMove(src, startOff) {
		return false, nil
	}
	s := src[startOff:]
	if len(s) == 0 || s[0] < 'a' || s[0] > 'z' {
		return false, nil
	}
	i := 1
	for i < len(s) && isWordByte(s[i]) {
		i++
	}
	if string(s[:i]) == "true" || string(s[:i]) == "false" {
		return false, nil
	}
	hasPhase5Step := false
path:
	for i < len(s) {
		// An identifier or ']' ends a line with NL (2.12), so only spaces and
		// tabs may stand before the next '.' or '[' on the same line.
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '.':
			i++
			// '.' does not insert NL (2.12), so whitespace, line breaks, and
			// comments may stand between '.' and the field name.
			for i < len(s) {
				if s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n' {
					i++
					continue
				}
				if s[i] == '/' {
					if end, ok := skipChidoliLiteralOrComment(s, i); ok {
						i = end
						continue
					}
				}
				break
			}
			if i >= len(s) || !((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || s[i] == '_') {
				return false, nil
			}
			start := i
			for i < len(s) && isWordByte(s[i]) {
				i++
			}
			field := string(s[start:i])
			if field == "len" || isSwizzleName(field) {
				hasPhase5Step = true
			}
		case '[':
			depth := 1
			for i++; i < len(s) && depth > 0; {
				if end, ok := skipChidoliLiteralOrComment(s, i); ok {
					i = end
					continue
				}
				if s[i] == '[' {
					depth++
				} else if s[i] == ']' {
					depth--
				}
				i++
			}
			if depth != 0 {
				return false, fmt.Errorf("E5008 anchor at line %d column %d has unclosed index bracket", line, col)
			}
			hasPhase5Step = true
		default:
			break path
		}
	}
	rest := string(s[i:])
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = strings.TrimSuffix(rest[:nl], "\r")
	}
	if !hasTargetFollow(rest) {
		return false, nil
	}
	if hasPhase5Step {
		return true, nil
	}
	return false, fmt.Errorf("E5008 anchor at line %d column %d is a target path without .len, swizzle, or index", line, col)
}

// eachToken calls f with the byte offset and the text of each token of src
// until f returns false. It leaves out white space, line breaks and comments.
// A word is one token, a string is `"`, a byte literal is `'`, and every other
// byte is a token of its own.
func eachToken(src []byte, f func(off int, tok string) bool) {
	n := len(src)
	for i := 0; i < n; {
		start := i
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			i++
			continue
		}
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			i = end
			if b != '/' {
				if !f(start, string(b)) {
					return
				}
			}
			continue
		}
		if isWordByte(b) {
			for i < n && isWordByte(src[i]) {
				i++
			}
		} else {
			i++
		}
		if !f(start, string(src[start:i])) {
			return
		}
	}
}

// openBracket is a bracket that is open at an anchor.
type openBracket struct {
	kind   byte   // '(', '[' or '{'
	owner  string // for '{': "match" or "union" if it opens the body of one
	commas int    // commas directly inside it before the anchor
}

// tokenAnchor is the place of a token at an anchor, found by tokens, so that
// spaces, line breaks and comments between them make no difference.
type tokenAnchor struct {
	prev, prev2 string        // the token before the anchor, and the one before that
	open        []openBracket // from the outermost to the innermost
}

// inside returns the innermost open bracket, or a zero value at the top level.
func (a tokenAnchor) inside() openBracket {
	if len(a.open) == 0 {
		return openBracket{}
	}
	return a.open[len(a.open)-1]
}

// findTokenAnchor returns the place of the token that starts at offset target;
// ok is false if no token starts there.
func findTokenAnchor(src []byte, target int) (a tokenAnchor, ok bool) {
	// The keyword match or union, until its body opens at the same depth.
	type pendingBody struct {
		word  string
		depth int
	}
	var pending []pendingBody
	eachToken(src, func(off int, tok string) bool {
		if off >= target {
			ok = off == target
			return false
		}
		switch tok {
		case "match", "union":
			pending = append(pending, pendingBody{tok, len(a.open)})
		case "(", "[", "{":
			open := openBracket{kind: tok[0]}
			if n := len(pending); tok == "{" && n > 0 && pending[n-1].depth == len(a.open) {
				open.owner = pending[n-1].word
				pending = pending[:n-1]
			}
			a.open = append(a.open, open)
		case ")", "]", "}":
			if len(a.open) > 0 {
				a.open = a.open[:len(a.open)-1]
			}
		case ",":
			if len(a.open) > 0 {
				a.open[len(a.open)-1].commas++
			}
		}
		a.prev2, a.prev = a.prev, tok
		return true
	})
	return a, ok
}

// isPhase4GlobalConstE9001 reports whether the E9001 error at 1-based
// (line, col) in src is the phase 4 global constant size limit (12.6, 13.3):
// a top-level let declaration whose name is within the limit and whose file
// does not itself exceed phase 1 size or token limits.
func isPhase4GlobalConstE9001(src []byte, line, col int) (bool, error) {
	off, err := lineColByteOffset(src, line, col)
	if err != nil {
		return false, err
	}
	if len(src) > limitFileSize || countLexTokens(src) > limitTokens {
		return false, nil
	}
	a, ok := findTokenAnchor(src, off)
	if !ok || len(a.open) > 0 || a.prev != "let" {
		return false, nil
	}
	name := wordAt(src, off)
	return name != "" && len(name) <= maxIdentLimit, nil
}

// wordAt returns the identifier or keyword at offset off of src, or "".
func wordAt(src []byte, off int) string {
	end := off
	for end < len(src) && isWordByte(src[end]) {
		end++
	}
	if end == off || src[off] >= '0' && src[off] <= '9' {
		return ""
	}
	return string(src[off:end])
}

// isPhase3ModuleLimitE9001 reports whether the E9001 error at 1-based (line, col)
// in src is the 1,024-module limit of 23.3, which fmt does not check (23.14):
// an import declaration anchored at its module name, within the identifier limit.
func isPhase3ModuleLimitE9001(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	m := e9001ImportRe.FindStringSubmatchIndex(text)
	return m != nil && m[2] == col-1 && m[3]-m[2] <= maxIdentLimit, nil
}

// isPhase7ColumnLimitE9001 reports whether the E9001 error at 1-based (line, col)
// in src is the phase 7 column limit of 12.6, anchored at the word "soa".
func isPhase7ColumnLimitE9001(src []byte, line, col int) (bool, error) {
	text, err := anchorLine(src, line, col)
	if err != nil {
		return false, err
	}
	rest := text[col-1:]
	if !strings.HasPrefix(rest, "soa") {
		return false, nil
	}
	return len(rest) == 3 || !isWordByte(rest[3]), nil
}

// scanLexTokens counts tokens in src according to 12.6 (excluding NL and EOF,
// and skipping E1001 bytes/characters other than '_'). When target > 0, it
// stops at the target-th token (1-based) and returns its byte offset.
func scanLexTokens(src []byte, target int) (count, offset int, reached bool) {
	n := len(src)
	if target > 0 && n < target {
		return 0, 0, false
	}
	for i := 0; i < n; {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			i++
			continue
		}
		tokStart := i
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			if b != '/' {
				count++
				if target > 0 && count == target {
					return count, tokStart, true
				}
			}
			i = end
			continue
		}
		if (b >= '0' && b <= '9') || (b == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			count++
			if target > 0 && count == target {
				return count, tokStart, true
			}
			isHex := b == '0' && i+1 < n && src[i+1] == 'x'
			i++
			for i < n {
				c := src[i]
				if isWordByte(c) {
					i++
					continue
				}
				if c == '.' {
					if i+1 < n && src[i+1] == '.' {
						break
					}
					i++
					continue
				}
				if (c == '+' || c == '-') && !isHex && (src[i-1] == 'e' || src[i-1] == 'E') {
					i++
					continue
				}
				break
			}
			continue
		}
		if isWordByte(b) {
			count++
			if target > 0 && count == target {
				return count, tokStart, true
			}
			for i < n && isWordByte(src[i]) {
				i++
			}
			continue
		}
		// 29.1: @noalloc is one token unless followed by a word byte.
		if b == '@' && i+8 <= n && string(src[i:i+8]) == "@noalloc" && (i+8 == n || !isWordByte(src[i+8])) {
			count++
			if target > 0 && count == target {
				return count, tokStart, true
			}
			i += 8
			continue
		}
		if i+2 < n {
			s3 := string(src[i : i+3])
			// 2.9 operators plus 2.10 error sequence "..=" (12.6 counts each as one token).
			if s3 == "<<=" || s3 == ">>=" || s3 == "..=" {
				count++
				if target > 0 && count == target {
					return count, tokStart, true
				}
				i += 3
				continue
			}
		}
		if i+1 < n {
			s2 := string(src[i : i+2])
			switch s2 {
			case "==", "!=", "<=", ">=", "<<", ">>", "->", "..",
				"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
				// 2.10 error sequences and 2.2 "/*" (12.6 counts each as one token).
				"&&", "||", "++", "--", ":=", "?.", "??", "/*":
				count++
				if target > 0 && count == target {
					return count, tokStart, true
				}
				i += 2
				continue
			}
		}
		switch b {
		case '+', '-', '*', '/', '%', '&', '|', '^', '~', '<', '>', '=',
			'(', ')', '[', ']', '{', '}', ',', ':', '.', '?',
			// 2.10 error characters and 2.11 ";" (12.6 counts each as one token).
			'!', ';', '@', '#', '$', '\\', '`':
			count++
			if target > 0 && count == target {
				return count, tokStart, true
			}
		}
		i++
	}
	return count, 0, false
}

// countLexTokens counts the tokens in src according to 12.6 (excluding NL and
// EOF, and skipping E1001 bytes/characters other than '_').
func countLexTokens(src []byte) int {
	n, _, _ := scanLexTokens(src, 0)
	return n
}

// nthLexTokenOffset returns the byte offset of the 1-based n-th token in src
// according to 12.6.
func nthLexTokenOffset(src []byte, n int) (int, bool) {
	_, off, ok := scanLexTokens(src, n)
	return off, ok
}

// hasGenericDecl reports whether src contains a top-level generic declaration
// (24.1) of one of the kinds ("fn", "struct", "union"), named name unless name
// is "".
func hasGenericDecl(src []byte, name string, kinds ...string) bool {
	depth, found := 0, false
	var prev, prev2 string
	eachToken(src, func(_ int, tok string) bool {
		if tok == "[" && depth == 0 && slices.Contains(kinds, prev2) && (name == "" || prev == name) {
			found = true
			return false
		}
		switch tok {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		prev2, prev = prev, tok
		return true
	})
	return found
}

// genericE9001Anchor checks the file-size and token limits and finds the
// identifier at 1-based (line, col) in src and its place. ok is false when a
// limit is exceeded or the anchor is not an identifier within maxIdentLimit.
func genericE9001Anchor(src []byte, line, col int) (a tokenAnchor, ident string, off int, ok bool, err error) {
	if len(src) > limitFileSize || countLexTokens(src) > limitTokens {
		return a, "", 0, false, nil
	}
	off, err = lineColByteOffset(src, line, col)
	if err != nil {
		return a, "", 0, false, err
	}
	ident = wordAt(src, off)
	if ident == "" || ident[0] == '_' || len(ident) > maxIdentLimit {
		return a, "", 0, false, nil
	}
	a, ok = findTokenAnchor(src, off)
	return a, ident, off, ok, nil
}

// isPhase7GenericUseE9001 reports whether the E9001 error at 1-based (line, col)
// in src is a phase 7 limit of 24.6 (use tokens, use name bytes, or column
// limit via a generic use), whose anchor is the origin naming a generic
// declaration in a call, type, struct literal, or case_value.
func isPhase7GenericUseE9001(src []byte, testRelPath string, line, col int) (bool, error) {
	a, ident, off, ok, err := genericE9001Anchor(src, line, col)
	if err != nil || !ok {
		return false, err
	}
	// The element, arm or case after the last allowed one is an error of phase
	// 3 (12.6), and no arm or case names a generic declaration (4.1, 24.6).
	in := a.inside()
	if in.kind == '[' && in.commas >= limitArrayElements || in.owner != "" {
		return false, nil
	}
	// An identifier ends its line (2.12), so what follows is on the same one.
	after := bytes.TrimLeft(src[off+len(ident):], " \t")
	if len(after) == 0 || !strings.ContainsRune("([{.", rune(after[0])) {
		return false, nil
	}
	if a.prev == "fn" || a.prev == "struct" || a.prev == "union" {
		return false, nil
	}
	if a.prev == "." && modPrefixRe.MatchString(a.prev2+".") {
		if testRelPath == "" {
			return false, nil
		}
		modPath := filepath.Join(filepath.Dir(filepath.FromSlash(testRelPath)), a.prev2+".chi")
		src, err = os.ReadFile(modPath)
		if err != nil {
			return false, nil
		}
	}
	return hasGenericDecl(src, ident, "fn", "struct", "union"), nil
}

// hasAnyGenericDeclInProgram reports whether src or any reachable module of
// the program at testRelPath contains a top-level generic declaration of the
// given kind ("struct" or "union") (24.1, 24.6).
func hasAnyGenericDeclInProgram(src []byte, testRelPath, kind string) bool {
	if hasGenericDecl(src, "", kind) {
		return true
	}
	if testRelPath == "" || !isMultiModuleTest(testRelPath) {
		return false
	}
	mainRaw, err := os.ReadFile(filepath.FromSlash(testRelPath))
	if err != nil {
		return false
	}
	modules, err := loadProgramModules(testRelPath, mainRaw)
	if err != nil {
		return false
	}
	for _, m := range modules {
		if hasGenericDecl(m.src, "", kind) {
			return true
		}
	}
	return false
}

// isPhase5GenericBodyE9001 reports whether the E9001 error at 1-based
// (line, col) in src is the phase 5 body limit of 24.6 anchored at a field
// access (after ".") on a generic struct or at a "match" keyword on a generic
// union. Calls, struct literals, and case values are handled by
// isPhase7GenericUseE9001.
func isPhase5GenericBodyE9001(src []byte, testRelPath string, line, col int) (bool, error) {
	a, ident, _, ok, err := genericE9001Anchor(src, line, col)
	if err != nil || !ok {
		return false, err
	}
	if a.prev == "." {
		if a.prev2 != "" && (isWordByte(a.prev2[0]) || a.prev2 == "]" || a.prev2 == ")") {
			return hasAnyGenericDeclInProgram(src, testRelPath, "struct"), nil
		}
		return false, nil
	}
	if ident == "match" {
		return hasAnyGenericDeclInProgram(src, testRelPath, "union"), nil
	}
	return false, nil
}

// isMultiModuleTotalLimitE9001 reports whether an E9001 on fileName in a
// multi-module test is a 23.3 program-total bytes or tokens limit that this
// file alone does not exceed (so fmt on this file alone does not report it).
func isMultiModuleTotalLimitE9001(testRelPath, fileName string, fileRaw []byte) (bool, error) {
	mainRaw := fileRaw
	if fileName != "main.chi" {
		var err error
		mainRaw, err = os.ReadFile(filepath.FromSlash(testRelPath))
		if err != nil {
			return false, err
		}
	}
	modules, err := loadProgramModules(testRelPath, mainRaw)
	if err != nil {
		return false, err
	}
	totalBytes := 0
	found := false
	for _, m := range modules {
		totalBytes += len(m.src)
		if m.file == fileName {
			found = true
			break
		}
	}
	if !found {
		return false, nil
	}
	if totalBytes > limitFileSize {
		return len(fileRaw) <= limitFileSize, nil
	}
	totalTokens := 0
	for _, m := range modules {
		totalTokens += countLexTokens(m.src)
		if m.file == fileName {
			break
		}
	}
	if totalTokens > limitTokens {
		return countLexTokens(fileRaw) <= limitTokens, nil
	}
	return false, nil
}

func classifyPhase1To3Error(src []byte, testRelPath, fileName string, isMulti bool, want expectedError) (expectedError, bool, error) {
	switch {
	case strings.HasPrefix(want.code, "E1"), strings.HasPrefix(want.code, "E2"):
		return want, true, nil
	case want.code == "E5008":
		isPhase5, err := isPhase5E5008(src, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		return want, !isPhase5, nil
	case want.code == "E9001":
		// A file over the 4 MiB or 1,000,000-token limit itself is always a phase 1
		// error (12.6, 13.3); for an imported file, fmt sees only that file so the
		// anchor is its own limit position rather than the program-total offset
		// shifted by earlier modules (23.3, 23.14).
		if len(src) > limitFileSize {
			if isMulti && fileName != "main.chi" {
				want.line, want.column = lineColAt(src, limitFileSize)
			}
			return want, true, nil
		}
		if off, ok := nthLexTokenOffset(src, limitTokens+1); ok {
			if isMulti && fileName != "main.chi" {
				want.line, want.column = lineColAt(src, off)
			}
			return want, true, nil
		}
		isGlobalConst, err := isPhase4GlobalConstE9001(src, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isGlobalConst {
			return expectedError{}, false, nil
		}
		isModLimit, err := isPhase3ModuleLimitE9001(src, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isModLimit {
			return expectedError{}, false, nil
		}
		isColLimit, err := isPhase7ColumnLimitE9001(src, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isColLimit {
			return expectedError{}, false, nil
		}
		isGenUse, err := isPhase7GenericUseE9001(src, testRelPath, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isGenUse {
			return expectedError{}, false, nil
		}
		isGenBody, err := isPhase5GenericBodyE9001(src, testRelPath, want.line, want.column)
		if err != nil {
			return expectedError{}, false, err
		}
		if isGenBody {
			return expectedError{}, false, nil
		}
		if isMulti && testRelPath != "" {
			isTotalLimit, err := isMultiModuleTotalLimitE9001(testRelPath, fileName, src)
			if err != nil {
				return expectedError{}, false, err
			}
			if isTotalLimit {
				return expectedError{}, false, nil
			}
		}
		return want, true, nil
	default:
		return expectedError{}, false, nil
	}
}

func isPhase1To3Error(src []byte, hdr testHeader) (bool, error) {
	_, ok, err := isPhase1To3ErrorForFile(src, "", false, hdr)
	return ok, err
}

// isPhase1To3ErrorForFile reports whether the file fileRelPath (with source src)
// has an expected phase 1-3 error on its own when formatted by `chidoli fmt`
// (15.5, 15.7, 23.14). Neither an error in another module nor a 23.3 limit
// across modules is expected.
func isPhase1To3ErrorForFile(src []byte, fileRelPath string, isMulti bool, hdr testHeader) (expectedError, bool, error) {
	return isPhase1To3ErrorForFileWithExtra(src, "", fileRelPath, isMulti, hdr, fmtExtraModuleErrors)
}

func isPhase1To3ErrorForFileWithExtra(src []byte, testRelPath, fileRelPath string, isMulti bool, hdr testHeader, extra map[string]expectedError) (expectedError, bool, error) {
	fileName := filepath.Base(filepath.FromSlash(fileRelPath))
	if fileRelPath == "" {
		fileName = ""
	}
	if hdr.kind == expectCompileError {
		first := expectedError{file: hdr.file, code: hdr.code, line: hdr.line, column: hdr.column}
		if len(hdr.errors) > 0 {
			first = hdr.errors[0]
		}
		matchesFile := true
		if isMulti {
			if fileName == "main.chi" {
				matchesFile = first.file == ""
			} else if first.file != fileName {
				matchesFile = false
			}
		}
		if matchesFile {
			return classifyPhase1To3Error(src, testRelPath, fileName, isMulti, first)
		}
	}
	if isMulti && len(extra) > 0 && fileRelPath != "" {
		if ent, ok := extra[versionRelPath(fileRelPath)]; ok {
			if fileName != "main.chi" {
				ent.file = fileName
			} else {
				ent.file = ""
			}
			return classifyPhase1To3Error(src, testRelPath, fileName, false, ent)
		}
	}
	if isMulti && len(src) > limitFileSize {
		// An imported file that exceeds 4 MiB on its own always fails `fmt`
		// with E9001 at its own byte limitFileSize (12.6, 13.3, 23.14).
		line, col := lineColAt(src, limitFileSize)
		f := fileName
		if fileName == "main.chi" {
			f = ""
		}
		return expectedError{file: f, code: "E9001", line: line, column: col}, true, nil
	}
	if isMulti {
		if off, ok := nthLexTokenOffset(src, limitTokens+1); ok {
			// An imported file that exceeds 1,000,000 tokens on its own fails `fmt`
			// with E9001 at its own 1,000,001st token (12.6, 13.3, 23.14).
			line, col := lineColAt(src, off)
			f := fileName
			if fileName == "main.chi" {
				f = ""
			}
			return expectedError{file: f, code: "E9001", line: line, column: col}, true, nil
		}
	}
	return expectedError{}, false, nil
}

// validateFmtExtraModuleErrors checks that every entry in table names a file of
// a test in allTests, is a valid phase 1-3 error on that file, and is not
// already named by the test header for that file.
func validateFmtExtraModuleErrors(table map[string]expectedError, allTests []string) error {
	if len(table) == 0 {
		return nil
	}
	type fileOwner struct {
		testRelPath string
		fileRelPath string
	}
	owners := make(map[string]fileOwner)
	for _, testPath := range allTests {
		files, err := testModuleFiles(testPath)
		if err != nil {
			return err
		}
		for _, f := range files {
			owners[versionRelPath(f)] = fileOwner{testRelPath: testPath, fileRelPath: f}
		}
	}
	for key, ent := range table {
		owner, ok := owners[key]
		if !ok {
			return fmt.Errorf("fmtExtraModuleErrors entry %q does not name any file of a test", key)
		}
		if !isMultiModuleTest(owner.testRelPath) {
			return fmt.Errorf("fmtExtraModuleErrors entry %q is for a single-file test", key)
		}
		if ent.code == "" || ent.line < 1 || ent.column < 1 {
			return fmt.Errorf("fmtExtraModuleErrors entry %q has invalid error %+v", key, ent)
		}
		mainRaw, err := os.ReadFile(filepath.FromSlash(owner.testRelPath))
		if err != nil {
			return err
		}
		hdr, issues := parseTestHeader(mainRaw)
		if len(issues) > 0 {
			return fmt.Errorf("%s:%d: %s", owner.testRelPath, issues[0].line, issues[0].msg)
		}
		fileName := filepath.Base(filepath.FromSlash(owner.fileRelPath))
		wantFile := fileName
		if fileName == "main.chi" {
			wantFile = ""
		}
		for _, er := range hdr.errors {
			if er.file == wantFile && er.code == ent.code && er.line == ent.line && er.column == ent.column {
				return fmt.Errorf("fmtExtraModuleErrors entry %q duplicates an error already named in the header of %s", key, owner.testRelPath)
			}
		}
		fileRaw, err := os.ReadFile(filepath.FromSlash(owner.fileRelPath))
		if err != nil {
			return err
		}
		if _, already, err := isPhase1To3ErrorForFileWithExtra(fileRaw, owner.testRelPath, owner.fileRelPath, isMultiModuleTest(owner.testRelPath), hdr, nil); err != nil {
			return err
		} else if already {
			return fmt.Errorf("fmtExtraModuleErrors entry %q: header of %s already names a phase 1-3 error for this file", key, owner.testRelPath)
		}
		ent.file = wantFile
		if _, ok, err := classifyPhase1To3Error(fileRaw, owner.testRelPath, fileName, false, ent); err != nil {
			return fmt.Errorf("fmtExtraModuleErrors entry %q: %w", key, err)
		} else if !ok {
			return fmt.Errorf("fmtExtraModuleErrors entry %q (%s at %d:%d) is not a phase 1-3 error for fmt", key, ent.code, ent.line, ent.column)
		}
	}
	return nil
}

// setupListedTest builds the compiler for the tests behind a special line of its
// list. It skips the test if the line is missing, unless CHIDOLI_ALL=1.
func setupListedTest(t *testing.T, entry string) (runner testRunner, listed bool) {
	t.Helper()

	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}

	listed = required[entry]
	runAll := os.Getenv("CHIDOLI_ALL") == "1"
	requireAll := os.Getenv("CHIDOLI_REQUIRE_ALL") == "1"
	if !listed && requireAll {
		if err := reportMissingConformance(listFile, implCompiler, []string{entry}, true, os.Stderr); err != nil {
			t.Fatal(err)
		}
	}
	if !listed && !runAll {
		t.Skipf("%s not listed in %s; set CHIDOLI_ALL=1 to run", entry, listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	return testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}, listed
}

// setupFmtVersions builds the compiler for formatter tests across all versions
// in suiteVersions. It skips if no version's 16/ section is listed and
// CHIDOLI_ALL=1 is not set.
func setupFmtVersions(t *testing.T) (runner testRunner, required map[string]bool, anyListed, runAll bool) {
	t.Helper()

	const (
		cmdDir   = "../compiler/cmd/chidoli"
		listFile = "../compiler/conformance.txt"
	)
	requireImplDir(t, "compiler", cmdDir)

	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err = loadCompilerConformanceList(listFile, allTests)
	if err != nil {
		t.Fatalf("%s: %v", listFile, err)
	}

	runAll = os.Getenv("CHIDOLI_ALL") == "1"
	requireAll := os.Getenv("CHIDOLI_REQUIRE_ALL") == "1"

	for _, v := range suiteVersions {
		if required[fmtSectionEntryFor(v)] {
			anyListed = true
		}
	}
	missing, err := findMissingFmtVersions(allTests, required, discoverFmtPairs)
	if err != nil {
		t.Fatal(err)
	}
	if err := reportMissingConformance(listFile, implCompiler, missing, requireAll, os.Stderr); err != nil {
		t.Fatal(err)
	}
	if !anyListed && !runAll {
		t.Skipf("no <version>/16/ section listed in %s; set CHIDOLI_ALL=1 to run", listFile)
	}

	bin := buildImpl(t, cmdDir, "chidoli")
	return testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}, required, anyListed, runAll
}

func failListed(t *testing.T, listed bool, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if !listed {
		t.Skip(err.Error())
	}
	t.Fatal(err.Error())
}

// firstDiffLine returns the 1-based line number in in of the first byte that
// differs from out, or the last line of in if in is only too short (16.4).
func firstDiffLine(in, out []byte) int {
	n := len(in)
	if len(out) < n {
		n = len(out)
	}
	for i := 0; i < n; i++ {
		if in[i] != out[i] {
			return bytes.Count(in[:i], []byte{'\n'}) + 1
		}
	}
	if len(in) > len(out) {
		return bytes.Count(in[:n], []byte{'\n'}) + 1
	}
	if len(in) == 0 {
		return 1
	}
	if in[len(in)-1] == '\n' {
		return bytes.Count(in[:len(in)-1], []byte{'\n'}) + 1
	}
	return bytes.Count(in, []byte{'\n'}) + 1
}

func checkSingleLayoutLine(res execResult, wantPrefix string) error {
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if strings.Count(res.stderr, "\n") != 1 || !strings.HasSuffix(res.stderr, "\n") {
		return errors.New(formatFailure("expected exactly one stderr line", res, nil))
	}
	line := strings.TrimSuffix(strings.TrimSuffix(res.stderr, "\n"), "\r")
	if !strings.HasPrefix(line, wantPrefix) {
		return errors.New(formatFailure(fmt.Sprintf("stderr does not start with %q", wantPrefix), res, nil))
	}
	if rest := strings.TrimPrefix(line, wantPrefix); !strings.HasPrefix(rest, " ") || strings.TrimSpace(rest[1:]) == "" {
		return errors.New(formatFailure("stderr has no space and message after layout line (16.4)", res, nil))
	}
	return nil
}

func checkCleanSuccess(r testRunner, res execResult, phase string) error {
	if err := r.checkExecOK(res, 0, phase, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if res.stderr != "" {
		return errors.New(formatFailure("expected empty stderr", res, nil))
	}
	return nil
}

func checkDirFiles(dir string, want ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	wantCopy := append([]string(nil), want...)
	sort.Strings(wantCopy)
	if len(got) != len(wantCopy) {
		return fmt.Errorf("dir %s entries = %v, want %v", dir, got, wantCopy)
	}
	for i := range got {
		if got[i] != wantCopy[i] {
			return fmt.Errorf("dir %s entries = %v, want %v", dir, got, wantCopy)
		}
	}
	return nil
}

func discoverFmtPairs(sectionEntry string) ([]string, error) {
	entries, err := os.ReadDir(sectionEntry)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".in") {
			names = append(names, strings.TrimSuffix(e.Name(), ".in"))
		}
	}
	sort.Strings(names)
	return names, nil
}

// findMissingFmtVersions returns the missing formatter pair paths across the
// versions checked for the compiler: the current version and also the newest
// version in suiteVersions that has a listed test in required.
func findMissingFmtVersions(allTests []string, required map[string]bool, pairsFor func(string) ([]string, error)) ([]string, error) {
	checked := compilerCheckedVersions(allTests, required)
	var missing []string
	for _, v := range suiteVersions {
		entry := fmtSectionEntryFor(v)
		if required[entry] || !checked[v] {
			continue
		}
		pairs, err := pairsFor(entry)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("discovering fmt pairs in %s: %w", entry, err)
		}
		missing = append(missing, findMissingFmtPairs(entry, pairs, false)...)
	}
	return missing, nil
}

// findMissingFmtPairs returns every formatter pair path when the formatter
// section is not listed in compiler/conformance.txt.
func findMissingFmtPairs(sectionEntry string, pairs []string, listed bool) []string {
	if listed || len(pairs) == 0 {
		return nil
	}
	missing := make([]string, len(pairs))
	for i, name := range pairs {
		missing[i] = sectionEntry + name
	}
	sort.Strings(missing)
	return missing
}

// TestFmtPairsStructure always runs to verify tests/<version>/16/ contains only
// matching <name>.in / <name>.out pairs following rule 15.1 naming.
func TestFmtPairsStructure(t *testing.T) {
	t.Parallel()

	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			entries, err := os.ReadDir(sectionEntry)
			if errors.Is(err, os.ErrNotExist) {
				t.Skipf("no pairs in %s yet", sectionEntry)
			}
			if err != nil {
				t.Fatalf("reading %s: %v", sectionEntry, err)
			}
			hasIn := make(map[string]bool)
			hasOut := make(map[string]bool)
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() {
					t.Errorf("%s%s: unexpected subdirectory", sectionEntry, name)
					continue
				}
				switch {
				case strings.HasSuffix(name, ".in"):
					stem := strings.TrimSuffix(name, ".in")
					if !fmtPairNameRe.MatchString(stem) {
						t.Errorf("%s%s: name must be lower case words joined by '_'", sectionEntry, name)
					}
					hasIn[stem] = true
				case strings.HasSuffix(name, ".out"):
					stem := strings.TrimSuffix(name, ".out")
					if !fmtPairNameRe.MatchString(stem) {
						t.Errorf("%s%s: name must be lower case words joined by '_'", sectionEntry, name)
					}
					hasOut[stem] = true
				default:
					t.Errorf("%s%s: unexpected file (only .in and .out allowed)", sectionEntry, name)
				}
			}
			if len(hasIn) == 0 {
				t.Fatalf("no .in files found in %s", sectionEntry)
			}
			for stem := range hasIn {
				if !hasOut[stem] {
					t.Errorf("%s%s.in: missing matching .out file", sectionEntry, stem)
				}
			}
			for stem := range hasOut {
				if !hasIn[stem] {
					t.Errorf("%s%s.out: missing matching .in file", sectionEntry, stem)
				}
			}
		})
	}
}

func TestFirstDiffLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in, out string
		want    int
	}{
		{"a\nb\nc\n", "a\nx\nc\n", 2},
		{" \n \n", "", 1},
		{"a\n\n\n", "a\n", 2},
		{"a\nb", "a\nb\n", 2},
		{"a\nb\n", "a\nb\nc\n", 2},
	} {
		if got := firstDiffLine([]byte(tc.in), []byte(tc.out)); got != tc.want {
			t.Errorf("firstDiffLine(%q, %q) = %d, want %d", tc.in, tc.out, got, tc.want)
		}
	}
}

func TestParseConformanceListFmtSection(t *testing.T) {
	t.Parallel()
	var all []string
	for _, v := range suiteVersions {
		all = append(all, v+"/02/a.chi")
	}

	// Every version of suiteVersions has its line.
	for _, v := range suiteVersions {
		entry := fmtSectionEntryFor(v)
		got, err := parseConformanceListMode(entry+"\n", all, true)
		if err != nil || !got[entry] {
			t.Fatalf("compiler list with %s: got (%v, %v), want %s listed", entry, got, err, entry)
		}
		if _, err := parseConformanceList(entry+"\n", all); err == nil {
			t.Fatalf("expected non-compiler list with %s to fail", entry)
		}
	}
}

func TestFmtPairs(t *testing.T) {
	runner, required, _, runAll := setupFmtVersions(t)

	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		listed := required[sectionEntry]
		if !listed && !runAll {
			continue
		}
		pairs, err := discoverFmtPairs(sectionEntry)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("discovering fmt pairs in %s: %v", sectionEntry, err)
		}

		for _, name := range pairs {
			name := name
			t.Run(sectionEntry+name, func(t *testing.T) {
				t.Parallel()
				inBytes, err := os.ReadFile(filepath.Join(sectionEntry, name+".in"))
				if err != nil {
					t.Fatalf("reading .in: %v", err)
				}
				outBytes, err := os.ReadFile(filepath.Join(sectionEntry, name+".out"))
				if err != nil {
					t.Fatalf("reading .out: %v", err)
				}

				dir := t.TempDir()
				chiName := name + ".chi"
				chiPath := filepath.Join(dir, chiName)
				if err := os.WriteFile(chiPath, inBytes, 0o644); err != nil {
					t.Fatalf("writing %s: %v", chiPath, err)
				}

				if !bytes.Equal(inBytes, outBytes) {
					checkRes := runner.execCmd(dir, runner.bin, "fmt", "--check", chiName)
					failListed(t, listed, runner.checkExecOK(checkRes, 1, "fmt --check", nil))
					wantPrefix := fmt.Sprintf("layout %s:%d:", chiName, firstDiffLine(inBytes, outBytes))
					failListed(t, listed, checkSingleLayoutLine(checkRes, wantPrefix))
					got, err := os.ReadFile(chiPath)
					if err != nil || !bytes.Equal(got, inBytes) {
						t.Fatalf("fmt --check modified %s (err=%v)", chiName, err)
					}
				}

				fmtRes := runner.execCmd(dir, runner.bin, "fmt", chiName)
				failListed(t, listed, checkCleanSuccess(runner, fmtRes, "fmt"))
				got, err := os.ReadFile(chiPath)
				if err != nil {
					t.Fatalf("reading formatted %s: %v", chiName, err)
				}
				if !bytes.Equal(got, outBytes) {
					failListed(t, listed, fmt.Errorf("%s: formatted bytes differ from %s.out\ngot:\n%q\nwant:\n%q", chiName, name, got, outBytes))
				}

				fmtAgain := runner.execCmd(dir, runner.bin, "fmt", chiName)
				failListed(t, listed, checkCleanSuccess(runner, fmtAgain, "fmt (idempotent)"))
				gotAgain, err := os.ReadFile(chiPath)
				if err != nil {
					t.Fatalf("reading re-formatted %s: %v", chiName, err)
				}
				if !bytes.Equal(gotAgain, outBytes) {
					failListed(t, listed, fmt.Errorf("%s: second fmt changed bytes", chiName))
				}

				checkOut := runner.execCmd(dir, runner.bin, "fmt", "--check", chiName)
				failListed(t, listed, checkCleanSuccess(runner, checkOut, "fmt --check (.out)"))
				if got, err := os.ReadFile(chiPath); err != nil || !bytes.Equal(got, gotAgain) {
					t.Fatalf("fmt --check modified the formatted %s (err=%v)", chiName, err)
				}
			})
		}
	}
}

// superseded reports whether relPath is a test of an older version that
// required does not name, and that a later rule changed: the current version
// has it with another expected result. An implementation of the current version
// cannot pass it. While the list names it, it still runs.
func superseded(root, relPath string, hdr testHeader, required map[string]bool) (bool, error) {
	if required[relPath] || versionOf(relPath) == currentVersion() {
		return false, nil
	}
	newer := filepath.Join(root, currentVersion(), filepath.FromSlash(versionRelativePath(relPath)))
	raw, err := os.ReadFile(newer)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now, issues := parseTestHeader(raw)
	if len(issues) > 0 {
		return false, fmt.Errorf("%s:%d: %s", newer, issues[0].line, issues[0].msg)
	}
	return hdr.kind != now.kind || hdr.file != now.file || hdr.code != now.code ||
		hdr.line != now.line || hdr.column != now.column || !slices.Equal(hdr.errors, now.errors), nil
}

// It changes suiteVersions, so it is not parallel.
func TestSuperseded(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()
	const (
		rule     = "// rule: 3.1\n"
		rejected = rule + "// expect: compile-error E2001 line 7 column 15\n"
		stop     = rule + "// expect: stop R0201 line 7 column 15\n"
	)
	older := prev + "/03/x.chi"
	for _, tc := range []struct {
		name, relPath, old, newer string
		listed, want              bool
	}{
		{"another code and place", older, rejected, rule + "// expect: compile-error E4032 line 7 column 9\n", false, true},
		{"the same, still listed", older, rejected, rule + "// expect: compile-error E4032 line 7 column 9\n", true, false},
		{"one more error", older, rejected, rejected + "// expect: compile-error E3001 line 8 column 1\n", false, true},
		{"accepted now", older, rejected, rule + "// expect: run\n", false, true},
		{"stop with another code", older, stop, rule + "// expect: stop R0202 line 7 column 15\n", false, true},
		{"stop on another line", older, stop, rule + "// expect: stop R0201 line 8 column 15\n", false, true},
		{"stop in another column", older, stop, rule + "// expect: stop R0201 line 7 column 16\n", false, true},
		{"the same stop", older, stop, stop, false, false},
		{"only the rules differ", older, rejected, "// rule: 3.2\n// expect: compile-error E2001 line 7 column 15\n", false, false},
		{"not in the current version", older, rejected, "", false, false},
		{"a test of the current version", cur + "/03/x.chi", rejected, stop, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.newer != "" {
				dir := filepath.Join(root, cur, "03")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "x.chi"), []byte(tc.newer), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			hdr, issues := parseTestHeader([]byte(tc.old))
			if len(issues) > 0 {
				t.Fatal(issues[0].msg)
			}
			got, err := superseded(root, tc.relPath, hdr, map[string]bool{tc.relPath: tc.listed})
			if err != nil || got != tc.want {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func fmtVersionMatters(relPath string, raw []byte, hdr testHeader, files []string, extra map[string]expectedError) (bool, error) {
	if hdr.kind != expectCompileError {
		return false, nil
	}
	for _, fileRelPath := range files {
		if ent, ok := extra[versionRelativePath(fileRelPath)]; ok && ent != (expectedError{}) {
			return true, nil
		}
	}
	return helpClassificationDiffers(relPath, currentVersionTwin(relPath), raw, hdr)
}

// It changes suiteVersions and helpDueEntries, so it is not parallel.
func TestFmtVersionMatters(t *testing.T) {
	saved := suiteVersions
	prev, cur := "v0.8.0", "v0.9.0"
	suiteVersions = []string{prev, cur}
	defer func() { suiteVersions = saved }()

	parse := func(t *testing.T, src string) ([]byte, testHeader) {
		t.Helper()
		raw := []byte(src)
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("parseTestHeader: %v", issues)
		}
		return raw, hdr
	}

	runRaw, runHdr := parse(t, "// rule: 2.1\n// expect: run\nfn main() {}\n")
	e4020SameRaw, e4020SameHdr := parse(t, "// rule: 4.1\n// expect: compile-error E4020 line 3 column 1\ntype T = i32\n")

	diffHelpRel := prev + "/04/fake_diff_help.chi"
	helpDueEntries[diffHelpRel] = true
	defer delete(helpDueEntries, diffHelpRel)

	cases := []struct {
		name    string
		relPath string
		raw     []byte
		hdr     testHeader
		files   []string
		extra   map[string]expectedError
		want    bool
	}{
		{
			name:    "run_left_out",
			relPath: prev + "/02/fake.chi",
			raw:     runRaw,
			hdr:     runHdr,
			files:   []string{prev + "/02/fake.chi"},
			want:    false,
		},
		{
			name:    "compile_error_different_help_kept",
			relPath: diffHelpRel,
			raw:     e4020SameRaw,
			hdr:     e4020SameHdr,
			files:   []string{diffHelpRel},
			want:    true,
		},
		{
			name:    "compile_error_same_help_left_out",
			relPath: prev + "/04/fake_e4020.chi",
			raw:     e4020SameRaw,
			hdr:     e4020SameHdr,
			files:   []string{prev + "/04/fake_e4020.chi"},
			want:    false,
		},
		{
			name:    "extra_module_error_kept",
			relPath: prev + "/23/mod/main.chi",
			raw:     e4020SameRaw,
			hdr:     e4020SameHdr,
			files:   []string{prev + "/23/mod/main.chi", prev + "/23/mod/b.chi"},
			extra:   map[string]expectedError{"23/mod/b.chi": {code: "E1001", line: 1, column: 1}},
			want:    true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := fmtVersionMatters(tc.relPath, tc.raw, tc.hdr, tc.files, tc.extra)
			if err != nil {
				t.Fatalf("fmtVersionMatters: %v", err)
			}
			if got != tc.want {
				t.Fatalf("fmtVersionMatters(%q) = %v, want %v", tc.relPath, got, tc.want)
			}
		})
	}
}

func TestFmtConformanceCorpus(t *testing.T) {
	runner, required, _, runAll := setupFmtVersions(t)

	curFmtSection := fmtSectionEntryFor(currentVersion())
	skipped := 0
	for _, version := range suiteVersions {
		sectionEntry := fmtSectionEntryFor(version)
		listed := required[sectionEntry]
		if !listed && !runAll {
			continue
		}

		allVersionTests, err := discoverTests(version)
		if err != nil {
			t.Fatalf("discovering %s tests: %v", version, err)
		}
		testSet := make(map[string]bool, len(allVersionTests))
		for _, p := range allVersionTests {
			files, err := testModuleFiles(p)
			if err != nil {
				t.Fatalf("listing module files of %s: %v", p, err)
			}
			for _, f := range files {
				testSet[versionRelativePath(f)] = true
			}
		}

		nonCanonical := make(map[string]int, len(nonCanonicalConformanceTests))
		prev := ""
		for _, entry := range nonCanonicalConformanceTests {
			if entry.path <= prev {
				t.Fatalf("nonCanonicalConformanceTests not strictly sorted at %q", entry.path)
			}
			prev = entry.path
			if !testSet[entry.path] {
				if !nonCanonicalEntryExists(entry.path) {
					t.Fatalf("nonCanonicalConformanceTests entry %q does not exist in any version", entry.path)
				}
				continue
			}
			nonCanonical[entry.path] = entry.line
		}

		for _, relPath := range allVersionTests {
			relPath := relPath
			raw, err := os.ReadFile(relPath)
			if err != nil {
				t.Fatalf("reading %s: %v", relPath, err)
			}
			hdr, issues := parseTestHeader(raw)
			if len(issues) > 0 {
				t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
			}
			old, err := superseded(".", relPath, hdr, required)
			if err != nil {
				t.Fatal(err)
			}
			if old {
				t.Run(relPath, func(t *testing.T) { t.Skipf("%s changed what this program gives", currentVersion()) })
				continue
			}
			files, err := testModuleFiles(relPath)
			if err != nil {
				t.Fatalf("listing module files of %s: %v", relPath, err)
			}
			covered, err := coveredByCurrentVersion(".", relPath, func(string) bool {
				return twinRuns(required, sectionEntry, curFmtSection, runAll)
			})
			if err != nil {
				t.Fatalf("checking twin of %s: %v", relPath, err)
			}
			if covered {
				keep, err := fmtVersionMatters(relPath, raw, hdr, files, fmtExtraModuleErrors)
				if err != nil {
					t.Fatalf("checking version dependence of %s: %v", relPath, err)
				}
				if !keep {
					skipped++
					continue
				}
			}

			for _, fileRelPath := range files {
				fileRelPath := fileRelPath
				fileRaw := raw
				if fileRelPath != relPath {
					fileRaw, err = os.ReadFile(fileRelPath)
					if err != nil {
						t.Fatalf("reading %s: %v", fileRelPath, err)
					}
				}
				t.Run(fileRelPath, func(t *testing.T) {
					t.Parallel()
					failListed(t, listed, runFmtCorpusFile(runner, t.TempDir(), relPath, fileRelPath, fileRaw, hdr, nonCanonical[versionRelativePath(fileRelPath)]))
				})
			}
		}
	}
	t.Logf("left out %d programs identical to a run twin in %s", skipped, currentVersion())
}

func TestFmtExtraModuleErrorsValid(t *testing.T) {
	t.Parallel()
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	if err := validateFmtExtraModuleErrors(fmtExtraModuleErrors, allTests); err != nil {
		t.Fatal(err)
	}
}

// runFmtCorpusFile runs `chidoli fmt` / `chidoli fmt --check` on one file of a
// conformance test by itself (15.5, 15.7, 23.14), without copying any other
// module into the working directory.
func runFmtCorpusFile(runner testRunner, workDir, testRelPath, fileRelPath string, fileRaw []byte, hdr testHeader, nonCanonicalLine int) error {
	return runFmtCorpusFileWithExtra(runner, workDir, testRelPath, fileRelPath, fileRaw, hdr, nonCanonicalLine, fmtExtraModuleErrors)
}

func runFmtCorpusFileWithExtra(runner testRunner, workDir, testRelPath, fileRelPath string, fileRaw []byte, hdr testHeader, nonCanonicalLine int, extra map[string]expectedError) error {
	return runFmtCorpusFileWithExtraAndHelp(runner, workDir, testRelPath, fileRelPath, fileRaw, hdr, nonCanonicalLine, extra, helpDueEntries, helpNotDueEntries)
}

func runFmtCorpusFileWithExtraAndHelp(runner testRunner, workDir, testRelPath, fileRelPath string, fileRaw []byte, hdr testHeader, nonCanonicalLine int, extra map[string]expectedError, due, notDue map[string]bool) error {
	baseName := filepath.Base(fileRelPath)
	isMulti := isMultiModuleTest(testRelPath)
	wantErr, phase1To3, err := isPhase1To3ErrorForFileWithExtra(fileRaw, testRelPath, fileRelPath, isMulti, hdr, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", fileRelPath, err)
	}
	fromExtra := false
	if !phase1To3 && len(extra) > 0 {
		wantErr, phase1To3, err = isPhase1To3ErrorForFileWithExtra(fileRaw, testRelPath, fileRelPath, isMulti, hdr, extra)
		if err != nil {
			return fmt.Errorf("%s: %w", fileRelPath, err)
		}
		fromExtra = phase1To3
	}
	if phase1To3 {
		fileHdr := testHeader{
			kind:   expectCompileError,
			file:   wantErr.file,
			code:   wantErr.code,
			line:   wantErr.line,
			column: wantErr.column,
			errors: []expectedError{wantErr},
		}
		exactHelpKey := fromExtra || len(hdr.errors) > 1
		for idx, args := range [][]string{{"fmt", baseName}, {"fmt", "--check", baseName}} {
			dir := filepath.Join(workDir, fmt.Sprintf("run_%d", idx))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			p := filepath.Join(dir, baseName)
			if err := os.WriteFile(p, fileRaw, 0o644); err != nil {
				return fmt.Errorf("writing %s: %w", p, err)
			}
			res := runner.execCmd(dir, runner.bin, args...)
			checkErr := checkFmtCompileErrorWithHelp(runner, res, strings.Join(args, " "), baseName, testRelPath, fileHdr, exactHelpKey, due, notDue)
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, fileRaw) {
				if checkErr != nil {
					return fmt.Errorf("%v; %s modified %s (err=%v)", checkErr, strings.Join(args, " "), baseName, err)
				}
				return fmt.Errorf("%s modified %s (err=%v)", strings.Join(args, " "), baseName, err)
			}
			if checkErr != nil {
				return checkErr
			}
		}
		return nil
	}

	p := filepath.Join(workDir, baseName)
	if err := os.WriteFile(p, fileRaw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", p, err)
	}
	res := runner.execCmd(workDir, runner.bin, "fmt", "--check", baseName)
	var checkErr error
	if nonCanonicalLine > 0 {
		if err := runner.checkExecOK(res, 1, "fmt --check", nil); err != nil {
			checkErr = err
		} else {
			checkErr = checkSingleLayoutLine(res, fmt.Sprintf("layout %s:%d:", baseName, nonCanonicalLine))
		}
	} else {
		checkErr = checkCleanSuccess(runner, res, "fmt --check")
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, fileRaw) {
		if checkErr != nil {
			return fmt.Errorf("%v; fmt --check modified %s (err=%v)", checkErr, baseName, err)
		}
		return fmt.Errorf("fmt --check modified %s (err=%v)", baseName, err)
	}
	return checkErr
}

func TestFmtCLI(t *testing.T) {
	runner, _, listed, _ := setupFmtVersions(t)

	const (
		canonicalSrc    = "fn main() {\n    print(1)\n}\n"
		nonCanonicalSrc = "fn main() {\n  print(1)\n}\n"
	)

	t.Run("canonical_preserves_mtime", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, canonicalSrc)
		oldTime := time.Now().Add(-30 * time.Second).Truncate(time.Second)
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
		for _, args := range [][]string{{"fmt", "--check", "a.chi"}, {"fmt", "a.chi"}} {
			phase := strings.Join(args, " ")
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, checkCleanSuccess(runner, res, phase))
			info, err := os.Stat(p)
			if err != nil {
				t.Fatalf("Stat: %v", err)
			}
			if !info.ModTime().Equal(oldTime) {
				failListed(t, listed, fmt.Errorf("%s: ModTime = %v, want %v (canonical file was rewritten)", phase, info.ModTime(), oldTime))
			}
			got, err := os.ReadFile(p)
			if err != nil || string(got) != canonicalSrc {
				t.Fatalf("%s changed a.chi (err=%v)", phase, err)
			}
			failListed(t, listed, checkDirFiles(dir, "a.chi"))
		}
	})

	t.Run("canonical_readonly_file_and_dir", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		roDir := filepath.Join(dir, "ro")
		if err := os.Mkdir(roDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		p := filepath.Join(roDir, "a.chi")
		writeCLIFile(t, p, canonicalSrc)
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatalf("Chmod file: %v", err)
		}
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("Chmod dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", filepath.Join("ro", "a.chi"))
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		failListed(t, listed, checkDirFiles(roDir, "a.chi"))
	})

	t.Run("preserves_mode_0640", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(p, 0o640); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		gotSrc, err := os.ReadFile(p)
		if err != nil || string(gotSrc) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("a.chi = %q (err=%v), want %q", gotSrc, err, canonicalSrc))
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if got := info.Mode().Perm(); got != fs.FileMode(0o640) {
			failListed(t, listed, fmt.Errorf("mode = %04o, want 0640", got))
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("preserves_group_and_mode", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(p, 0o640); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		before, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat before: %v", err)
		}
		beforeStat, ok := before.Sys().(*syscall.Stat_t)
		if !ok {
			t.Skip("skipping group test: file stat does not expose unix gid")
		}
		// Without rights of an administrator a file can only move to a group of
		// this process, and in a container perhaps to none.
		groups, err := os.Getgroups()
		if err != nil {
			t.Logf("cannot list the groups of this process: %v", err)
		}
		if os.Geteuid() == 0 {
			groups = append(groups, int(beforeStat.Gid)+1)
		}
		altGid := -1
		for _, g := range groups {
			if uint32(g) != beforeStat.Gid && os.Chown(p, -1, g) == nil {
				altGid = g
				break
			}
		}
		if altGid < 0 {
			t.Logf("this process can give the file no other group; checking only its mode and its own group")
			altGid = int(beforeStat.Gid)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		gotSrc, err := os.ReadFile(p)
		if err != nil || string(gotSrc) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("a.chi = %q (err=%v), want %q", gotSrc, err, canonicalSrc))
		}
		after, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat after: %v", err)
		}
		if got := after.Mode().Perm(); got != fs.FileMode(0o640) {
			failListed(t, listed, fmt.Errorf("mode = %04o, want 0640", got))
		}
		afterStat, ok := after.Sys().(*syscall.Stat_t)
		if !ok {
			t.Skip("skipping group check: file stat does not expose unix gid")
		}
		if afterStat.Gid != uint32(altGid) {
			failListed(t, listed, fmt.Errorf("gid = %d, want %d", afterStat.Gid, altGid))
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("symlink_updates_target_and_keeps_link", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		target := filepath.Join(dir, "target.chi")
		link := filepath.Join(dir, "link.chi")
		writeCLIFile(t, target, nonCanonicalSrc)
		if err := os.Symlink("target.chi", link); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "link.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		linfo, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("Lstat: %v", err)
		}
		if linfo.Mode()&os.ModeSymlink == 0 {
			failListed(t, listed, errors.New("link.chi is no longer a symbolic link"))
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("target.chi = %q (err=%v), want %q", got, err, canonicalSrc))
		}
		failListed(t, listed, checkDirFiles(dir, "link.chi", "target.chi"))
	})

	t.Run("hardlink_other_keeps_old_contents", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a := filepath.Join(dir, "a.chi")
		b := filepath.Join(dir, "b.chi")
		writeCLIFile(t, a, nonCanonicalSrc)
		if err := os.Link(a, b); err != nil {
			t.Fatalf("Link: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		gotA, err := os.ReadFile(a)
		if err != nil || string(gotA) != canonicalSrc {
			failListed(t, listed, fmt.Errorf("a.chi = %q (err=%v), want %q", gotA, err, canonicalSrc))
		}
		gotB, err := os.ReadFile(b)
		if err != nil || string(gotB) != nonCanonicalSrc {
			failListed(t, listed, fmt.Errorf("b.chi = %q (err=%v), want %q", gotB, err, nonCanonicalSrc))
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi", "b.chi"))
	})

	t.Run("readonly_file_needs_change", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		p := filepath.Join(dir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
		res := runner.execCmd(dir, runner.bin, "fmt", "a.chi")
		failListed(t, listed, runner.checkExecOK(res, 2, "fmt", nil))
		failListed(t, listed, checkUsageStderr(res))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != nonCanonicalSrc {
			t.Fatalf("a.chi changed or removed (err=%v)", err)
		}
		failListed(t, listed, checkDirFiles(dir, "a.chi"))
	})

	t.Run("readonly_dir_needs_change", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test as root")
		}
		dir := t.TempDir()
		roDir := filepath.Join(dir, "ro")
		if err := os.Mkdir(roDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		p := filepath.Join(roDir, "a.chi")
		writeCLIFile(t, p, nonCanonicalSrc)
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatalf("Chmod dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "fmt", filepath.Join("ro", "a.chi"))
		failListed(t, listed, runner.checkExecOK(res, 2, "fmt", nil))
		failListed(t, listed, checkUsageStderr(res))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != nonCanonicalSrc {
			t.Fatalf("a.chi changed or removed (err=%v)", err)
		}
		failListed(t, listed, checkDirFiles(roDir, "a.chi"))
	})

	t.Run("options_both_orders", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{{"fmt", "--check", "a.chi"}, {"fmt", "a.chi", "--check"}} {
			dir := t.TempDir()
			p := filepath.Join(dir, "a.chi")
			writeCLIFile(t, p, nonCanonicalSrc)
			phase := strings.Join(args, " ")
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, runner.checkExecOK(res, 1, phase, nil))
			failListed(t, listed, checkSingleLayoutLine(res, "layout a.chi:2:"))
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, []byte(nonCanonicalSrc)) {
				failListed(t, listed, fmt.Errorf("%s modified a.chi (err=%v)", phase, err))
			}
			failListed(t, listed, checkDirFiles(dir, "a.chi"))
		}
	})

	usageCases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
	}{
		{"no_file", nil, []string{"fmt"}},
		{"only_check", nil, []string{"fmt", "--check"}},
		{"two_files", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
			writeCLIFile(t, filepath.Join(dir, "b.chi"), canonicalSrc)
		}, []string{"fmt", "a.chi", "b.chi"}},
		{"check_twice", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
		}, []string{"fmt", "--check", "--check", "a.chi"}},
		{"unknown_option_o", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), canonicalSrc)
		}, []string{"fmt", "-o", "x", "a.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.txt"), canonicalSrc)
		}, []string{"fmt", "a.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, ".chi"), canonicalSrc)
		}, []string{"fmt", ".chi"}},
		{"missing_file", nil, []string{"fmt", "missing.chi"}},
		{"missing_file_check", nil, []string{"fmt", "--check", "missing.chi"}},
	}
	for _, tc := range usageCases {
		tc := tc
		t.Run("usage_error/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			failListed(t, listed, runner.checkExecOK(res, 2, strings.Join(tc.args, " "), nil))
			failListed(t, listed, checkUsageStderr(res))
		})
	}

	t.Run("rule_16_3/comment_limit_exceeded", func(t *testing.T) {
		t.Parallel()
		const commentLines = 1_048_570
		var buf bytes.Buffer
		buf.Grow(commentLines*4 + len("fn main() {}\n"))
		for i := 0; i < commentLines; i++ {
			buf.WriteString("//x\n")
		}
		buf.WriteString("fn main() {}\n")
		src := buf.Bytes()

		for _, args := range [][]string{{"fmt", "big.chi"}, {"fmt", "--check", "big.chi"}} {
			dir := t.TempDir()
			p := filepath.Join(dir, "big.chi")
			if err := os.WriteFile(p, src, 0o644); err != nil {
				t.Fatalf("writing big.chi: %v", err)
			}
			res := runner.execCmd(dir, runner.bin, args...)
			failListed(t, listed, checkCommentLimitResult(runner, res, strings.Join(args, " ")))
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("%s modified big.chi (err=%v)", strings.Join(args, " "), err)
			}
			failListed(t, listed, checkDirFiles(dir, "big.chi"))
		}
	})

	t.Run("rule_16_3/comment_limit_one_line_accepted", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "small.chi")
		writeCLIFile(t, p, "//x\nfn main() {}\n")
		res := runner.execCmd(dir, runner.bin, "fmt", "small.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "fmt"))
		got, err := os.ReadFile(p)
		if err != nil || string(got) != "// x\nfn main() {}\n" {
			failListed(t, listed, fmt.Errorf("small.chi = %q (err=%v), want %q", got, err, "// x\nfn main() {}\n"))
		}
		checkRes := runner.execCmd(dir, runner.bin, "fmt", "--check", "small.chi")
		failListed(t, listed, checkCleanSuccess(runner, checkRes, "fmt --check"))
	})
}

func checkFmtCompileError(r testRunner, res execResult, command, baseName, relPath string, hdr testHeader) error {
	return checkFmtCompileErrorWithHelp(r, res, command, baseName, relPath, hdr, false, helpDueEntries, helpNotDueEntries)
}

func checkFmtCompileErrorWithHelp(r testRunner, res execResult, command, baseName, relPath string, hdr testHeader, exactHelpKey bool, due, notDue map[string]bool) error {
	if err := r.checkExecOK(res, 1, command, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if err := checkCompileErrorDiagnosticsWithHelp(res.stderr, baseName, relPath, hdr, exactHelpKey, due, notDue); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// checkCommentLimitResult checks what fmt and fmt --check give for the file over the
// limit of 16.3 in TestFmtCLI: exit code 1 and exactly the E9001 diagnostic at 1:1,
// with its message (13.1) and at most a help line.
func checkCommentLimitResult(r testRunner, res execResult, command string) error {
	if err := r.checkExecOK(res, 1, command, nil); err != nil {
		return err
	}
	if res.stdout != "" {
		return errors.New(formatFailure("expected empty stdout", res, nil))
	}
	if err := checkCompileErrorDiagnostic(res.stderr, "error[E9001] big.chi:1:1:", false); err != nil {
		return errors.New(formatFailure(err.Error(), res, nil))
	}
	return nil
}

// TestCheckFmtCompileError sees the faults of checkFmtCompileError.
func TestCheckFmtCompileError(t *testing.T) {
	t.Parallel()
	var r testRunner
	hdr := testHeader{kind: expectCompileError, errors: []expectedError{{code: "E1005", line: 2, column: 5}}}
	diag := "error[E1005] a.chi:2:5: unexpected semicolon\nhelp: Remove `;`.\n"
	for _, tc := range []struct {
		name    string
		res     execResult
		wantErr string
	}{
		{"ok", execResult{exitCode: 1, stderr: diag}, ""},
		{"stdout", execResult{exitCode: 1, stdout: "noise\n", stderr: diag}, "expected empty stdout"},
		{"exit", execResult{exitCode: 0, stderr: diag}, "exited with 0, want 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkFmtCompileError(r, tc.res, "fmt a.chi", "a.chi", "", hdr), tc.wantErr)
		})
	}
}

// TestCheckCommentLimitResult sees the faults of checkCommentLimitResult.
func TestCheckCommentLimitResult(t *testing.T) {
	t.Parallel()
	var r testRunner
	for _, tc := range []struct {
		name    string
		res     execResult
		wantErr string
	}{
		{"ok", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: too many lines\n"}, ""},
		{"ok_help", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: too many lines\nhelp: split the file\n"}, ""},
		{"stdout", execResult{exitCode: 1, stdout: "noise\n", stderr: "error[E9001] big.chi:1:1: too many lines\n"}, "expected empty stdout"},
		{"no_message", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1:\n"}, "no space and message"},
		{"blank_message", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1:  \n"}, "no space and message"},
		{"exit", execResult{exitCode: 0}, "exited with 0, want 1"},
		{"anchor", execResult{exitCode: 1, stderr: "error[E9001] big.chi:2:1: too many lines\n"}, "does not start with"},
		{"second_error", execResult{exitCode: 1, stderr: "error[E9001] big.chi:1:1: x\nerror[E9001] big.chi:1:1: x\n"}, "wrote 2 lines"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErrSubstr(t, checkCommentLimitResult(r, tc.res, "fmt --check"), tc.wantErr)
		})
	}
}

func TestIsPhase5E5008(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"assign_len", "fn main() {\n    a.len = 3\n}\n", 2, 5, true, ""},
		{"assign_len_compound", "fn main() {\n    a.len += 1\n}\n", 2, 5, true, ""},
		{"assign_len_shift_compound", "fn main() {\n    a.len <<= 1\n}\n", 2, 5, true, ""},
		{"assign_rows_len", "fn main() {\n    bodies.rows.len = 3\n}\n", 2, 5, true, ""},
		{"assign_fields_indices_len", "fn main() {\n    g.items[i + 1].rows[0].len = 2\n}\n", 2, 5, true, ""},
		{"assign_len_then_index", "fn main() {\n    a.len[0] = true\n}\n", 2, 5, true, ""},
		{"assign_len_then_field", "fn main() {\n    a.len.x = 1\n}\n", 2, 5, true, ""},
		{"assign_index_len_and_outer_len", "fn main() {\n    a[b.len].len = 1\n}\n", 2, 5, true, ""},
		{"mut_arg_len", "fn main() {\n    f(mut a.len)\n}\n", 2, 11, true, ""},
		{"mut_arg_rows_len", "fn main() {\n    take(mut bodies.rows.len)\n}\n", 2, 14, true, ""},
		{"mut_arg_fields_indices_len_comma", "fn main() {\n    take(mut g.items[i].rows.len, 1)\n}\n", 2, 14, true, ""},
		{"mut_arg_len_then_index", "fn main() {\n    f(mut a.len[0])\n}\n", 2, 11, true, ""},
		{"assign_swizzle", "fn main() {\n    v.xy = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_four", "fn main() {\n    v.wzyx = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_compound", "fn main() {\n    v.xy += a\n}\n", 2, 5, true, ""},
		{"mut_arg_swizzle", "fn main() {\n    turn(mut v.xy)\n}\n", 2, 14, true, ""},
		{"assign_fields_indices_swizzle", "fn main() {\n    g.items[i + 1].pos[0].xyz = a\n}\n", 2, 5, true, ""},
		{"assign_swizzle_then_field", "fn main() {\n    v.xy.x = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane", "fn main() {\n    v[0] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_compound", "fn main() {\n    v[0] += 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_field", "fn main() {\n    s.v[0] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_array_elem", "fn main() {\n    xs[1][0] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_then_field", "fn main() {\n    v[0].x = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_multiline_index", "fn main() {\n    v[0 +\n        1] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_multiline_dot", "fn main() {\n    s.\n        v[0] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_lane_multiline_dot_comment", "fn main() {\n    s. // field\n        // next\n        v[0] = 1.0\n}\n", 2, 5, true, ""},
		{"assign_len_multiline_dot", "fn main() {\n    a.\n        len = 3\n}\n", 2, 5, true, ""},
		{"assign_nl_before_dot", "fn main() {\n    s\n        .v[0] = 1.0\n}\n", 2, 5, false, ""},
		{"assign_dot_missing_field", "fn main() {\n    s.\n        = 1.0\n}\n", 2, 5, false, ""},
		{"assign_nl_before_eq", "fn main() {\n    s.v[0]\n        = 1.0\n}\n", 2, 5, false, ""},
		{"mut_arg_lane", "fn main() {\n    raise(mut v[0])\n}\n", 2, 15, true, ""},
		{"assign_paren", "fn main() {\n    (a)[0] = 3\n}\n", 2, 5, false, ""},
		{"assign_paren_len", "fn main() {\n    (a.len) = 3\n}\n", 2, 5, false, ""},
		{"assign_paren_with_index", "fn main() {\n    (v[0]) = 1.0\n}\n", 2, 5, false, ""},
		{"assign_call", "fn main() {\n    f() = 1\n}\n", 2, 5, false, ""},
		{"assign_call_with_index_arg", "fn main() {\n    a.f(b[0]) = 1\n}\n", 2, 5, false, ""},
		{"assign_literal", "fn main() {\n    1 = 2\n}\n", 2, 5, false, ""},
		{"assign_true_multiline_len", "fn main() {\n    true.\n        len = 0\n}\n", 2, 5, false, ""},
		{"assign_true_index", "fn main() {\n    true [0] = 0\n}\n", 2, 5, false, ""},
		{"assign_false_space_len", "fn main() {\n    false .len = 0\n}\n", 2, 5, false, ""},
		{"assign_truex_len", "fn main() {\n    truex.len = 0\n}\n", 2, 5, true, ""},
		{"assign_binary", "fn main() {\n    a + b = 1\n}\n", 2, 5, false, ""},
		{"assign_index_binary", "fn main() {\n    a[0] + b = 1\n}\n", 2, 5, false, ""},
		{"assign_case_value", "fn main() {\n    Shape.Nothing = 1\n}\n", 2, 5, false, ""},
		{"assign_eq_comparison", "fn main() {\n    a.len == 1\n}\n", 2, 5, false, ""},
		{"mut_arg_paren", "fn main() {\n    f(mut (x))\n}\n", 2, 11, false, ""},
		{"mut_arg_call", "fn main() {\n    f(mut g(1))\n}\n", 2, 11, false, ""},
		{"mut_arg_literal", "fn main() {\n    f(mut 1)\n}\n", 2, 11, false, ""},
		{"mut_arg_binary", "fn main() {\n    f(mut a + b)\n}\n", 2, 11, false, ""},
		{"mut_arg_index_binary", "fn main() {\n    f(mut a[0] + b)\n}\n", 2, 11, false, ""},
		{"mut_arg_case_value", "fn main() {\n    f(mut Shape.Nothing)\n}\n", 2, 11, false, ""},
		{"move_index", "fn main() {\n    close_file(move files[0])\n}\n", 2, 21, false, ""},
		{"move_index_field", "fn main() {\n    close_file(move files[0].handle)\n}\n", 2, 21, false, ""},
		{"move_len", "fn main() {\n    close_file(move a.len)\n}\n", 2, 21, false, ""},
		{"move_multiline_comment", "fn main() {\n    close_file(move // comment\n        files[0])\n}\n", 3, 9, false, ""},
		{"prev_name_ends_in_move", "fn main() {\n    let x = remove\n    a.len = 1\n}\n", 3, 5, true, ""},
		{"valid_assign_no_len", "fn main() {\n    a = 1\n}\n", 2, 5, false, "without .len, swizzle, or index"},
		{"assign_index_with_len_expr", "fn main() {\n    a[b.len] = 1\n}\n", 2, 5, true, ""},
		{"mut_arg_index_with_len_expr", "fn main() {\n    f(mut a[b.len])\n}\n", 2, 11, true, ""},
		{"valid_assign_one_letter_field", "fn main() {\n    v.x = 1.0\n}\n", 2, 5, false, "without .len, swizzle, or index"},
		{"valid_assign_five_letter_swizzle", "fn main() {\n    v.xyzxy = a\n}\n", 2, 5, false, "without .len, swizzle, or index"},
		{"valid_assign_non_swizzle_letter", "fn main() {\n    v.xya = a\n}\n", 2, 5, false, "without .len, swizzle, or index"},
		{"valid_assign_upper_swizzle_letter", "fn main() {\n    v.XY = a\n}\n", 2, 5, false, "without .len, swizzle, or index"},
		{"nested_index_brackets_len", "fn main() {\n    a[b[0]].len = 1\n}\n", 2, 5, true, ""},
		{"nested_index_brackets_deep_swizzle", "fn main() {\n    a[b[c[0]]].xy = v\n}\n", 2, 5, true, ""},
		{"nested_index_brackets_mut_arg", "fn main() {\n    f(mut a[b[0]].len)\n}\n", 2, 11, true, ""},
		{"nested_index_brackets_with_len_expr", "fn main() {\n    a[b[c.len]] = 1\n}\n", 2, 5, true, ""},
		{"nested_index_brackets_unclosed", "fn main() {\n    a[b[0] = 1\n}\n", 2, 5, false, "unclosed index bracket"},
		// Rules 3.7, 13.3: ']' inside a string literal and multi-line index expressions.
		{"index_rbracket_in_string", "fn main() {\n    a[f(\"]\")].len = 1\n}\n", 2, 5, true, ""},
		{"index_escaped_quote_rbracket_in_string", "fn main() {\n    a[f(\"\\\"]\")].len = 1\n}\n", 2, 5, true, ""},
		{"index_multiline_len", "fn main() {\n    a[\n        0\n    ].len = 1\n}\n", 2, 5, true, ""},
		{"index_multiline_mut_arg", "fn main() {\n    f(mut a[\n        0\n    ].len)\n}\n", 2, 11, true, ""},
		{"index_multiline_comment_rbracket", "fn main() {\n    a[ // ]\n        0\n    ].len = 1\n}\n", 2, 5, true, ""},
		{"move_after_double_quote_byte_lit", "fn main() {\n    take('\"', move x.len)\n}\n", 2, 20, false, ""},
		{"index_lbracket_byte_lit", "fn main() {\n    var v: f32x4 = filled(1.0)\n    v['['] = 1.0\n}\n", 3, 5, true, ""},
		{"index_rbracket_byte_lit", "fn main() {\n    var v: f32x4 = filled(1.0)\n    v[']'] = 1.0\n}\n", 3, 5, true, ""},
		{"out_of_range_line", "fn main() {}\n", 9, 1, false, "out of range"},
		{"out_of_range_col", "fn main() {}\n", 1, 20, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase5E5008([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase5E5008 = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsPhase4GlobalConstE9001(t *testing.T) {
	t.Parallel()
	id255 := strings.Repeat("a", 255)
	id256 := strings.Repeat("a", 256)
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"global_const_short", "let e: u8 = 0\n", 1, 5, true, ""},
		{"global_const_pub_short", "pub let e: u8 = 0\n", 1, 9, true, ""},
		{"global_const_multiline", "let\n    e: u8 = 0\n", 2, 5, true, ""},
		{"global_const_multiline_comment", "let // comment\n    // another\n    e: u8 = 0\n", 3, 5, true, ""},
		{"global_const_pub_multiline", "pub\n    let\n    e: u8 = 0\n", 3, 5, true, ""},
		{"global_const_multiline_256_bytes", "let\n    " + id256 + ": u8 = 0\n", 2, 5, false, ""},
		{"global_const_255_bytes", "let " + id255 + ": u8 = 0\n", 1, 5, true, ""},
		{"global_const_256_bytes", "let " + id256 + ": u8 = 0\n", 1, 5, false, ""},
		{"local_let_short", "fn main() {\n    let x = 1\n}\n", 2, 9, false, ""},
		{"local_let_256_bytes", "fn main() {\n    let " + id256 + " = 1\n}\n", 2, 9, false, ""},
		{"anchor_not_at_name", "let e: u8 = 0\n", 1, 1, false, ""},
		{"brackets_over_limit", "fn main() {\n    let x = (((1)))\n}\n", 2, 15, false, ""},
		{"unary_minus_over_limit", "fn main() {\n    let x = - - a\n}\n", 2, 15, false, ""},
		{"struct_ident_256", "struct A" + id255 + " {\n    x: i32\n}\n", 1, 8, false, ""},
		// Rules 12.6, 13.3: file over 1,000,000 tokens whose 1,000,001st token is a global name.
		{"over_tokens_global_name", "let a = -" + strings.Repeat("1+", 499_997) + "1\nlet x = 1\n", 2, 5, false, ""},
		// Rules 12.6, 16.4, 31.1: '(' inside a byte literal does not open a bracket.
		{
			"after_lparen_byte_lit",
			"let x = '('\n" +
				"let a: [16777216]u8 = zeroed()\n" +
				"let b: [16777216]u8 = zeroed()\n" +
				"let c: [16777216]u8 = zeroed()\n" +
				"let d: [16777216]u8 = zeroed()\n" +
				"fn main() {}\n",
			5, 5, true, "",
		},
		{"out_of_range_line", "let e: u8 = 0\n", 9, 1, false, "out of range"},
		{"out_of_range_col", "let e: u8 = 0\n", 1, 20, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase4GlobalConstE9001([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase4GlobalConstE9001 = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsPhase1To3Error(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		hdr     testHeader
		want    bool
		wantErr string
	}{
		{"run", "fn main() {}\n", testHeader{kind: expectRun}, false, ""},
		{"stop", "fn main() {}\n", testHeader{kind: expectStop, code: "R0201", line: 1, column: 1}, false, ""},
		{"lex_e1", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E1001", line: 1, column: 1}, true, ""},
		{"syntax_e2", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E2001", line: 1, column: 1}, true, ""},
		{"name_e3", "fn main() {}\n", testHeader{kind: expectCompileError, code: "E3001", line: 1, column: 1}, false, ""},
		{"e5008_phase3", "fn main() {\n    (a)[0] = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, true, ""},
		{"e5008_phase5", "fn main() {\n    a.len = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, ""},
		{"e5008_phase5_swizzle", "fn main() {\n    v.xy = a\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, ""},
		{"e5008_move_after_double_quote_byte_lit", "fn main() {\n    take('\"', move x.len)\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 20}, true, ""},
		{"e5008_lane_lbracket_byte_lit", "fn main() {\n    var v: f32x4 = filled(1.0)\n    v['['] = 1.0\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 3, column: 5}, false, ""},
		{"e5008_lane_rbracket_byte_lit", "fn main() {\n    var v: f32x4 = filled(1.0)\n    v[']'] = 1.0\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 3, column: 5}, false, ""},
		{
			"e9001_global_const_after_lparen_byte_lit",
			"let x = '('\n" +
				"let a: [16777216]u8 = zeroed()\n" +
				"let b: [16777216]u8 = zeroed()\n" +
				"let c: [16777216]u8 = zeroed()\n" +
				"let d: [16777216]u8 = zeroed()\n" +
				"fn main() {}\n",
			testHeader{kind: expectCompileError, code: "E9001", line: 5, column: 5},
			false, "",
		},
		{"e9001_phase1_to_3", "fn main() {\n    let x = - - a\n}\n", testHeader{kind: expectCompileError, code: "E9001", line: 2, column: 15}, true, ""},
		{"e9001_phase4", "let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 5}, false, ""},
		{"e9001_phase4_pub_let", "pub let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 9}, false, ""},
		{"e9001_phase4_pub_let_wrong_col", "pub let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 5}, true, ""},
		{"e9001_phase1_pub_let_long_ident", "pub let " + strings.Repeat("a", 256) + ": u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 9}, true, ""},
		// Rules 12.6, 13.3: > 1,000,000 tokens with the 1,000,001st token at a global name.
		{"e9001_phase1_over_tokens_global_name", "let a = -" + strings.Repeat("1+", 499_997) + "1\nlet x = 1\n", testHeader{kind: expectCompileError, code: "E9001", line: 2, column: 5}, true, ""},
		// Rules 12.6, 29.1: @noalloc is one token, so 1,000,000 tokens with a mark stays at the limit.
		{"e9001_phase4_at_tokens_with_noalloc", "@noalloc\nfn f() {}\nlet a = -" + strings.Repeat("1+", 499_992) + "1\nlet x = 1\n", testHeader{kind: expectCompileError, code: "E9001", line: 4, column: 5}, false, ""},
		{"e9001_phase1_over_tokens_with_noalloc", "@noalloc\nfn f() {}\nlet a = - -" + strings.Repeat("1+", 499_993) + "1\nlet x = 1\n", testHeader{kind: expectCompileError, code: "E9001", line: 4, column: 5}, true, ""},
		{"e9001_phase7_column_limit", "fn main() {\n    let a: soa [5]Wide = zeroed()\n}\n", testHeader{kind: expectCompileError, code: "E9001", line: 2, column: 12}, false, ""},
		{"multi_error_keeps_first_code", "fn main() {\n    let x: bool = e\n}\nlet e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E4001", line: 2, column: 19, errors: []expectedError{{code: "E4001", line: 2, column: 19}, {code: "E9001", line: 4, column: 5}}}, false, ""},
		{"e5008_bad_anchor", "fn main() {\n    a = 1\n}\n", testHeader{kind: expectCompileError, code: "E5008", line: 2, column: 5}, false, "without .len, swizzle, or index"},
		{"e9001_bad_anchor", "let e: u8 = 0\n", testHeader{kind: expectCompileError, code: "E9001", line: 9, column: 1}, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase1To3Error([]byte(tc.src), tc.hdr)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase1To3Error = %v, want %v", got, tc.want)
			}
		})
	}
	// Rules 12.6, 13.3, 23.3, 23.14: an imported file that is itself over
	// 4 MiB fails `fmt` at its own byte limitFileSize, not at the earlier
	// program-total offset shifted by main.chi.
	t.Run("e9001_imported_file_itself_too_large", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.3\n// expect: compile-error E9001 b.chi line 2 column 100\nimport b\n\nfn main() {}\n"
		bSrc := "pub let x = 1\n// " + strings.Repeat("y", limitFileSize) + "\n"
		writeFiles(t, root, map[string]string{
			"23/big_imp/main.chi": mainSrc,
			"23/big_imp/b.chi":    bSrc,
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/big_imp/main.chi"))
		bPath := filepath.ToSlash(filepath.Join(root, "23/big_imp/b.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))
		wantErr, got, err := isPhase1To3ErrorForFileWithExtra([]byte(bSrc), mainPath, bPath, true, hdr, nil)
		if err != nil || !got {
			t.Fatalf("isPhase1To3ErrorForFileWithExtra(big b.chi) = (%+v, %v, %v), want phase1To3=true", wantErr, got, err)
		}
		wantLine, wantCol := lineColAt([]byte(bSrc), limitFileSize)
		if wantErr.line != wantLine || wantErr.column != wantCol {
			t.Fatalf("big imported file anchor = %d:%d, want %d:%d (own limitFileSize)", wantErr.line, wantErr.column, wantLine, wantCol)
		}
		// Even when main.chi has an earlier error, an oversized imported file still fails fmt on its own.
		hdrMainErr := testHeader{kind: expectCompileError, code: "E2001", line: 3, column: 1}
		wantErr2, got2, err2 := isPhase1To3ErrorForFileWithExtra([]byte(bSrc), mainPath, bPath, true, hdrMainErr, nil)
		if err2 != nil || !got2 || wantErr2.code != "E9001" || wantErr2.line != wantLine || wantErr2.column != wantCol {
			t.Fatalf("big imported file with main.chi error = (%+v, %v, %v), want E9001 at %d:%d", wantErr2, got2, err2, wantLine, wantCol)
		}
	})
	// Rules 12.6, 13.3, 23.3, 23.14: an imported file that alone exceeds
	// 1,000,000 tokens fails `fmt` at its own 1,000,001st token, not at the
	// earlier program-total offset shifted by main.chi.
	t.Run("e9001_imported_file_itself_over_tokens", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.3\n// expect: compile-error E9001 b.chi line 1 column 100\nimport b\n\nfn main() {}\n"
		bSrc := "pub let a = -" + strings.Repeat("1+", 499_996) + "1\npub let x = 1\n"
		writeFiles(t, root, map[string]string{
			"23/tok_imp/main.chi": mainSrc,
			"23/tok_imp/b.chi":    bSrc,
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/tok_imp/main.chi"))
		bPath := filepath.ToSlash(filepath.Join(root, "23/tok_imp/b.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))
		wantErr, got, err := isPhase1To3ErrorForFileWithExtra([]byte(bSrc), mainPath, bPath, true, hdr, nil)
		if err != nil || !got {
			t.Fatalf("isPhase1To3ErrorForFileWithExtra(over-tokens b.chi) = (%+v, %v, %v), want phase1To3=true", wantErr, got, err)
		}
		if wantErr.line != 2 || wantErr.column != 9 {
			t.Fatalf("over-tokens imported file anchor = %d:%d, want 2:9 (own 1,000,001st token)", wantErr.line, wantErr.column)
		}
		// Even when main.chi has an earlier error, an over-tokens imported file still fails fmt on its own.
		hdrMainErr := testHeader{kind: expectCompileError, code: "E2001", line: 3, column: 1}
		wantErr2, got2, err2 := isPhase1To3ErrorForFileWithExtra([]byte(bSrc), mainPath, bPath, true, hdrMainErr, nil)
		if err2 != nil || !got2 || wantErr2.code != "E9001" || wantErr2.line != 2 || wantErr2.column != 9 {
			t.Fatalf("over-tokens imported file with main.chi error = (%+v, %v, %v), want E9001 at 2:9", wantErr2, got2, err2)
		}
	})
}

func TestFmtPhase7ColumnLimitE9001(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"soa_type", "fn main() {\n    let a: soa [5]Wide = zeroed()\n}\n", 2, 12, true, ""},
		{"soa_end_of_line", "soa\n", 1, 1, true, ""},
		{"ident_prefix_soa", "fn main() {\n    let soax = 1\n}\n", 2, 9, false, ""},
		{"not_soa", "fn main() {\n    let a: [5]Wide = zeroed()\n}\n", 2, 12, false, ""},
		{"out_of_range_line", "soa\n", 5, 1, false, "out of range"},
		{"out_of_range_col", "soa\n", 1, 10, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase7ColumnLimitE9001([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase7ColumnLimitE9001 = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFmtPhase3ModuleLimitE9001(t *testing.T) {
	t.Parallel()
	id255 := strings.Repeat("a", 255)
	id256 := strings.Repeat("a", 256)
	cases := []struct {
		name    string
		src     string
		line    int
		col     int
		want    bool
		wantErr string
	}{
		{"import_short", "import m1024\n", 1, 8, true, ""},
		{"import_255_bytes", "import " + id255 + "\n", 1, 8, true, ""},
		{"import_two_spaces", "import  m1024\n", 1, 9, true, ""},
		{"import_tab", "import\tm1024\n", 1, 8, true, ""},
		{"import_wrong_space", "import  m1024\n", 1, 8, false, ""},
		{"import_256_bytes", "import " + id256 + "\n", 1, 8, false, ""},
		{"wrong_col", "import m1024\n", 1, 1, false, ""},
		{"not_import", "let m1024 = 1\n", 1, 8, false, ""},
		{"out_of_range_line", "import m1024\n", 5, 8, false, "out of range"},
		{"out_of_range_col", "import m1024\n", 1, 30, false, "out of range"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase3ModuleLimitE9001([]byte(tc.src), tc.line, tc.col)
			if tc.wantErr != "" {
				checkErrSubstr(t, err, tc.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isPhase3ModuleLimitE9001 = %v, want %v", got, tc.want)
			}
		})
	}
	// An import whose name has 256 bytes is a phase 1 identifier limit error that fmt reports.
	src256 := "import " + id256 + "\nfn main() {}\n"
	hdr := testHeader{kind: expectCompileError, code: "E9001", line: 1, column: 8}
	got, err := isPhase1To3Error([]byte(src256), hdr)
	if err != nil || !got {
		t.Fatalf("isPhase1To3Error(import 256 bytes) = (%v, %v), want (true, nil)", got, err)
	}
}

func TestCountLexTokens(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"comments_and_newlines", "// /* ; &&\nlet x = 1 // trailing\n\nlet y = 2\n", 8},
		{"strings_escape_and_eol", "\"a\\\"b\" \"a\\\\\" x\n\"unclosed\nlet y = 1\n\"esc\\\"\nz\n", 10},
		{"numbers", "0 42 0x1F 0b1010 1.5e-3 .5 123abc 1.2.3 0..n 0x1e-3", 14},
		{"words_and_e1001_skip", "fn _ _x while print a\u00d7b", 7},
		{"ops_3char", "<<= >>= ..=", 3},
		{"ops_2char_valid", "== != <= >= << >> -> .. += -= *= /= %= &= |= ^=", 16},
		{"ops_2char_error_12_6", "&& || ++ -- := ?. ?? /*a", 9},
		{"ops_1char_valid", "+ - * / % & | ^ ~ < > = ( ) [ ] { } , : . ?", 22},
		{"ops_1char_error_12_6", "! ; @ # $ \\ `", 7},
		// Under 12.6 and 31.1, ' starts an unclosed byte literal running to EOL: ! ; '<rest> = 3 tokens.
		{"unclosed_byte_lit_31_1", "! ; ' @ # $ \\ `", 3},
		{"noalloc_mark_29_1", "@noalloc", 1},
		{"noalloc_space_29_1", "@ noalloc", 2},
		{"noalloc_suffix_29_1", "@noallocs", 2},
		{"noalloc_underscore_29_1", "@noalloc_", 2},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := countLexTokens([]byte(tc.src)); got != tc.want {
				t.Fatalf("countLexTokens(%q) = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
	t.Run("noalloc_token_limit_both_sides", func(t *testing.T) {
		t.Parallel()
		atLimit := []byte("@noalloc\nfn f() {}\nlet a = -" + strings.Repeat("1+", 499_992) + "1\nlet x = 1\n")
		if got := countLexTokens(atLimit); got != limitTokens {
			t.Fatalf("countLexTokens(atLimit) = %d, want %d", got, limitTokens)
		}
		if _, ok := nthLexTokenOffset(atLimit, limitTokens+1); ok {
			t.Fatalf("nthLexTokenOffset(atLimit, %d) reached, want false", limitTokens+1)
		}
		overLimit := []byte("@noalloc\nfn f() {}\nlet a = - -" + strings.Repeat("1+", 499_993) + "1\nlet x = 1\n")
		if got := countLexTokens(overLimit); got != limitTokens+3 {
			t.Fatalf("countLexTokens(overLimit) = %d, want %d", got, limitTokens+3)
		}
		off, ok := nthLexTokenOffset(overLimit, limitTokens+1)
		if !ok {
			t.Fatalf("nthLexTokenOffset(overLimit, %d) = false, want true", limitTokens+1)
		}
		line, col := lineColAt(overLimit, off)
		if line != 4 || col != 5 {
			t.Fatalf("1,000,001st token at %d:%d, want 4:5 (x)", line, col)
		}
	})
	t.Run("byte_literals_31_1", func(t *testing.T) {
		t.Parallel()
		lits := []string{`'\n'`, `'\t'`, `'\''`, `'\\'`}
		for b := byte(0x20); b <= 0x7E; b++ {
			if b == '\'' || b == '\\' {
				continue
			}
			lits = append(lits, "'"+string(b)+"'")
		}
		for _, lit := range lits {
			if got := countLexTokens([]byte(lit)); got != 1 {
				t.Fatalf("countLexTokens(%q) = %d, want 1", lit, got)
			}
			if got := countLexTokens([]byte(lit + " x")); got != 2 {
				t.Fatalf("countLexTokens(%q) = %d, want 2", lit+" x", got)
			}
		}
	})
}

func TestFmtPhase7GenericUseE9001(t *testing.T) {
	t.Parallel()
	// The four phase 7 generic E9001 tests under v0.0.7/24/ must all give false.
	four := []string{
		"v0.0.7/24/limit_use_name_bytes_e9001.chi",
		"v0.0.7/24/limit_use_tokens_second_origin_e9001.chi",
		"v0.0.7/24/generic_pairs_million_tokens_e9001.chi",
		"v0.0.7/24/limit_columns_generic_use_e9001.chi",
	}
	for _, p := range four {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("reading %s: %v", p, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s: %v", p, issues)
		}
		got, err := isPhase1To3Error(raw, hdr)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if got {
			t.Errorf("%s: isPhase1To3Error = true, want false (phase 7 generic use E9001)", p)
		}
	}

	root := filepath.Join(t.TempDir(), "v0.0.7")
	writeFiles(t, root, map[string]string{
		"24/mod_gen/main.chi": "// rule: 24.6\n// expect: compile-error E9001 line 6 column 7\nimport g\n\nfn main() {\n    g.f1(1)\n}\n",
		"24/mod_gen/g.chi":    "pub fn f1[T](x: T) {}\npub fn plain(x: i32) {}\n",
	})
	modMainPath := filepath.ToSlash(filepath.Join(root, "24/mod_gen/main.chi"))

	id256 := strings.Repeat("a", 256)
	overBytesSrc := "fn f[T](x: T) {}\nfn main() {\n    f(1)\n}\n// " + strings.Repeat("x", limitFileSize) + "\n"
	overTokensSrc := "fn f[T](x: T) {}\nfn main() {\n    f(1)\n    let x = " + strings.Repeat("1+", 500_001) + "1\n}\n"
	arr65536ElemsCall := "fn f[T](x: T) -> i32 {\n    return 0\n}\nfn main() {\n    let a = [" + strings.Repeat("0,", limitArrayElements-1) + "f(1)]\n}\n"
	arr65537ElemsCall := "fn f[T](x: T) -> i32 {\n    return 0\n}\nfn main() {\n    let a = [" + strings.Repeat("0,", limitArrayElements) + "f(1)]\n}\n"
	arr65536ElemsLit := "struct Box[T] {\n    v: T\n}\nfn main() {\n    let a = [" + strings.Repeat("0,", limitArrayElements-1) + "Box{v: 1}]\n}\n"
	arr65537ElemsLit := "struct Box[T] {\n    v: T\n}\nfn main() {\n    let a = [" + strings.Repeat("0,", limitArrayElements) + "Box{v: 1}]\n}\n"

	// Commas of a call's arguments, of a closed array, and brackets in strings and comments do not count.
	manyArgsCall := "fn f[T](x: T) -> i32 {\n    return 0\n}\nfn main() {\n    let a = g(" + strings.Repeat("0,", limitArrayElements) + "f(1))\n}\n"
	afterFullArrayCall := "fn f[T](x: T) -> i32 {\n    return 0\n}\nfn main() {\n    let a = [" + strings.Repeat("0,", limitArrayElements) + "]\n    let b = f(1)\n}\n"
	arr65537StringsCall := "fn f[T](x: T) -> str {\n    return \"\"\n}\nfn main() {\n    let a = [ // ]\n" + strings.Repeat("\"]\",", limitArrayElements) + "f(1)]\n}\n"

	makeGenericMatch := func(n int) (string, int) {
		raw, _ := genMatchArms(n)
		s := string(raw)
		s = strings.Replace(s, "union Big {", "union Big[T] {", 1)
		s = strings.Replace(s, "    C1\n", "    C1(T)\n", 1)
		s = strings.Replace(s, "    let b: Big = Big.C1\n", "    let b: Big[i32] = Big.C1(0)\n", 1)
		s = strings.ReplaceAll(s, "        Big.C1 {}\n", "        Big.C1(x) {}\n")
		lastArm := strings.LastIndex(s, "        Big.C")
		return s, lastArm + 8
	}
	match65537Src, match65537Off := makeGenericMatch(limitMatchArms + 1)
	match65537Line, match65537Col := lineColAt([]byte(match65537Src), match65537Off)
	match65536Base, _ := makeGenericMatch(limitMatchArms)
	match65536CaseOff := strings.Index(match65536Base, "Big.C1(0)")
	match65536CaseLine, match65536CaseCol := lineColAt([]byte(match65536Base), match65536CaseOff)
	match65536InArm := strings.Replace(match65536Base, " {}\n    }\n", " {\n            let x = Big.C1(0)\n        }\n    }\n", 1)
	match65536InArmOff := strings.LastIndex(match65536InArm, "Big.C1(0)")
	match65536InArmLine, match65536InArmCol := lineColAt([]byte(match65536InArm), match65536InArmOff)

	cases := []struct {
		name        string
		src         string
		testRelPath string
		line        int
		col         int
		wantGenUse  bool // return value of isPhase7GenericUseE9001
	}{
		// Acceptances: call, type, literal, case value, through a module, and 24.6 inside an array within 65,536 elements.
		{"accept_call", "fn f[T](x: T) {}\nfn main() {\n    f(1)\n}\n", "", 3, 5, true},
		{"accept_type", "struct Box[T] {\n    v: T\n}\nfn main() {\n    let x: Box[i32] = Box{v: 1}\n}\n", "", 5, 12, true},
		{"accept_struct_lit", "struct Box[T] {\n    v: T\n}\nfn main() {\n    let x = Box{v: 1}\n}\n", "", 5, 13, true},
		{"accept_case_value", "union Tree[T] {\n    Node(T)\n}\nfn main() {\n    let x = Tree.Node(1)\n}\n", "", 5, 13, true},
		{"accept_through_module", "import g\nfn main() {\n    g.f1(1)\n}\n", modMainPath, 3, 7, true},
		{"accept_through_module_next_line", "import g\nfn main() {\n    g. // use\n        f1(1)\n}\n", modMainPath, 4, 9, true},
		{"accept_array_at_element_limit_call", arr65536ElemsCall, "", 5, 14 + 2*(limitArrayElements-1), true},
		{"accept_array_at_element_limit_lit", arr65536ElemsLit, "", 5, 14 + 2*(limitArrayElements-1), true},
		{"accept_many_call_args", manyArgsCall, "", 5, 15 + 2*limitArrayElements, true},
		{"accept_after_full_array", afterFullArrayCall, "", 6, 13, true},
		{"accept_match_65536_arms_case_value", match65536Base, "", match65536CaseLine, match65536CaseCol, true},
		{"accept_match_65536_arms_in_arm_body", match65536InArm, "", match65536InArmLine, match65536InArmCol, true},
		{"accept_match_scrutinee_case_value", "union Big[T] {\n    C1(T)\n}\nfn main() {\n    match Big.C1(0) {\n        Big.C1(x) {}\n    }\n}\n", "", 5, 11, true},

		// The same across spaces, lines and comments (2.12).
		{"accept_call_space", "fn  g[T](x: T) {}\nfn main() {\n    g (1)\n}\n", "", 3, 5, true},
		{"accept_type_space", "struct Box[T] {\n    v: T\n}\nfn main() {\n    let x: Box [i32] = zeroed()\n}\n", "", 5, 12, true},
		{"accept_scrutinee_in_nested_match", "union Big[T] {\n    A(T)\n}\nfn g[T](x: T) -> T {\n    return x\n}\nfn f(a: Big[i32]) {\n    match a {\n        Big.A(x) {\n            match g(a) {\n                Big.A(y) {}\n            }\n        }\n    }\n}\n", "", 10, 19, true},
		{"accept_after_match_in_string", "fn g[T](x: T) {}\nfn main() {\n    print(\"match { (\")\n    g(1)\n}\n", "", 4, 5, true},
		{"accept_after_match_in_comment", "fn g[T](x: T) {}\nfn main() { // match {\n    g(1)\n}\n", "", 3, 5, true},

		// Refusals: limits, anchor shape, declarations, module lookup, non-generic, array element limit.
		{"refuse_arm_after_struct_literal", "struct Key {\n    id: i32\n}\nunion Big[T] {\n    A(T)\n}\nfn main() {\n    match find(Key{id: 1}) {\n        Big.A(x) {}\n    }\n}\n", "", 9, 9, false},
		{"refuse_arm_of_nested_match", "union Big[T] {\n    A(T)\n}\nfn f(a: Big[i32]) {\n    match a {\n        Big.A(x) {\n            match a {\n                Big.A(y) {}\n            }\n        }\n    }\n}\n", "", 8, 17, false},
		{"refuse_case_named_like_its_union", "union Big[T] {\n    A(T)\n    Big(T)\n}\n", "", 3, 5, false},
		{"refuse_over_bytes", overBytesSrc, "", 3, 5, false},
		{"refuse_over_tokens", overTokensSrc, "", 3, 5, false},
		{"refuse_anchor_digit", "fn f[T](x: T) {}\nfn main() {\n    let x = 1\n}\n", "", 3, 13, false},
		{"refuse_anchor_underscore", "fn f[T](x: T) {}\nfn main() {\n    _f(1)\n}\n", "", 3, 5, false},
		{"refuse_ident_over_limit", "fn " + id256 + "[T](x: T) {}\nfn main() {\n    " + id256 + "(1)\n}\n", "", 3, 5, false},
		{"refuse_nothing_after_name", "fn f[T](x: T) {}\nfn main() {\n    f\n}\n", "", 3, 5, false},
		{"refuse_other_char_after_name", "fn f[T](x: T) {}\nfn main() {\n    let x = f + 1\n}\n", "", 3, 13, false},
		{"refuse_decl_fn", "fn f[T](x: T) {}\n", "", 1, 4, false},
		{"refuse_decl_pub_fn", "pub fn f[T](x: T) {}\n", "", 1, 8, false},
		{"refuse_decl_struct", "struct S[T] {\n    v: T\n}\n", "", 1, 8, false},
		{"refuse_decl_pub_struct", "pub struct S[T] {\n    v: T\n}\n", "", 1, 12, false},
		{"refuse_decl_union", "union U[T] {\n    A(T)\n}\n", "", 1, 7, false},
		{"refuse_decl_pub_union", "pub union U[T] {\n    A(T)\n}\n", "", 1, 11, false},
		{"refuse_module_non_generic", "import g\nfn main() {\n    g.plain(1)\n}\n", modMainPath, 3, 7, false},
		{"refuse_module_missing_file", "import nope\nfn main() {\n    nope.f1(1)\n}\n", modMainPath, 3, 10, false},
		{"refuse_module_empty_path", "import g\nfn main() {\n    g.f1(1)\n}\n", "", 3, 7, false},
		{"refuse_not_generic", "fn f(x: i32) {}\nfn main() {\n    f(1)\n}\n", "", 3, 5, false},
		{"refuse_array_over_element_limit_call", arr65537ElemsCall, "", 5, 14 + 2*limitArrayElements, false},
		{"refuse_array_over_element_limit_strings", arr65537StringsCall, "", 6, 1 + 4*limitArrayElements, false},
		{"refuse_array_over_element_limit_lit", arr65537ElemsLit, "", 5, 14 + 2*limitArrayElements, false},
		{"refuse_match_over_arms_limit_generic_union", match65537Src, "", match65537Line, match65537Col, false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase7GenericUseE9001([]byte(tc.src), tc.testRelPath, tc.line, tc.col)
			if err != nil {
				t.Fatalf("isPhase7GenericUseE9001 unexpected error: %v", err)
			}
			if got != tc.wantGenUse {
				t.Fatalf("isPhase7GenericUseE9001 = %v, want %v", got, tc.wantGenUse)
			}
			// Also check through classifyPhase1To3Error (opposite boolean: phase 7 generic use => not phase 1-3).
			_, isPhase1To3, err := classifyPhase1To3Error([]byte(tc.src), tc.testRelPath, "main.chi", false, expectedError{code: "E9001", line: tc.line, column: tc.col})
			if err != nil {
				t.Fatalf("classifyPhase1To3Error unexpected error: %v", err)
			}
			if isPhase1To3 == tc.wantGenUse {
				t.Fatalf("classifyPhase1To3Error = %v, want %v", isPhase1To3, !tc.wantGenUse)
			}
		})
	}
}

func TestFmtPhase5GenericBodyE9001(t *testing.T) {
	t.Parallel()
	// The five phase 5 generic body E9001 tests under v0.0.7/24/ must all give false.
	five := []string{
		"v0.0.7/24/limit_body_tokens_after_e9001.chi",
		"v0.0.7/24/limit_body_tokens_field_over_e9001.chi",
		"v0.0.7/24/limit_body_tokens_match_e9001.chi",
		"v0.0.7/24/limit_body_tokens_mixed_over_e9001.chi",
		"v0.0.7/24/limit_body_tokens_soa_field_over_e9001.chi",
	}
	for _, p := range five {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("reading %s: %v", p, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s: %v", p, issues)
		}
		got, err := isPhase1To3Error(raw, hdr)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if got {
			t.Errorf("%s: isPhase1To3Error = true, want false (phase 5 generic body E9001)", p)
		}
	}

	root := filepath.Join(t.TempDir(), "v0.0.7")
	writeFiles(t, root, map[string]string{
		"24/mod_body_struct/main.chi": "import g\nfn main() {\n    let x = a.f\n}\n",
		"24/mod_body_struct/g.chi":    "pub struct Box[T] {\n    f: T\n}\n",
		"24/mod_body_union/main.chi":  "import g\nfn main() {\n    match u {\n        g.U.A(x) {}\n    }\n}\n",
		"24/mod_body_union/g.chi":     "pub union U[T] {\n    A(T)\n}\n",
	})
	modStructPath := filepath.ToSlash(filepath.Join(root, "24/mod_body_struct/main.chi"))
	modUnionPath := filepath.ToSlash(filepath.Join(root, "24/mod_body_union/main.chi"))

	id256 := strings.Repeat("a", 256)
	overBytesSrc := "struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = a.f\n}\n// " + strings.Repeat("x", limitFileSize) + "\n"
	overTokensSrc := "struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = a.f\n    let y = " + strings.Repeat("1+", 500_001) + "1\n}\n"

	cases := []struct {
		name        string
		src         string
		testRelPath string
		line        int
		col         int
		wantBody    bool
	}{
		// Acceptances: field on generic struct, indexed field, call-result field, match on generic union,
		// and rules 24.6, 13.3: generic struct/union declared in an imported module.
		{"accept_field", "struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = a.f\n}\n", "", 5, 15, true},
		{"accept_pub_struct_field", "pub struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = xs[0].f\n}\n", "", 5, 19, true},
		{"accept_call_field", "struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = get().f\n}\n", "", 5, 19, true},
		{"accept_match", "union U[T] {\n    A(T)\n}\nfn main() {\n    match u {\n        U.A(x) {}\n    }\n}\n", "", 5, 5, true},
		{"accept_pub_union_match", "pub union U[T] {\n    A(T)\n}\nfn main() {\n    match u {\n        U.A(x) {}\n    }\n}\n", "", 5, 5, true},
		{"accept_field_generic_in_other_module", "import g\nfn main() {\n    let x = a.f\n}\n", modStructPath, 3, 15, true},
		{"accept_match_generic_in_other_module", "import g\nfn main() {\n    match u {\n        g.U.A(x) {}\n    }\n}\n", modUnionPath, 3, 5, true},

		// The same across spaces, lines and comments (2.12).
		{"accept_field_next_line", "struct  Box[T] {\n    f: T\n}\nfn main() {\n    let x = a. // field\n        f\n}\n", "", 6, 9, true},
		{"accept_field_after_space", "struct Box [T] {\n    f: T\n}\nfn main() {\n    let x = a. f\n}\n", "", 5, 16, true},
		{"accept_match_value_next_line", "union U[T] {\n    A(T)\n}\nfn main() {\n    match\n        u {\n        U.A(x) {}\n    }\n}\n", "", 5, 5, true},
		{"accept_match_tab", "union U[T] {\n    A(T)\n}\nfn main() {\n    match\tu {\n        U.A(x) {}\n    }\n}\n", "", 5, 5, true},

		// Refusals: limits, no generic decl, wrong anchor shape, nearest neighbors fmt refuses.
		{"refuse_over_bytes", overBytesSrc, "", 5, 15, false},
		{"refuse_over_tokens", overTokensSrc, "", 5, 15, false},
		{"refuse_field_ident_over_limit", "struct Box[T] {\n    f: T\n}\nfn main() {\n    let x = a." + id256 + "\n}\n", "", 5, 15, false},
		{"refuse_field_without_generic_struct", "struct Box {\n    f: i32\n}\nfn main() {\n    let x = a.f\n}\n", "", 5, 15, false},
		{"refuse_field_with_only_generic_union", "union U[T] {\n    A(T)\n}\nfn main() {\n    let x = a.f\n}\n", "", 5, 15, false},
		{"refuse_match_without_generic_union", "union U {\n    A(i32)\n}\nfn main() {\n    match u {\n        U.A(x) {}\n    }\n}\n", "", 5, 5, false},
		{"refuse_match_with_only_generic_struct", "struct Box[T] {\n    f: T\n}\nfn main() {\n    match u {\n    }\n}\n", "", 5, 5, false},
		{"refuse_match_as_field_name", "union U[T] {\n    A(T)\n}\nfn main() {\n    let x = a.match \n}\n", "", 5, 15, false},
		{"refuse_match_prefix_ident", "union U[T] {\n    A(T)\n}\nfn main() {\n    matcher u\n}\n", "", 5, 5, false},
		{"refuse_struct_field_decl", "struct Box[T] {\n    f: T\n}\n", "", 2, 5, false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := isPhase5GenericBodyE9001([]byte(tc.src), tc.testRelPath, tc.line, tc.col)
			if err != nil {
				t.Fatalf("isPhase5GenericBodyE9001 unexpected error: %v", err)
			}
			if got != tc.wantBody {
				t.Fatalf("isPhase5GenericBodyE9001 = %v, want %v", got, tc.wantBody)
			}
			_, isPhase1To3, err := classifyPhase1To3Error([]byte(tc.src), tc.testRelPath, "main.chi", tc.testRelPath != "", expectedError{code: "E9001", line: tc.line, column: tc.col})
			if err != nil {
				t.Fatalf("classifyPhase1To3Error unexpected error: %v", err)
			}
			if isPhase1To3 == tc.wantBody {
				t.Fatalf("classifyPhase1To3Error = %v, want %v", isPhase1To3, !tc.wantBody)
			}
		})
	}
}
