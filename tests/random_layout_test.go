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

func roundUpAlign(n, align int64) int64 {
	if align <= 1 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

// typeSizeAlign computes size and alignment directly from rules 5.5, 5.11, 21.2
// and 22.2 using the generator's type model.
func typeSizeAlign(t genType, structs []genStruct, unions []genUnion) (size, align int64) {
	switch t.kind {
	case gkPrim:
		switch t.prim.name {
		case "i8", "u8", "bool":
			return 1, 1
		case "i16", "u16":
			return 2, 2
		case "i32", "u32", "f32":
			return 4, 4
		case "i64", "u64", "f64":
			return 8, 8
		}
		panic(fmt.Sprintf("layout: unknown primitive %q", t.prim.name))
	case gkVec:
		// 22.2: Vec2/Vec3/Vec4 are structs of 2/3/4 f32 fields.
		return int64(t.vecLen) * 4, 4
	case gkArray:
		// 5.5: [0]T has size 1, alignment 1; [N]T (N > 0) has size N*size(T), alignment align(T).
		if t.arrLen == 0 {
			return 1, 1
		}
		es, ea := typeSizeAlign(*t.elem, structs, unions)
		return int64(t.arrLen) * es, ea
	case gkStruct:
		// 5.5: fields in declaration order, each aligned to its alignment, total rounded up to max alignment.
		var off int64
		align = 1
		for _, f := range structs[t.structIdx].fields {
			fs, fa := typeSizeAlign(f.typ, structs, unions)
			if fa > align {
				align = fa
			}
			off = roundUpAlign(off, fa) + fs
		}
		return roundUpAlign(off, align), align
	case gkUnion:
		var payloads []genType
		for _, c := range unions[t.unionIdx].cases {
			if c.hasPayload {
				payloads = append(payloads, c.payload)
			}
		}
		return taggedUnionSizeAlign(payloads, structs, unions)
	case gkOption:
		return taggedUnionSizeAlign([]genType{*t.elem}, structs, unions)
	case gkResult:
		return taggedUnionSizeAlign([]genType{*t.elem, *t.errTyp}, structs, unions)
	case gkSoaArray:
		// 21.2: same size and alignment as a struct whose fields are [N]F for each field f: F of T.
		fields := elemFields(*t.elem, structs)
		if t.arrLen == 0 {
			return int64(len(fields)), 1
		}
		var off int64
		align = 1
		for _, f := range fields {
			fs, fa := typeSizeAlign(f.typ, structs, unions)
			if fa > align {
				align = fa
			}
			off = roundUpAlign(off, fa) + int64(t.arrLen)*fs
		}
		return roundUpAlign(off, align), align
	}
	unhandledKind("typeSizeAlign", t.kind)
	return 0, 0
}

// taggedUnionSizeAlign computes size and alignment of a union (5.5): 4-byte tag,
// payloads at alignUp(4, maxPayloadAlign), total rounded up to max(4, maxPayloadAlign).
func taggedUnionSizeAlign(payloads []genType, structs []genStruct, unions []genUnion) (size, align int64) {
	if len(payloads) == 0 {
		return 4, 4
	}
	var maxSize, maxAlign int64
	for _, p := range payloads {
		ps, pa := typeSizeAlign(p, structs, unions)
		if ps > maxSize {
			maxSize = ps
		}
		if pa > maxAlign {
			maxAlign = pa
		}
	}
	align = maxAlign
	if align < 4 {
		align = 4
	}
	payOff := roundUpAlign(4, maxAlign)
	return roundUpAlign(payOff+maxSize, align), align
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
				fs, fa = typeSizeAlign(f.typ, m.structs, m.unions)
				if f.typ.kind == gkStruct {
					hasNested = true
				}
			}
			if fa > maxAlign {
				maxAlign = fa
			}
			aligned := roundUpAlign(off, fa)
			if aligned > off {
				hasInnerPad = true
			}
			fieldLines[i] = fmt.Sprintf("%s:%d:%d:   field %s: offset %d, size %d",
				filePath, sd.fieldPos[i].line, sd.fieldPos[i].col, f.name, aligned, fs)
			off = aligned + fs
			sumFieldSizes += fs
		}
		totalSize := roundUpAlign(off, maxAlign)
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
				ps, pa := typeSizeAlign(c.payload, m.structs, m.unions)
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
			payOff = roundUpAlign(4, maxPayAlign)
			totalSize = roundUpAlign(payOff+maxPaySize, align)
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
				fs, fa := typeSizeAlign(f.typ, m.structs, m.unions)
				cs, ca = int64(su.arrLen)*fs, fa
			}
			if ca > maxAlign {
				maxAlign = ca
			}
			aligned := roundUpAlign(off, ca)
			colLines[i] = fmt.Sprintf("%s:%d:%d:   column %s: offset %d, size %d",
				filePath, su.pos.line, su.pos.col, f.name, aligned, cs)
			off = aligned + cs
			sumColSizes += cs
		}
		totalSize := roundUpAlign(off, maxAlign)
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

