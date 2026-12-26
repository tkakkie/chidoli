package tests

import (
	"fmt"
	"strings"
	"testing"
)

const maxPrintBlockSize = 64

type printBlockStat struct {
	maxDirectPrintRun int
	maxDirectPrintLn  int
	maxLoopPrints     int
	maxLoopLn         int
	maxFuncPrints     int
	maxFuncLn         int
	maxFuncName       string
}

// scanPrintBlocks finds the largest consecutive run of direct print statements
// in any block, the largest number of prints in any loop body, and the largest
// number of prints in any function.
func scanPrintBlocks(src string) printBlockStat {
	type frame struct {
		kind        string // "fn", "for", "block"
		name        string
		line        int
		directRun   int
		totalPrints int
	}
	var st printBlockStat
	var stack []frame
	lines := strings.Split(src, "\n")

	for i, raw := range lines {
		ln := i + 1
		t := strings.TrimSpace(raw)
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		isPrint := strings.HasPrefix(t, "print(") || strings.HasPrefix(t, "defer print(")
		if len(stack) > 0 {
			top := &stack[len(stack)-1]
			if isPrint {
				top.directRun++
				if top.directRun > st.maxDirectPrintRun {
					st.maxDirectPrintRun = top.directRun
					st.maxDirectPrintLn = ln
				}
				for j := range stack {
					stack[j].totalPrints++
				}
			} else if !strings.Contains(t, "{") && !strings.HasPrefix(t, "}") {
				top.directRun = 0
			}
		}

		opens := strings.Count(t, "{")
		closes := strings.Count(t, "}")
		if strings.HasPrefix(t, "}") && closes > 0 {
			closes--
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.kind == "for" && f.totalPrints > st.maxLoopPrints {
					st.maxLoopPrints = f.totalPrints
					st.maxLoopLn = f.line
				}
				if f.kind == "fn" && f.totalPrints > st.maxFuncPrints {
					st.maxFuncPrints = f.totalPrints
					st.maxFuncLn = f.line
					st.maxFuncName = f.name
				}
			}
		}
		for k := 0; k < opens; k++ {
			f := frame{kind: "block", line: ln}
			if k == 0 {
				switch {
				case strings.HasPrefix(t, "fn "):
					f.kind = "fn"
					rest := strings.TrimPrefix(t, "fn ")
					if idx := strings.IndexAny(rest, "( "); idx >= 0 {
						f.name = rest[:idx]
					}
				case strings.HasPrefix(t, "for "):
					f.kind = "for"
				}
			}
			stack = append(stack, f)
		}
		for k := 0; k < closes; k++ {
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.kind == "for" && f.totalPrints > st.maxLoopPrints {
					st.maxLoopPrints = f.totalPrints
					st.maxLoopLn = f.line
				}
				if f.kind == "fn" && f.totalPrints > st.maxFuncPrints {
					st.maxFuncPrints = f.totalPrints
					st.maxFuncLn = f.line
					st.maxFuncName = f.name
				}
			}
		}
	}
	return st
}

func TestRandomPrintBlockBound(t *testing.T) {
	seeds := []uint64{1, 42, 3322, 100, 2025, 7777}
	count := 100
	checked := 0
	for _, seed := range seeds {
		for idx := 0; idx < count; idx++ {
			src := generateRandomProgram(seed, idx)
			checked++
			got := scanPrintBlocks(src)
			if got.maxDirectPrintRun > maxPrintBlockSize {
				t.Errorf("seed=%d idx=%d: direct print run of %d at line %d exceeds bound %d (maxFunc=%s:%d)",
					seed, idx, got.maxDirectPrintRun, got.maxDirectPrintLn, maxPrintBlockSize, got.maxFuncName, got.maxFuncPrints)
			}
			if got.maxLoopPrints > maxPrintBlockSize {
				t.Errorf("seed=%d idx=%d: loop body has %d prints at line %d, exceeds bound %d (maxFunc=%s:%d)",
					seed, idx, got.maxLoopPrints, got.maxLoopLn, maxPrintBlockSize, got.maxFuncName, got.maxFuncPrints)
			}
		}
	}
	t.Logf("checked %d generated programs against print bound %d", checked, maxPrintBlockSize)
}

func TestRandomPrintBlockBoundSeed3322Idx44(t *testing.T) {
	src := generateRandomProgram(3322, 44)
	got := scanPrintBlocks(src)
	t.Logf("seed=3322 idx=44: len=%d lines=%d maxDirectPrintRun=%d (line %d) maxLoopPrints=%d (line %d) maxFuncPrints=%d (%s line %d)",
		len(src), strings.Count(src, "\n")+1, got.maxDirectPrintRun, got.maxDirectPrintLn,
		got.maxLoopPrints, got.maxLoopLn, got.maxFuncPrints, got.maxFuncName, got.maxFuncLn)
	if got.maxDirectPrintRun > maxPrintBlockSize || got.maxLoopPrints > maxPrintBlockSize {
		t.Fatalf("%s", fmt.Sprintf("exceeds bound %d", maxPrintBlockSize))
	}
}
