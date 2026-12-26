package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// layoutPos is a 1-based position in the text of a program (13.1).
type layoutPos struct {
	line int
	col  int
}

type layoutStructEntry struct {
	name     string
	pos      layoutPos
	fields   []genField
	fieldPos []layoutPos
	isPool   []bool // true for Pool[T] fields (size 40, alignment 8, rule 5.11)
}

type layoutUnionEntry struct {
	name    string
	pos     layoutPos
	cases   []genCase
	casePos []layoutPos
}

type layoutSoaEntry struct {
	arrLen int
	elem   genType
	pos    layoutPos
}

type genLayoutModel struct {
	structs     []genStruct
	unions      []genUnion
	structDecls []layoutStructEntry
	unionDecls  []layoutUnionEntry
	soaUses     []layoutSoaEntry
}

var (
	layoutDeclRe = regexp.MustCompile(`^(struct|union) (\w+) \{$`)
	layoutSoaRe  = regexp.MustCompile(`\bsoa \[([0-9]+|g_len)\](\w+)`)
)

// newLayoutModel takes the types from the generator, and from the text of the
// program only where they stand: a declaration has one member on each line,
// and a column array type is where the text names it first. gLen is the value
// of the constant g_len.
func newLayoutModel(src string, structs []genStruct, unions []genUnion, gLen int) (genLayoutModel, error) {
	m := genLayoutModel{structs: structs, unions: unions}
	seen := map[string]bool{} // length and element of a column array type
	members := func(line, n int) []layoutPos {
		ps := make([]layoutPos, n)
		for i := range ps {
			ps[i] = layoutPos{line: line + 1 + i, col: len("    ") + 1}
		}
		return ps
	}
	for i, text := range strings.Split(src, "\n") {
		line := i + 1
		if d := layoutDeclRe.FindStringSubmatch(text); d != nil {
			pos := layoutPos{line: line, col: len(d[1]) + 2}
			if d[1] == "union" {
				k := slices.IndexFunc(unions, func(u genUnion) bool { return u.name == d[2] })
				if k < 0 {
					return m, fmt.Errorf("line %d: the generator has no union %s", line, d[2])
				}
				m.unionDecls = append(m.unionDecls, layoutUnionEntry{d[2], pos, unions[k].cases, members(line, len(unions[k].cases))})
				continue
			}
			var fields []genField
			var isPool []bool
			if k := slices.IndexFunc(structs, func(s genStruct) bool { return s.name == d[2] }); k >= 0 {
				fields = structs[k].fields
				isPool = make([]bool, len(fields))
			} else if d[2] == "PWorld" { // emitPoolStructDecl
				fields = []genField{
					{name: "items"}, {name: "nums"},
					{name: "tag", typ: genType{kind: gkPrim, prim: intPrims[3]}},
					{name: "active", typ: genType{kind: gkPrim, prim: boolPrim}},
				}
				isPool = []bool{true, true, false, false}
			} else {
				return m, fmt.Errorf("line %d: the generator has no struct %s", line, d[2])
			}
			m.structDecls = append(m.structDecls, layoutStructEntry{d[2], pos, fields, members(line, len(fields)), isPool})
		}
		for _, at := range layoutSoaRe.FindAllStringSubmatchIndex(text, -1) {
			length, name := text[at[2]:at[3]], text[at[4]:at[5]]
			if length == "g_len" {
				length = strconv.Itoa(gLen)
			}
			if seen[length+name] {
				continue
			}
			seen[length+name] = true
			n, err := strconv.Atoi(length)
			if err != nil {
				return m, err
			}
			var elem genType
			if k := slices.IndexFunc(structs, func(s genStruct) bool { return s.name == name }); k >= 0 {
				elem = genType{kind: gkStruct, structIdx: k}
			} else if v, ok := strings.CutPrefix(name, "Vec"); ok && len(v) == 1 && v >= "2" && v <= "4" {
				elem = genType{kind: gkVec, vecLen: int(v[0] - '0')}
			} else {
				return m, fmt.Errorf("line %d: the generator has no struct %s", line, name)
			}
			m.soaUses = append(m.soaUses, layoutSoaEntry{n, elem, layoutPos{line: line, col: at[0] + 1}})
		}
	}
	return m, nil
}

