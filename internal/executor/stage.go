package executor

import (
	"context"
	"fmt"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// startFilter starts a worker that evaluates a predicate against each incoming
// record and forwards records for which it returns true.
//
// The predicate must return a boolean. Evaluation errors and non-boolean
// results stop the worker and are reported with the stage and record positions.
//
// Matching records are forwarded unchanged and in their original order.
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

// startLimit starts a worker that forwards up to the specified number of
// records in the order they are received.
//
// Once the limit is reached, the worker stops its upstream producer without
// waiting for the remaining input. A limit of zero completes without receiving
// any records.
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

// startOffset skips the requested number of records, then forwards the rest
// unchanged and in their original order.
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

// startProject starts a worker that creates a new record containing the
// selected fields for each incoming record.
//
// Each field is evaluated against the original input record. The projected
// record is forwarded only after all fields have been evaluated successfully.
//
// Nested objects and arrays may remain shared with the input record and must be
// treated as read-only.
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
