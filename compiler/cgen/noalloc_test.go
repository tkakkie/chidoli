package cgen

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func TestNoAllocLeavesOutputIdentical(t *testing.T) {
	const marked = `@noalloc
extern "ready" fn ready() -> bool

@noalloc
fn keep[T](value: ref T) -> T {
    return copy(value)
}

@noalloc
fn main() {
    let value = keep(3)
    assert(ready())
    print(value + 1)
}
`
	// Preserve line numbers when removing the marks.
	unmarked := strings.ReplaceAll(marked, "@noalloc", "")
	var codes [2][3]string
	var headers [2]strings.Builder
	var notices [2][]check.Notice
	for i, source := range []string{marked, unmarked} {
		tree := parse(t, source)
		hash := strings.Repeat(fmt.Sprint(i), 64)
		for j, trace := range []Recording{{}, {Hash: hash}, {Hash: hash, Replay: true}} {
			var code strings.Builder
			if _, diagnostic, err := trace.Translate(tree, "noalloc.chi", false, nil, &code); diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			codes[i][j] = code.String()
			if trace.Hash != "" {
				if !strings.Contains(codes[i][j], trace.Hash) {
					t.Fatal("generated C is missing the source hash")
				}
				codes[i][j] = strings.ReplaceAll(codes[i][j], trace.Hash, "<source hash>")
			}
		}
		if diagnostic, err := WriteHeader(tree, &headers[i]); diagnostic != nil || err != nil {
			t.Fatalf("header: %v, %v", diagnostic, err)
		}
		tokens, lexical := lexer.Scan([]byte(source))
		if lexical != nil {
			t.Fatal(lexical)
		}
		items, diagnostic := check.Notices(tree, tokens, true, true)
		if diagnostic != nil {
			t.Fatal(diagnostic)
		}
		notices[i] = items
	}
	for i, name := range []string{"ordinary", "record", "replay"} {
		if codes[0][i] != codes[1][i] {
			t.Errorf("%s C differs", name)
		}
	}
	if headers[0].String() != headers[1].String() {
		t.Error("C headers differ")
	}
	if len(notices[0]) == 0 || !reflect.DeepEqual(notices[0], notices[1]) {
		t.Errorf("check notices differ: %v", notices)
	}
}