var copyLineTailRe = regexp.MustCompile(`^[1-9][0-9]*:[1-9][0-9]*: copy of [1-9][0-9]* bytes$`)

func isCopyLine(fileName, line string) bool {
	rest, ok := strings.CutPrefix(line, fileName+":")
	return ok && copyLineTailRe.MatchString(rest)
}

// compareLayoutOutput checks stdout from `chidoli check --layout` against the
// expected 12.11 layout lines. Valid 12.7 copy lines for fileName are ignored;
// any other line must match wantLines in exact order.
func compareLayoutOutput(fileName, stdout string, wantLines []string) error {
	var gotLines []string
	if stdout != "" {
		if !strings.HasSuffix(stdout, "\n") {
			return fmt.Errorf("stdout does not end with newline: %q", stdout)
		}
		for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
			if isCopyLine(fileName, line) {
				continue
			}
			gotLines = append(gotLines, line)
		}
	}
	if !slices.Equal(gotLines, wantLines) {
		return fmt.Errorf("layout lines mismatch (got %d lines, want %d lines):\n%s",
			len(gotLines), len(wantLines),
			diffOutput(strings.Join(wantLines, "\n")+"\n", strings.Join(gotLines, "\n")+"\n"))
	}
	return nil
}

// TestRandomLayout checks rule 12.11 (and 5.5, 5.11, 21.2) by running
// `chidoli check --layout` on structured random programs and comparing the
// output against the layout computed from the generator's own declarations.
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

	var indices []int
	if cfg.hasOnly {
		if cfg.only%2 != 0 || cfg.only%8 == 0 {
			t.Skipf("index %d is not a structured random program", cfg.only)
		}
		indices = []int{cfg.only}
	} else {
		for i := 0; i < cfg.count; i++ {
			if i%2 == 0 && i%8 != 0 {
				indices = append(indices, i)
			}
		}
	}

	var totCov layoutCoverage
	progs := make([]string, len(indices))
	wants := make([][]string, len(indices))
	for k, idx := range indices {
		src, st := generateRandomProgramWithStats(cfg.seed, idx)
		fileName := fmt.Sprintf("rand_%d.chi", idx)
		model, err := newLayoutModel(src, st.structs, st.unions, st.gLen)
		if err != nil {
			t.Fatalf("seed=%d index=%d: %v\nprogram:\n%s", cfg.seed, idx, err, src)
		}
		want, cov := expectedLayoutLines(model, fileName)
		progs[k] = src
		wants[k] = want
		totCov.add(cov)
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

	t.Logf("layout coverage over %d structured programs (seed=%d, count=%d): "+
		"struct_with_padding=%d, struct_with_inner_padding=%d, nested_struct=%d, "+
		"pool_struct=%d, union_with_payload=%d, union_with_empty_case=%d, "+
		"union_without_payload=%d, column_array=%d",
		len(indices), cfg.seed, cfg.count,
		totCov.structWithPadding, totCov.structWithInnerPadding, totCov.nestedStruct,
		totCov.poolStruct, totCov.unionWithPayload, totCov.unionWithEmptyCase,
		totCov.unionWithoutPayload, totCov.columnArray)

	if !cfg.hasOnly && cfg.count >= defaultRandomCount {
		if totCov.structWithInnerPadding == 0 {
			t.Errorf("no struct with padding inside appeared across %d structured programs", len(indices))
		}
		if totCov.unionWithPayload == 0 {
			t.Errorf("no union with payloads appeared across %d structured programs", len(indices))
		}
		if totCov.unionWithEmptyCase == 0 {
			t.Errorf("no union empty case appeared across %d structured programs", len(indices))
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
