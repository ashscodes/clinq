package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

// interruptibleOutput preserves the reason a write was interrupted when
// cancellation closes the underlying writer.
//
// A blocked write may report that the file was closed. Keeping the cancellation
// error as well allows callers to determine why it was closed.
type interruptibleOutput struct {
	commandErr func() error // Reports cancellation of the entire command.
	output     core.Output  // Output responsible for writing query results.
}

// outputError preserves both the original writer error and the cancellation
// error when a write is interrupted.
//
// The command and executor use separate contexts. Cancellation can close the
// writer before the executor's context has received the cancellation signal.
//
// In that case, the command's context provides the reason the writer was
// closed.
//
// Writer errors unrelated to a closed file are returned unchanged.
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

	// Keep both errors so callers can use errors.Is to check for cancellation
	// and the original writer failure independently.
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

// watchOutputCancellation closes the supplied writer when the command is
// cancelled, allowing a blocked write to return.
//
// Monitoring continues for the duration of the query. A single cancellation
// callback is shared by all writes and does not need to be created for every
// record.
//
// The returned function stops monitoring and waits for any close operation
// already in progress. It may be called more than once.
func watchOutputCancellation(ctx context.Context, writer io.Closer) func() {
	if ctx == nil {
		return func() {}
	}

	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = writer.Close()
		close(closeDone)
	})

	// Monitoring is stopped explicitly after execution and again during
	// deferred cleanup. Run the shutdown logic only once.
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			if !stop() {
				<-closeDone
			}
		})
	}
}
