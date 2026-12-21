package executor

import (
	"context"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

type event struct {
	err  error
	item core.Item
}

type stream struct {
	events <-chan event
	stop   context.CancelFunc
}

func receive(ctx context.Context, src <-chan event) (event, bool, error) {
	err := ctx.Err()
	if err != nil {
		return event{}, false, err
	}

	select {
	case <-ctx.Done():
		return event{}, false, ctx.Err()

	case value, ok := <-src:
		return value, ok, nil
	}
}

func send(ctx context.Context, dst chan<- event, value event) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()

	case dst <- value:
		return nil
	}
}

func startWorker(
	ctx context.Context,
	workers *sync.WaitGroup,
	stopInput context.CancelFunc,
	run func(context.Context, func(core.Item) error) error) stream {
	workerCtx, stop := context.WithCancel(ctx)
	events := make(chan event)

	workers.Go(func() {
		defer stop()
		defer close(events)

		if stopInput != nil {
			defer stopInput()
		}

		emit := func(item core.Item) error {
			return send(workerCtx, events, event{item: item})
		}

		err := run(workerCtx, emit)
		if err != nil && workerCtx.Err() == nil {
			// A stopped consumer can cancel this terminal send.
			_ = send(workerCtx, events, event{err: err})
		}
	})

	return stream{
		events: events,
		stop:   stop,
	}
}
