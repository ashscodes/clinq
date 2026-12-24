// Package jsonnumber converts JSON numbers into the numeric types supported by
// clinq.
//
// It provides the same conversion rules for numbers read from JSON input and
// those supplied directly by Go applications.
//
// Whole numbers such as 42 become int64 values. Numbers containing a decimal
// point or exponent, such as 42.0 or 4.2e1, become float64 values.
package jsonnumber

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// Convert checks that a [json.Number] contains exactly one valid JSON number
// and converts it to an int64 or float64.
//
// A Go application can create a [json.Number] from any string, so the value
// must be checked before conversion.
//
// Convert returns an error for invalid numbers, integers outside the int64
// range and floating-point values that exceed the finite float64 range.
//
// Use [ConvertDecoded] when the JSON decoder has already checked the number's
// syntax.
func Convert(value json.Number) (any, error) {
	raw := value.String()

	if len(raw) == 0 {
		return nil, errors.New("invalid JSON number")
	}

	// json.Valid also accepts surrounding whitespace and other JSON values,
	// such as strings and null. Check the first and last bytes to ensure the
	// input contains only a number.
	first := raw[0]
	last := raw[len(raw)-1]

	if first != '-' && (first < '0' || first > '9') {
		return nil, errors.New("invalid JSON number")
	}

	if last < '0' || last > '9' || !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid JSON number")
	}
	return convert(raw)
}

// ConvertDecoded converts a [json.Number] that has already been validated by
// the JSON decoder.
//
// It applies the same numeric conversion and range checks as [Convert] without
// checking the JSON syntax a second time.
//
// Use [Convert] for numbers supplied directly by Go applications.
func ConvertDecoded(value json.Number) (any, error) {
	return convert(value.String())
}

// convert converts a validated JSON number to an int64 or float64.
//
// Integers are parsed directly as int64 to avoid losing precision. For example,
// converting 9007199254740993 to float64 first would change its value to
// 9007199254740992.
func convert(raw string) (any, error) {
	if !strings.ContainsAny(raw, ".eE") {
		number, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, errors.New("JSON integer is outside int64 range")
		}
		return number, nil
	}

	// Very small numbers may round to zero, which is allowed. Reject invalid
	// numbers here and check separately for values that exceed the finite
	// float64 range.
	number, err := strconv.ParseFloat(raw, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, errors.New("invalid JSON decimal")
	}

	if math.IsNaN(number) || math.IsInf(number, 0) {
		return nil, errors.New("JSON decimal is outside finite float64 range")
	}
	return number, nil
}
