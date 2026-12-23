package json

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/ashscodes/clinq/internal/core"
)

type InputFormat uint8

const (
	Auto InputFormat = iota
	Array
	Lines
)

type source struct {
	format InputFormat
	reader io.Reader
}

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

		startLine = detectedLine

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

func NewSource(reader io.Reader, format InputFormat) core.Source {
	return &source{
		format: format,
		reader: reader,
	}
}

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

func isJSONWhitespace(value byte) bool {
	return value == ' ' ||
		value == '\t' ||
		value == '\r' ||
		value == '\n'
}
