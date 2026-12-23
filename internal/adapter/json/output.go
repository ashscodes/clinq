package json

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/ashscodes/clinq/internal/core"
)

type OutputFormat uint8

const (
	JSON OutputFormat = iota
	JSONL
)

const maxJSONOutputDepth = 10000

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

	depth := 0
	if o.format == JSON {
		depth = 1
	}

	containsFloat, err := requiresJSONPreparation(item, depth)
	if err != nil {
		return fmt.Errorf("marshal JSON record: %w", err)
	}

	var data []byte
	if containsFloat {
		prepared, _, prepareErr := prepareJSONOutputItem(item)
		if prepareErr != nil {
			return fmt.Errorf("marshal JSON record: %w", prepareErr)
		}
		data, err = stdjson.Marshal(prepared)
	} else {
		data, err = stdjson.Marshal(item)
	}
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

func containsJSONFloatMap(value map[string]any, depth int) (bool, error) {
	if value == nil {
		return false, nil
	}

	depth++

	if depth > maxJSONOutputDepth {
		return false, errors.New("JSON value exceeds maximum nesting depth")
	}

	found := false
	for _, child := range value {
		containsFloat, err := requiresJSONPreparation(child, depth)
		if err != nil {
			return false, err
		}
		found = found || containsFloat
	}
	return found, nil
}

func prepareJSONOutputItem(item core.Item) (core.Item, bool, error) {
	prepared, changed, err := prepareJSONOutputMap(map[string]any(item))
	if err != nil || !changed {
		return item, false, err
	}
	return core.Item(prepared), true, nil
}

func prepareJSONOutputMap(value map[string]any) (map[string]any, bool, error) {
	var prepared map[string]any
	for key, child := range value {
		converted, changed, err := prepareJSONOutputValue(child)
		if err != nil {
			return nil, false, err
		}

		if changed && prepared == nil {
			prepared = make(map[string]any, len(value))
			maps.Copy(prepared, value)
		}

		if prepared != nil {
			prepared[key] = converted
		}
	}

	if prepared == nil {
		return value, false, nil
	}
	return prepared, true, nil
}

func prepareJSONOutputValue(value any) (any, bool, error) {
	switch value := value.(type) {
	case float64:
		if !requiresJSONFloatPreparation(value) {
			return value, false, nil
		}

		number := strconv.FormatFloat(value, 'g', -1, 64)
		if !strings.ContainsAny(number, ".eE") {
			number += ".0"
		}
		return stdjson.Number(number), true, nil

	case core.Item:
		prepared, changed, err := prepareJSONOutputMap(map[string]any(value))
		if err != nil || !changed {
			return value, false, err
		}
		return core.Item(prepared), true, nil

	case map[string]any:
		return prepareJSONOutputMap(value)

	case []any:
		var prepared []any
		for i, child := range value {
			converted, changed, err := prepareJSONOutputValue(child)
			if err != nil {
				return nil, false, err
			}

			if changed && prepared == nil {
				prepared = append([]any(nil), value...)
			}

			if prepared != nil {
				prepared[i] = converted
			}
		}

		if prepared == nil {
			return value, false, nil
		}
		return prepared, true, nil

	default:
		return value, false, nil
	}
}

func requiresJSONFloatPreparation(value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	return math.Trunc(value) == value
}

func requiresJSONPreparation(value any, depth int) (bool, error) {
	if depth > maxJSONOutputDepth {
		return false, errors.New("JSON value exceeds maximum nesting depth")
	}

	switch value := value.(type) {
	case float64:
		return requiresJSONFloatPreparation(value), nil

	case core.Item:
		if value == nil {
			return false, nil
		}
		return containsJSONFloatMap(map[string]any(value), depth)

	case map[string]any:
		return containsJSONFloatMap(value, depth)

	case []any:
		if value == nil {
			return false, nil
		}

		depth++

		if depth > maxJSONOutputDepth {
			return false, errors.New("JSON value exceeds maximum nesting depth")
		}

		found := false
		for _, child := range value {
			containsFloat, err := requiresJSONPreparation(child, depth)
			if err != nil {
				return false, err
			}
			found = found || containsFloat
		}
		return found, nil

	default:
		return false, nil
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
