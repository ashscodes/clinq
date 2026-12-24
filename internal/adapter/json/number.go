package json

import (
	"errors"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/jsonnumber"
)

// normalizeJSONRecord converts a decoded JSON object into a [core.Item].
//
// Each record must be a JSON object. Other top-level values, such as arrays,
// strings and null, are rejected.
//
// Numbers are converted to the types supported by clinq, including those inside
// nested objects and arrays.
func normalizeJSONRecord(value any) (core.Item, error) {
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, errors.New("JSON record must be an object")
	}

	normalized, err := normalizeJSONValue(object)
	if err != nil {
		return nil, err
	}

	result, ok := normalized.(map[string]any)
	if !ok {
		return nil, errors.New("normalized JSON record is not an object")
	}
	return core.Item(result), nil
}

// normalizeJSONValue converts decoded JSON numbers into the numeric types
// supported by clinq.
//
// For example, 42 becomes an int64, while 42.0 and 4.2e1 become float64 values.
//
// Nested objects and arrays are checked recursively. Strings, booleans and null
// values are left unchanged.
//
// The decoded record belongs to the adapter at this point, so its contents can
// be updated directly without creating a copy.
func normalizeJSONValue(value any) (any, error) {
	switch value := value.(type) {
	case stdjson.Number:
		// The JSON decoder has already checked the number's syntax, so only
		// conversion and range checks are needed.
		return jsonnumber.ConvertDecoded(value)

	// The adapter has just decoded this record and has not shared it with the
	// query yet. It is safe to update its values directly.
	case map[string]any:
		for key, child := range value {
			result, err := normalizeJSONValue(child)
			if err != nil {
				return nil, err
			}

			value[key] = result
		}
		return value, nil

	case []any:
		for i, child := range value {
			result, err := normalizeJSONValue(child)
			if err != nil {
				return nil, err
			}

			value[i] = result
		}
		return value, nil

	default:
		return value, nil
	}
}
