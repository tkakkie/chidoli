package cgen

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func (g *generator) fieldName(t check.Type, name string) string {
	if t.VectorWidth() != 0 {
		return name
	}
	if g.abi.seen[t] {
		return abiName(name)
	}
	return user(name)
}

func (g *generator) vectorOperator(op lexer.Token, t check.Type, a, b string, leftVector, rightVector bool) string {
	r := g.storage(op.Position, t, "")
	g.vectorComponents(op, t, r, a, b, leftVector, rightVector)
	return r
}

func (g *generator) vectorComponents(op lexer.Token, t check.Type, r, a, b string, leftVector, rightVector bool) {
	for i := range t.VectorWidth() {
		field, _ := g.program.Field(t, i)
		left, right := a, b
		if leftVector {
			left = cLvalue(a).member(field).load()
		}
		if rightVector {
			right = cLvalue(b).member(field).load()
		}
		value := "-" + left
		if b != "" {
			value = left + " " + string(op.Kind) + " " + right
		}
		g.emit(op.Position, "%s", cLvalue(r).member(field).store(value))
	}
}

func (g *generator) dotCode(at lexer.Position, scalar, vector check.Type, a, b string) string {
	var sum string
	for i := range vector.VectorWidth() {
		field, _ := g.program.Field(vector, i)
		product := cLvalue(a).member(field).load() + " * " + cLvalue(b).member(field).load()
		if i == 0 {
			sum = product
		} else {
			sum = fmt.Sprintf("(%s + %s)", sum, product)
		}
	}
	return g.storage(at, scalar, sum)
}

func (g *generator) crossCode(at lexer.Position, t check.Type, a, b string) string {
	r := g.storage(at, t, "")
	for i := range t.VectorWidth() {
		out, _ := g.program.Field(t, i)
		j, _ := g.program.Field(t, (i+1)%3)
		k, _ := g.program.Field(t, (i+2)%3)
		left, right := cLvalue(a), cLvalue(b)
		value := fmt.Sprintf("%s * %s - %s * %s", left.member(j).load(), right.member(k).load(),
			left.member(k).load(), right.member(j).load())
		g.emit(at, "%s", cLvalue(r).member(out).store(value))
	}
	return r
}

func (g *generator) swizzleCode(at lexer.Position, t check.Type, base, swizzle string) string {
	r := g.storage(at, t, "")
	for i := range len(swizzle) {
		out, _ := g.program.Field(t, i)
		g.emit(at, "%s", cLvalue(r).member(out).store(cLvalue(base).member(swizzle[i:i+1]).load()))
	}
	return r
}
