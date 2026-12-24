package executor

import (
	"errors"
	"fmt"

	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/token"
)

// Error describes a failure encountered while running a query.
//
// Where available, it identifies the operation, stage, record and location in
// the original query.
//
// Record numbers are counted within each stage. For example, after a filter
// removes nine records, the tenth input record may be the first record received
// by the next stage.
type Error struct {
	Cause      error       // The underlying error.
	Phase      string      // Execution phase: input, evaluate or output.
	Record     int64       // One-based record number within the stage, zero when unavailable.
	Span       *token.Span // Location in the original query, nil when unavailable.
	Stage      string      // Stage name, empty when unavailable.
	StageIndex int         // One-based stage position, zero when unavailable.
}

// Error returns the underlying error message with the execution phase and any
// available stage, record and query location information.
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

		// Avoid repeating the line and column when the underlying evaluation
		// error already reports the same location.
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

// evaluationError adds the stage name, stage position and record number to an
// evaluation failure.
//
// If the underlying error identifies a specific expression in the query, its
// location is preserved. Otherwise, the location of the entire stage is used.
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
