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

// Records identifies queries that produce a stream of records.
const Records = core.Records

// Item is a record passed between a Source and an Output.
type Item = core.Item

// Output receives the results produced by a query.
type Output = core.Output

// ResultKind identifies the kind of result produced by a query.
type ResultKind = core.ResultKind

// Source supplies records to a query. Its Read implementation must stop
// promptly when ctx is cancelled; cancellation does not unblock an arbitrary
// io.Reader, so implementations must arrange to interrupt blocking I/O.
type Source = core.Source

// Query is a compiled query that can be run with caller-provided sources and
// outputs.
type Query struct {
	plan *core.Plan
}

// ResultKind reports the kind of result produced by q.
func (q *Query) ResultKind() ResultKind {
	return q.plan.ResultKind()
}

// Run executes q using src as input and out as output. It returns an error if q
// is nil, uninitialized, or execution fails.
func (q *Query) Run(ctx context.Context, src Source, out Output) error {
	if q == nil || q.plan == nil {
		return errors.New("query is nil or uninitialized")
	}
	return executor.Run(ctx, q.plan, src, out)
}

// Compile parses and compiles query text into a reusable Query. Errors are
// wrapped with the phase that failed: lex, parse, or compile.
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
