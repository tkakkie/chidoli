package cgen

import (
	"fmt"
	"strings"
	"testing"
)

// 27.6. Test every listed word and both suffix rules, including their overlap.
func TestABIFieldAndParameterNames(t *testing.T) {
	const words = `alignas alignof and_eq asm assert auto bitand bitor bool break case char compl complex const constexpr continue default do double else enum errno extern false float for fpclassify goto if imaginary inline int
isfinite isgreater isgreaterequal isinf isless islessequal islessgreater isnan isnormal isunordered kill_dependency linux long math_errhandling noreturn not_eq nullptr offsetof or_eq register restrict return
setjmp short signbit signed sizeof static static_assert stderr stdin stdout struct switch thread_local true typedef typeof typeof_unqual union unix unsigned va_arg va_copy va_end va_start void volatile while xor xor_eq`
	type names struct{ reserved, suffix, neighbor string }
	cases := []names{
		{"atomic_flag", "__", "atomix_flag"},
		{"atomic_size_t", "__", "atomic"},
		{"uint8_t", "_", "uint8_t0"},
	}
	for _, word := range strings.Fields(words) {
		cases = append(cases, names{word, "_", word + "0"})
	}
	for _, tc := range cases {
		if got, want := abiName(tc.reserved), tc.reserved+tc.suffix; got != want {
			t.Errorf("abiName(%q) = %q, want %q", tc.reserved, got, want)
		}
		if got := abiName(tc.neighbor); got != tc.neighbor {
			t.Errorf("abiName(%q) = %q, want unchanged", tc.neighbor, got)
		}
	}
}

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
		{"PRIX", "PRIY"},
		{"PRIa", "PRI0"},
		{"SCNX", "SCNY"},
		{"SCNz", "SCNZ"},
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
			tree := parse(t, source)
			var out, header strings.Builder
			if _, d, err := Translate(tree, "tags.chi", false, &out); d != nil || err != nil {
				t.Fatalf("translate: %v, %v", d, err)
			}
			if d, err := WriteHeader(tree, &header); d != nil || err != nil {
				t.Fatalf("header: %v, %v", d, err)
			}
			for _, tag := range []string{"struct_" + tc.reserved, tc.neighbor} {
				for _, c := range []string{out.String(), header.String()} {
					if !strings.Contains(c, "\nstruct "+tag+" {\n") ||
						!strings.Contains(c, "const struct "+tag+" *") {
						t.Errorf("missing definition or external parameter for struct %s", tag)
					}
				}
			}
		})
	}
}
