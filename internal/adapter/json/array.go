package json

import (
	"bufio"
	"context"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ashscodes/clinq/internal/core"
)

type pendingErrorReader struct {
	pending error
	reader  io.Reader
}

func (r *pendingErrorReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.pending != nil {
		err := r.pending
		r.pending = nil
		return 0, err
	}

	n, err := r.reader.Read(data)
	if n > 0 && err != nil {
		r.pending = err
		return n, nil
	}
	return n, err
}

func readArray(
	ctx context.Context,
	reader *bufio.Reader,
	emit func(core.Item) error) error {
	arrayReader := &pendingErrorReader{reader: reader}
	decoder := stdjson.NewDecoder(arrayReader)
	decoder.UseNumber()

	err := ctx.Err()
	if err != nil {
		return err
	}

	opening, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read JSON array opening delimiter: %w", err)
	}

	openingDelimiter, ok := opening.(stdjson.Delim)
	if !ok || openingDelimiter != '[' {
		return errors.New("expected a JSON array")
	}

	var record int64

	for {
		err = ctx.Err()
		if err != nil {
			return err
		}

		more := decoder.More()
		err = ctx.Err()
		if err != nil {
			return err
		}

		if !more {
			break
		}

		var value any
		err = decoder.Decode(&value)
		if err != nil {
			return fmt.Errorf("decode JSON array record %d: %w", record+1, err)
		}

		record++

		item, err := normalizeJSONRecord(value)
		if err != nil {
			return fmt.Errorf("JSON array record %d: %w", record, err)
		}

		err = ctx.Err()
		if err != nil {
			return err
		}

		err = emit(item)
		if err != nil {
			return err
		}
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	closing, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read JSON array closing delimiter: %w", err)
	}

	closingDelimiter, ok := closing.(stdjson.Delim)
	if !ok || closingDelimiter != ']' {
		return errors.New("expected the end of the JSON array")
	}

	tail := bufio.NewReader(io.MultiReader(decoder.Buffered(), arrayReader))

	for {
		err := ctx.Err()
		if err != nil {
			return err
		}

		value, err := tail.ReadByte()
		if err == io.EOF {
			return nil
		}

		if err != nil {
			return fmt.Errorf("read after JSON array: %w", err)
		}

		if !isJSONWhitespace(value) {
			return errors.New("unexpected data after JSON array")
		}
	}
}
