package cgen

import (
	"fmt"
	"strings"
	"testing"
)

func TestFeatureMacrosBeforeHeaders(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"with external", "extern \"send\" fn send(x: i32)\n\nfn main() {}\n"},
		{"without external", "fn main() {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if _, d, err := Translate(parse(t, tc.source), "features.chi", false, &out); d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			code := "\n" + out.String()
			firstInclude := strings.Index(code, "#include ")
			if firstInclude < 0 {
				t.Fatal("generated C has no includes")
			}
			for _, macro := range []string{"_POSIX_C_SOURCE", "_DEFAULT_SOURCE", "_DARWIN_C_SOURCE"} {
				define := "\n#define " + macro + " "
				if count := strings.Count(code, define); count != 1 {
					t.Errorf("%s is defined %d times, want 1", macro, count)
				}
				if !strings.Contains(code[:firstInclude], define) {
					t.Errorf("%s is missing before the first include", macro)
				}
			}
		})
	}
}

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
