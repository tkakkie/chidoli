package check

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// 5.6 and 21.2. Exercise all positive length residues, plus zero.
func TestColumnArraySizeByResidue(t *testing.T) {
	var source strings.Builder
	source.WriteString("struct Row {\n    first: u8\n    second: u16\n    third: u8\n    last: u64\n}\n\nfn g(\n")
	for n := range 17 {
		fmt.Fprintf(&source, "    p%d: ref soa [%d]Row,\n", n, n)
	}
	source.WriteString(") {}\n\nfn main() {}\n")
	tree := parse(t, source.String())
	c, diagnostic := analyze(tree)
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	fn := tree.Decls[1].(*ast.Function)
	for n, p := range fn.Params {
		layout := columnLayout{length: int64(n), align: 1}
		for _, typ := range []string{"u8", "u16", "u8", "u64"} {
			layout.add(primitives[typ])
		}
		assertLayout(t, fmt.Sprintf("soa [%d]Row", n), c.Body(fn).types[p.Type],
			roundUp(layout.end, layout.align), layout.align, 2)
	}
}

// 5.5, 5.6 and 21.2. An invalid row must be diagnosed before its
// column layout is used, even when the array has no rows.
func TestColumnArrayInvalidRow(t *testing.T) {
	for _, tc := range []struct {
		name, field, code string
		line, column      int // from the line of the struct
	}{
		{"empty", "", "E4013", 0, 8},
		{"unknown field type", "    value: Unknown\n", "E3001", 1, 12},
		{"oversized field", "    value: [16777217]u8\n", "E4012", 1, 12},
		{"direct cycle", "    value: Row\n", "E4011", 0, 8},
		{"column array cycle", "    value: soa [2]Row\n", "E4011", 0, 8},
	} {
		row := "struct Row {\n" + tc.field + "}\n\n"
		for _, length := range []int{3, 0} {
			use := fmt.Sprintf("struct Uses {\n    rows: soa [%d]Row\n}\n\n", length)
			for _, order := range []struct {
				name, source string
				line         int
			}{
				{"before", use + row, 5},
				{"after", row + use, 1},
			} {
				t.Run(fmt.Sprintf("%s/length %d/%s", tc.name, length, order.name), func(t *testing.T) {
					_, ds := analyzeAll(parse(t, order.source+"fn main() {}\n"))
					want := lexer.Position{Line: int32(order.line + tc.line), Column: int32(tc.column)}
					if ds == nil || ds.Code != tc.code || ds.Position != want || len(ds.Rest) != 0 || ds.More != 0 {
						t.Fatalf("got diagnostics %+v, want only %s at %v", ds, tc.code, want)
					}
				})
			}
		}
	}
}

