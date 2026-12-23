package json

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ashscodes/clinq/internal/core"
)

type OutputFormat uint8

const (
	JSON OutputFormat = iota
	JSONL
)

type output struct {
	format    OutputFormat
	writer    io.Writer
	wroteItem bool
}

func (o *output) Begin(ctx context.Context, kind core.ResultKind) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if o.writer == nil {
		return errors.New("JSON writer is nil")
	}

	if o.format != JSON && o.format != JSONL {
		return errors.New("unknown JSON output format")
	}

	if kind != core.Records {
		return errors.New("unsupported result kind for JSON output")
	}

	o.wroteItem = false

	err := ctx.Err()
	if err != nil {
		return err
	}

	switch o.format {
	case JSON:
		return writeBytes(o.writer, []byte("["))

	case JSONL:
		// JSONL does not require any special beginning
		return nil

	default:
		return errors.New("unknown JSON output format")
	}
}

func (o *output) End(ctx context.Context) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if o.writer == nil {
		return errors.New("JSON writer is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	switch o.format {
	case JSON:
		return writeBytes(o.writer, []byte("]\n"))

	case JSONL:
		// JSONL does not require any special ending
		return nil

	default:
		return errors.New("unknown JSON output format")
	}
}

func (o *output) WriteItem(ctx context.Context, item core.Item) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if o.writer == nil {
		return errors.New("JSON writer is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	data, err := stdjson.Marshal(item)
	if err != nil {
		return fmt.Errorf("marshal JSON record: %w", err)
	}

	switch o.format {
	case JSON:
		if o.wroteItem {
			err := writeBytes(o.writer, []byte(","))
			if err != nil {
				return err
			}

			err = ctx.Err()
			if err != nil {
				return err
			}
		}

		err := writeBytes(o.writer, data)
		if err != nil {
			return err
		}
		o.wroteItem = true

	case JSONL:
		err := writeBytes(o.writer, append(data, '\n'))
		if err != nil {
			return err
		}
		o.wroteItem = true

	default:
		return errors.New("unknown JSON output format")
	}
	return nil
}

func (o *output) WriteValue(ctx context.Context, value any) error {
	return errors.New("JSON output does not support value results")
}

func NewOutput(writer io.Writer, format OutputFormat) core.Output {
	return &output{
		format: format,
		writer: writer,
	}
}

func writeBytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err != nil {
		return err
	}

	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}
