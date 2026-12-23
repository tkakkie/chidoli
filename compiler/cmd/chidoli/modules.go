package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
	"github.com/tkakkie/chidoli/compiler/parser"
)

const maxModules = 1024

type programSource struct {
	tree   *ast.Program
	tokens []lexer.Token
	files  []sourceFile
}

type sourceFile struct {
	path  string
	info  os.FileInfo
	sum   [sha256.Size]byte
	index lexer.FileIndex
}

func (p programSource) recordHash() string {
	hash := sha256.New()
	for _, file := range p.files {
		fmt.Fprintf(hash, "%x", file.sum)
		if file.index != 0 {
			fmt.Fprintf(hash, " %s", p.tree.Modules[file.index].Name)
		}
		fmt.Fprintln(hash)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func loadProgram(path string, mainSource []byte, mainInfo os.FileInfo) (programSource, *check.Diagnostics, error) {
	tree := &ast.Program{Modules: []ast.Module{{Path: path}}}
	program := programSource{tree: tree}
	dir, _ := filepath.Split(path)
	var files map[string]bool
	var missing []bool
	byName := make(map[string]lexer.FileIndex)
	bytesLeft, tokensLeft := lexer.MaxSourceBytes, lexer.MaxTokens
	for i := 0; i < len(tree.Modules); i++ {
		file := lexer.FileIndex(i)
		module := tree.Modules[i]
		source := mainSource
		info := mainInfo
		if i != 0 {
			if !files[module.Name+".chi"] {
				missing = append(missing, true)
				continue
			}
			var err error
			source, info, err = readSourceLimit(module.Path, bytesLeft)
			if err != nil {
				return program, nil, fmt.Errorf("cannot read %q: %q", module.Path, err.Error())
			}
		}
		missing = append(missing, false)
		program.files = append(program.files, sourceFile{module.Path, info, sha256.Sum256(source), file})
		tokens, count, diagnostic := lexer.ScanModule(source, file, bytesLeft, tokensLeft)
		if diagnostic != nil {
			return program, check.FileDiagnostic(tree, diagnostic), nil
		}
		tree.Modules[i].Lines = tokens[len(tokens)-1].Line
		bytesLeft -= len(source)
		tokensLeft -= count
		moduleTree, diagnostic := parser.ParseModule(tokens, tree.ExprCount, func(d *ast.Import) *lexer.Diagnostic {
			name := d.Name.Text
			if !builtin.Importable(name) {
				return nil
			}
			importPath := dir + name + ".chi"
			target, exists := byName[name]
			switch {
			case importPath == path:
				target = 0
			case exists:
			case len(tree.Modules) == maxModules:
				return &lexer.Diagnostic{Position: d.Name.Position, Code: "E9001", Message: "program exceeds 1,024 modules"}
			default:
				target = lexer.FileIndex(len(tree.Modules))
				byName[name] = target
				tree.Modules = append(tree.Modules, ast.Module{Name: name, Path: importPath})
			}
			if tree.Imports == nil {
				tree.Imports = make(map[*ast.Import]ast.ImportTarget)
			}
			tree.Imports[d] = ast.ImportTarget{File: target}
			return nil
		})
		if diagnostic != nil {
			return program, check.FileDiagnostic(tree, diagnostic), nil
		}
		if i == 0 {
			tree.At = moduleTree.At
		}
		tree.Decls = append(tree.Decls, moduleTree.Decls...)
		tree.ExprCount = moduleTree.ExprCount
		tree.TokenCount += moduleTree.TokenCount
		program.tokens = append(program.tokens, tokens...)
		if len(moduleTree.Public) != 0 {
			if tree.Public == nil {
				tree.Public = make(map[ast.Decl]bool)
			}
			maps.Copy(tree.Public, moduleTree.Public)
		}
		if files == nil && len(tree.Imports) != 0 {
			searchDir := dir
			if searchDir == "" {
				searchDir = "."
			}
			var err error
			files, err = moduleFiles(searchDir)
			if err != nil {
				return program, nil, fmt.Errorf("cannot read module directory %q: %q", searchDir, err.Error())
			}
		}
	}
	for d, target := range tree.Imports {
		target.Missing = missing[target.File] || target.File == 0 && !files[d.Name.Text+".chi"]
		tree.Imports[d] = target
	}
	return program, nil, nil
}

// A directory scan supplies exact names even if the filesystem folds case.
// Keep only names that could be imported and avoid sorting unrelated entries.
func moduleFiles(path string) (map[string]bool, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	files := make(map[string]bool)
	for {
		names, err := dir.Readdirnames(128)
		for _, entry := range names {
			if name, ok := strings.CutSuffix(entry, ".chi"); ok && len(name) <= 255 && builtin.Importable(name) {
				files[entry] = true
			}
		}
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
