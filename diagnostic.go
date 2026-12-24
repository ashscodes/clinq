package clinq

import (
	"errors"
	"fmt"

	"github.com/ashscodes/clinq/internal/compiler"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/executor"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser"
	"github.com/ashscodes/clinq/internal/token"
)

// Phase identifies which part of preparing or running a query failed.
type Phase string

const (
	// PhaseCompile identifies query compilation failures.
	PhaseCompile Phase = "compile"

	// PhaseEvaluate identifies failures while evaluating a query.
	PhaseEvaluate Phase = "evaluate"

	// PhaseInput identifies input failures.
	PhaseInput Phase = "input"

	// PhaseLex identifies query lexing failures.
	PhaseLex Phase = "lex"

	// PhaseOutput identifies output failures.
	PhaseOutput Phase = "output"

	// PhaseParse identifies query parsing failures.
	PhaseParse Phase = "parse"
)

// Diagnostic describes a query or execution failure and its available context.
// Use [errors.As] to find a *Diagnostic and [errors.Is] to check its cause.
// A query location refers to the query text. InputLine and InputRecord refer
// to the data being read.
type Diagnostic struct {
	// Err is the wrapped error.
	Err error

	// InputLine is the one-based physical input line, or zero if unavailable.
	InputLine int64

	// InputRecord identifies the record being read from the input, starting at
	// one, or zero if unavailable.
	//
	// If a JSON array ends unexpectedly, this may identify the next record the
	// reader was expecting.
	InputRecord int64

	// Phase identifies the operation that failed.
	Phase Phase

	// Record is the position of the record within the current stage, starting
	// at one, or zero if unavailable.
	//
	// For example, if a filter removes the first nine input records, the tenth
	// input record becomes record one in the next stage.
	Record int64

	// Span identifies a location in the query, or is nil if unavailable.
	Span *Span

	// Stage is the stage name, or empty if unavailable.
	Stage string

	// StageIndex is the one-based stage position, or zero if unavailable.
	StageIndex int
}

// Error returns the diagnostic's error message.
func (d *Diagnostic) Error() string {
	if d.Err == nil {
		return "clinq: diagnostic has no cause"
	}
	return d.Err.Error()
}

// Unwrap returns the wrapped error.
func (d *Diagnostic) Unwrap() error {
	return d.Err
}

// Position identifies a location in the original query.
type Position struct {
	// Column is the one-based column, counted in Unicode code points.
	Column int

	// Line is the one-based line number.
	Line int

	// Offset is the zero-based byte offset.
	Offset int
}

// Span identifies a range in the original query, including Start and
// excluding End.
type Span struct {
	End   Position
	Start Position
}

// compileDiagnostic keeps the original error and adds any query location or stage details.
func compileDiagnostic(phase Phase, err error) *Diagnostic {
	diagnostic := &Diagnostic{
		Err:   fmt.Errorf("%s: %w", phase, err),
		Phase: phase,
	}

	switch phase {
	case PhaseLex:
		lexErr, ok := errors.AsType[*lexer.Error](err)
		if ok {
			diagnostic.Span = publicSpan(lexErr.Span)
		}

	case PhaseParse:
		parseErr, ok := errors.AsType[*parser.Error](err)
		if ok {
			diagnostic.Span = publicSpan(parseErr.Span)
		}

	case PhaseCompile:
		compileErr, ok := errors.AsType[*compiler.Error](err)
		if ok {
			diagnostic.Span = publicSpan(compileErr.Span)
			diagnostic.Stage = compileErr.Stage
			diagnostic.StageIndex = compileErr.StageIndex
		}
	}
	return diagnostic
}

// publicSpan copies a query range into the public location types.
func publicSpan(span token.Span) *Span {
	return &Span{
		Start: Position{
			Offset: span.Start.Offset,
			Line:   span.Start.Line,
			Column: span.Start.Column,
		},
		End: Position{
			Offset: span.End.Offset,
			Line:   span.End.Line,
			Column: span.End.Column,
		},
	}
}

// runDiagnostic exposes executor metadata while preserving the original error.
func runDiagnostic(err error) error {
	if err == nil {
		return nil
	}

	execErr, ok := errors.AsType[*executor.Error](err)
	if !ok {
		return err
	}

	diagnostic := &Diagnostic{
		Err:        err,
		Phase:      Phase(execErr.Phase),
		Record:     execErr.Record,
		Stage:      execErr.Stage,
		StageIndex: execErr.StageIndex,
	}

	if execErr.Span != nil {
		diagnostic.Span = publicSpan(*execErr.Span)
	}

	if execErr.Phase == "input" {
		inputErr, ok := errors.AsType[*core.InputError](execErr.Cause)
		if ok {
			diagnostic.InputRecord = inputErr.Record
			diagnostic.InputLine = inputErr.Line
		}
	}
	return diagnostic
}
