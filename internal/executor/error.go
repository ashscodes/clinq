package executor

import (
	"errors"
	"fmt"

	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a runtime failure and its execution context.
type Error struct {
	Cause      error
	Phase      string
	Record     int64
	Span       *token.Span
	Stage      string
	StageIndex int
}

// Error formats the execution context and cause.
func (e *Error) Error() string {
	prefix := e.Phase
	if e.StageIndex != 0 {
		prefix += fmt.Sprintf(" stage %d (%s)", e.StageIndex, e.Stage)
	}

	if e.Record != 0 {
		prefix += fmt.Sprintf(" record %d", e.Record)
	}

	message := fmt.Sprintf("%s: %v", prefix, e.Cause)
	if e.Span != nil {
		var evalErr *eval.Error
		hasPosition := errors.As(e.Cause, &evalErr) && evalErr.Span == *e.Span
		if !hasPosition {
			message += fmt.Sprintf(
				" at line %d, column %d",
				e.Span.Start.Line,
				e.Span.Start.Column)
		}
	}
	return message
}

// Unwrap returns the underlying failure.
func (e *Error) Unwrap() error {
	return e.Cause
}

func evaluationError(
	cause error,
	stage string,
	stageIndex int,
	record int64,
	fallback token.Span) *Error {
	span := fallback

	var evalErr *eval.Error
	if errors.As(cause, &evalErr) {
		span = evalErr.Span
	}

	return &Error{
		Cause:      cause,
		Phase:      "evaluate",
		Record:     record,
		Span:       &span,
		Stage:      stage,
		StageIndex: stageIndex,
	}
}
