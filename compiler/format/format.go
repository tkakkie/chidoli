// Package format applies Chidoli's canonical source layout.
package format

import (
	"strings"

	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

// Format returns the canonical bytes, a phase 1–3 diagnostic, or E9001 if
// the canonical bytes would exceed the source size limit.
func Format(source []byte) ([]byte, *lexer.Diagnostic) {
	tokens, comments, diagnostic := lexer.ScanWithComments(source)
	if diagnostic != nil {
		return nil, diagnostic
	}
	layout, diagnostic := parser.ParseLayout(tokens)
	if diagnostic != nil {
		return nil, diagnostic
	}
	out := render(tokens, comments, layout)
	if len(out) > lexer.MaxSourceBytes {
		return nil, &lexer.Diagnostic{Code: "E9001", Message: "source exceeds 4 MiB", Position: lexer.Position{Line: 1, Column: 1}}
	}
	return out, nil
}

// render may stop once the prefix alone exceeds the formatted source limit.
func render(tokens []lexer.Token, comments []lexer.Comment, layout []parser.Layout) []byte {
	r := renderer{comments: comments}
	for i, token := range tokens {
		switch {
		case token.Kind == lexer.EOF:
			r.gap(token, 0, false, false)
		case token.Kind != lexer.NL && layout[i]&parser.Omit == 0:
			r.token(token, layout[i])
		}
		if len(r.out) > lexer.MaxSourceBytes {
			break
		}
	}
	return r.out
}

type list struct {
	indent, anchor int
	multiline      bool
}

type renderer struct {
	out         []byte
	comments    []lexer.Comment
	prev        lexer.Token
	prevRole    parser.Layout
	declaration lexer.Kind
	lists       []list
	depth       int // Block and declaration-body nesting.
	anchor      int // Indentation of the current item or list element.
	lineIndent  int // Indentation of the current output line.
}

func (r *renderer) token(t lexer.Token, role parser.Layout) {
	top := role&parser.Declaration != 0
	kind := t.Kind
	if role&parser.GlobalLet != 0 {
		kind = "let"
	}
	separate := top && r.declaration != "" &&
		(r.declaration != kind || kind != "let" && kind != "import")
	if top {
		r.declaration = kind
	}
	if role&parser.BodyClose != 0 {
		r.depth--
	}
	if role&(parser.Declaration|parser.Item) != 0 {
		r.anchor = r.depth
	}

	indent := r.anchor + 1
	newline := t.Line != r.prev.Line
	if role&(parser.Declaration|parser.Item|parser.BodyClose) != 0 {
		indent = r.depth
	}
	if len(r.lists) != 0 {
		inner := r.lists[len(r.lists)-1]
		switch {
		case role&parser.ListClose != 0:
			if inner.multiline {
				indent = inner.indent
			}
			r.anchor = inner.anchor
			r.lists = r.lists[:len(r.lists)-1]
		case role&parser.Element != 0 && inner.multiline:
			indent = inner.indent + 1
			r.anchor = indent
			newline = true
		}
	}

	// An adjacent pair of body braces is empty unless there is a comment
	// on the opening line or on a line between the two.
	join := role&parser.BodyClose != 0 && r.prevRole&parser.BodyOpen != 0 &&
		(len(r.comments) == 0 || r.comments[0].Line >= t.Line)
	if newline && !join {
		r.gap(t, indent, top, separate)
		r.indent(indent)
		r.lineIndent = indent
	} else if space(r.prev, t, r.prevRole, role) {
		r.out = append(r.out, ' ')
	}
	r.out = append(r.out, t.Text...)
	if role&parser.BodyOpen != 0 {
		r.depth++
	}
	if role&parser.ListOpen != 0 {
		r.lists = append(r.lists, list{r.lineIndent, r.anchor, role&parser.Multiline != 0})
	}
	r.prev, r.prevRole = t, role
}

// gap finishes the code line and emits the comments and blank lines before
// the next code line. EOF has no following code line.
func (r *renderer) gap(next lexer.Token, indent int, top, separate bool) {
	eof := next.Kind == lexer.EOF
	line := r.prev.Line
	if !eof && next.Line == line {
		// A list split leaves the original trailing comment with the
		// last token on the original line.
		r.out = append(r.out, '\n')
		return
	}
	if line != 0 {
		if len(r.comments) != 0 && r.comments[0].Line == line {
			r.out = append(r.out, ' ', ' ')
			r.comment()
		}
		r.out = append(r.out, '\n')
	}

	// At a declaration boundary the first existing blank line wins, even
	// when it follows one or more comment lines.
	if separate {
		last := line
		for _, c := range r.comments {
			if c.Line >= next.Line || c.Line > last+1 {
				break
			}
			last = c.Line
		}
		if next.Line == last+1 {
			r.out = append(r.out, '\n')
		}
	}

	// Before the first declaration, each single blank line stays.
	blankKept := false
	commentIndent := indent
	if closing(next.Kind) {
		commentIndent++
	}
	for len(r.comments) != 0 && (eof || r.comments[0].Line < next.Line) {
		if !r.suppressBlankAfter(line) && !blankKept && line != 0 && r.comments[0].Line > line+1 {
			r.out = append(r.out, '\n')
			blankKept = top && r.prev.Line != 0
		}
		line = r.comments[0].Line
		r.indent(commentIndent)
		r.comment()
		r.out = append(r.out, '\n')
		if len(r.out) > lexer.MaxSourceBytes {
			return
		}
	}
	if !eof && !r.suppressBlankAfter(line) && !blankKept && !closing(next.Kind) && line != 0 && next.Line > line+1 {
		r.out = append(r.out, '\n')
	}
}

func (r *renderer) suppressBlankAfter(line int32) bool {
	return line == r.prev.Line && (opening(r.prev.Kind) || r.prev.Kind == "@noalloc")
}

func (r *renderer) indent(level int) {
	for range level {
		r.out = append(r.out, "    "...)
	}
}

func (r *renderer) comment() {
	t := strings.TrimRight(r.comments[0].Text[2:], " ")
	r.comments = r.comments[1:]
	r.out = append(r.out, '/', '/')
	if t != "" && t[0] != ' ' {
		r.out = append(r.out, ' ')
	}
	r.out = append(r.out, t...)
}

func opening(k lexer.Kind) bool { return k == "(" || k == "[" || k == "{" }
func closing(k lexer.Kind) bool { return k == ")" || k == "]" || k == "}" }

func space(a, b lexer.Token, left, right parser.Layout) bool {
	switch {
	case a.Kind == "?" && b.Kind == "..":
		return true // Joining them would start the forbidden token ?.
	case b.Kind == "." && (a.Kind == lexer.Integer || a.Kind == lexer.Float):
		return true // A dot would become part of the number.
	case left&parser.TightAfter != 0 && a.Kind == "-" && b.Kind == "-":
		return true // The two minuses would become a forbidden token.
	case opening(a.Kind), closing(b.Kind), b.Kind == ",", b.Kind == ":":
		return false
	case a.Kind == ".", b.Kind == ".", a.Kind == "..", b.Kind == "..":
		return false
	default:
		return left&parser.TightAfter == 0 && right&parser.TightBefore == 0
	}
}
