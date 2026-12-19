package check

import "github.com/tkakkie/chidoli/compiler/ast"

// TestBuiltinCodeRejectsMissingBorrow injects inconsistent private facts.
// Adapt its pointer-based setup here so the generator only sees handles.
func analyzeForTranslation(tree *ast.Program) (Program, *Diagnostics) {
	return AnalyzeForTranslation(tree)
}

type cGenerator struct {
	generator
	program   Program
	typeNames map[*checkedType]string
}

func (g *cGenerator) cType(t *checkedType) string {
	g.generator.program = g.program
	g.generator.typeNames = make(map[Type]string, len(g.typeNames))
	for key, name := range g.typeNames {
		g.generator.typeNames[Type{key}] = name
	}
	return g.generator.cType(Type{t})
}

func (g *cGenerator) callCode(call *ast.Call, t *checkedType) string {
	return g.generator.callCode(call, Type{t})
}
