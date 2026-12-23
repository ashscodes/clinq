package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/ashscodes/clinq/internal/core"
)

type interruptibleOutput struct {
	output core.Output
}

func (o interruptibleOutput) Begin(ctx context.Context, kind core.ResultKind) error {
	err := o.output.Begin(ctx, kind)
	return outputError(ctx, err)
}

func (o interruptibleOutput) End(ctx context.Context) error {
	err := o.output.End(ctx)
	return outputError(ctx, err)
}

func (o interruptibleOutput) WriteItem(ctx context.Context, item core.Item) error {
	err := o.output.WriteItem(ctx, item)
	return outputError(ctx, err)
}

func (o interruptibleOutput) WriteValue(ctx context.Context, value any) error {
	err := o.output.WriteValue(ctx, value)
	return outputError(ctx, err)
}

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

func watchOutputCancellation(ctx context.Context, writer io.Closer) func() {
	if ctx == nil {
		return func() {}
	}

	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = writer.Close()
		close(closeDone)
	})

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			if !stop() {
				<-closeDone
			}
		})
	}
}