func TestColumnArraySizeOverflow(t *testing.T) {
	const source = `struct Wide {
    first: u64
}

fn main() {}
`
	c, diagnostic := analyze(parse(t, source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	var reported []lexer.Diagnostic
	c.report = func(d lexer.Diagnostic) { reported = append(reported, d) }
	at := lexer.Position{Line: 5, Column: 17}
	row := c.records[c.names[declarationKey{name: "Wide"}]]
	result := c.arrayLayout(at, math.MaxInt64, row, true)
	want := []lexer.Diagnostic{{Position: at, Code: "E4012", Message: "type exceeds 16 MiB"}}
	if result.size != 0 || !slices.Equal(reported, want) {
		t.Fatalf("size %d, diagnostics %v; want size 0 and %v", result.size, reported, want)
	}
}

// 5.5, 5.6, 5.11 and 14.3: fixed layouts do not depend on element layout.
func TestFixedTypeLayouts(t *testing.T) {
	for i, names := range [][]string{
		{"bool", "i8", "u8"},
		{"i16", "u16"},
		{"i32", "u32", "f32"},
		{"i64", "u64", "f64"},
	} {
		for _, name := range names {
			size := int64(1 << i)
			assertLayout(t, name, primitives[name], size, size, 0)
		}
	}
	c := newChecker(&ast.Program{}, nil)
	assertLayout(t, "distinct f64", newDistinctType(primitives["f64"]), 8, 8, 0)
	assertLayout(t, "str", stringType, 16, 8, 0)
	for _, name := range []string{"u8", "f64"} {
		t.Run("[1]"+name, func(t *testing.T) {
			elem := c.array(lexer.Position{}, 1, primitives[name])
			assertLayout(t, "slice", newSliceType(elem), 16, 8, 0)
			assertLayout(t, "list", newListType(elem), 24, 8, 0)
			assertLayout(t, "pool", newPoolType(elem), 40, 8, 0)
			assertLayout(t, "handle", c.handle(elem), 12, 4, 0)
		})
	}
}

// 5.5, 5.6 and 5.11: padding, offsets and the tag-only representation.
func TestAggregateTypeLayouts(t *testing.T) {
	const source = `struct Padded {
    first: u8
    wide: i64
    last: [0]i64
}

struct Managed {
    first: u8
    pool: Pool[Padded]
    last: u8
}

union Tagged {
    Empty
    Bytes([9]u8)
    Wide(f64)
}

union TagOnly {
    First
    Second
}

fn main() {}
`
	c, diagnostic := analyze(parse(t, source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	padded := c.records[c.names[declarationKey{name: "Padded"}]]
	managed := c.records[c.names[declarationKey{name: "Managed"}]]
	assertLayout(t, "Padded", padded, 24, 8, 2)
	assertLayout(t, "Managed", managed, 56, 8, 1)
	if !slices.Equal(padded.fieldOffsets, []int64{0, 8, 16}) {
		t.Errorf("Padded field offsets = %v, want [0 8 16]", padded.fieldOffsets)
	}
	if !slices.Equal(managed.fieldOffsets, []int64{0, 8, 48}) {
		t.Errorf("Managed field offsets = %v, want [0 8 48]", managed.fieldOffsets)
	}
	zero := c.types[padded.record.Fields[2].Type]
	assertLayout(t, "[0]i64", zero, 1, 1, 1)
	at := lexer.Position{}
	bytes := c.array(at, 9, primitives["u8"])
	assertLayout(t, "[9]u8", bytes, 9, 1, 1)
	assertLayout(t, "[3]i64", c.array(at, 3, primitives["i64"]), 24, 8, 1)
	for _, tc := range []struct {
		name                string
		typ                 *checkedType
		size, align, offset int64
		depth               int
	}{
		{"Tagged", c.records[c.names[declarationKey{name: "Tagged"}]], 24, 8, 8, 2},
		{"TagOnly", c.records[c.names[declarationKey{name: "TagOnly"}]], 4, 4, 0, 1},
		{"Option[u8]", c.tagged(at, primitives["u8"], nil), 8, 4, 4, 1},
		{"Result[[9]u8, f64]", c.tagged(at, bytes, primitives["f64"]), 24, 8, 8, 2},
	} {
		assertLayout(t, tc.name, tc.typ, tc.size, tc.align, tc.depth)
		if tc.typ.payloadOffset != tc.offset {
			t.Errorf("%s payload offset = %d, want %d", tc.name, tc.typ.payloadOffset, tc.offset)
		}
	}
}

// 5.5 and 5.11: handle arguments get their layout after the containing struct.
func TestDeferredTypeLayouts(t *testing.T) {
	const source = `struct Cell {
    value: i64
    next: Handle[Option[Cell]]
    pair: Handle[[2]Cell]
}

fn main() {}
`
	c, diagnostic := analyze(parse(t, source))
	if diagnostic != nil {
		t.Fatal(diagnostic.Format("test.chi"))
	}
	cell := c.records[c.names[declarationKey{name: "Cell"}]]
	// Read the original argument types held by the handles after analysis.
	option := c.types[cell.record.Fields[1].Type].elem
	assertLayout(t, "Option[Cell]", option, 40, 8, 2)
	if option.payloadOffset != 8 {
		t.Errorf("Option[Cell] payload offset = %d, want 8", option.payloadOffset)
	}
	array := c.types[cell.record.Fields[2].Type].elem
	assertLayout(t, "[2]Cell", array, 64, 8, 2)
}

// 5.6: arrays and tagged values accept the exact limits and reject one more.
func TestTypeLayoutLimits(t *testing.T) {
	var diagnostics []lexer.Diagnostic
	c := newChecker(&ast.Program{}, func(d lexer.Diagnostic) {
		diagnostics = append(diagnostics, d)
	})
	at := lexer.Position{Line: 1, Column: 2}
	u8 := primitives["u8"]
	assertLayout(t, "array at size limit", c.array(at, 16_777_216, u8), 16_777_216, 1, 1)
	assertLayout(t, "oversized array", c.array(at, 16_777_217, u8), 0, 0, 0)
	last := c.array(at, 16_777_212, u8)
	assertLayout(t, "option at size limit", c.tagged(at, last, nil), 16_777_216, 4, 2)
	// The unpadded size exceeds the limit by one before tail padding.
	excess := c.array(at, 16_777_213, u8)
	assertLayout(t, "oversized option", c.tagged(at, excess, nil), 0, 0, 0)
	deep := u8
	for range 999 {
		deep = c.array(at, 1, deep)
	}
	array := c.array(at, 1, deep)
	assertLayout(t, "array at depth limit", array, 1, 1, 1000)
	assertLayout(t, "overdepth zero-length array", c.array(at, 0, array), 0, 0, 0)
	result := c.tagged(at, u8, deep)
	assertLayout(t, "result at depth limit", result, 8, 4, 1000)
	assertLayout(t, "overdepth result", c.tagged(at, u8, array), 0, 0, 0)
	want := []lexer.Diagnostic{
		{Position: at, Code: "E4012", Message: "type exceeds 16 MiB"},
		{Position: at, Code: "E4012", Message: "type exceeds 16 MiB"},
		{Position: at, Code: "E4012", Message: "type depth exceeds 1,000"},
		{Position: at, Code: "E4012", Message: "type depth exceeds 1,000"},
	}
	if !slices.Equal(diagnostics, want) {
		t.Errorf("diagnostics = %+v, want %+v", diagnostics, want)
	}
}

func assertLayout(t *testing.T, name string, typ *checkedType, size, align int64, depth int) {
	t.Helper()
	if typ.size != size || typ.align != align || typ.depth != depth {
		t.Errorf("%s layout = (%d, %d, %d), want (%d, %d, %d)",
			name, typ.size, typ.align, typ.depth, size, align, depth)
	}
}
