package parser

import (
	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/token"
)

const (
	// maxExpressionDepth limits how deeply expressions can be nested while
	// parsing and how deep the resulting expression tree can be.
	//
	// Both checks are needed because a long sequence of operations can produce
	// a deeply nested tree without requiring deeply nested parser calls.
	maxExpressionDepth = 256

	// prefixBindingPower gives unary operators a higher priority than binary
	// operators.
	//
	// For example, -price * quantity is interpreted as (-price) * quantity.
	prefixBindingPower = 70
)

// ParseExpression reads one expression from the current [Cursor] position and
// returns its [ast.Expr] representation.
//
// The first token after the expression is left for the caller. For example,
// when reading the arguments in select(name, age), parsing name leaves the
// cursor at the comma.
//
// An error is returned if the expression is invalid or exceeds the maximum
// permitted depth.
func ParseExpression(c *Cursor) (ast.Expr, error) {
	// Start at depth one and allow operators of any precedence to participate
	// in the expression.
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
// the operator is supported.
//
// Binding power determines how operators are grouped. Operators with higher
// values take precedence over those with lower values.
//
// For example, multiplication has a higher binding power than addition, so
// a + b * c is interpreted as a + (b * c).
func infixPower(kind token.Kind) (int, bool) {
	switch kind {
	// Logical OR
	case token.OrOr:
		return 10, true

	// Logical AND
	case token.AndAnd:
		return 20, true

	// Equality
	case token.EqualEqual, token.NotEqual:
		return 30, true

	// Comparison
	case token.Less, token.LessEqual, token.Greater, token.GreaterEqual:
		return 40, true

	// Addition and subtraction
	case token.Plus, token.Minus:
		return 50, true

	// Multiplication, division and remainder
	case token.Star, token.Slash, token.Percent:
		return 60, true

	default:
		return 0, false
	}
}

// parseCall reads the arguments of a function call and its closing parenthesis,
// returning an [ast.Call].
//
// The caller has already consumed the function name and opening parenthesis.
//
// Each argument is parsed as a separate expression, allowing function calls to
// be nested, as in contains(lower(name), "john").
func parseCall(c *Cursor, name token.Token, depth int) (ast.Expr, error) {
	var args []ast.Expr

	// An immediate closing parenthesis means the function was called without
	// arguments. The compiler checks whether this is allowed.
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

// parseExpr builds an expression tree using Pratt parsing, a technique that
// uses operator precedence to determine how expressions are grouped.
//
// It starts by reading the left side of an expression. If the next operator has
// sufficient binding power, it reads the right side and combines both sides
// into an [ast.Binary].
//
// For example, the expression a + b * c produces the following tree:
//
//	  +
//	 / \
//	a   *
//	   / \
//	  b   c
//
// Multiplication has a higher binding power than addition, so b * c becomes the
// right side of the addition.
//
// minPower determines which operators this call can consume. Operators with
// lower binding power are left for the caller.
//
// depth tracks how deeply the parser has entered nested expressions.
func parseExpr(c *Cursor, minPower int, depth int) (ast.Expr, error) {
	if depth > maxExpressionDepth {
		return nil, &Error{
			Message: "expression nesting limit exceeded",
			Span:    c.Peek().Span,
		}
	}

	// Start with the first part of the expression, such as a field, literal,
	// function call or parenthesised expression.
	left, err := parsePrimary(c, depth)
	if err != nil {
		return nil, err
	}

	for {
		next := c.Peek()
		power, ok := infixPower(next.Kind)

		// Stop when the next token is not a binary operator or belongs to an
		// expression being handled by the caller.
		if !ok || power < minPower {
			return left, nil
		}

		operator := c.Advance()

		// Requiring a higher binding power on the right leaves operators of
		// equal precedence for the current loop. This groups them from left to
		// right, so a - b - c becomes (a - b) - c.
		right, err := parseExpr(c, power+1, depth+1)
		if err != nil {
			return nil, err
		}

		// The combined expression becomes the left side of the next operation,
		// allowing longer expressions to be built one step at a time.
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

// parsePrimary reads the first part of an expression.
//
// This may be a literal, a field such as address.city, a function call, an
// expression in parentheses or a unary operation such as !active or -price.
//
// Binary operators are handled separately by parseExpr.
func parsePrimary(c *Cursor, depth int) (ast.Expr, error) {
	current := c.Peek()

	switch current.Kind {
	case token.Identifier:
		// An identifier followed by an opening parenthesis begins a function
		// call. Otherwise, it begins a field path.
		first := c.Advance()
		if c.Match(token.LeftParen) {
			return parseCall(c, first, depth)
		}

		parts := []string{first.Lexeme}
		end := first.Span.End

		// Collect each part of a nested field path. For example, address.city
		// contains the two names address and city.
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

		// Start again with the lowest binding power so that everything inside
		// the parentheses is grouped independently of the surrounding
		// expression.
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

		// Give the unary operator priority over any following binary operator.
		// For example, !active && verified becomes (!active) && verified.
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
		return nil, &Error{
			Message: "expected expression",
			Span:    current.Span,
		}
	}
}

// validateTreeDepth checks that the completed expression tree does not exceed
// the maximum permitted depth.
//
// An expression such as a + b + c + d is grouped from left to right, producing
// a tree equivalent to ((a + b) + c) + d.
//
// A sufficiently long expression can therefore produce a deep tree even when
// the parser itself uses very little recursion.
//
// An explicit stack allows the tree to be checked without making another
// recursive function call for each level.
func validateTreeDepth(root ast.Expr) error {
	// Each entry records an expression that still needs checking and its depth
	// within the tree.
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
		// Remove the most recently added expression from the stack and check
		// its depth.
		last := len(stack) - 1
		current := stack[last]
		stack = stack[:last]

		if current.depth > maxExpressionDepth {
			return &Error{
				Message: "expression tree depth limit exceeded",
				Span:    current.expr.Span(),
			}
		}

		nextDepth := current.depth + 1

		switch node := current.expr.(type) {
		case *ast.Field, *ast.Literal:
			// Fields and literals have no child expressions to check.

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
			return &Error{
				Message: "unsupported expression node",
				Span:    current.expr.Span(),
			}
		}
	}
	return nil
}
