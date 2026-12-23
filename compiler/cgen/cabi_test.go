package cgen

import (
	"fmt"
	"strings"
	"testing"
)

// 27.6. Check both reserved tags and nearby names that keep their spelling.
func TestExternalStructTags(t *testing.T) {
	for _, tc := range []struct{ reserved, neighbor string }{
		{"BUFSIZ", "BUFSIZE"},
		{"EOF", "Eof"},
		{"I", "Ii"},
		{"INFINITY", "Infinity"},
		{"NAN", "NaN"},
		{"NULL", "Null"},
		{"WEOF", "WEOFX"},
		{"E0", "E"},
		{"EA", "Ea"},
		{"SIGA", "SIGa"},
		{"SIGZ", "SIG"},
		{"PRIX", "PRIA"},
		{"PRIa", "PRI0"},
		{"SCNX", "SCNA"},
		{"SCNz", "SCN"},
	} {
		t.Run(tc.reserved, func(t *testing.T) {
			source := fmt.Sprintf(`struct %[1]s {
    value: f32
}

struct %[2]s {
    value: f32
}

extern "send" fn send(x: ref %[1]s, y: ref %[2]s)

fn main() {}
`, tc.reserved, tc.neighbor)
			var out strings.Builder
			if _, d, err := Translate(parse(t, source), "tags.chi", false, &out); d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			for _, tag := range []string{"struct_" + tc.reserved, tc.neighbor} {
				if !strings.Contains(out.String(), "\nstruct "+tag+" {\n") ||
					!strings.Contains(out.String(), "const struct "+tag+" *") {
					t.Errorf("missing definition or external parameter for struct %s", tag)
				}
			}
		})
	}
}
