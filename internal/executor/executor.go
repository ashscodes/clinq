// Package executor runs compiled queries against a source of records and writes
// the results to an output.
//
// It connects pipeline stages, manages their workers and coordinates
// cancellation, early completion and error handling.
package executor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// Run executes a compiled plan, reading records from src and writing results to
// out.
//
// Each execution creates its own workers and can safely share a plan with other
// executions. All workers must exit before Run returns.
//
// A stage may finish early when it has received enough records. In that case,
// upstream workers are stopped and the remaining input may go unread.
//
// Run calls End only after the pipeline completes successfully and all workers
// have exited. A successful End completes the execution, even if the context is
// cancelled during finalisation.
func Run(ctx context.Context, plan *core.Plan, src core.Source, out core.Output) error {
	if ctx == nil {
		return errors.New("context is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if nilEndpoint(src) || nilEndpoint(out) {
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

	// Each stage reads from the preceding stage and provides the input for the
	// next one.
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

// nilEndpoint reports whether a source or output is nil, including when an
// interface contains a nil pointer.
func nilEndpoint(value any) bool {
	if value == nil {
		return true
	}

	ref := reflect.ValueOf(value)
	return ref.Kind() == reflect.Pointer && ref.IsNil()
}

// outputError adds execution context to an output failure. If the output
// returns the caller's context error directly, that error is returned
// unchanged.
//
// Wrapped errors retain their additional information.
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

// validatePlan checks that a plan contains supported steps and that each step
// has the information required for execution.
//
// It returns a copy of the validated steps so that invalid plans can be
// rejected before reading input or writing output.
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