type layoutCoverage struct {
	structWithPadding      int
	structWithInnerPadding int
	unionWithPayload       int
	unionWithoutPayload    int
	unionWithEmptyCase     int
	nestedStruct           int
	columnArray            int
	poolStruct             int
}

func (c *layoutCoverage) add(o layoutCoverage) {
	c.structWithPadding += o.structWithPadding
	c.structWithInnerPadding += o.structWithInnerPadding
	c.unionWithPayload += o.unionWithPayload
	c.unionWithoutPayload += o.unionWithoutPayload
	c.unionWithEmptyCase += o.unionWithEmptyCase
	c.nestedStruct += o.nestedStruct
	c.columnArray += o.columnArray
	c.poolStruct += o.poolStruct
}

type layoutGroup struct {
	pos   layoutPos
	lines []string
}

// expectedLayoutLines computes the exact 12.11 layout lines for a structured
// random program from its generator model alone.
func expectedLayoutLines(m genLayoutModel, filePath string) ([]string, layoutCoverage) {
	var groups []layoutGroup
	var cov layoutCoverage

	for _, sd := range m.structDecls {
		var off, sumFieldSizes int64
		var maxAlign int64 = 1
		hasInnerPad := false
		hasNested := false
		hasPool := false
		fieldLines := make([]string, len(sd.fields))
		for i, f := range sd.fields {
			var fs, fa int64
			if sd.isPool[i] {
				// 5.11, 12.11: Pool[T] field counts with size 40 and alignment 8.
				fs, fa = 40, 8
				hasPool = true
			} else {
				fs, fa = f.typ.layout(m.structs, m.unions...)
				if f.typ.kind == gkStruct {
					hasNested = true
				}
			}
			if fa > maxAlign {
				maxAlign = fa
			}
			aligned := alignUp(off, fa)
			if aligned > off {
				hasInnerPad = true
			}
			fieldLines[i] = fmt.Sprintf("%s:%d:%d:   field %s: offset %d, size %d",
				filePath, sd.fieldPos[i].line, sd.fieldPos[i].col, f.name, aligned, fs)
			off = aligned + fs
			sumFieldSizes += fs
		}
		totalSize := alignUp(off, maxAlign)
		padding := totalSize - sumFieldSizes
		if padding > 0 {
			cov.structWithPadding++
		}
		if hasInnerPad {
			cov.structWithInnerPadding++
		}
		if hasNested {
			cov.nestedStruct++
		}
		if hasPool {
			cov.poolStruct++
		}
		header := fmt.Sprintf("%s:%d:%d: struct %s: size %d, alignment %d, padding %d",
			filePath, sd.pos.line, sd.pos.col, sd.name, totalSize, maxAlign, padding)
		groups = append(groups, layoutGroup{
			pos:   sd.pos,
			lines: append([]string{header}, fieldLines...),
		})
	}

	for _, ud := range m.unionDecls {
		var maxPaySize, maxPayAlign int64
		hasAnyPayload := false
		hasAnyEmpty := false
		paySizes := make([]int64, len(ud.cases))
		for i, c := range ud.cases {
			if c.hasPayload {
				hasAnyPayload = true
				ps, pa := c.payload.layout(m.structs, m.unions...)
				paySizes[i] = ps
				if ps > maxPaySize {
					maxPaySize = ps
				}
				if pa > maxPayAlign {
					maxPayAlign = pa
				}
			} else {
				hasAnyEmpty = true
			}
		}
		var totalSize, align, payOff, padding int64
		if !hasAnyPayload {
			totalSize, align, padding = 4, 4, 0
			cov.unionWithoutPayload++
		} else {
			cov.unionWithPayload++
			align = maxPayAlign
			if align < 4 {
				align = 4
			}
			payOff = alignUp(4, maxPayAlign)
			totalSize = alignUp(payOff+maxPaySize, align)
			padding = totalSize - 4 - maxPaySize
		}
		if hasAnyEmpty {
			cov.unionWithEmptyCase++
		}
		caseLines := make([]string, len(ud.cases))
		for i, c := range ud.cases {
			if c.hasPayload {
				caseLines[i] = fmt.Sprintf("%s:%d:%d:   case %s: offset %d, size %d",
					filePath, ud.casePos[i].line, ud.casePos[i].col, c.name, payOff, paySizes[i])
			} else {
				caseLines[i] = fmt.Sprintf("%s:%d:%d:   case %s: no payload",
					filePath, ud.casePos[i].line, ud.casePos[i].col, c.name)
			}
		}
		header := fmt.Sprintf("%s:%d:%d: union %s: size %d, alignment %d, padding %d",
			filePath, ud.pos.line, ud.pos.col, ud.name, totalSize, align, padding)
		groups = append(groups, layoutGroup{
			pos:   ud.pos,
			lines: append([]string{header}, caseLines...),
		})
	}

	for _, su := range m.soaUses {
		cov.columnArray++
		fields := elemFields(su.elem, m.structs)
		var off, sumColSizes int64
		var maxAlign int64 = 1
		colLines := make([]string, len(fields))
		for i, f := range fields {
			var cs, ca int64
			if su.arrLen == 0 {
				// 5.5, 21.2: [0]F has size 1, alignment 1.
				cs, ca = 1, 1
			} else {
				fs, fa := f.typ.layout(m.structs, m.unions...)
				cs, ca = int64(su.arrLen)*fs, fa
			}
			if ca > maxAlign {
				maxAlign = ca
			}
			aligned := alignUp(off, ca)
			colLines[i] = fmt.Sprintf("%s:%d:%d:   column %s: offset %d, size %d",
				filePath, su.pos.line, su.pos.col, f.name, aligned, cs)
			off = aligned + cs
			sumColSizes += cs
		}
		totalSize := alignUp(off, maxAlign)
		padding := totalSize - sumColSizes
		header := fmt.Sprintf("%s:%d:%d: soa [%d]%s: size %d, alignment %d, padding %d",
			filePath, su.pos.line, su.pos.col, su.arrLen, su.elem.name(m.structs, m.unions...), totalSize, maxAlign, padding)
		groups = append(groups, layoutGroup{
			pos:   su.pos,
			lines: append([]string{header}, colLines...),
		})
	}

	// 12.11: groups are in the order of the position of their first line.
	slices.SortFunc(groups, func(a, b layoutGroup) int {
		if a.pos.line != b.pos.line {
			return a.pos.line - b.pos.line
		}
		return a.pos.col - b.pos.col
	})

	var out []string
	for _, g := range groups {
		out = append(out, g.lines...)
	}
	return out, cov
}

