package cgen

import (
	"bufio"
	"fmt"
	"io"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

// WriteHeader checks the program and writes its external C declarations (27.6).
func WriteHeader(tree *ast.Program, dst io.Writer) (*check.Diagnostics, error) {
	program, diagnostic := check.AnalyzeForTranslation(tree)
	if diagnostic != nil {
		return diagnostic, nil
	}
	abi := newCABI(tree, &program)
	out := bufio.NewWriter(dst)
	out.WriteString("#ifndef CHIDOLI_HEADER\n#define CHIDOLI_HEADER\n#include <stdbool.h>\n#include <stdint.h>\n")

	seen := make(map[string]bool)
	var externs []*ast.Extern
	emit := func(t check.Type) { abi.emitType(out, t) }
	for _, e := range program.Externals() {
		symbol := string(e.Symbol.Value)
		if seen[symbol] {
			continue
		}
		seen[symbol] = true
		externs = append(externs, e)
		abi.collectExternal(e, emit)
	}
	for _, e := range externs {
		result, pointer := abiResult(program.Resolve(e.Result))
		name := string(e.Symbol.Value) + "(" + abi.parameters(e, true) + ")"
		fmt.Fprintf(out, "%s;\n", abi.declaration(result, name, pointer, false))
	}
	out.WriteString("#endif\n")
	return nil, out.Flush()
}
