// Package compiler converts parsed queries into reusable execution plans.
//
// For example, the query:
//
//	where(age >= 18).select(name)
//
// is compiled into a filter that checks each record's age and a projection that
// creates a record containing only the name field.
//
// Expressions are converted into Go functions that can be reused across
// records. This allows the executor to process records without repeatedly
// examining the original syntax tree.
//
// The compiler also checks stage names, function names, operators and arguments
// before any input records are read.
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

// Error describes a compilation failure and identifies where it occurred in the
// original query.
//
// Errors within a pipeline also identify the affected stage and its position in
// the query.
type Error struct {
	Cause      error      // Underlying reason compilation failed.
	Message    string     // Optional message displayed in place of the cause.
	Span       token.Span // Location of the problem in the original query.
	Stage      string     // Stage name, empty for standalone expressions.
	StageIndex int        // Stage position starting at one, or zero if unavailable.
}

// Error returns the error message with its line and column number, including
// the stage name and position when available.
func (e *Error) Error() string {
	detail := e.Message
	if detail == "" {
		detail = fmt.Sprint(e.Cause)
	}

	message := fmt.Sprintf(
		"%s at line %d, column %d",
		detail,
		e.Span.Start.Line,
		e.Span.Start.Column)

	if e.StageIndex != 0 {
		return fmt.Sprintf("stage %d (%s): %s", e.StageIndex, e.Stage, message)
	}
	return message
}

// Unwrap returns the underlying compilation error.
func (e *Error) Unwrap() error {
	return e.Cause
}

// CompileExpression converts a parsed [ast.Expr] into a reusable
// [core.EvalFunc] that evaluates individual records.
//
// For example, when compiling age >= 18, the compiler determines which
// comparison to perform and converts 18 into an int64.
//
// The returned function looks up the age field and performs the comparison each
// time it receives a record.
//
// Operators, built-in functions and literal values are resolved once during
// compilation. Checks that depend on individual record values take place during
// evaluation.
//
// The expression must come from the parser, which checks its structure and
// depth. Manually constructed or modified trees may cause a panic. The tree
// must not be modified while it is being compiled.
func CompileExpression(expr ast.Expr) (core.EvalFunc, error) {
	switch node := expr.(type) {
	case *ast.Binary:
		return compileBinary(node)

	case *ast.Call:
		return compileCall(node)

	case *ast.Field:
		// Copy the field path so that later changes to the syntax tree cannot
		// affect the compiled evaluator.
		parts := slices.Clone(node.Parts)
		span := node.Range

		// Keep the field path and its location so that the same lookup can be
		// performed on each record.
		return func(item core.Item) (any, error) {
			value, err := eval.Lookup(item, parts)
			if err != nil {
				return nil, &eval.Error{Cause: err, Span: span}
			}
			return value, nil
		}, nil

	case *ast.Group:
		// The parser has already used the parentheses to determine how the
		// expression is grouped. Only the expression inside them needs to be
		// compiled.
		return CompileExpression(node.Inner)

	case *ast.Literal:
		run, err := compileLiteral(node)
		if err != nil {
			compileErr := &Error{
				Cause: err,
				Span:  node.Range,
			}

			// Provide a consistent message for out-of-range numbers while
			// keeping the original conversion error available to callers.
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

// compileBinary prepares an operation involving two expressions.
//
// For example, compiling price * quantity creates a function for reading each
// field and selects the multiplication operation.
//
// When a record is processed, the left expression is evaluated first, followed
// by the right expression. Their results are passed to the selected operation.
//
// Logical operators are handled separately by compileLogical because they may
// only need to evaluate one side.
func compileBinary(node *ast.Binary) (core.EvalFunc, error) {
	var operation func(any, any) (any, error)

	// Choose the operation once during compilation so that the operator does
	// not need to be checked for every record.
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

	// If the operation fails, report the location of the operator that caused
	// the error. Errors from either expression already carry their own
	// location.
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

// compileCall looks up a built-in function, checks its argument count and
// compiles each argument.
//
// For example, compiling contains(lower(name), "ash") prepares the call to
// lower and the string literal before preparing the call to contains.
//
// Arguments are evaluated from left to right when a record is processed.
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

	// Arity is the number of arguments a function accepts. Current built-in
	// functions accept either one or two arguments.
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

	// Handle each argument count separately to avoid allocating an argument
	// slice for every record.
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

// compileLiteral converts a literal into its Go value once during compilation.
//
// For example, the numeric literal 42 becomes an int64 and the string literal
// "Alice" becomes a Go string.
//
// The returned function reuses the same value for every record because a
// literal does not depend on the input.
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

		// The lexer has already checked the string's syntax. Decode its quotes
		// and escape sequences once so that every record can use the resulting
		// Go string.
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

// compileLogical compiles an expression using && or ||.
//
// During evaluation, the right side is skipped when the left side is enough to
// determine the result. This is known as short-circuit evaluation.
//
// For example, in active && age >= 18, the age field is never read when active
// is false.
//
// Similarly, in admin || active, the active field is never read when admin is
// true.
//
// Both sides must still compile successfully, even if one side may be skipped
// during execution.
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

		// A false left side determines the result of &&. A true left side
		// determines the result of ||.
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

// compileUnary prepares an operation applied to a single expression, such as
// !active or -price.
//
// A minus sign applied directly to an integer literal is handled during
// compilation. Other values are evaluated and negated when a record is
// processed.
func compileUnary(node *ast.Unary) (core.EvalFunc, error) {
	var operation func(any) (any, error)

	switch node.Operator.Kind {
	case token.Minus:
		// Parse the sign and digits together. The smallest int64 value,
		// -9223372036854775808, is valid, but its positive equivalent
		// is larger than the maximum value an int64 can hold.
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
