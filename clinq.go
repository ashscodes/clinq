// Package clinq compiles and runs LINQ-inspired queries over structured records.
//
// Use [Compile] once and call [Query.Run] with a fresh [Source] and [Output]
// for each run. The [JSON adapter] provides both for JSON arrays and JSON
// Lines. You can also implement either interface yourself.
//
// Most stages process one record at a time. Sorting holds all incoming records
// in memory. If you only need the record with the smallest or largest key,
// minBy or maxBy keeps just the best match.
//
// [JSON adapter]: https://pkg.go.dev/github.com/ashscodes/clinq/adapter/json
package clinq

import (
	"context"
	"errors"

	"github.com/ashscodes/clinq/internal/compiler"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/executor"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser"
)

const (
	// Records identifies queries that produce zero or more records.
	Records = core.Records

	// Value identifies queries that produce one value.
	Value = core.Value
)

// Item represents a single record, with field names as keys and their
// corresponding values. An Item must not be nil.
//
// For example, a person might be represented as:
//
//	Item{"name": "Alice", "age": int64(32)}
//
// Supported values are nil, bool, valid UTF-8 strings, int64, finite float64,
// non-nil map[string]any and non-nil []any. The same rules apply to nested
// objects and arrays.
//
// A nil value represents an explicit null. Looking up a missing field
// returns an error.
//
// Use [NormalizeItem] to convert ordinary Go values such as int into supported
// types before passing a record to a query.
//
// Once a record has been passed to a query, it and its nested values must
// remain read-only.
type Item = core.Item

// Output receives the results of a query.
//
// Methods are called one at a time. Outputs may keep records after receiving
// them but must not modify them.
//
// Operations that can block must respond to context cancellation. If a query
// fails, earlier results may already have been written.
type Output interface {
	// Begin prepares the output for a sequence of records or a single value. It
	// is called before the source starts reading.
	Begin(ctx context.Context, kind ResultKind) error

	// End completes the output after successful processing, once all workers
	// have stopped. Returning nil completes the query.
	End(ctx context.Context) error

	// WriteItem receives one record from a query that produces a sequence of
	// records.
	WriteItem(ctx context.Context, item Item) error

	// WriteValue receives the result of a single-value query.
	//
	// The result is an int64 for count, a number or string for min and max, or
	// an Item for first, last, minBy and maxBy.
	//
	// When there are no records, count returns zero and the other single-value
	// queries return nil.
	WriteValue(ctx context.Context, value any) error
}

// ResultKind indicates whether a query produces a sequence of records or a
// single value.
type ResultKind = core.ResultKind

// Source supplies records to a query.
type Source interface {
	// Read calls emit once for each record, in the order the records should be
	// processed. Each call must finish before the next begins.
	//
	// If emit returns an error, Read must stop immediately and return that
	// error unchanged. Read must not retain emit after returning.
	//
	// Once a record has been passed to emit, the source must not modify it or
	// any of its nested values.
	//
	// Read must return promptly when the context is cancelled. If reading can
	// block, the source must provide a way to interrupt it.
	Read(ctx context.Context, emit func(Item) error) error
}

// Query represents a compiled query ready for execution.
//
// A Query can be reused across multiple executions and called concurrently with
// independent sources and outputs.
//
// Queries should be created using [Compile].
type Query struct {
	plan *core.Plan
}

// ResultKind reports whether the query returns [Records] or a single [Value].
//
// It returns zero if the query is nil or has not been compiled.
func (q *Query) ResultKind() ResultKind {
	if q == nil || q.plan == nil {
		return 0
	}
	return q.plan.ResultKind()
}

// Run executes the query, reading records from src and writing results to out.
//
// A query may finish without reading every record. For example, take(5) can
// stop once five records have been received.
//
// All workers have stopped by the time Run returns.
//
// Run returns an error if the query is nil or uninitialised, or if reading,
// processing or writing records fails. Cancellation also stops the query unless
// the output has already completed successfully.
//
// Use [errors.As] to inspect a [Diagnostic] and [errors.Is] to check for
// cancellation or an expired deadline.
//
// The caller remains responsible for closing any readers and writers.
func (q *Query) Run(ctx context.Context, src Source, out Output) error {
	if q == nil || q.plan == nil {
		return errors.New("query is nil or uninitialized")
	}
	return runDiagnostic(executor.Run(ctx, q.plan, src, out))
}

// Compile parses and validates a query and returns a reusable [Query].
//
// Compilation checks the query syntax, stage names, arguments and supported
// operations without reading any input records.
//
// Checks that depend on individual record values are deferred until execution.
//
// On failure, Compile returns a nil query and a [Diagnostic] identifying
// the phase and location of the error.
func Compile(text string) (*Query, error) {
	tokens, err := lexer.Lex(text)
	if err != nil {
		return nil, compileDiagnostic(PhaseLex, err)
	}

	tree, err := parser.ParsePipeline(tokens)
	if err != nil {
		return nil, compileDiagnostic(PhaseParse, err)
	}

	plan, err := compiler.CompilePipeline(tree)
	if err != nil {
		return nil, compileDiagnostic(PhaseCompile, err)
	}
	return &Query{plan: plan}, nil
}
