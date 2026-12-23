// Package clinq provides a LINQ-inspired query engine for processing streams of
// structured records.
//
// Queries can filter records, select fields and limit results using a chain of
// operations.
//
// A query is compiled once and can be executed multiple times against different
// sources and outputs.
//
// For example, the following query selects the names of the first ten active
// users aged 18 or over.
//
//	q, err := clinq.Compile("where(active && age >= 18).select(name).take(10)")
//
// Callers provide implementations of [Source] and [Output] to control
// how records are read and results are written.
package clinq

import (
	"context"
	"errors"
	"fmt"

	"github.com/ashscodes/clinq/internal/compiler"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/executor"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser/pipeline"
)

const (
	// Records identifies queries that produce zero or more records.
	Records = core.Records

	// Value identifies queries that produce one value.
	Value = core.Value
)

// Item represents a single record containing named values. An Item must be
// non-nil.
//
// Supported values are nil, bool, valid UTF-8 strings, int64, finite float64,
// non-nil map[string]any and non-nil []any. The same rules apply to values
// inside nested objects and arrays.
//
// Records and their nested values must be treated as read-only once supplied to
// a query.
type Item = core.Item

// Output receives the results of a query.
//
// The executor calls Begin before writing results. Record queries call
// WriteItem for each record, while value queries call WriteValue exactly once
// on success.
//
// End is called only after successful processing.
//
// Methods are called sequentially within each execution. Records may be
// retained but must remain read-only.
//
// Implementations that perform blocking operations must respond to context
// cancellation. Earlier writes may remain visible if execution fails.
type Output = core.Output

// ResultKind identifies the form of output produced by a query.
type ResultKind = core.ResultKind

// Source supplies records to a query in the order they are read.
//
// Implementations must call emit sequentially and must not retain the callback
// after Read returns. If emit returns an error, Read must stop immediately and
// return that error unchanged.
//
// Once emitted, records and their nested values must remain read-only.
//
// Read must return promptly when the context is cancelled. Sources that perform
// blocking I/O must arrange to interrupt pending reads.
type Source = core.Source

// Query represents a compiled query ready for execution.
//
// A Query can be reused across multiple executions and called concurrently with
// independent sources and outputs.
//
// Queries should be created using [Compile].
type Query struct {
	plan *core.Plan
}

// ResultKind reports the form of output produced by the query. A nil or
// uninitialised query returns the reserved zero kind.
func (q *Query) ResultKind() ResultKind {
	if q == nil || q.plan == nil {
		return 0
	}
	return q.plan.ResultKind()
}

// Run executes the query, reading records from src and writing results to out.
//
// A query may finish before the entire source has been consumed. All execution
// workers have exited when Run returns.
//
// Run returns an error if the query is nil or uninitialised, the context is
// cancelled before successful completion, or an error occurs while reading,
// evaluating or writing records.
//
// The caller retains ownership of any underlying readers and writers.
func (q *Query) Run(ctx context.Context, src Source, out Output) error {
	if q == nil || q.plan == nil {
		return errors.New("query is nil or uninitialized")
	}
	return executor.Run(ctx, q.plan, src, out)
}

// Compile parses and validates a query and returns a reusable [Query].
//
// Compilation checks the query syntax, stage names, arguments and supported
// operations without reading any input records.
//
// Checks that depend on individual record values are deferred until execution.
//
// If compilation fails, the returned error identifies whether the failure
// occurred during lexing, parsing or compilation.
func Compile(text string) (*Query, error) {
	tokens, err := lexer.Lex(text)
	if err != nil {
		return nil, fmt.Errorf("lex: %w", err)
	}

	tree, err := pipeline.Parse(tokens)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	plan, err := compiler.CompilePipeline(tree)
	if err != nil {
		return nil, fmt.Errorf("compile: %w", err)
	}
	return &Query{plan: plan}, nil
}
