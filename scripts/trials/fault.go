package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// fault is one change of the source: New stands for the bytes from Start to End.
type fault struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function"`
	Change   string `json:"change"`
	Text     string `json:"text"` // the line, without the space around it
	Start    int    `json:"-"`
	End      int    `json:"-"`
	New      string `json:"-"`
}

func (f fault) String() string { return fmt.Sprintf("%s:%d: %s: %s", f.File, f.Line, f.Change, f.Text) }

// key names the fault in equal.txt, without its line number, which other
// changes move.
func (f fault) key() string {
	return strings.Join([]string{f.File, f.Function, f.Change, f.Text}, " | ")
}

func (f fault) apply(source []byte) []byte {
	return []byte(string(source[:f.Start]) + f.New + string(source[f.End:]))
}

var operators = map[token.Token]token.Token{
	token.LSS: token.LEQ, token.LEQ: token.LSS, token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.EQL: token.NEQ, token.NEQ: token.EQL, token.LAND: token.LOR, token.LOR: token.LAND,
	token.ADD: token.SUB, token.SUB: token.ADD,
}

// findFaults lists the possible faults in the files under directories that are
// not tests, in the order of paths and places.
func findFaults(root string, directories []string) ([]fault, error) {
	var faults []fault
	for _, directory := range directories {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			found, err := faultsOf(filepath.ToSlash(name), source)
			faults = append(faults, found...)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return faults, nil
}

func faultsOf(name string, source []byte) ([]fault, error) {
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(source), "\n")
	var faults []fault
	keys := make(map[string]int)
	for _, decl := range tree.Decls {
		function, ok := decl.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		add := func(from, to token.Pos, change, text string) {
			// PositionFor without //line comments gives the place in this file.
			start, end := files.PositionFor(from, false), files.PositionFor(to, false)
			f := fault{File: name, Line: start.Line, Function: function.Name.Name, Change: change,
				Text: strings.TrimSpace(lines[start.Line-1]), Start: start.Offset, End: end.Offset, New: text}
			// Equal lines of a function, or two places in one line, are told
			// apart by their order.
			key := f.key()
			if keys[key]++; keys[key] > 1 {
				f.Change += fmt.Sprintf(" (%d)", keys[key])
			}
			faults = append(faults, f)
		}
		ast.Inspect(function.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BinaryExpr:
				if op, ok := operators[n.Op]; ok {
					add(n.OpPos, n.OpPos+token.Pos(len(n.Op.String())), n.Op.String()+" to "+op.String(), op.String())
				}
			case *ast.BasicLit:
				if v, err := strconv.ParseUint(n.Value, 0, 32); n.Kind == token.INT && err == nil {
					add(n.Pos(), n.End(), n.Value+" plus 1", strconv.FormatUint(v+1, 10))
				}
			case *ast.Ident:
				if n.Name == "true" {
					add(n.Pos(), n.End(), "true to false", "false")
				} else if n.Name == "false" {
					add(n.Pos(), n.End(), "false to true", "true")
				}
			case *ast.IfStmt:
				// The operands stay in use, so this compiles.
				from, to := files.PositionFor(n.Cond.Pos(), false).Offset, files.PositionFor(n.Cond.End(), false).Offset
				add(n.Cond.Pos(), n.Cond.End(), "condition never holds", "("+string(source[from:to])+") && false")
			case *ast.ExprStmt:
				add(n.Pos(), n.End(), "statement left out", "")
			case *ast.AssignStmt:
				if n.Tok != token.DEFINE {
					add(n.Pos(), n.End(), "statement left out", "")
				}
			}
			return true
		})
	}
	return faults, nil
}

func shuffle(faults []fault, seed uint64) {
	rand.New(rand.NewPCG(seed, 0)).Shuffle(len(faults), func(i, j int) { faults[i], faults[j] = faults[j], faults[i] })
}

// knownFaults are the keys in equal.txt: faults that change no meaning.
type knownFaults []string

func readKnown(path string) (knownFaults, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var known knownFaults
	reason := false
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			reason = false
		case strings.HasPrefix(line, "#"):
			reason = true
		case !reason:
			return nil, fmt.Errorf("%s:%d: no comment with a reason above the entry", path, i+1)
		case strings.Count(line, " | ") < 3:
			return nil, errors.New(path + ": not an entry: " + line)
		default:
			known = append(known, line)
		}
	}
	return known, nil
}

// remove returns the faults that are not known, and the entries that match none.
func (known knownFaults) remove(all []fault) (faults []fault, stale []string) {
	used := make(map[string]bool, len(known))
	for _, key := range known {
		used[key] = false
	}
	for _, f := range all {
		if _, ok := used[f.key()]; ok {
			used[f.key()] = true
		} else {
			faults = append(faults, f)
		}
	}
	for _, key := range known {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	return faults, stale
}
