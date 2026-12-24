package executor

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
)

// orderEntry keeps a record alongside the value used to sort it.
//
// Storing the key allows the sorting algorithm to compare records repeatedly
// without recalculating the expression.
type orderEntry struct {
	item core.Item // Original record.
	key  any       // Value used to determine its position.
}

// startOrder implements orderBy and orderByDescending.
//
// Each incoming record is stored alongside its calculated sort key. For
// example, orderBy(price * quantity) calculates the total once for each record.
//
// All incoming records must be collected before sorting begins. Memory usage
// therefore grows with the number of records that reach this stage.
//
// Records with equal keys retain their original order in both ascending and
// descending results.
//
// If reading or evaluating a key fails, the stage returns an error before
// forwarding any sorted records.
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

				// The first key determines whether the remaining keys must be
				// numbers or strings. Check each key as it arrives so that
				// sorting can proceed without repeating these checks.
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

			// A stable sort preserves the original order of records with equal
			// keys.
			slices.SortStableFunc(entries, func(left, right orderEntry) int {
				// Swap the comparison arguments for descending order. Reversing
				// the completed slice would also reverse records with equal
				// keys.
				if descending {
					return eval.CompareValidated(right.key, left.key)
				}
				return eval.CompareValidated(left.key, right.key)
			})

			// Sorting cannot be interrupted once it has started. Check for
			// cancellation before sorting and again before forwarding results.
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
