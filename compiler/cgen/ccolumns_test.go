package cgen

import (
	"fmt"
	"strings"
	"testing"
)

func TestSourceLineAfterColumnHelper(t *testing.T) {
	// 14.12: a helper between user functions changes the active source path.
	const source = `struct Row {
    value: u8
}

fn before() {}

fn main() {
    let rows: soa [3]Row = filled(Row{value: 7})
    print(rows[0].value)
}
`
	const path = "columns.chi"
	var out strings.Builder
	_, diagnostic, err := Translate(parse(t, source), path, false, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	_, afterFirst, found := strings.Cut(out.String(), "void chdu_before(void) {\n")
	if !found {
		t.Fatal("missing first function definition")
	}
	const signature = "static __attribute__((used)) __attribute__((noinline)) void chdu_main(void) {\n"
	beforeSecond, _, found := strings.Cut(afterFirst, signature)
	if !found {
		t.Fatal("missing second function definition")
	}
	if !strings.Contains(beforeSecond, "\n#line 1 \"<chidoli columns>\"\n") {
		t.Fatal("missing column helper between function definitions")
	}
	if want := fmt.Sprintf("\n#line 7 %q\n", path); !strings.HasSuffix(beforeSecond, want) {
		t.Errorf("expected %q directly before the second function signature, got:\n%s", want, beforeSecond)
	}
}

func TestColumnAccessCSize(t *testing.T) {
	const fields, few, many = 512, 2, 48
	var record strings.Builder
	record.WriteString("struct Wide {\n")
	for i := range fields {
		fmt.Fprintf(&record, "    f%d: u8\n", i)
	}
	record.WriteString("}\n\n")

	for _, tc := range []struct {
		name, sequence string
		statement      func(int) string
	}{
		{"array element", "[2]", func(int) string { return "ps[0] = ps[1]" }},
		{"slice element", "[]", func(int) string { return "ps[0] = ps[1]" }},
		{"slice field", "[]", func(int) string { return "ps[0].f511 = 0" }},
		{"distinct slice fields", "[]", func(i int) string { return fmt.Sprintf("ps[0].f%d = 0", fields-1-i) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			size := func(accesses int) int {
				var source strings.Builder
				source.WriteString(record.String())
				fmt.Fprintf(&source, "fn update(ps: mut soa %sWide) {\n", tc.sequence)
				for i := range accesses {
					fmt.Fprintln(&source, "    "+tc.statement(i))
				}
				source.WriteString("}\n\nfn main() {}\n")
				return len(translateConstantData(t, source.String()))
			}
			if growth := size(many) - size(few); growth > 1024*(many-few) {
				t.Errorf("%d additional accesses grew the C by %d bytes", many-few, growth)
			}
		})
	}
}
