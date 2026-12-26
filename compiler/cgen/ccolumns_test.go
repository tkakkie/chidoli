package cgen

import (
	"fmt"
	"regexp"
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
	t.Run("straight transfer limit", func(t *testing.T) {
		testColumnAccessCSize(t, 64, 30)
	})
	t.Run("wide layout table", func(t *testing.T) {
		testColumnAccessCSize(t, 4096, 25)
	})
}

func testColumnAccessCSize(t *testing.T, fields, sizeRatio int) {
	t.Helper()
	const few, many = 2, 48
	var record strings.Builder
	record.WriteString("struct Wide {\n")
	types := [...]string{"u8", "u16", "u32", "u8", "u64"}
	for i := range fields {
		fmt.Fprintf(&record, "    f%d: %s\n", i, types[i%len(types)])
	}
	record.WriteString("}\n\n")
	empty := len(translateConstantData(t, "fn main() {}\n"))

	for _, tc := range []struct {
		name, sequence string
		statement      func(int) string
	}{
		{"array element", "[2]", func(int) string { return "ps[0] = ps[1]" }},
		{"slice element", "[]", func(int) string { return "ps[0] = ps[1]" }},
		{"slice field", "[]", func(int) string { return fmt.Sprintf("ps[0].f%d = 0", fields-1) }},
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
				code := translateConstantData(t, source.String())
				// Declarations and helper bodies grow linearly with field count.
				if growth := len(code) - empty; growth > sizeRatio*source.Len() {
					t.Errorf("C grew by %d bytes for %d source bytes", growth, source.Len())
				}
				if tc.name == "slice field" || tc.name == "distinct slice fields" {
					if strings.Contains(code, "_fields[] = {") {
						t.Error("direct slice field access emitted a whole-row layout table")
					}
				}
				return len(code)
			}
			if growth := size(many) - size(few); growth > 1024*(many-few) {
				t.Errorf("%d additional accesses grew the C by %d bytes", many-few, growth)
			}
		})
	}
}

func TestColumnTransferLimits(t *testing.T) {
	for _, tc := range []struct {
		fields int
		typ    string
		helper bool
	}{
		{4, "u8", false}, {4, "f32", false}, {5, "u8", true}, {16, "u8", true},
		{16, "u16", true}, {17, "u16", true}, {64, "u16", true}, {65, "u16", true},
	} {
		t.Run(fmt.Sprintf("%d-%s", tc.fields, tc.typ), func(t *testing.T) {
			var source strings.Builder
			source.WriteString("struct Row {\n")
			for i := range tc.fields {
				fmt.Fprintf(&source, "    f%d: %s\n", i, tc.typ)
			}
			source.WriteString(`}

fn update_array(rows: mut soa [3]Row) {
    rows[2] = rows[1]
}

fn update_slice(rows: mut soa []Row) {
    rows[2] = rows[1]
}

fn main() {}
`)
			code := translateConstantData(t, source.String())
			for _, sequence := range []string{"soa", "cols"} {
				for _, op := range []string{"read", "write"} {
					pattern := fmt.Sprintf(`(?m)^(.*)void chd_%s_[0-9]+_%s\([^\n]*\) \{\n([^}]*)`, sequence, op)
					definition := regexp.MustCompile(pattern).FindStringSubmatch(code)
					if (definition != nil) != tc.helper {
						t.Errorf("%s %s helper present = %t, want %t", sequence, op, definition != nil, tc.helper)
						continue
					}
					if !tc.helper {
						continue
					}
					wantPrefix := noinlinePrefix
					if tc.fields <= 16 {
						wantPrefix = functionPrefix + "inline "
					}
					if definition[1] != wantPrefix {
						t.Errorf("%s %s helper prefix = %q, want %q", sequence, op, definition[1], wantPrefix)
					}
					loop := fmt.Sprintf("for (int f = 0; f < %d; ++f)", tc.fields)
					wantLoop := tc.fields > 64
					if got := strings.Contains(definition[2], loop); got != wantLoop {
						t.Errorf("%s %s helper has %d-field loop = %t, want %t", sequence, op, tc.fields, got, wantLoop)
					}
				}
			}
		})
	}
}
