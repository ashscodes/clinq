package executor

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/ashscodes/clinq/internal/core"
)

func TestReceive(t *testing.T) {
	sourceErr := errors.New("source failed")
	tests := []struct {
		name      string
		value     event
		send      bool
		close     bool
		cancel    bool
		want      event
		wantOpen  bool
		wantError error
	}{
		{
			name: "record",
			value: event{
				item: core.Item{
					"id": int64(1),
				},
			},
			send: true,
			want: event{
				item: core.Item{
					"id": int64(1),
				},
			},
			wantOpen: true,
		},
		{
			name:     "terminal error",
			value:    event{err: sourceErr},
			send:     true,
			want:     event{err: sourceErr},
			wantOpen: true,
		},
		{
			name:  "closed",
			close: true,
		},
		{
			name: "already cancelled",
			value: event{
				item: core.Item{
					"id": int64(1),
				},
			},
			send:      true,
			cancel:    true,
			wantError: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// Buffer the event so it can already be waiting when we cancel.
			// An earlier cancellation should win even when a record is
			// ready.
			events := make(chan event, 1)
			if tt.send {
				events <- tt.value
			}

			if tt.close {
				close(events)
			}

			if tt.cancel {
				cancel()
			}

			got, open, err := receive(ctx, events)
			if !reflect.DeepEqual(got.item, tt.want.item) ||
				got.err != tt.want.err ||
				open != tt.wantOpen ||
				!errors.Is(err, tt.wantError) {
				t.Fatalf("got %+v, open=%v, error=%v; want %+v, open=%v, error=%v",
					got,
					open,
					err,
					tt.want,
					tt.wantOpen,
					tt.wantError)
			}
		})
	}
}

func TestWorkerStopWhileReceiving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		input := make(chan event)
		started := make(chan struct{})
		inputStopped := make(chan struct{})

		var workers sync.WaitGroup

		output := startWorker(
			t.Context(),
			&workers,
			func() { close(inputStopped) },
			func(ctx context.Context, _ func(core.Item) error) error {
				close(started)
				_, _, err := receive(ctx, input)
				return err
			})

		defer output.stop()

		done := make(chan struct{})

		go func() {
			workers.Wait()
			close(done)
		}()

		// No one sends on input. Wait until the worker is blocked so the
		// test exercises cancellation during a read.
		synctest.Wait()

		select {
		case <-started:
		default:
			t.Fatal("worker did not start")
		}

		select {
		case <-done:
			t.Fatal("worker exited before being stopped")
		default:
		}

		output.stop()
		<-done

		select {
		case <-inputStopped:
		default:
			t.Fatal("upstream was not stopped")
		}

		_, open := <-output.events
		if open {
			t.Fatal("expected the stopped output to be closed")
		}
	})
}

func TestWorkerStopWithUndeliveredError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		started := make(chan struct{})
		cause := errors.New("worker failed")

		var workers sync.WaitGroup

		output := startWorker(ctx, &workers, nil, func(
			_ context.Context,
			_ func(core.Item) error) error {
			close(started)
			return cause
		})

		defer output.stop()

		done := make(chan struct{})

		go func() {
			workers.Wait()
			close(done)
		}()

		// No one reads the error. Wait until the worker is blocked trying to
		// send it, then check that stopping the stream releases it.
		synctest.Wait()

		select {
		case <-started:
		default:
			t.Fatal("worker did not start")
		}

		select {
		case <-done:
			t.Fatal("worker exited without delivering its error")
		default:
		}

		// Several callers may stop the same stream at once. All should
		// return safely without cancelling the parent context.
		var stoppers sync.WaitGroup

		for range 8 {
			stoppers.Go(func() {
				output.stop()
			})
		}

		stoppers.Wait()
		<-done

		_, open := <-output.events
		if open {
			t.Fatal("expected the stopped output to be closed")
		}

		if ctx.Err() != nil {
			t.Fatalf("local stop cancelled the parent: %v", ctx.Err())
		}
	})
}
