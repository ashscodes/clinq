package compiler

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ashscodes/clinq/internal/ast"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a compilation error and its source location.
type Error struct {
	Cause      error
	Message    string // Optional display message; an empty message uses Cause.
	Span       token.Span
	Stage      string // Stage name, empty for standalone expressions.
	StageIndex int    // One-based stage index, zero when unavailable.
}

// Error formats the cause, source position and optional stage context.
func (e *Error) Error() string {
	detail := e.Message
	if detail == "" {
		detail = fmt.Sprint(e.Cause)
	}

	message := fmt.Sprintf(
		"%s at line %d, column %d",
		detail,
		e.Span.Start.Line,
		e.Span.Start.Column,
	)
	if e.StageIndex != 0 {
		return fmt.Sprintf("stage %d (%s): %s", e.StageIndex, e.Stage, message)
	}
	return message
}

// Unwrap returns the underlying compilation error.
func (e *Error) Unwrap() error {
	return e.Cause
}

// CompileExpression compiles an expression produced by the depth-checked
// parser. Manually constructed or modified trees are not validated and may
// panic. Callers must not modify the tree during compilation.
func CompileExpression(expr ast.Expr) (core.EvalFunc, error) {
	switch node := expr.(type) {
	case *ast.Binary:
		return compileBinary(node)

	case *ast.Call:
		return compileCall(node)

	case *ast.Field:
		parts := slices.Clone(node.Parts)
		span := node.Range

		return func(item core.Item) (any, error) {
			value, err := eval.Lookup(item, parts)
			if err != nil {
				return nil, &eval.Error{Cause: err, Span: span}
			}
			return value, nil
		}, nil

	case *ast.Group:
		return CompileExpression(node.Inner)

	case *ast.Literal:
		run, err := compileLiteral(node)
		if err != nil {
			compileErr := &Error{
				Cause: err,
				Span:  node.Range,
			}

			if node.Kind == token.Number && errors.Is(err, strconv.ErrRange) {
				compileErr.Message = "numeric literal is out of range"
			}
			return nil, compileErr
		}
		return run, nil

	case *ast.Unary:
		return compileUnary(node)

	default:
		return nil, fmt.Errorf("unsupported expression type %T", expr)
	}
}

// compileBinary compiles both operands and binds the operator once.
func compileBinary(node *ast.Binary) (core.EvalFunc, error) {
	var operation func(any, any) (any, error)

	switch node.Operator.Kind {
	case token.Plus:
		operation = eval.Add

	case token.Minus:
		operation = eval.Subtract

	case token.Star:
		operation = eval.Multiply

	case token.Slash:
		operation = eval.Divide

	case token.Percent:
		operation = eval.Remainder

	case token.AndAnd, token.OrOr:
		return compileLogical(node)

	case token.EqualEqual:
		operation = eval.Equal

	case token.Greater:
		operation = eval.Greater

	case token.GreaterEqual:
		operation = eval.GreaterEqual

	case token.Less:
		operation = eval.Less

	case token.LessEqual:
		operation = eval.LessEqual

	case token.NotEqual:
		operation = eval.NotEqual

	default:
		return nil, fmt.Errorf("unsupported binary operator %v", node.Operator.Kind)
	}

	left, err := CompileExpression(node.Left)
	if err != nil {
		return nil, err
	}

	right, err := CompileExpression(node.Right)
	if err != nil {
		return nil, err
	}

	span := node.Operator.Span

	return func(item core.Item) (any, error) {
		l, err := left(item)
		if err != nil {
			return nil, err
		}

		r, err := right(item)
		if err != nil {
			return nil, err
		}

		value, err := operation(l, r)
		if err != nil {
			return nil, &eval.Error{
				Cause: err,
				Span:  span,
			}
		}
		return value, nil
	}, nil
}

// compileCall resolves a function and compiles its arguments.
func compileCall(node *ast.Call) (core.EvalFunc, error) {
	name := node.Name.Lexeme
	span := node.Name.Span

	builtin, err := eval.ResolveBuiltin(name)
	if err != nil {
		return nil, &Error{
			Cause: err,
			Span:  span,
		}
	}

	var arity int
	switch {
	case builtin.Unary != nil && builtin.Binary == nil:
		arity = 1

	case builtin.Binary != nil && builtin.Unary == nil:
		arity = 2

	default:
		return nil, &Error{
			Cause: fmt.Errorf("invalid built-in definition for %q", name),
			Span:  span,
		}
	}

	if len(node.Args) != arity {
		word := "arguments"
		if arity == 1 {
			word = "argument"
		}

		return nil, &Error{
			Cause: fmt.Errorf("%s expects %d %s, got %d", name, arity, word, len(node.Args)),
			Span:  span,
		}
	}

	first, err := CompileExpression(node.Args[0])
	if err != nil {
		return nil, err
	}

	if arity == 1 {
		operation := builtin.Unary
		return func(item core.Item) (any, error) {
			arg, err := first(item)
			if err != nil {
				return nil, err
			}

			value, err := operation(arg)
			if err != nil {
				return nil, &eval.Error{
					Cause: err,
					Span:  span,
				}
			}
			return value, nil
		}, nil
	}

	second, err := CompileExpression(node.Args[1])
	if err != nil {
		return nil, err
	}

	operation := builtin.Binary
	return func(item core.Item) (any, error) {
		left, err := first(item)
		if err != nil {
			return nil, err
		}

		right, err := second(item)
		if err != nil {
			return nil, err
		}

		value, err := operation(left, right)
		if err != nil {
			return nil, &eval.Error{
				Cause: err,
				Span:  span,
			}
		}
		return value, nil
	}, nil
}

