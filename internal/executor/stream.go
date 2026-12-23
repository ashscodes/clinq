package executor

import (
	"context"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// event carries either a single record or an error between workers. An error is
// the final event in a stream. No further records are sent after it.
type event struct {
	err  error
	item core.Item
}

// stream connects a worker to its consumer through a channel of events. The
// worker owns and closes the channel. The consumer can stop the worker when it
// no longer needs additional records.
type stream struct {
	events <-chan event       // Records and errors received in order.
	stop   context.CancelFunc // Requests that the producing worker stop.
}

// receive waits for the next event or context cancellation. The boolean reports
// whether an event was received.
//
// An error returned directly by receive indicates context cancellation. Errors
// from upstream workers are carried by the event itself.
func receive(ctx context.Context, src <-chan event) (event, bool, error) {
	// Check for existing cancellation before selecting between a ready channel
	// and a cancelled context.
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

// send delivers an event to the receiving worker or returns the context error
// if cancellation interrupts the send.
func send(ctx context.Context, dst chan<- event, value event) error {
	// Check for existing cancellation before selecting between a ready channel
	// and a cancelled context.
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

// startWorker starts a goroutine that produces records and returns a stream
// through which they can be received.
//
// Each worker has its own cancellation context, allowing consumers to stop
// individual workers without cancelling the entire execution.
//
// When the worker finishes, it stops its upstream producer, if present, and
// closes its output channel. If the worker fails, it attempts to deliver the
// error before closing the channel.
//
// The worker is registered with the supplied wait group so that the executor
// can wait for it to exit.
func startWorker(
	ctx context.Context,
	workers *sync.WaitGroup,
	stopInput context.CancelFunc,
	run func(context.Context, func(core.Item) error) error) stream {
	workerCtx, stop := context.WithCancel(ctx)

	// An unbuffered channel makes the producer wait until the consumer is ready
	// to receive each event.
	events := make(chan event)

	workers.Go(func() {
		defer stop()
		defer close(events)

		// Stop the upstream producer when this worker exits, including when a
		// stage has received enough records to finish early.
		if stopInput != nil {
			defer stopInput()
		}

		emit := func(item core.Item) error {
			return send(workerCtx, events, event{item: item})
		}

		err := run(workerCtx, emit)

		// Forward failures while the consumer is still interested in the
		// result. A consumer that finishes early can interrupt this send.
		if err != nil && workerCtx.Err() == nil {
			_ = send(workerCtx, events, event{err: err})
		}
	})

	return stream{
		events: events,
		stop:   stop,
	}
}
