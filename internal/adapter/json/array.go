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

// pendingErrorReader preserves the first error from the underlying reader.
//
// The JSON decoder may encounter a read error while checking whether another
// array element exists. That check does not return the error directly, so a
// later read must still receive it.
//
// Without this, the decoder could continue reading after a failure and
// incorrectly report that the input was processed successfully.
//
// Any data returned alongside an error is delivered first.
type pendingErrorReader struct {
	pending error
	reader  io.Reader
}

// Read returns any available data before reporting an error.
//
// Once an error has been encountered, every subsequent non-empty read returns
// that error without reading any more input.
func (r *pendingErrorReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.pending != nil {
		return 0, r.pending
	}

	n, err := r.reader.Read(data)
	if err != nil {
		r.pending = err
		if n > 0 {
			return n, nil
		}
	}
	return n, err
}

// readArray reads a JSON array one object at a time.
//
// It first checks for an opening bracket, then decodes each object individually
// and passes it to emit. This allows processing to begin before the entire
// array has been received.
//
// After the final object, readArray checks for a closing bracket and rejects
// any remaining input other than JSON whitespace.
//
// Reading stops if decoding fails, the context is cancelled or emit returns an
// error.
func readArray(
	ctx context.Context,
	reader *bufio.Reader,
	emit func(core.Item) error) error {

	// Preserve errors returned alongside data so that decoder buffering cannot
	// hide a failure from the underlying reader.
	arrayReader := &pendingErrorReader{reader: reader}
	decoder := stdjson.NewDecoder(arrayReader)

	// Keep numbers in their original text form until we can determine whether
	// they should become int64 or float64 values. Converting everything to
	// float64 immediately could lose precision.
	decoder.UseNumber()

	err := ctx.Err()
	if err != nil {
		return err
	}

	// Read the opening bracket separately so that each object in the array can
	// be decoded without loading the entire array into memory.
	opening, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read JSON array opening delimiter: %w", err)
	}

	openingDelimiter, ok := opening.(stdjson.Delim)
	if !ok || openingDelimiter != '[' {
		return errors.New("expected a JSON array")
	}

	// The record number advances only after decoding succeeds. A decoding
	// failure therefore belongs to the next record.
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
			return &core.InputError{
				Err:    fmt.Errorf("decode JSON array record %d: %w", record+1, err),
				Record: record + 1,
			}
		}

		record++

		item, err := normalizeJSONRecord(value)
		if err != nil {
			return &core.InputError{
				Err:    fmt.Errorf("JSON array record %d: %w", record, err),
				Record: record,
			}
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

	// More can return false when reading fails as well as when the array ends.
	// Reading the closing bracket allows us to distinguish a complete array
	// from an interrupted or incomplete one.
	closing, err := decoder.Token()
	if err != nil {
		return &core.InputError{
			Err:    fmt.Errorf("read JSON array closing delimiter: %w", err),
			Record: record + 1,
		}
	}

	closingDelimiter, ok := closing.(stdjson.Delim)
	if !ok || closingDelimiter != ']' {
		return errors.New("expected the end of the JSON array")
	}

	// The decoder may already have read past the closing bracket. Check its
	// buffered data first so that unexpected trailing input cannot be missed.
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
