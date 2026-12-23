package executor

import (
	"context"
	"errors"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// startSource starts a worker that reads records from the supplied source and
// forwards them to the execution pipeline in order.
//
// Nil records are rejected, and errors returned by the source are wrapped as
// input errors while preserving their underlying cause.
//
// The source must respond to cancellation so that reading can stop when
// downstream stages no longer require additional records.
func startSource(ctx context.Context, workers *sync.WaitGroup, src core.Source) stream {
	return startWorker(ctx,
		workers,
		nil,
		func(workerCtx context.Context, emit func(core.Item) error) error {
			// Use the worker's context so that reading can stop independently
			// of the overall execution.
			err := src.Read(workerCtx, func(item core.Item) error {
				if item == nil {
					return errors.New("source emitted a nil record")
				}
				return emit(item)
			})

			if err != nil {
				return &Error{Phase: "input", Cause: err}
			}
			return nil
		})
}
