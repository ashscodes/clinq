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
	commandErr func() error
	output     core.Output
}

// outputError preserves both the writer error and the cancellation error when
// closing the output interrupts a write.
//
// The command context may be cancelled before cancellation reaches the
// execution context.
func (o interruptibleOutput) outputError(ctx context.Context, err error) error {
	if err == nil || !errors.Is(err, os.ErrClosed) {
		return err
	}

	var ctxErr error
	if ctx != nil {
		ctxErr = ctx.Err()
	}

	if ctxErr == nil && o.commandErr != nil {
		ctxErr = o.commandErr()
	}

	if ctxErr == nil {
		return err
	}
	return errors.Join(ctxErr, err)
}

// Begin prepares the underlying output for the requested result kind.
func (o interruptibleOutput) Begin(ctx context.Context, kind core.ResultKind) error {
	err := o.output.Begin(ctx, kind)
	return o.outputError(ctx, err)
}

// End finalises the underlying output.
func (o interruptibleOutput) End(ctx context.Context) error {
	err := o.output.End(ctx)
	return o.outputError(ctx, err)
}

// WriteItem forwards a single record to the underlying output.
func (o interruptibleOutput) WriteItem(ctx context.Context, item core.Item) error {
	err := o.output.WriteItem(ctx, item)
	return o.outputError(ctx, err)
}

// WriteValue forwards a single value to the underlying output.
func (o interruptibleOutput) WriteValue(ctx context.Context, value any) error {
	err := o.output.WriteValue(ctx, value)
	return o.outputError(ctx, err)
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
