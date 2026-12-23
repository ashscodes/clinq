// Package json provides input and output adapters for JSON and JSON Lines
// (JSONL).
//
// It reads and writes records individually, allowing queries to process large
// datasets without loading the entire input into memory.
package json

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/ashscodes/clinq/internal/core"
)

// InputFormat specifies how records are encoded in the input.
type InputFormat uint8

const (
	// Auto detects the input format from the first non-whitespace byte.
	Auto InputFormat = iota

	// Array reads records from a JSON array of objects.
	Array

	// Lines reads one JSON object per non-blank line.
	Lines
)

// source reads records from an underlying reader using the configured input
// format.
type source struct {
	format InputFormat
	reader io.Reader
}

// Read decodes records in order and passes each one to emit. Reading stops when
// the input is exhausted, an error occurs, the context is cancelled or emit
// returns an error.
//
// When automatic detection is enabled, empty input and input containing only
// whitespace produce no records.
//
// Errors returned by emit are passed back to the caller unchanged.
func (s *source) Read(ctx context.Context, emit func(core.Item) error) error {
	if s == nil {
		return errors.New("JSON source is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if s.reader == nil {
		return errors.New("JSON reader is nil")
	}

	if emit == nil {
		return errors.New("JSON emit callback is nil")
	}

	if s.format != Auto && s.format != Array && s.format != Lines {
		return errors.New("unknown JSON input format")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	reader := bufio.NewReader(s.reader)
	startLine := int64(1)
	format := s.format

	if format == Auto {
		first, detectedLine, found, err := firstSignificantByte(ctx, reader)
		if err != nil {
			return err
		}

		if !found {
			return nil
		}

		// Preserve the original line number for diagnostics after skipping
		// leading whitespace during format detection.
		startLine = detectedLine

		// An opening bracket indicates a JSON array. An opening brace indicates
		// JSON Lines, which also supports a single object.
		switch first {
		case '[':
			format = Array

		case '{':
			format = Lines

		default:
			return fmt.Errorf(
				"JSON input starts with unexpected byte %#x at line %d",
				first,
				detectedLine)
		}
	}

	switch format {
	case Array:
		return readArray(ctx, reader, emit)

	case Lines:
		return readLines(ctx, reader, emit, startLine)

	default:
		return errors.New("unknown JSON input format")
	}
}

// NewSource creates a source that reads JSON records from reader using the
// supplied input format.
//
// The caller retains ownership of the reader and is responsible for closing it
// when necessary. If reading can block, the caller must arrange to interrupt
// pending reads when the context is cancelled.
func NewSource(reader io.Reader, format InputFormat) core.Source {
	return &source{
		format: format,
		reader: reader,
	}
}

// firstSignificantByte skips leading JSON whitespace and returns the first
// remaining byte and its one-based line number without consuming that byte.
//
// The boolean reports whether a non-whitespace byte was found.
func firstSignificantByte(ctx context.Context, reader *bufio.Reader) (byte, int64, bool, error) {
	line := int64(1)

	for {
		err := ctx.Err()
		if err != nil {
			return 0, line, false, err
		}

		bytes, err := reader.Peek(1)
		if err != nil {
			if err == io.EOF {
				return 0, line, false, nil
			}
			return 0, line, false, err
		}

		value := bytes[0]
		if !isJSONWhitespace(value) {
			return value, line, true, nil
		}

		_, err = reader.ReadByte()
		if err != nil {
			return 0, line, false, err
		}

		if value == '\n' {
			line++
		}
	}
}

// isJSONWhitespace reports whether a byte is a space, tab, carriage return or
// line feed.
func isJSONWhitespace(value byte) bool {
	return value == ' ' ||
		value == '\t' ||
		value == '\r' ||
		value == '\n'
}
