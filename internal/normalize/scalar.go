// Package normalize checks records supplied by Go applications and converts
// their values into types supported by clinq.
//
// It checks nested objects and arrays, rejects unsupported values and detects
// circular references.
//
// Records are never modified. Maps and slices are copied only when one of their
// values needs to change.
package normalize

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/jsonnumber"
)

// normalizeScalar checks and converts individual values such as numbers,
// strings and booleans.
//
// For example, int(42) becomes int64(42), while the string "42" remains
// unchanged.
//
// The boolean reports whether the value was converted to a different type.
func normalizeScalar(value any) (any, bool, error) {
	switch value := value.(type) {
	case nil, bool, int64:
		return value, false, nil

	case string:
		if !utf8.ValidString(value) {
			return nil, false, errors.New("string is not valid UTF-8")
		}
		return value, false, nil

	case int:
		return int64(value), true, nil

	case int8:
		return int64(value), true, nil

	case int16:
		return int64(value), true, nil

	case int32:
		return int64(value), true, nil

	case uint:
		return normalizeUnsigned(uint64(value))

	case uint8:
		return normalizeUnsigned(uint64(value))

	case uint16:
		return normalizeUnsigned(uint64(value))

	case uint32:
		return normalizeUnsigned(uint64(value))

	case uint64:
		return normalizeUnsigned(value)

	case float32:
		number, err := validateFloat(float64(value))
		if err != nil {
			return nil, false, err
		}
		return number, true, nil

	case float64:
		number, err := validateFloat(value)
		if err != nil {
			return nil, false, err
		}
		return number, false, nil

	case json.Number:
		// Go applications can create a json.Number from any string, so its
		// contents must be checked before conversion.
		number, err := jsonnumber.Convert(value)
		if err != nil {
			return nil, false, err
		}
		return number, true, nil

	default:
		return nil, false, fmt.Errorf("unsupported value type %T", value)
	}
}

// normalizeUnsigned converts an unsigned integer when it fits in int64.
func normalizeUnsigned(value uint64) (any, bool, error) {
	// Check the value before converting it, as an unsigned integer larger than
	// int64 can hold would become a negative number.
	if value > math.MaxInt64 {
		return nil, false, errors.New("unsigned integer is outside int64 range")
	}
	return int64(value), true, nil
}

// validateFloat rejects NaN, positive infinity and negative infinity.
func validateFloat(value float64) (float64, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("floating-point value must be finite")
	}
	return value, nil
}