var (
	copyLineRe   = regexp.MustCompile(`^: copy of [1-9][0-9]* bytes$`)
	layoutHeadRe = regexp.MustCompile(`^([1-9][0-9]*):([1-9][0-9]*)(: .*)$`)
)

// compareLayoutOutput checks stdout from `chidoli check --layout` against the
// expected 12.11 layout lines. The 12.7 copy lines for fileName are not
// compared, but must stand between the groups, in the order of position.
func compareLayoutOutput(fileName, stdout string, wantLines []string) error {
	var gotLines []string
	if stdout != "" {
		if !strings.HasSuffix(stdout, "\n") {
			return fmt.Errorf("stdout does not end with newline: %q", stdout)
		}
		var last layoutPos
		inGroup := false
		for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
			rest, ok := strings.CutPrefix(line, fileName+":")
			m := layoutHeadRe.FindStringSubmatch(rest)
			if !ok || m == nil {
				return fmt.Errorf("line without a position in %s: %q", fileName, line)
			}
			isCopy := copyLineRe.MatchString(m[3])
			if !isCopy {
				gotLines = append(gotLines, line)
			}
			if strings.HasPrefix(m[3], ":   ") { // a field, case or column
				if !inGroup {
					return fmt.Errorf("line apart from its group: %q", line)
				}
				continue
			}
			inGroup = !isCopy
			l, _ := strconv.Atoi(m[1])
			c, _ := strconv.Atoi(m[2])
			if l < last.line || l == last.line && c < last.col {
				return fmt.Errorf("line not in the order of position: %q", line)
			}
			last = layoutPos{line: l, col: c}
		}
	}
	if !slices.Equal(gotLines, wantLines) {
		return fmt.Errorf("layout lines mismatch (got %d lines, want %d lines):\n%s",
			len(gotLines), len(wantLines),
			diffOutput(strings.Join(wantLines, "\n")+"\n", strings.Join(gotLines, "\n")+"\n"))
	}
	return nil
}

