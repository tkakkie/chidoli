package main

import (
	"testing"

	"github.com/tkakkie/chidoli/compiler/check"
)

func TestNoAllocImportedExtern(t *testing.T) {
	const source = `import work

@noalloc
fn main() {
    work.step()
}

@noalloc
fn indirect() {
    work.bridge()
}
`
	const work = `pub extern "step" fn step()

pub fn bridge() {
    step()
}
`
	for _, tc := range []struct {
		name, mark string
	}{
		{"marked", "@noalloc\n"},
		{"unmarked", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeModules(t, map[string]string{"main": source, "work": tc.mark + work})
			program, diagnostic, err := loadProgram(path, []byte(source), nil)
			if err != nil || diagnostic != nil {
				t.Fatalf("loading: %v, %v", diagnostic, err)
			}
			_, d := check.AnalyzeForTranslation(program.tree)
			if tc.mark != "" {
				if d != nil {
					t.Fatal(d.Format(path))
				}
				return
			}
			if d == nil || len(d.Rest) != 1 || d.More != 0 {
				t.Fatalf("got %+v, want two diagnostics", d)
			}
			const directHelp = "Mark its declaration with `@noalloc` if the C function takes no memory from the system."
			if d.Code != "E5018" || d.Line != 5 || d.Column != 10 || d.Help != directHelp {
				t.Errorf("direct call: got %+v, want E5018 at 5:10 with help %q", d.Diagnostic, directHelp)
			}
			const indirectHelp = "`work.bridge` calls `work.step`."
			if indirect := d.Rest[0]; indirect.Code != "E5018" || indirect.Line != 10 || indirect.Column != 10 || indirect.Help != indirectHelp {
				t.Errorf("indirect call: got %+v, want E5018 at 10:10 with help %q", indirect, indirectHelp)
			}
		})
	}
}
