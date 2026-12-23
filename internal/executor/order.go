package executor

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
)

// orderEntry pairs a record with its validated sort key.
type orderEntry struct {
	item core.Item
	key  any
}

// startOrder collects records and evaluates each key once before sorting.
// Equal keys retain their input order in both directions.
func startOrder(
	ctx context.Context,
	workers *sync.WaitGroup,
	input stream,
	step core.Step,
	stageIndex int) stream {
	return startWorker(ctx, workers, input.stop,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			var name string
			var descending bool

			switch step.Kind {
			case core.SortAscending:
				name = "orderBy"

			case core.SortDescending:
				name = "orderByDescending"
				descending = true

			default:
				return fmt.Errorf("unsupported ordering kind %v", step.Kind)
			}

			var entries []orderEntry
			var firstKey any

			for {
				result, open, err := receive(workerCtx, input.events)
				if err != nil {
					return err
				}

				if !open {
					break
				}

				if result.err != nil {
					return result.err
				}

				record := int64(len(entries)) + 1

				key, err := step.Key(result.item)
				if err != nil {
					return evaluationError(err, name, stageIndex, record, step.Span)
				}

				err = eval.ValidateOrderKey(key, firstKey)
				if err != nil {
					return evaluationError(err, name, stageIndex, record, step.Span)
				}

				if len(entries) == 0 {
					firstKey = key
				}

				entries = append(entries, orderEntry{
					item: result.item,
					key:  key,
				})
			}

			err := workerCtx.Err()
			if err != nil {
				return err
			}

			slices.SortStableFunc(entries, func(left, right orderEntry) int {
				if descending {
					return eval.CompareValidated(right.key, left.key)
				}
				return eval.CompareValidated(left.key, right.key)
			})

			err = workerCtx.Err()
			if err != nil {
				return err
			}

			for _, entry := range entries {
				err := emit(entry.item)
				if err != nil {
					return err
				}
			}
			return nil
		})
}
