package executor

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/ashscodes/clinq/internal/core"
)

type endlessSource struct {
	exited  chan struct{}
	started chan struct{}
}

func (s endlessSource) Read(ctx context.Context, emit func(core.Item) error) error {
	close(s.started)
	defer close(s.exited)

	for {
		err := ctx.Err()
		if err != nil {
			return err
		}

		err = emit(core.Item{"name": "Sam"})
		if err != nil {
			return err
		}
	}
}

type failingSource struct {
	err error
}

func (s failingSource) Read(_ context.Context, _ func(core.Item) error) error {
	return s.err
}

// repeatingSource keeps sending the same three people until stopped. A query
// that waits for the input to end would never finish.
type repeatingSource struct {
	started chan struct{}
	exited  chan struct{}
}

func (s repeatingSource) Read(ctx context.Context, emit func(core.Item) error) error {
	close(s.started)
	defer close(s.exited)

	records := []struct {
		name string
		age  int64
	}{
		{name: "A", age: 32},
		{name: "B", age: 16},
		{name: "C", age: 24},
	}

	for {
		for _, record := range records {
			err := ctx.Err()
			if err != nil {
				return err
			}

			err = emit(core.Item{"name": record.name, "age": record.age})
			if err != nil {
				return err
			}
		}
	}
}

type signallingSource struct {
	exited  chan struct{}
	started chan struct{}
}

func (s signallingSource) Read(ctx context.Context, emit func(core.Item) error) error {
	close(s.started)
	defer close(s.exited)

	return emit(core.Item{"id": int64(1)})
}

type sliceSource []core.Item

func (s sliceSource) Read(ctx context.Context, emit func(core.Item) error) error {
	for _, item := range s {
		err := ctx.Err()
		if err != nil {
			return err
		}

		err = emit(item)
		if err != nil {
			return err
		}
	}
	return nil
}

func TestSourceStream(t *testing.T) {
	sourceErr := errors.New("source failed")
	tests := []struct {
		name    string
		source  core.Source
		want    []core.Item
		wantErr error
	}{
		{
			name:   "empty",
			source: sliceSource{},
		},
		{
			name:   "records",
			source: sliceSource{{"id": int64(1)}, {"id": int64(2)}},
			want:   []core.Item{{"id": int64(1)}, {"id": int64(2)}},
		},
		{
			name:    "failure",
			source:  failingSource{err: sourceErr},
			wantErr: sourceErr,
		},
		{
			name:    "source returns cancellation",
			source:  failingSource{err: context.Canceled},
			wantErr: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

			var workers sync.WaitGroup
			stream := startSource(ctx, &workers, tt.source)
			defer func() {
				cancel()
				stream.stop()
				workers.Wait()
			}()

			var got []core.Item
			var gotErr error

			for {
				select {
				case <-ctx.Done():
					t.Fatalf("timed out waiting for source: %v", ctx.Err())

				case event, ok := <-stream.events:
					if !ok {
						if !reflect.DeepEqual(got, tt.want) {
							t.Fatalf("got records %#v, want %#v", got, tt.want)
						}

						if !errors.Is(gotErr, tt.wantErr) {
							t.Fatalf("got error %v, want %v", gotErr, tt.wantErr)
						}
						return
					}

					if gotErr != nil {
						t.Fatal("received an event after the terminal error")
					}

					if event.err != nil {
						if event.item != nil {
							t.Fatal("event contains both an item and an error")
						}
						gotErr = event.err
						continue
					}

					if event.item == nil {
						t.Fatal("received an empty event")
					}
					got = append(got, event.item)
				}
			}
		})
	}
}

func TestSourceStreamLocalStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	source := signallingSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	var workers sync.WaitGroup
	stream := startSource(ctx, &workers, source)
	defer stream.stop()

	select {
	case <-source.started:
	case <-ctx.Done():
		t.Fatalf("source did not start: %v", ctx.Err())
	}

	// Leave the record unread. Stopping twice must release the sender safely
	// and leave the caller's context active.
	stream.stop()
	stream.stop()

	done := make(chan struct{})
	go func() {
		workers.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("worker did not exit: %v", ctx.Err())
	}

	select {
	case <-source.exited:
	default:
		t.Fatal("source has not exited")
	}

	if ctx.Err() != nil {
		t.Fatalf("local stop cancelled the parent: %v", ctx.Err())
	}

	_, ok := <-stream.events
	if ok {
		t.Fatal("expected the stopped stream to be closed")
	}
}

func TestSourceStreamRejectsNilRecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	var workers sync.WaitGroup
	stream := startSource(ctx, &workers, sliceSource{nil})
	defer func() {
		cancel()
		stream.stop()
		workers.Wait()
	}()

	select {
	case <-ctx.Done():
		t.Fatalf("timed out waiting for error: %v", ctx.Err())

	case event, ok := <-stream.events:
		if !ok || event.item != nil || event.err == nil {
			t.Fatalf("expected a terminal error, got %+v, open=%v", event, ok)
		}
	}

	select {
	case <-ctx.Done():
		t.Fatalf("timed out waiting for closure: %v", ctx.Err())

	case event, ok := <-stream.events:
		if ok {
			t.Fatalf("unexpected event after error: %+v", event)
		}
	}
}
