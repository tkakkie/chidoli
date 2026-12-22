package cgen

import (
	"fmt"
	"strings"
	"testing"
)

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
