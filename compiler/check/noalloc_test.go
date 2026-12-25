package check

import (
	"fmt"
	"strings"
	"testing"
)

func TestNoAllocShortestHelp(t *testing.T) {
	const source = `@noalloc
fn main() {
    choose()
}

fn choose() {
    longer()
    first()
    second()
}

fn longer() {
    first()
}

fn second() {
    arena storage(64) {}
}

fn first() {
    arena storage(64) {}
}
`
	for range 10 {
		d := Check(parse(t, source))
		if d == nil || d.Code != "E5018" || d.Line != 3 || d.Column != 5 {
			t.Fatalf("got %+v, want E5018 at choose", d)
		}
		if want := "`choose` calls `first`, which calls `arena`."; d.Help != want {
			t.Fatalf("help = %q, want %q", d.Help, want)
		}
	}
}

func TestNoAllocEarliestSite(t *testing.T) {
	const prefix = `@noalloc
fn main() {
    longer()
`
	const suffix = `}

fn longer() {
    shorter()
}

fn shorter() {
    arena storage(64) {}
}
`
	const wantHelp = "`longer` calls `shorter`, which calls `arena`."
	for _, tc := range []struct {
		name      string
		laterSite string
	}{
		{"before_shorter_call", "    shorter()\n"},
		{"before_local_arena", "    arena local(64) {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Rules 29.3 and 17 select the earliest anchor in the marked function.
			d := Check(parse(t, prefix+tc.laterSite+suffix))
			if d == nil || d.Code != "E5018" {
				t.Fatalf("got %+v, want E5018", d)
			}
			if d.Line != 3 || d.Column != 5 {
				t.Errorf("E5018 at %d:%d, want 3:5 (longer)", d.Line, d.Column)
			}
			if d.Help != wantHelp {
				t.Errorf("help = %q, want %q", d.Help, wantHelp)
			}
		})
	}
}

func TestNoAllocDeepChain(t *testing.T) {
	const functions = 100_000
	var source strings.Builder
	source.WriteString("@noalloc\nfn main() {\n    step0()\n}\n")
	for i := range functions - 1 {
		fmt.Fprintf(&source, "fn step%d() {\n    step%d()\n}\n", i, i+1)
	}
	fmt.Fprintf(&source, "fn step%d() {\n    arena storage(64) {}\n}\n", functions-1)
	d := Check(parse(t, source.String()))
	if d == nil || d.Code != "E5018" || d.Line != 3 || d.Column != 5 {
		t.Fatalf("got %+v, want E5018 at step0", d)
	}
	for _, part := range []string{"`step0`", "`step3`", "…", "`step99996`", "`step99999`", "`arena`"} {
		if !strings.Contains(d.Help, part) {
			t.Errorf("help %q lacks %s", d.Help, part)
		}
	}
	if strings.Count(d.Help, "`") != 2*9 {
		t.Errorf("help should contain eight function names and arena, got %q", d.Help)
	}
}

func TestNoAllocHelpChainLength(t *testing.T) {
	for _, tc := range []struct {
		names string
		want  string
	}{
		{"abcdwxyz", "`a` calls `b`, which calls `c`, which calls `d`, which calls `w`, which calls `x`, which calls `y`, which calls `z`, which calls `arena`."},
		{"abcdewxyz", "`a` calls `b`, which calls `c`, which calls `d`, which calls …, which calls `w`, which calls `x`, which calls `y`, which calls `z`, which calls `arena`."},
	} {
		t.Run(fmt.Sprint(len(tc.names)), func(t *testing.T) {
			var source strings.Builder
			source.WriteString("@noalloc\nfn main() {\n    a()\n}\n")
			for i := 0; i < len(tc.names)-1; i++ {
				fmt.Fprintf(&source, "\nfn %c() {\n    %c()\n}\n", tc.names[i], tc.names[i+1])
			}
			source.WriteString("\nfn z() {\n    arena storage(64) {}\n}\n")
			d := Check(parse(t, source.String()))
			if d == nil || d.Code != "E5018" || d.Line != 3 || d.Column != 5 {
				t.Fatalf("got %+v, want E5018 at a", d)
			}
			if d.Help != tc.want {
				t.Fatalf("help = %q, want %q", d.Help, tc.want)
			}
		})
	}
}

func TestNoAllocCycleWithoutSource(t *testing.T) {
	const source = `@noalloc
fn update(a: mut Arena, values: mut List[i64]) {
    first(mut a, mut values, 2)
}

fn first(a: mut Arena, values: mut List[i64], n: i64) {
    if n > 0 {
        second(mut a, mut values, n - 1)
    }
}

fn second(a: mut Arena, values: mut List[i64], n: i64) {
    append(mut values, n)
    first(mut a, mut values, n)
}

fn main() {
    arena storage(64) {
        var values: List[i64] = alloc_list(mut storage, 2)
        update(mut storage, mut values)
    }
}
`
	if d := Check(parse(t, source)); d != nil {
		t.Fatal(d)
	}
}

func TestNoAllocDiagnosticLimit(t *testing.T) {
	var source strings.Builder
	source.WriteString("fn main() {}\n")
	for i := range 22 {
		fmt.Fprintf(&source, "@noalloc\nfn step%d() {\n    arena storage(64) {}\n}\n", i)
	}
	_, d := analyzeAll(parse(t, source.String()))
	if d == nil || d.Code != "E5018" || d.Line != 4 || len(d.Rest) != 19 || d.More != 2 {
		t.Fatalf("got %+v, want first 20 diagnostics and 2 omitted", d)
	}
	for i, item := range d.Rest {
		if item.Code != "E5018" || item.Line != int32(8+i*4) || item.Help == "" {
			t.Errorf("unexpected diagnostic %+v", item)
		}
	}
}
