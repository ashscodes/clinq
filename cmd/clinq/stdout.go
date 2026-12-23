package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// interruptibleOutput wraps an output and preserves cancellation information
// when closing the underlying writer interrupts a pending write.
type interruptibleOutput struct {
	output core.Output
}

// Begin prepares the underlying output for the requested result kind.
func (o interruptibleOutput) Begin(ctx context.Context, kind core.ResultKind) error {
	err := o.output.Begin(ctx, kind)
	return outputError(ctx, err)
}

// End finalises the underlying output.
func (o interruptibleOutput) End(ctx context.Context) error {
	err := o.output.End(ctx)
	return outputError(ctx, err)
}

// WriteItem forwards a single record to the underlying output.
func (o interruptibleOutput) WriteItem(ctx context.Context, item core.Item) error {
	err := o.output.WriteItem(ctx, item)
	return outputError(ctx, err)
}

// WriteValue forwards a single value to the underlying output.
func (o interruptibleOutput) WriteValue(ctx context.Context, value any) error {
	err := o.output.WriteValue(ctx, value)
	return outputError(ctx, err)
}

// outputError combines a closed-writer error with the context error when
// cancellation has occurred.
//
// Both errors are preserved so that callers can inspect the original failure
// and determine whether the context was cancelled.
func outputError(ctx context.Context, err error) error {
	if err == nil || ctx == nil || !errors.Is(err, os.ErrClosed) {
		return err
	}

	ctxErr := ctx.Err()
	if ctxErr == nil {
		return err
	}
	return errors.Join(ctxErr, err)
}

// watchOutputCancellation closes the writer when the context is cancelled,
// allowing blocked writes to return.
//
// The returned function stops monitoring cancellation and waits for any close
// operation already in progress. It is safe to call more than once.
func watchOutputCancellation(ctx context.Context, writer io.Closer) func() {
	if ctx == nil {
		return func() {}
	}

	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = writer.Close()
		close(closeDone)
	})

	// The caller may stop monitoring explicitly after execution and again
	// during deferred cleanup.
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			if !stop() {
				<-closeDone
			}
		})
	}
}