// layoutIndices returns the structured program indices that TestRandomLayout
// checks for cfg (rule 12.11). When !cfg.hasOnly and cfg.count is 1 or 2, the
// first structured index (2) is included so the test never passes with 0 programs.
func layoutIndices(cfg randomConfig) (indices []int, skip bool) {
	if cfg.hasOnly {
		if cfg.only%2 != 0 || cfg.only%8 == 0 {
			return nil, true
		}
		return []int{cfg.only}, false
	}
	for i := 0; i < cfg.count; i++ {
		if i%2 == 0 && i%8 != 0 {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		indices = []int{2}
	}
	return indices, false
}

// TestRandomLayout checks rule 12.11 (and 5.5, 5.11, 21.2) by running
// `chidoli check --layout` on structured random programs and comparing the
// output against the layout computed from the generator's own declarations.
// The generator makes no struct field of a union type, and no field or payload
// of type Option or Result; TestRandomLayoutModel has struct fields of union type.
func TestRandomLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random layout tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	const compilerDir = "../compiler/cmd/chidoli"
	requireImplDir(t, "compiler", compilerDir)
	compBin := buildImpl(t, compilerDir, "chidoli")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout}
	ver := compilerVersion(t)

	indices, skip := layoutIndices(cfg)
	if skip {
		t.Skipf("index %d is not a structured random program", cfg.only)
	}

	var totCov layoutCoverage
	progs := make([]string, len(indices))
	wants := make([][]string, len(indices))
	withLines := 0
	for k, idx := range indices {
		src, st := generateRandomProgramWithStatsForVersion(cfg.seed, idx, ver)
		fileName := fmt.Sprintf("rand_%d.chi", idx)
		model, err := newLayoutModel(src, st.structs, st.unions, st.gLen)
		if err != nil {
			t.Fatalf("seed=%d index=%d: %v\nprogram:\n%s", cfg.seed, idx, err, src)
		}
		want, cov := expectedLayoutLines(model, fileName)
		progs[k] = src
		wants[k] = want
		if len(want) > 0 {
			withLines++
		}
		totCov.add(cov)
	}

	// Rule 12.11: never pass silently without comparing enough programs.
	minCompared := 1
	if !cfg.hasOnly && cfg.count >= defaultRandomCount {
		minCompared = 5
	}
	if len(indices) == 0 || withLines < minCompared {
		t.Fatalf("structured programs with layout lines = %d (indices=%d), want >= %d (seed=%d, count=%d)",
			withLines, len(indices), minCompared, cfg.seed, cfg.count)
	}

	t.Run("compare", func(t *testing.T) {
		for k, idx := range indices {
			t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
				t.Parallel()
				workDir := t.TempDir()
				fileName := fmt.Sprintf("rand_%d.chi", idx)
				if err := os.WriteFile(filepath.Join(workDir, fileName), []byte(progs[k]), 0o644); err != nil {
					t.Fatalf("writing %s: %v", fileName, err)
				}
				res := compRunner.execCmd(workDir, compBin, "check", "--layout", fileName)
				if err := compRunner.checkExecOK(res, 0, "check --layout", nil); err != nil {
					t.Fatalf("seed=%d index=%d: %v\nprogram:\n%s", cfg.seed, idx, err, progs[k])
				}
				if res.stderr != "" {
					t.Fatalf("seed=%d index=%d: check --layout wrote stderr: %q\nprogram:\n%s", cfg.seed, idx, res.stderr, progs[k])
				}
				if err := compareLayoutOutput(fileName, res.stdout, wants[k]); err != nil {
					t.Fatalf("seed=%d index=%d: %v\nprogram:\n%s", cfg.seed, idx, err, progs[k])
				}
			})
		}
	})

	t.Logf("layout coverage over %d structured programs (with_lines=%d, seed=%d, count=%d): "+
		"struct_with_padding=%d, struct_with_inner_padding=%d, nested_struct=%d, "+
		"pool_struct=%d, union_with_payload=%d, union_with_empty_case=%d, "+
		"union_without_payload=%d, column_array=%d",
		len(indices), withLines, cfg.seed, cfg.count,
		totCov.structWithPadding, totCov.structWithInnerPadding, totCov.nestedStruct,
		totCov.poolStruct, totCov.unionWithPayload, totCov.unionWithEmptyCase,
		totCov.unionWithoutPayload, totCov.columnArray)

	// With few programs, another seed can miss one of these.
	if !cfg.hasOnly && cfg.seed == defaultRandomSeed && cfg.count >= defaultRandomCount {
		if totCov.structWithInnerPadding == 0 {
			t.Errorf("no struct with padding inside appeared across %d structured programs", len(indices))
		}
		if totCov.unionWithPayload == 0 {
			t.Errorf("no union with payloads appeared across %d structured programs", len(indices))
		}
		if totCov.unionWithEmptyCase == 0 {
			t.Errorf("no union empty case appeared across %d structured programs", len(indices))
		}
		if totCov.unionWithoutPayload == 0 {
			t.Errorf("no union without payloads appeared across %d structured programs", len(indices))
		}
		if totCov.nestedStruct == 0 {
			t.Errorf("no nested struct appeared across %d structured programs", len(indices))
		}
		if totCov.columnArray == 0 {
			t.Errorf("no column array appeared across %d structured programs", len(indices))
		}
	}
}

