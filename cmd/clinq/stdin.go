package main

import (
	"context"
	"io"

	"github.com/ashscodes/clinq"
)

// interruptibleInputSource wraps a source so that cancellation can interrupt a
// blocked read by closing the underlying input.
//
// Only input owned by the command may be closed.
type interruptibleInputSource struct {
	closeInput bool
	input      io.ReadCloser
	source     clinq.Source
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

	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = s.input.Close()
		close(closeDone)
	})

	err := s.source.Read(ctx, emit)

	// If cancellation has already started closing the input, wait for the
	// callback to finish before returning.
	if !stop() {
		<-closeDone
	}
	return err
}
