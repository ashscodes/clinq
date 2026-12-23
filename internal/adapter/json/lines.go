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

func decodeJSONLine(line []byte) (core.Item, error) {
	decoder := stdjson.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()

	var value any
	err := decoder.Decode(&value)
	if err != nil {
		return nil, err
	}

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

func isBlankJSONLine(line []byte) bool {
	for _, value := range line {
		if !isJSONWhitespace(value) {
			return false
		}
	}
	return true
}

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

		line, readErr := reader.ReadBytes('\n')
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
