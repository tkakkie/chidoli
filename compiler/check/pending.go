package check

import (
	"slices"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

func pendingSyntax(tree *ast.Program) *lexer.Diagnostic {
	return pending(tree, true)
}

func pendingFlow(tree *ast.Program) *lexer.Diagnostic {
	return pending(tree, false)
}

// Both temporary gates report the first unsupported construct in source order.
func pending(tree *ast.Program, beforeCheck bool) *lexer.Diagnostic {
	var marked map[string]bool
	if beforeCheck {
		marked = make(map[string]bool)
		seen := make(map[string]bool)
		for _, decl := range tree.Decls {
			switch n := decl.(type) {
			case *ast.Function:
				if !seen[n.Name.Text] && !predeclared(n.Name.Text) {
					for _, param := range n.Params {
						if param.Mode.Kind != "" {
							marked[n.Name.Text] = true
							break
						}
					}
				}
				seen[n.Name.Text] = true
			case *ast.Struct:
				seen[n.Name.Text] = true
			case *ast.Binding:
				seen[n.Name.Text] = true
			default:
				panic("unexpected declaration")
			}
		}
	}
	stack := []ast.Node{tree}
	for len(stack) != 0 {
		last := len(stack) - 1
		node := stack[last]
		stack = stack[:last]
		var feature string
		at := node
		// The worklist holds pointers to complete AST nodes.
		// exhaustiveness: omit At *At ExprAt *ExprAt
		// exhaustiveness: omit Arena Argument ArrayLiteral ArrayType Assign Binary Binding Block Call CallStmt
		// exhaustiveness: omit Field FieldInit For Function Group If Index Jump ListType Literal Member
		// exhaustiveness: omit Name NamedType Program SliceType Struct StructLiteral Unary
		switch n := node.(type) {
		case nil, *ast.Name:
		case *ast.Program:
			for _, decl := range n.Decls {
				stack = append(stack, decl)
			}
		case *ast.Function:
			for i := range n.Params {
				stack = append(stack, &n.Params[i])
			}
			stack = append(stack, n.Result, n.Body)
		case *ast.Struct:
			for i := range n.Fields {
				stack = append(stack, &n.Fields[i])
			}
		case *ast.Member:
			if !beforeCheck && n.Mode.Kind != "" {
				feature, at = "parameter modes", ast.At(n.Mode.Position)
			}
			stack = append(stack, n.Type)
		case *ast.Binding:
			stack = append(stack, n.Type, n.Value)
		case *ast.NamedType:
			if !beforeCheck && (n.Name.Text == "str" || n.Name.Text == "Arena") {
				feature = n.Name.Text
			}
		case *ast.ArrayType:
			stack = append(stack, n.Length, n.Elem)
		case *ast.SliceType:
			if !beforeCheck {
				feature = "slice types"
			}
			stack = append(stack, n.Elem)
		case *ast.ListType:
			if !beforeCheck {
				feature = "list types"
			}
			stack = append(stack, n.Elem)
		case *ast.Block:
			for _, stmt := range n.Stmts {
				stack = append(stack, stmt)
			}
		case *ast.Assign:
			stack = append(stack, n.Target, n.Value)
		case *ast.CallStmt:
			stack = append(stack, n.Call)
		case *ast.If:
			stack = append(stack, n.Cond, n.Then)
			if n.ElseIf != nil {
				stack = append(stack, n.ElseIf)
			}
			if n.Else != nil {
				stack = append(stack, n.Else)
			}
		case *ast.For:
			stack = append(stack, n.Start, n.End, n.Cond, n.Body)
		case *ast.Arena:
			if !beforeCheck {
				feature = "arena statements"
			}
			stack = append(stack, n.Capacity, n.Body)
		case *ast.Jump:
			stack = append(stack, n.Value)
		case *ast.Literal:
			if !beforeCheck && n.Token.Kind == lexer.String {
				feature = "string literals"
			}
		case *ast.Group:
			stack = append(stack, n.Value)
		case *ast.Unary:
			stack = append(stack, n.Value)
		case *ast.Binary:
			stack = append(stack, n.Left, n.Right)
		case *ast.Call:
			if beforeCheck {
				switch {
				case pendingBuiltin(n.Callee.Text):
					feature = n.Callee.Text
				case marked[n.Callee.Text]:
					feature = "parameter modes"
				}
			}
			for i := range n.Args {
				stack = append(stack, &n.Args[i])
			}
		case *ast.Argument:
			if beforeCheck && n.Mut.Line != 0 {
				feature = "mut arguments"
			}
			stack = append(stack, n.Value)
		case *ast.ArrayLiteral:
			for _, elem := range n.Elems {
				stack = append(stack, elem)
			}
		case *ast.StructLiteral:
			for i := range n.Fields {
				stack = append(stack, &n.Fields[i])
			}
		case *ast.FieldInit:
			stack = append(stack, n.Value)
		case *ast.Field:
			stack = append(stack, n.Base)
		case *ast.Index:
			stack = append(stack, n.Base, n.Index)
		default:
			panic("unexpected syntax in pending gate")
		}
		if feature != "" {
			return &lexer.Diagnostic{Position: at.Position(), Code: "E2001", Message: feature + " not implemented yet"}
		}
		slices.Reverse(stack[last:])
	}
	return nil
}

func pendingBuiltin(name string) bool {
	switch name {
	case "alloc_zeroed", "alloc_filled", "alloc_list", "append", "clear", "copy_string", "is_utf8":
		return true
	default:
		return false
	}
}
