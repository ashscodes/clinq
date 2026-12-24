package json

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

// decodeJSONLine reads a single JSON object from a line of input and converts
// it into a [core.Item].
//
// Whitespace is allowed before and after the object. Additional objects, values
// or invalid trailing characters are rejected.
func decodeJSONLine(line []byte) (core.Item, error) {
	decoder := stdjson.NewDecoder(bytes.NewReader(line))

	// Keep numbers in their original text form until we can determine whether
	// they should become int64 or float64 values. Converting everything to
	// float64 immediately could lose precision.
	decoder.UseNumber()

	var value any
	err := decoder.Decode(&value)
	if err != nil {
		return nil, err
	}

	// Decoding one object successfully does not guarantee that the rest of the
	// line is empty. A second decode must reach the end of the line without
	// finding another value or invalid data.
	var extra any
	err = decoder.Decode(&extra)
	if err == nil {
		return nil, errors.New("line contains more than one JSON value")
	}

	if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid data after JSON object: %w", err)
	}
	return normalizeJSONRecord(value)
}

// isBlankJSONLine reports whether a line is empty or contains only JSON
// whitespace.
func isBlankJSONLine(line []byte) bool {
	for _, value := range line {
		if !isJSONWhitespace(value) {
			return false
		}
	}
	return true
}

// readLines reads one JSON object from each non-blank line and passes it to
// emit.
//
// Blank lines are skipped, and the final record does not need to end with a
// newline.
//
// Line numbers and record numbers are tracked separately. For example, if the
// first two lines are blank, the first record appears on line three.
//
// Reading stops if decoding fails, the context is cancelled or emit returns an
// error.
func readLines(
	ctx context.Context,
	reader *bufio.Reader,
	emit func(core.Item) error,
	firstLine int64) error {
	var record int64
	lineNumber := firstLine

	for {
		err := ctx.Err()
		if err != nil {
			return err
		}

		// A single JSON record can be larger than the default line size
		// supported by bufio.Scanner. ReadBytes allows longer records without
		// requiring a fixed maximum line size.
		line, readErr := reader.ReadBytes('\n')

		// A final record may arrive alongside EOF without a trailing newline.
		// Only a standalone EOF indicates successful completion.
		finalLine := readErr == io.EOF
		if readErr != nil && !finalLine {
			return &core.InputError{
				Err:  fmt.Errorf("read JSON Lines at line %d: %w", lineNumber, readErr),
				Line: lineNumber,
			}
		}

		if len(line) == 0 {
			if finalLine {
				return nil
			}
			continue
		}

		// Count every physical line, including blank lines, while counting
		// only successfully decoded records towards the record number.
		currentLine := lineNumber
		lineNumber++

		if isBlankJSONLine(line) {
			if finalLine {
				return nil
			}
			continue
		}

		err = ctx.Err()
		if err != nil {
			return err
		}

		item, err := decodeJSONLine(line)
		if err != nil {
			return &core.InputError{
				Err:    fmt.Errorf("JSON Lines record %d, line %d: %w", record+1, currentLine, err),
				Record: record + 1,
				Line:   currentLine,
			}
		}

		err = ctx.Err()
		if err != nil {
			return err
		}

		record++
		err = emit(item)
		if err != nil {
			return err
		}

		if finalLine {
			return nil
		}
	}
}
