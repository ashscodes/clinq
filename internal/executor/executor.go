// Package executor runs compiled queries against a source of records and writes
// the results to an output.
//
// Each stage receives records from the previous stage, performs its operation
// and passes the results to the next stage.
//
// For example, the query:
//
//	where(active).select(name).take(5)
//
// creates the following pipeline:
//
//	Source
//	  ↓
//	Filter     Keep active records
//	  ↓
//	Project    Select the name field
//	  ↓
//	Limit      Forward up to five records
//	  ↓
//	Output
//
// The source and each intermediate stage run in separate goroutines. Channels
// carry records and errors between them.
//
// Most stages process one record at a time. Sorting requires all incoming
// records to be collected before results can be returned.
//
// The executor coordinates cancellation, early completion and error handling
// across the pipeline.
package executor

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// Run executes a compiled [core.Plan], reading records from src and writing
// results to out.
//
// Each run creates its own workers, allowing the same plan to be used by
// multiple queries at the same time.
//
// A query may finish before reading every record. For example, take(5) stops
// earlier stages once five records have been received.
//
// Run waits for all workers to stop before returning. If the query produces a
// single value, that value is written after the workers have stopped.
//
// End is called only after successful processing and output writes. Returning
// nil from End completes the run, even if the context is cancelled during
// finalisation.
func Run(ctx context.Context, plan *core.Plan, src core.Source, out core.Output) error {
	if ctx == nil {
		return errors.New("context is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if core.IsNilEndpoint(src) || core.IsNilEndpoint(out) {
		return errors.New("source or output is nil")
	}

	steps, err := validatePlan(plan)
	if err != nil {
		return err
	}

	terminal, hasTerminal := plan.Terminal()

	// Give this execution its own cancellation context so that workers can be
	// stopped without cancelling the caller's context.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Prepare the output before starting any workers. If the output cannot be
	// used, there is no need to start reading input.
	err = out.Begin(runCtx, plan.ResultKind())
	if err != nil {
		return outputError(ctx, err)
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	var workers sync.WaitGroup
	current := startSource(runCtx, &workers, src)

	// Start with the source as the current stream. Each new stage reads from
	// that stream and replaces it with its own output, building the pipeline in
	// query order.
	for i, step := range steps {
		switch step.Kind {
		case core.Filter:
			current = startFilter(runCtx, &workers, current, step, i+1)

		case core.Limit:
			current = startLimit(runCtx, &workers, current, step)

		case core.Offset:
			current = startOffset(runCtx, &workers, current, step)

		case core.Project:
			current = startProject(runCtx, &workers, current, step, i+1)

		case core.SortAscending, core.SortDescending:
			current = startOrder(runCtx, &workers, current, step, i+1)
		}
	}

	var runErr error
	var value any

	// Terminal operations consume the final stream and produce one value.
	// Otherwise, records are written individually as they arrive.
	if hasTerminal {
		switch terminal.Kind {
		case core.Count:
			var count int64
			count, runErr = consumeCount(runCtx, current, terminal, len(steps)+1)
			if runErr == nil {
				value = count
			}

		case core.First:
			value, runErr = consumeFirst(runCtx, current)

		case core.Last:
			value, runErr = consumeLast(runCtx, current)

		case core.Max, core.MaxBy, core.Min, core.MinBy:
			value, runErr = consumeExtrema(runCtx, current, terminal, len(steps)+1)

		default:
			runErr = fmt.Errorf("unsupported terminal kind %v", terminal.Kind)
		}
	} else {
		for {
			result, open, err := receive(runCtx, current.events)
			if err != nil {
				runErr = err
				break
			}

			if !open {
				break
			}

			if result.err != nil {
				runErr = result.err
				break
			}

			err = out.WriteItem(runCtx, result.item)
			if err != nil {
				runErr = outputError(ctx, err)
				break
			}
		}
	}

	// Stop the final stream so that upstream workers can exit. Keep the
	// execution context active on success so that output can be finalised.
	current.stop()
	if runErr != nil || ctx.Err() != nil {
		cancel()
	}

	// Wait for every worker to finish before writing a final value or
	// completing the output. This also ensures that no worker is still using
	// the source when Run returns.
	workers.Wait()

	if runErr != nil {
		return runErr
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	if hasTerminal {
		err = out.WriteValue(runCtx, value)
		if err != nil {
			return outputError(ctx, err)
		}

		err = ctx.Err()
		if err != nil {
			return err
		}
	}

	err = out.End(runCtx)
	if err != nil {
		return outputError(ctx, err)
	}
	return nil
}

// outputError adds context to a failure reported by the output.
//
// If the output returns the caller's cancellation error directly, that error is
// returned unchanged.
//
// A wrapped error may contain additional information about a failed write, so
// the complete error is preserved.
func outputError(ctx context.Context, cause error) error {
	callerErr := ctx.Err()
	if callerErr != nil && cause == callerErr {
		return callerErr
	}

	return &Error{
		Cause: cause,
		Phase: "output",
	}
}

// validatePlan checks that the plan contains supported operations and that each
// operation has the information it needs to run.
//
// For example, a filter requires a condition and a sorting stage requires an
// expression that produces a sort key.
//
// Invalid plans are rejected before reading input or writing output. A copy of
// the validated steps is returned.
func validatePlan(plan *core.Plan) ([]core.Step, error) {
	if plan == nil {
		return nil, errors.New("plan is nil")
	}

	kind := plan.ResultKind()
	if kind != core.Records && kind != core.Value {
		return nil, errors.New("unsupported result kind")
	}

	terminal, hasTerminal := plan.Terminal()
	if hasTerminal {
		switch terminal.Kind {
		case core.Count:
			if terminal.Key != nil {
				return nil, errors.New("count terminal must not have a key")
			}

		case core.First, core.Last:
			if terminal.Key != nil {
				return nil, errors.New("first and last terminals must not have a key")
			}

		case core.Max, core.MaxBy, core.Min, core.MinBy:
			if terminal.Key == nil {
				return nil, errors.New("extrema terminal must have a key")
			}

		default:
			return nil, fmt.Errorf("unsupported terminal kind %v", terminal.Kind)
		}
	}

	steps := plan.Steps()
	if len(steps) == 0 && !hasTerminal {
		return nil, errors.New("plan has no steps")
	}

	for i, step := range steps {
		switch step.Kind {
		case core.Filter:
			if step.Predicate == nil {
				return nil, fmt.Errorf("stage %d: missing predicate", i+1)
			}

		case core.Offset:
			if step.Limit < 0 {
				return nil, fmt.Errorf("stage %d: negative offset %d", i+1, step.Limit)
			}

		case core.Project:
			if len(step.Projection) == 0 {
				return nil, fmt.Errorf("stage %d: empty projection", i+1)
			}

			names := make(map[string]struct{}, len(step.Projection))

			for _, field := range step.Projection {
				if field.Name == "" || field.Eval == nil {
					return nil, fmt.Errorf("stage %d: invalid projection", i+1)
				}

				_, exists := names[field.Name]
				if exists {
					return nil, fmt.Errorf("stage %d: duplicate projection %q", i+1, field.Name)
				}

				names[field.Name] = struct{}{}
			}

		case core.Limit:
			if step.Limit < 0 {
				return nil, fmt.Errorf("stage %d: negative limit %d", i+1, step.Limit)
			}

		case core.SortAscending, core.SortDescending:
			if step.Key == nil {
				return nil, fmt.Errorf("stage %d: missing ordering key", i+1)
			}

		default:
			return nil, fmt.Errorf("stage %d: unsupported step kind %v", i+1, step.Kind)
		}
	}
	return steps, nil
}
