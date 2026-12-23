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

// decodeJSONLine decodes and normalises a single JSON Lines record. The line
// must contain exactly one JSON object, optionally surrounded by whitespace.
// Additional values and invalid trailing data are rejected.
func decodeJSONLine(line []byte) (core.Item, error) {
	decoder := stdjson.NewDecoder(bytes.NewReader(line))

	// Preserve the original numeric text until it can be converted to
	// an int64 or float64 during normalisation.
	decoder.UseNumber()

	var value any
	err := decoder.Decode(&value)
	if err != nil {
		return nil, err
	}

	// A second decode must reach the end of the line. Any additional
	// value or malformed data makes the record invalid.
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

// readLines reads JSON Lines input and emits one record for each non-blank
// line. The final record does not require a trailing newline.
//
// Physical line numbers and record numbers are tracked separately so that
// errors identify the correct location, including when blank lines have been
// skipped.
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

		// ReadBytes allows records to exceed the default token size limit
		// imposed by bufio.Scanner.
		line, readErr := reader.ReadBytes('\n')

		// A final record may arrive alongside EOF without a trailing newline.
		// Only a standalone EOF indicates successful completion.
		finalLine := readErr == io.EOF
		if readErr != nil && !finalLine {
			return fmt.Errorf("read JSON Lines at line %d: %w", lineNumber, readErr)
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
			return fmt.Errorf("JSON Lines record %d, line %d: %w", record+1, currentLine, err)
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
