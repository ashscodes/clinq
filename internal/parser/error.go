package parser

import (
	"fmt"

	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a syntax error and identifies where it occurred
// in the original query.
type Error struct {
	Message string
	Span    token.Span
}

// Error returns the error message with its line and column number.
func (e *Error) Error() string {
	return fmt.Sprintf(
		"%s at line %d, column %d",
		e.Message,
		e.Span.Start.Line,
		e.Span.Start.Column)
}
