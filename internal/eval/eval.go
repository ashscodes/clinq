package eval

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/token"
)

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

// ResolveBuiltin resolves a function name and its required argument count.
func ResolveBuiltin(name string) (func([]any) (any, error), int, error) {
	switch name {
	case "contains":
		return func(args []any) (any, error) {
			if len(args) != 2 {
				return nil, fmt.Errorf("contains expects 2 arguments, got %d", len(args))
			}
			return StringContains(args[0], args[1])
		}, 2, nil

	case "len":
		return func(args []any) (any, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("len expects 1 argument, got %d", len(args))
			}
			return StringLength(args[0])
		}, 1, nil

	case "lower":
		return func(args []any) (any, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("lower expects 1 argument, got %d", len(args))
			}
			return StringLower(args[0])
		}, 1, nil

	default:
		return nil, 0, fmt.Errorf("unknown function %q", name)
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
