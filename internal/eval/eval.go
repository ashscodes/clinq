package eval

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/token"
)

// Builtin holds a function with one or two arguments.
// Exactly one of Unary or Binary must be set.
type Builtin struct {
	Binary func(any, any) (any, error)
	Unary  func(any) (any, error)
}

// Error describes an evaluation error and its source location.
type Error struct {
	Cause error
	Span  token.Span
}

// Error formats the cause and its starting position.
func (e *Error) Error() string {
	return fmt.Sprintf(
		"%v at line %d, column %d",
		e.Cause,
		e.Span.Start.Line,
		e.Span.Start.Column,
	)
}

// Unwrap returns the underlying evaluation error.
func (e *Error) Unwrap() error {
	return e.Cause
}

// ResolveBuiltin resolves a function name.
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

// StringContains reports whether text contains part.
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

// StringLength returns the number of Unicode code points in a string.
func StringLength(value any) (any, error) {
	text, err := stringArgument("len", value)
	if err != nil {
		return nil, err
	}
	return int64(utf8.RuneCountInString(text)), nil
}

// StringLower converts a string to lowercase.
func StringLower(value any) (any, error) {
	text, err := stringArgument("lower", value)
	if err != nil {
		return nil, err
	}
	return strings.ToLower(text), nil
}

// stringArgument validates a built-in's string argument.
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