// TestRandomLayoutFilter checks that compareLayoutOutput ignores 12.7 copy
// lines and rejects any line that is neither a 12.7 copy line nor an expected
// 12.11 layout line.
func TestRandomLayoutFilter(t *testing.T) {
	t.Parallel()
	const fn = "rand_2.chi"
	want := []string{
		"rand_2.chi:1:8: struct S0: size 8, alignment 4, padding 3",
		"rand_2.chi:2:5:   field f0: offset 0, size 1",
		"rand_2.chi:3:5:   field f1: offset 4, size 4",
	}
	withCopies := strings.Join([]string{
		want[0],
		want[1],
		want[2],
		"rand_2.chi:10:13: copy of 16 bytes",
		"rand_2.chi:22:9: copy of 1 bytes",
	}, "\n") + "\n"
	if err := compareLayoutOutput(fn, withCopies, want); err != nil {
		t.Fatalf("valid output with 12.7 copy lines rejected: %v", err)
	}
	badOutputs := []struct {
		name string
		out  string
	}{
		{"extra_check_line", withCopies + "rand_2.chi:25:12: bounds check\n"},
		{"extra_unknown_line", withCopies + "rand_2.chi:25:12: unexpected\n"},
		{"copy_wrong_file", withCopies + "other.chi:10:13: copy of 16 bytes\n"},
		{"copy_inside_group", strings.Join([]string{want[0], "rand_2.chi:1:8: copy of 16 bytes", want[1], want[2]}, "\n") + "\n"},
		{"copy_before_its_place", "rand_2.chi:10:13: copy of 16 bytes\n" + strings.Join(want, "\n") + "\n"},
		{"copies_out_of_order", withCopies + "rand_2.chi:10:13: copy of 16 bytes\n"},
		{"copy_zero_bytes", withCopies + "rand_2.chi:10:13: copy of 0 bytes\n"},
		{"missing_newline", strings.TrimSuffix(withCopies, "\n")},
	}
	for _, tc := range badOutputs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := compareLayoutOutput(fn, tc.out, want); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

// TestRandomLayoutModel checks the model against the example of 12.11, with
// a union without payloads and a second place of the same array type.
func TestRandomLayoutModel(t *testing.T) {
	t.Parallel()
	const src = `struct Tile {
    kind: u8
    height: f32
}

union Shape {
    Circle(f64)
    Nothing
}

union Side {
    Left
    Right
}

struct Mark {
    side: Side
    shape: Shape
}

fn main() {
    let tiles: soa [3]Tile = zeroed()
    let more: soa [g_len]Tile = zeroed()
}
`
	u8 := genType{kind: gkPrim, prim: intPrims[4]}
	f32 := genType{kind: gkPrim, prim: floatPrims[0]}
	f64 := genType{kind: gkPrim, prim: floatPrims[1]}
	m, err := newLayoutModel(src,
		[]genStruct{
			{name: "Tile", fields: []genField{{"kind", u8}, {"height", f32}}},
			{name: "Mark", fields: []genField{
				{"side", genType{kind: gkUnion, unionIdx: 1}},
				{"shape", genType{kind: gkUnion, unionIdx: 0}},
			}},
		},
		[]genUnion{
			{name: "Shape", cases: []genCase{{name: "Circle", hasPayload: true, payload: f64}, {name: "Nothing"}}},
			{name: "Side", cases: []genCase{{name: "Left"}, {name: "Right"}}},
		}, 3)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := expectedLayoutLines(m, "a.chi")
	want := []string{
		"a.chi:1:8: struct Tile: size 8, alignment 4, padding 3",
		"a.chi:2:5:   field kind: offset 0, size 1",
		"a.chi:3:5:   field height: offset 4, size 4",
		"a.chi:6:7: union Shape: size 16, alignment 8, padding 4",
		"a.chi:7:5:   case Circle: offset 8, size 8",
		"a.chi:8:5:   case Nothing: no payload",
		"a.chi:11:7: union Side: size 4, alignment 4, padding 0",
		"a.chi:12:5:   case Left: no payload",
		"a.chi:13:5:   case Right: no payload",
		"a.chi:16:8: struct Mark: size 24, alignment 8, padding 4",
		"a.chi:17:5:   field side: offset 0, size 4",
		"a.chi:18:5:   field shape: offset 8, size 16",
		"a.chi:22:16: soa [3]Tile: size 16, alignment 4, padding 1",
		"a.chi:22:16:   column kind: offset 0, size 3",
		"a.chi:22:16:   column height: offset 4, size 12",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRandomLayoutSmallCount(t *testing.T) {
	t.Parallel()
	for _, count := range []int{1, 2, 3, 20} {
		indices, skip := layoutIndices(randomConfig{seed: defaultRandomSeed, count: count})
		if skip || len(indices) == 0 {
			t.Errorf("count=%d: got indices=%v skip=%v, want at least 1 structured index", count, indices, skip)
		}
		for _, idx := range indices {
			if idx%2 != 0 || idx%8 == 0 {
				t.Errorf("count=%d: index %d is not a structured program", count, idx)
			}
		}
	}
}
