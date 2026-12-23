// Package eval provides the operations used to evaluate expressions against
// individual records.
//
// It handles field lookups, built-in functions, arithmetic, comparisons and
// value validation.
package eval

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/token"
)

// Builtin represents a built-in function that accepts either one or two
// arguments. Exactly one of Unary or Binary must be set.
type Builtin struct {
	Binary func(any, any) (any, error)
	Unary  func(any) (any, error)
}

// Error describes a failure while evaluating an expression and identifies where
// it occurred in the original query.
type Error struct {
	Cause error
	Span  token.Span
}

// Error returns the underlying error message with its line and column number.
func (e *Error) Error() string {
	return fmt.Sprintf(
		"%v at line %d, column %d",
		e.Cause,
		e.Span.Start.Line,
		e.Span.Start.Column)
}

// Unwrap returns the underlying evaluation error.
func (e *Error) Unwrap() error {
	return e.Cause
}

// ResolveBuiltin looks up a built-in function by its case-sensitive name and
// returns an error if the function is unknown.
func ResolveBuiltin(name string) (Builtin, error) {
	switch name {
	case "contains":
		return Builtin{Binary: StringContains}, nil

	case "len":
		return Builtin{Unary: StringLength}, nil

	case "lower":
		return Builtin{Unary: StringLower}, nil

	default:
		return Builtin{}, fmt.Errorf("unknown function %q", name)
	}
}

// StringContains reports whether value contains part. The comparison is
// case-sensitive and both arguments must be valid UTF-8 strings.
func StringContains(value, part any) (any, error) {
	text, err := stringArgument("contains", value)
	if err != nil {
		return nil, err
	}

	needle, err := stringArgument("contains", part)
	if err != nil {
		return nil, err
	}
	return strings.Contains(text, needle), nil
}

// StringLength returns the number of Unicode code points in a valid UTF-8
// string as an int64.
func StringLength(value any) (any, error) {
	text, err := stringArgument("len", value)
	if err != nil {
		return nil, err
	}
	return int64(utf8.RuneCountInString(text)), nil
}

// StringLower returns a lowercase copy of a valid UTF-8 string using Unicode
// case mappings.
func StringLower(value any) (any, error) {
	text, err := stringArgument("lower", value)
	if err != nil {
		return nil, err
	}
	return strings.ToLower(text), nil
}

// stringArgument checks that value is a valid UTF-8 string. Validation errors
// include the name of the calling built-in function.
func stringArgument(name string, value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s requires a string, got %T", name, value)
	}

	if !utf8.ValidString(text) {
		return "", fmt.Errorf("%s requires valid UTF-8", name)
	}
	return text, nil
}
