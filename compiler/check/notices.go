package check

import (
	"fmt"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// The order is the stop-code order required by 12.10.
var listedChecks = [...]struct {
	mask runtimeChecks
	text string
}{
	{overflowCheck, "overflow check"},
	{zeroCheck, "zero check"},
	{shiftCheck, "shift check"},
	{conversionCheck, "conversion check"},
	{boundsCheck, "bounds check"},
}

// Notice is one line of successful check output, without the source path.
type Notice struct {
	lexer.Position
	Text string
}

// Notices uses the original tokens to report copies, checks and type layouts in source order.
func Notices(program *ast.Program, tokens []lexer.Token, includeChecks, includeLayout bool) ([]Notice, *Diagnostics) {
	c, diagnostic := analyzeAll(program)
	if diagnostic != nil {
		return nil, diagnostic
	}
	var layouts map[lexer.Position][]Notice
	if includeLayout {
		layouts = c.layoutNotices(program)
	}
	copies := make(map[lexer.Position]*checkedType)
	for at, typ := range c.declarationCopies {
		copies[at] = typ
	}
	var plans map[lexer.Position]runtimeChecks
	if includeChecks {
		plans = make(map[lexer.Position]runtimeChecks)
	}
	// A copy site has one notice, using the largest size across bodies (24.8).
	addCopies := func(body *Body) {
		for at, symbolic := range body.copies {
			typ := body.concrete(symbolic)
			if prev := copies[at]; prev == nil || prev.size < typ.size {
				copies[at] = typ
			}
		}
	}
	for _, body := range c.bodies {
		if len(body.fn.TypeParams) == 0 {
			addCopies(body)
		}
		if includeChecks {
			for at, checks := range body.checks {
				plans[at] |= checks
			}
		}
	}
	for _, use := range c.functionUses {
		addCopies(use.generic.body)
	}
	var notices []Notice
	for _, token := range tokens {
		at := token.Position
		notices = append(notices, layouts[at]...)
		if typ := copies[at]; typ != nil {
			notices = append(notices, Notice{at, fmt.Sprintf("copy of %d bytes", typ.size)})
		}
		if remaining := plans[at]; remaining != 0 {
			for _, check := range listedChecks {
				if remaining&check.mask != 0 {
					notices = append(notices, Notice{at, check.text})
				}
			}
		}
	}
	return notices, nil
}
