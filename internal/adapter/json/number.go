package json

import (
	"errors"
	"math"
	"strconv"
	"strings"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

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

func normalizeJSONValue(value any) (any, error) {
	switch value := value.(type) {
	case stdjson.Number:
		raw := value.String()
		if !strings.ContainsAny(raw, ".eE") {
			number, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return nil, errors.New("JSON integer is outside int64 range")
			}
			return number, nil
		}

		number, err := strconv.ParseFloat(raw, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, errors.New("invalid JSON decimal")
		}

		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, errors.New("JSON decimal is outside finite float64 range")
		}
		return number, nil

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
