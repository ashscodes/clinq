package executor

import (
	"context"
	"fmt"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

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
