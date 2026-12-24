package main

import (
	"context"
	"io"

	"github.com/ashscodes/clinq"
)

// interruptibleInputSource allows a query to stop while the source is waiting
// for more input.
//
// For example, a program may send one record through a pipe and leave the pipe
// open. A query using take(1) should still be able to finish without waiting
// for another record.
//
// Cancelling a context alone cannot interrupt every blocked read. When the
// command owns the input, closing it allows a supported reader to stop waiting.
type interruptibleInputSource struct {
	closeInput bool          // Whether the command may close the input.
	input      io.ReadCloser // Input that can be closed to interrupt a read.
	source     clinq.Source  // Source responsible for decoding records.
}

// Read delegates record processing to the underlying source.
//
// When the command owns the input, cancellation closes it to interrupt any
// pending read. If closing has already started, Read waits for it to finish
// before returning.
//
// Borrowed input remains under the caller's control.
func (s interruptibleInputSource) Read(
	ctx context.Context,
	emit func(clinq.Item) error) error {
	if !s.closeInput {
		return s.source.Read(ctx, emit)
	}

	// Arrange for cancellation to close the input even if the source is blocked
	// inside Read and cannot check the context itself.
	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = s.input.Close()
		close(closeDone)
	})

	err := s.source.Read(ctx, emit)

	// A false result means the callback has already started or completed. Wait
	// for it to finish so that Read cannot return while the input is still
	// being closed.
	if !stop() {
		<-closeDone
	}
	return err
}
