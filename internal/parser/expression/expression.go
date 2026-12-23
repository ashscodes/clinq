// Package expression parses query expressions into abstract syntax trees. It
// uses Pratt parsing to determine how operators and their operands are grouped
// according to precedence.
package expression

import (
	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/token"
)

const (
	// maxExpressionDepth limits both parser recursion and the depth of the
	// resulting expression tree.
	maxExpressionDepth = 256

	// prefixBindingPower gives unary operators higher precedence than all
	// binary operators.
	prefixBindingPower = 70
)

// Parse reads a single expression from the current cursor position and returns
// its syntax tree.
//
// It leaves the first token following the expression for the caller. An error
// is returned if the expression is invalid or exceeds the maximum nesting or
// tree depth.
func Parse(c *parser.Cursor) (ast.Expr, error) {
	expr, err := parseExpr(c, 0, 1)
	if err != nil {
		return nil, err
	}

	err = validateTreeDepth(expr)
	if err != nil {
		return nil, err
	}

	return expr, nil
}

// infixPower returns the binding power of a binary operator and reports whether
// it is supported. Higher values give operators greater precedence.
func infixPower(kind token.Kind) (int, bool) {
	switch kind {
	case token.OrOr:
		return 10, true

	case token.AndAnd:
		return 20, true

	case token.EqualEqual, token.NotEqual:
		return 30, true

	case token.Less, token.LessEqual, token.Greater, token.GreaterEqual:
		return 40, true

	case token.Plus, token.Minus:
		return 50, true

	case token.Star, token.Slash, token.Percent:
		return 60, true

	default:
		return 0, false
	}
}

// parseCall reads a function's arguments and closing parenthesis. The caller
// must have already consumed the function name and opening parenthesis.
func parseCall(c *parser.Cursor, name token.Token, depth int) (ast.Expr, error) {
	var args []ast.Expr

	if c.Peek().Kind != token.RightParen {
		for {
			arg, err := parseExpr(c, 0, depth+1)
			if err != nil {
				return nil, err
			}

			args = append(args, arg)
			if !c.Match(token.Comma) {
				break
			}
		}
	}

	close, err := c.Expect(token.RightParen, "expected closing parenthesis")
	if err != nil {
		return nil, err
	}

	return &ast.Call{
		Name: name,
		Args: args,
		Range: token.Span{
			Start: name.Span.Start,
			End:   close.Span.End,
		},
	}, nil
}

// parseExpr builds an expression tree using Pratt parsing. It reads an initial
// expression, then consumes binary operators whose binding power is at least
// minPower.
//
// Operators with lower binding power are left for the caller.
func parseExpr(c *parser.Cursor, minPower int, depth int) (ast.Expr, error) {
	if depth > maxExpressionDepth {
		return nil, &parser.Error{
			Message: "expression nesting limit exceeded",
			Span:    c.Peek().Span,
		}
	}

	left, err := parsePrimary(c, depth)
	if err != nil {
		return nil, err
	}

	for {
		next := c.Peek()
		power, ok := infixPower(next.Kind)
		if !ok || power < minPower {
			return left, nil
		}

		operator := c.Advance()

		// Increasing the minimum binding power makes operators of equal
		// precedence associate from left to right. For example, a - b - c is
		// parsed as (a - b) - c.
		right, err := parseExpr(c, power+1, depth+1)
		if err != nil {
			return nil, err
		}

		left = &ast.Binary{
			Left:     left,
			Operator: operator,
			Range: token.Span{
				Start: left.Span().Start,
				End:   right.Span().End,
			},
			Right: right,
		}
	}
}

// parsePrimary reads the first part of an expression, which may be a literal,
// field path, function call, parenthesised expression or unary operation.
func parsePrimary(c *parser.Cursor, depth int) (ast.Expr, error) {
	current := c.Peek()

	switch current.Kind {
	case token.Identifier:
		first := c.Advance()
		if c.Match(token.LeftParen) {
			return parseCall(c, first, depth)
		}

		parts := []string{first.Lexeme}
		end := first.Span.End

		for c.Match(token.Dot) {
			next, err := c.Expect(token.Identifier, "expected field name after dot")
			if err != nil {
				return nil, err
			}

			parts = append(parts, next.Lexeme)
			end = next.Span.End
		}

		return &ast.Field{
			Parts: parts,
			Range: token.Span{
				Start: first.Span.Start,
				End:   end,
			},
		}, nil

	case token.Number, token.String, token.True, token.False, token.Null:
		c.Advance()
		return &ast.Literal{
			Kind:  current.Kind,
			Range: current.Span,
			Raw:   current.Lexeme,
		}, nil

	case token.LeftParen:
		open := c.Advance()

		// Parentheses allow the enclosed expression to establish its own
		// operator precedence.
		inner, err := parseExpr(c, 0, depth+1)
		if err != nil {
			return nil, err
		}

		close, err := c.Expect(token.RightParen, "expected closing parenthesis")
		if err != nil {
			return nil, err
		}

		return &ast.Group{
			Inner: inner,
			Range: token.Span{
				Start: open.Span.Start,
				End:   close.Span.End,
			},
		}, nil

	case token.Not, token.Minus:
		operator := c.Advance()

		operand, err := parseExpr(c, prefixBindingPower, depth+1)
		if err != nil {
			return nil, err
		}

		return &ast.Unary{
			Operand:  operand,
			Operator: operator,
			Range: token.Span{
				Start: operator.Span.Start,
				End:   operand.Span().End,
			},
		}, nil

	default:
		return nil, &parser.Error{
			Message: "expected expression",
			Span:    current.Span,
		}
	}
}

// validateTreeDepth checks that the completed expression tree does not exceed
// the maximum depth.
//
// A long sequence of binary operations can produce a deeply nested tree even
// when parser recursion remains shallow. An explicit stack allows the tree to
// be checked without further recursion.
func validateTreeDepth(root ast.Expr) error {
	type entry struct {
		depth int
		expr  ast.Expr
	}

	stack := []entry{
		{
			expr:  root,
			depth: 1,
		},
	}

	for len(stack) > 0 {
		last := len(stack) - 1
		current := stack[last]
		stack = stack[:last]

		if current.depth > maxExpressionDepth {
			return &parser.Error{
				Message: "expression tree depth limit exceeded",
				Span:    current.expr.Span(),
			}
		}

		nextDepth := current.depth + 1

		switch node := current.expr.(type) {
		case *ast.Field, *ast.Literal:

		case *ast.Unary:
			stack = append(stack, entry{
				expr:  node.Operand,
				depth: nextDepth,
			})

		case *ast.Group:
			stack = append(stack, entry{
				expr:  node.Inner,
				depth: nextDepth,
			})

		case *ast.Binary:
			stack = append(stack,
				entry{
					expr:  node.Left,
					depth: nextDepth,
				},
				entry{
					expr:  node.Right,
					depth: nextDepth,
				})

		case *ast.Call:
			for _, arg := range node.Args {
				stack = append(stack, entry{
					expr:  arg,
					depth: nextDepth,
				})
			}

		default:
			return &parser.Error{
				Message: "unsupported expression node",
				Span:    current.expr.Span(),
			}
		}
	}
	return nil
}
