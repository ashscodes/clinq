package executor

import (
	"context"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// event carries a record or an error from one worker to the next.
//
// A record allows processing to continue. An error ends the stream and no
// further records are sent.
type event struct {
	err  error     // Failure reported by the worker.
	item core.Item // Record passed to the next stage.
}

// stream connects a worker that produces records to the next stage that
// receives them.
//
// For example, in where(active).take(5), the filter produces matching records
// and the limit receives them.
//
// Records and errors travel forwards through the events channel. The receiving
// stage can request that the producing worker stops when it no longer needs any
// records.
//
// The producing worker is responsible for closing the channel.
//
// Records and errors move forwards through the pipeline. Requests to stop
// reading move backwards.
//
//	Source ──→ Filter ──→ Project ──→ Limit ──→ Output
//	       ←──        ←──         ←──
//
// When the limit has received enough records, it stops the projection worker.
// The projection worker stops the filter, which in turn stops the source.
type stream struct {
	events <-chan event       // Records and errors received in order.
	stop   context.CancelFunc // Requests that the producing worker stop.
}

// receive waits for a record, a worker error, the end of the stream or context
// cancellation.
//
// The boolean reports whether an event was received. A false value with no error
// means the stream has ended.
//
// An error returned directly by receive indicates cancellation. An error
// reported by an earlier worker is carried inside the event.
func receive(ctx context.Context, src <-chan event) (event, bool, error) {
	// Check for cancellation before waiting. If both the channel and the
	// context are ready, select may otherwise choose to receive another record.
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

// send passes an event to the next worker.
//
// If the receiving worker is busy, send waits until it is ready. Cancelling the
// context interrupts that wait so that the sending worker can stop.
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

// startWorker runs a function in a new goroutine and returns a stream through
// which its results can be received.
//
// Each worker has its own cancellation context. This allows a stage to stop
// earlier workers without cancelling the entire query.
//
// For example, in where(active).take(5), the limit can stop the filter after
// receiving five matching records. The filter then stops the source.
//
// When a worker finishes, it requests that its input stops and closes its
// output channel. Any failure is passed to the next stage while it is still
// waiting for results.
//
// The worker is registered with the wait group so that [Run] can wait for it to
// finish.
func startWorker(
	ctx context.Context,
	workers *sync.WaitGroup,
	stopInput context.CancelFunc,
	run func(context.Context, func(core.Item) error) error) stream {
	workerCtx, stop := context.WithCancel(ctx)

	// An unbuffered channel makes the producer wait until the next worker is
	// ready. This prevents a faster stage from building up a queue of records
	// while a slower stage processes them.
	events := make(chan event)

	workers.Go(func() {
		// Deferred calls run in reverse order. Stop the input first, then close
		// the output channel and release the worker's context.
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
