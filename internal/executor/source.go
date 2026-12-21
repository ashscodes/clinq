package executor

import (
	"context"
	"errors"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

func startSource(ctx context.Context, workers *sync.WaitGroup, src core.Source) stream {
	return startWorker(ctx,
		workers,
		nil,
		func(workerCtx context.Context, emit func(core.Item) error) error {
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
