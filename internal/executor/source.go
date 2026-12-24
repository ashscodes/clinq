package executor

import (
	"context"
	"errors"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// startSource starts the first worker in a query pipeline.
//
// Each record supplied by the source is passed to the next stage in the order
// it was received.
//
// A nil record is rejected. Errors returned by the source are reported as input
// failures, preserving the original cause.
//
// The source must respond to cancellation so that it can stop reading when
// later stages have received enough records.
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
