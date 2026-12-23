package main

import (
	"context"
	"io"

	"github.com/ashscodes/clinq"
)

type interruptibleInputSource struct {
	closeInput bool
	input      io.ReadCloser
	source     clinq.Source
}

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
	if !stop() {
		<-closeDone
	}
	return err
}
