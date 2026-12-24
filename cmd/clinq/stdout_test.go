package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ashscodes/clinq/internal/core"

	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

type benchmarkWriteCloser struct{}

func (benchmarkWriteCloser) Write(p []byte) (int, error) {
	return io.Discard.Write(p)
}

func (benchmarkWriteCloser) Close() error {
	return nil
}

type blockingOutput struct {
	writer *blockingWriter
}

func (o blockingOutput) Begin(context.Context, core.ResultKind) error {
	return nil
}

func (o blockingOutput) End(context.Context) error {
	return nil
}

func (o blockingOutput) WriteItem(context.Context, core.Item) error {
	_, err := o.writer.Write(nil)
	return err
}

func (o blockingOutput) WriteValue(context.Context, any) error {
	return nil
}

// blockingWriter signals when Write starts and waits for Close to release
// it. This lets the test cancel during a write without guessing how long to
// wait.
type blockingWriter struct {
	closed    chan struct{}
	closeOnce sync.Once
	entered   chan struct{}
	enterOnce sync.Once
	writeErr  error
}

func (w *blockingWriter) Close() error {
	w.closeOnce.Do(func() {
		close(w.closed)
	})
	return nil
}

func (w *blockingWriter) Write([]byte) (int, error) {
	w.enterOnce.Do(func() {
		close(w.entered)
	})
	<-w.closed
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return 0, os.ErrClosed
}

func BenchmarkInterruptibleOutputWriteItem(b *testing.B) {
	item := core.Item{
		"id":     int64(42),
		"active": true,
		"name":   "Ada",
		"tags":   []any{"compiler", "query"},
	}

	b.Run("background-context", func(b *testing.B) {
		benchmarkWriteItemVariants(b, context.Background(), item)
	})

	b.Run("cancellable-context", func(b *testing.B) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		benchmarkWriteItemVariants(b, ctx, item)
	})
}

func TestInterruptibleOutputCancelsBlockedValueWrite(t *testing.T) {
	tests := []struct {
		name   string
		format jsonadapter.OutputFormat
	}{
		{
			name:   "JSON",
			format: jsonadapter.JSON,
		},
		{
			name:   "JSONL",
			format: jsonadapter.JSONL,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			ctx, cancel := context.WithCancel(testCtx)

			writerErr := errors.New("underlying write failure")
			writer := &blockingWriter{
				entered:  make(chan struct{}),
				closed:   make(chan struct{}),
				writeErr: errors.Join(os.ErrClosed, writerErr),
			}

			out := interruptibleOutput{
				output: jsonadapter.NewOutput(writer, tt.format),
			}

			stop := watchOutputCancellation(ctx, writer)

			defer func() {
				cancel()
				stop()
			}()

			err := out.Begin(ctx, core.Value)
			if err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)

			go func() {
				done <- out.WriteValue(ctx, int64(1))
			}()

			select {
			case <-writer.entered:
			case <-testCtx.Done():
				t.Fatalf("waiting for blocked write: %v", testCtx.Err())
			}

			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got error %v, want context cancellation", err)
				}

				if !errors.Is(err, writerErr) {
					t.Fatalf("got error %v, want writer error preserved", err)
				}

			case <-testCtx.Done():
				t.Fatalf("waiting for WriteValue: %v", testCtx.Err())
			}
		})
	}
}

func TestInterruptibleOutputClosesBlockedWriterOnCancel(t *testing.T) {
	writer := &blockingWriter{
		entered: make(chan struct{}),
		closed:  make(chan struct{}),
	}

	err := cancelBlockedOutput(t, writer)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context cancellation", err)
	}
}

func TestInterruptibleOutputPreservesCommandCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// WithoutCancel keeps the execution context active even after the
	// command closes the writer. This reproduces the gap before cancellation
	// reaches the executor without relying on timing.
	executionCtx := context.WithoutCancel(ctx)

	writerErr := errors.New("underlying write failure")
	writer := &blockingWriter{
		entered:  make(chan struct{}),
		closed:   make(chan struct{}),
		writeErr: errors.Join(os.ErrClosed, writerErr),
	}

	output := interruptibleOutput{
		commandErr: ctx.Err,
		output:     blockingOutput{writer: writer},
	}

	stop := watchOutputCancellation(ctx, writer)

	defer stop()
	defer writer.Close()

	done := make(chan error, 1)

	go func() {
		done <- output.WriteItem(executionCtx, core.Item{})
	}()

	select {
	case <-writer.entered:
	case <-time.After(time.Second):
		t.Fatal("output did not enter the blocked write")
	}

	cancel()

	select {
	case err := <-done:
		if executionCtx.Err() != nil {
			t.Fatal("execution context should still be active")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got error %v, want command cancellation", err)
		}

		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("got error %v, want closed writer error", err)
		}

		if !errors.Is(err, writerErr) {
			t.Fatalf("got error %v, want underlying writer error", err)
		}

	case <-time.After(time.Second):
		t.Fatal("output did not return after command cancellation")
	}
}

func TestInterruptibleOutputPreservesJoinedWriterErrorOnCancel(t *testing.T) {
	writerErr := errors.New("underlying write failure")
	writer := &blockingWriter{
		closed:   make(chan struct{}),
		entered:  make(chan struct{}),
		writeErr: errors.Join(os.ErrClosed, writerErr),
	}

	err := cancelBlockedOutput(t, writer)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context cancellation", err)
	}

	if !errors.Is(err, writerErr) {
		t.Fatalf("got error %v, want underlying writer error preserved", err)
	}
}

func benchmarkWriteItem(
	b *testing.B,
	ctx context.Context,
	item core.Item,
	wrap bool) {
	b.Helper()

	writer := benchmarkWriteCloser{}
	base := jsonadapter.NewOutput(writer, jsonadapter.JSONL)

	var output core.Output = base
	if wrap {
		output = interruptibleOutput{
			output: base,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()

	// The CLI sets up cancellation once per query. Reuse the same watcher
	// across all the records in this benchmark.
	var stopOutputCancellation func()
	if wrap {
		stopOutputCancellation = watchOutputCancellation(ctx, writer)
		defer stopOutputCancellation()
	}

	err := output.Begin(ctx, core.Records)
	if err != nil {
		b.Fatal(err)
	}

	for i := 0; i < b.N; i++ {
		err := output.WriteItem(ctx, item)
		if err != nil {
			b.Fatal(err)
		}
	}

	b.StopTimer()

	err = output.End(ctx)
	if err != nil {
		b.Fatal(err)
	}

	if stopOutputCancellation != nil {
		stopOutputCancellation()
	}
	b.StopTimer()
}

func benchmarkWriteItemVariants(b *testing.B, ctx context.Context, item core.Item) {
	b.Helper()

	b.Run("direct", func(b *testing.B) {
		benchmarkWriteItem(b, ctx, item, false)
	})

	b.Run("interruptible", func(b *testing.B) {
		benchmarkWriteItem(b, ctx, item, true)
	})
}

func cancelBlockedOutput(t *testing.T, writer *blockingWriter) error {
	t.Helper()

	output := interruptibleOutput{
		output: blockingOutput{writer: writer},
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopOutputCancellation := watchOutputCancellation(ctx, writer)
	defer stopOutputCancellation()

	done := make(chan error, 1)

	go func() {
		var item core.Item
		done <- output.WriteItem(ctx, item)
	}()

	select {
	case <-writer.entered:
	case <-time.After(time.Second):
		t.Fatal("output did not enter the blocked write")
	}

	cancel()

	select {
	case err := <-done:
		stopOutputCancellation()
		return err

	case <-time.After(time.Second):
		t.Fatal("output did not return after cancellation")
		return nil
	}
}
