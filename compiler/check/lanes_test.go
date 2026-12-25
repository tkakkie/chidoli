package check

import (
	"strings"
	"testing"
)

func TestLanePairHelpWithExpectedType(t *testing.T) {
	const prefix = `fn main() {
    let v: f32x4 = zeroed()
    let x: f32 = 2.0
    `
	for _, expression := range []string{
		"let w: f32x4 = @x + v",
		"let w: f32 = @v * x",
		"let w: f32x8 = 2.0 / @v",
	} {
		t.Run(expression, func(t *testing.T) {
			source, at := marked(t, prefix+expression+"\n}\n")
			_, ds := analyzeAll(parse(t, source))
			if ds == nil || ds.Code != "E4001" || ds.Position != at ||
				!strings.Contains(ds.Help, "f32x4 = filled(x)") {
				t.Fatalf("expected E4001 and spreading help at %v, got %+v", at, ds)
			}
		})
	}
}
