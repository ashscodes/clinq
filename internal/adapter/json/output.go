package json

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"strconv"
	"strings"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

// OutputFormat specifies how query results are encoded.
type OutputFormat uint8

const (
	// JSON writes a sequence of records as a single JSON array.
	JSON OutputFormat = iota

	// JSONL writes each record on a separate line.
	JSONL
)

// maxJSONOutputDepth limits nesting so that generated JSON can be read back by
// the standard library's JSON decoder.
const maxJSONOutputDepth = 10000

// output writes query results to the supplied writer in the
// configured JSON format.
type output struct {
	format    OutputFormat    // Format used for record streams.
	kind      core.ResultKind // Whether the query returns records or a single value.
	writer    io.Writer       // Destination for the encoded results.
	wroteItem bool            // Whether a record has already been written.
}

// Begin checks the writer and output format before the query starts reading
// records.
//
// When writing a sequence of records as JSON, Begin writes the opening square
// bracket.
//
// JSON Lines and single-value results require no opening bracket.
func (o *output) Begin(ctx context.Context, kind core.ResultKind) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if core.IsNilEndpoint(o.writer) {
		return errors.New("JSON writer is nil")
	}

	if o.format != JSON && o.format != JSONL {
		return errors.New("unknown JSON output format")
	}

	if kind != core.Records && kind != core.Value {
		return errors.New("unsupported result kind for JSON output")
	}

	o.wroteItem = false

	err := ctx.Err()
	if err != nil {
		return err
	}

	o.kind = kind
	if kind == core.Value {
		return nil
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

// End completes a JSON record stream by writing the closing bracket and a
// trailing newline.
//
// JSON Lines and single-value results require no additional output.
func (o *output) End(ctx context.Context) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if core.IsNilEndpoint(o.writer) {
		return errors.New("JSON writer is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.kind == core.Value {
		return nil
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

// WriteItem encodes and writes one record without modifying the original record
// or its nested values.
//
// JSON arrays use commas to separate records. The complete record is encoded
// before writing its comma so that an encoding failure cannot leave a trailing
// comma.
//
// JSON Lines records are followed by a newline.
//
// Integer and floating-point values retain their numeric types when read back
// by clinq.
func (o *output) WriteItem(ctx context.Context, item core.Item) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if core.IsNilEndpoint(o.writer) {
		return errors.New("JSON writer is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.kind != core.Records {
		return errors.New("JSON output is not in record mode")
	}

	// The enclosing JSON array contributes one level of nesting. JSON Lines
	// records have no surrounding container.
	depth := 0
	if o.format == JSON {
		depth = 1
	}

	prepared, _, err := prepareJSONOutputValue(item, depth)
	if err != nil {
		return fmt.Errorf("marshal JSON record: %w", err)
	}

	data, err := stdjson.Marshal(prepared)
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

			// Writing the comma may have blocked. Check for cancellation again
			// before attempting to write the record.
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

// WriteValue writes a single query result as JSON followed by a newline.
//
// Both output formats use the same representation. For example, count() writes
// a number and first() writes an object or null. Neither result is wrapped in
// an array.
func (o *output) WriteValue(ctx context.Context, value any) error {
	if o == nil {
		return errors.New("JSON output is nil")
	}

	if ctx == nil {
		return errors.New("context is nil")
	}

	if core.IsNilEndpoint(o.writer) {
		return errors.New("JSON writer is nil")
	}

	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.kind != core.Value {
		return errors.New("JSON output is not in value mode")
	}

	prepared, _, err := prepareJSONOutputValue(value, 0)
	if err != nil {
		return fmt.Errorf("marshal JSON value: %w", err)
	}

	data, err := stdjson.Marshal(prepared)
	if err != nil {
		return fmt.Errorf("marshal JSON value: %w", err)
	}

	return writeBytes(o.writer, append(data, '\n'))
}

// NewOutput creates a [core.Output] that writes query results to writer using
// the supplied format.
//
// The writer and format are checked when Begin is called. Creating the output
// does not write any data.
//
// The caller is responsible for flushing or closing the writer when necessary
// and interrupting blocked writes if the context is cancelled.
func NewOutput(writer io.Writer, format OutputFormat) core.Output {
	return &output{
		format: format,
		writer: writer,
	}
}

// prepareJSONOutputMap checks an object's nesting depth and prepares its fields
// for JSON encoding.
//
// The original map is reused when no values need changing. Otherwise, a copy is
// created when the first change is encountered.
//
// The boolean reports whether a copy was created.
func prepareJSONOutputMap(value map[string]any, depth int) (map[string]any, bool, error) {
	if value == nil {
		return value, false, nil
	}

	depth++
	if depth > maxJSONOutputDepth {
		return nil, false, errors.New("JSON value exceeds maximum nesting depth")
	}

	var prepared map[string]any
	for key, child := range value {
		converted, changed, err := prepareJSONOutputValue(child, depth)
		if err != nil {
			return nil, false, err
		}

		// Delay copying until the first conversion is required so that
		// unchanged objects can be reused without additional allocations.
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

// prepareJSONOutputValue prepares a value for JSON encoding and checks the
// nesting depth of objects and arrays.
//
// The standard JSON encoder can write float64(42) as 42. Reading that value
// back into clinq would produce an int64 instead of a float64. Preparing it as
// 42.0 preserves its original type.
//
// Nested objects and arrays are checked in a single pass. They are copied only
// when one of their values needs to change.
//
// The boolean reports whether the original value was replaced.
func prepareJSONOutputValue(original any, depth int) (any, bool, error) {
	switch value := original.(type) {
	case float64:
		if !requiresJSONFloatPreparation(value) {
			return original, false, nil
		}

		number := strconv.FormatFloat(value, 'g', -1, 64)

		// A decimal point or exponent tells clinq to read the number back as a
		// float64. Add a decimal point only when the formatted number contains
		// neither.
		if !strings.ContainsAny(number, ".eE") {
			number += ".0"
		}

		// json.Number lets the encoder write the prepared number directly.
		// Returning a string would surround it with quotation marks.
		return stdjson.Number(number), true, nil

	case core.Item:
		prepared, changed, err := prepareJSONOutputMap(map[string]any(value), depth)
		if err != nil || !changed {
			return original, false, err
		}

		return core.Item(prepared), true, nil

	case map[string]any:
		prepared, changed, err := prepareJSONOutputMap(value, depth)
		if err != nil || !changed {
			return original, false, err
		}

		return prepared, true, nil

	case []any:
		if value == nil {
			return original, false, nil
		}

		depth++
		if depth > maxJSONOutputDepth {
			return nil, false, errors.New("JSON value exceeds maximum nesting depth")
		}

		var prepared []any
		for i, child := range value {
			converted, changed, err := prepareJSONOutputValue(child, depth)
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
			return original, false, nil
		}

		return prepared, true, nil

	default:
		return original, false, nil
	}
}

// requiresJSONFloatPreparation reports whether a floating-point value
// represents a whole number that may be written as an integer by the JSON
// encoder.
//
// Values such as 42.5 already contain a fractional part and can be encoded
// directly.
func requiresJSONFloatPreparation(value float64) bool {
	// Leave non-finite values unchanged so that the JSON encoder reports the
	// encoding error.
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	return math.Trunc(value) == value
}

// writeBytes writes all of data to w.
//
// If the writer accepts only part of the data without reporting an error,
// writeBytes returns [io.ErrShortWrite].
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
