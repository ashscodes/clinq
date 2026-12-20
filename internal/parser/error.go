package parser

import (
	"fmt"

	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a syntax error and its source location.
type Error struct {
	Message string
	Span    token.Span
}

// Error formats the message and its starting position.
func (e *Error) Error() string {
	return fmt.Sprintf(
		"%s at line %d, column %d",
		e.Message,
		e.Span.Start.Line,
		e.Span.Start.Column,
	)
}