// compileLiteral decodes a literal once during compilation.
func compileLiteral(literal *ast.Literal) (core.EvalFunc, error) {
	var value any
	switch literal.Kind {
	case token.Number:
		if strings.ContainsAny(literal.Raw, ".eE") {
			number, err := strconv.ParseFloat(literal.Raw, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid float literal %q: %w", literal.Raw, err)
			}

			if math.IsInf(number, 0) || math.IsNaN(number) {
				return nil, fmt.Errorf("float literal %q must be finite", literal.Raw)
			}
			value = number
		} else {
			number, err := strconv.ParseInt(literal.Raw, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid integer literal %q: %w", literal.Raw, err)
			}
			value = number
		}

	case token.String:
		var text string
		err := json.Unmarshal([]byte(literal.Raw), &text)
		if err != nil {
			return nil, fmt.Errorf("invalid string literal %q: %w", literal.Raw, err)
		}
		value = text

	case token.True:
		value = true

	case token.False:
		value = false

	case token.Null:
		value = nil

	default:
		return nil, fmt.Errorf("unsupported literal kind %v", literal.Kind)
	}

	return func(_ core.Item) (any, error) {
		return value, nil
	}, nil
}

// compileLogical compiles both operands and short-circuits evaluation.
func compileLogical(node *ast.Binary) (core.EvalFunc, error) {
	left, err := CompileExpression(node.Left)
	if err != nil {
		return nil, err
	}

	right, err := CompileExpression(node.Right)
	if err != nil {
		return nil, err
	}

	isAnd := node.Operator.Kind == token.AndAnd
	operator := node.Operator.Lexeme
	span := node.Operator.Span

	return func(item core.Item) (any, error) {
		leftValue, err := left(item)
		if err != nil {
			return nil, err
		}

		leftBool, ok := leftValue.(bool)
		if !ok {
			return nil, &eval.Error{
				Cause: fmt.Errorf("%s left operand must be boolean, got %T", operator, leftValue),
				Span:  span,
			}
		}

		if (isAnd && !leftBool) || (!isAnd && leftBool) {
			return leftBool, nil
		}

		rightValue, err := right(item)
		if err != nil {
			return nil, err
		}

		rightBool, ok := rightValue.(bool)
		if !ok {
			return nil, &eval.Error{
				Cause: fmt.Errorf("%s right operand must be boolean, got %T", operator, rightValue),
				Span:  span,
			}
		}
		return rightBool, nil
	}, nil
}

// compileUnary compiles a unary operation, including signed integer literals.
func compileUnary(node *ast.Unary) (core.EvalFunc, error) {
	var operation func(any) (any, error)

	switch node.Operator.Kind {
	case token.Minus:
		literal, ok := node.Operand.(*ast.Literal)
		if ok && literal.Kind == token.Number && !strings.ContainsAny(literal.Raw, ".eE") {
			signed := "-" + literal.Raw
			value, err := strconv.ParseInt(signed, 10, 64)
			if err != nil {
				return nil, &Error{
					Cause: fmt.Errorf("invalid integer literal %q: %w", signed, err),
					Span:  node.Range,
				}
			}

			return func(_ core.Item) (any, error) {
				return value, nil
			}, nil
		}

		operation = eval.Negate

	case token.Not:
		operation = eval.Not

	default:
		return nil, fmt.Errorf("unsupported unary operator %v", node.Operator.Kind)
	}

	operand, err := CompileExpression(node.Operand)
	if err != nil {
		return nil, err
	}

	span := node.Operator.Span

	return func(item core.Item) (any, error) {
		value, err := operand(item)
		if err != nil {
			return nil, err
		}

		result, err := operation(value)
		if err != nil {
			return nil, &eval.Error{
				Cause: err,
				Span:  span,
			}
		}
		return result, nil
	}, nil
}
