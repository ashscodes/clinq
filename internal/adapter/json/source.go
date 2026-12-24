// Package json implements reading and writing JSON arrays and JSON Lines
// (JSONL) for clinq.
//
// Records are read and written individually, allowing queries to process large
// inputs without the adapter having to load the entire dataset into memory.
//
// The implementation is shared by the command-line application and the public
// JSON adapter.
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
	// Auto determines the input format from the first character after any
	// leading whitespace. An opening square bracket indicates a JSON array and
	// an opening brace indicates JSON Lines.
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

// Read reads records from the input and passes each one to emit in the order it
// appears.
//
// When [Auto] is selected, Read determines the input format before processing
// the first record. Empty input and input containing only whitespace produce no
// records.
//
// Reading stops when the input ends, an error occurs or the context is
// cancelled.
//
// If emit returns an error, Read stops immediately and returns that error
// unchanged.
func (s *source) Read(ctx context.Context, emit func(core.Item) error) error {
	if s == nil {
		return errors.New("JSON source is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if core.IsNilEndpoint(s.reader) {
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
			return &core.InputError{
				Err: fmt.Errorf(
					"JSON input starts with unexpected byte %#x at line %d",
					first,
					detectedLine),
				Line: detectedLine,
			}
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

// NewSource creates a [core.Source] that reads JSON records from reader using
// the supplied format.
//
// The reader and format are checked when Read is called. Creating the source
// does not read any input.
//
// The caller is responsible for closing the reader when necessary and
// interrupting blocked reads if the context is cancelled.
func NewSource(reader io.Reader, format InputFormat) core.Source {
	return &source{
		format: format,
		reader: reader,
	}
}

// firstSignificantByte skips leading JSON whitespace and returns the first
// remaining byte and its line number, starting at one.
//
// The byte is left in the reader so that the JSON decoder can process it as
// part of the input.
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
