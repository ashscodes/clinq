package json

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

// pendingErrorReader preserves errors returned alongside data by an underlying
// reader.
//
// It allows the JSON decoder to process the available data before receiving the
// associated error on a subsequent read.
type pendingErrorReader struct {
	pending error
	reader  io.Reader
}

// Read returns any pending error before reading additional data. If the
// underlying reader returns both data and an error, the error is saved for the
// next non-empty read.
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

// readArray reads a JSON array of objects and emits each record as it becomes
// available.
//
// Each record is decoded and normalised individually. Reading stops if decoding
// fails, the context is cancelled or emit returns an error.
//
// Once the array has been consumed, the closing delimiter is checked and any
// remaining input must contain only JSON whitespace.
func readArray(
	ctx context.Context,
	reader *bufio.Reader,
	emit func(core.Item) error) error {
	// Preserve errors returned alongside data so that decoder buffering cannot
	// hide a failure from the underlying reader.
	arrayReader := &pendingErrorReader{reader: reader}
	decoder := stdjson.NewDecoder(arrayReader)

	// Preserve the original numeric text until it can be converted to an int64
	// or float64 during normalisation.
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

		// More may read additional input, so check for cancellation both before
		// and after looking ahead.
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

	// The decoder may have read beyond the closing bracket. Check its buffered
	// data before continuing with the underlying reader.
	tail := bufio.NewReader(io.MultiReader(decoder.Buffered(), arrayReader))

	for {
		err := ctx.Err()
		if err != nil {
			return err
		}

		value, err := tail.ReadByte()

		// Only a standalone EOF indicates successful completion. An error
		// joined with EOF may also contain a reader failure.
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
