package executor

import (
	"context"
	"fmt"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// startFilter implements the where stage.
//
// It evaluates a condition against each incoming record and forwards the record
// unchanged when the condition is true.
//
// For example, where(age >= 18) forwards only records where age is at least 18.
//
// The condition must produce a boolean. Evaluation failures and unexpected
// result types are reported with the stage and record number.
func startFilter(
	ctx context.Context,
	workers *sync.WaitGroup,
	input stream,
	step core.Step,
	stageIndex int) stream {
	return startWorker(ctx,
		workers,
		input.stop,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			// Record numbers are relative to this stage because earlier stages
			// may have filtered or reordered the input.
			var record int64

			for {
				result, open, err := receive(workerCtx, input.events)
				if err != nil {
					return err
				}

				if !open {
					return nil
				}

				if result.err != nil {
					return result.err
				}

				record++
				value, err := step.Predicate(result.item)
				if err != nil {
					return evaluationError(err, "where", stageIndex, record, step.Span)
				}

				keep, ok := value.(bool)
				if !ok {
					return evaluationError(
						fmt.Errorf("predicate returned %T, want bool", value),
						"where",
						stageIndex,
						record,
						step.Span)
				}

				if !keep {
					continue
				}

				err = emit(result.item)
				if err != nil {
					return err
				}
			}
		})
}

// startLimit implements the take stage.
//
// It forwards up to the requested number of records in their original order,
// then stops the preceding worker.
//
// For example, take(5) can finish after five records even when the source has
// more records available.
//
// A limit of zero finishes without requesting any records from the preceding
// worker.
func startLimit(
	ctx context.Context,
	workers *sync.WaitGroup,
	input stream,
	step core.Step) stream {
	return startWorker(ctx,
		workers,
		input.stop,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			remaining := step.Limit

			// Check the remaining count before receiving so that the worker
			// never requests an additional record after reaching the limit.
			for remaining > 0 {
				result, open, err := receive(workerCtx, input.events)
				if err != nil {
					return err
				}

				if !open {
					return nil
				}

				if result.err != nil {
					return result.err
				}

				err = emit(result.item)
				if err != nil {
					return err
				}
				remaining--
			}
			return nil
		})
}

// startOffset implements the skip stage.
//
// It discards the requested number of records before forwarding the remaining
// records unchanged and in their original order.
//
// Errors encountered while skipping records are still reported.
func startOffset(
	ctx context.Context,
	workers *sync.WaitGroup,
	input stream,
	step core.Step) stream {
	return startWorker(ctx,
		workers,
		input.stop,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			remaining := step.Limit

			for {
				result, open, err := receive(workerCtx, input.events)
				if err != nil {
					return err
				}

				if !open {
					return nil
				}

				if result.err != nil {
					return result.err
				}

				if remaining > 0 {
					remaining--
					continue
				}

				err = emit(result.item)
				if err != nil {
					return err
				}
			}
		})
}

// startProject implements the select stage.
//
// It creates a new record containing the requested fields. For example,
// select(name, address.city) produces a record containing name and city.
//
// Every field is read from the same incoming record. The new record is
// forwarded only after all fields have been read successfully.
//
// Nested objects and arrays may be shared with the original record and must
// remain read-only.
func startProject(
	ctx context.Context,
	workers *sync.WaitGroup,
	input stream,
	step core.Step,
	stageIndex int) stream {
	return startWorker(ctx,
		workers,
		input.stop,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			// Record numbers are relative to this stage because earlier stages
			// may have filtered or reordered the input.
			var record int64

			for {
				result, open, err := receive(workerCtx, input.events)
				if err != nil {
					return err
				}

				if !open {
					return nil
				}

				if result.err != nil {
					return result.err
				}

				record++

				// Allocate a separate record so that selecting fields leaves
				// the original input unchanged.
				projected := make(core.Item, len(step.Projection))

				for _, field := range step.Projection {
					value, err := field.Eval(result.item)
					if err != nil {
						return evaluationError(err, "select", stageIndex, record, step.Span)
					}
					projected[field.Name] = value
				}

				err = emit(projected)
				if err != nil {
					return err
				}
			}
		})
}
