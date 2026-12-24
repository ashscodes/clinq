package json

import (
	"errors"
	"testing"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

func BenchmarkNestedJSONNormalization(b *testing.B) {
	// Both runs build a fresh record each time. The in-place version replaces
	// the original numbers, so reusing the record would skip those conversions
	// on later passes.
	b.Run("in-place", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := normalizeJSONRecord(nestedJSONRecordForBenchmark())
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("copying", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := normalizeJSONRecordCopying(nestedJSONRecordForBenchmark())
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

func nestedJSONRecordForBenchmark() map[string]any {
	return map[string]any{
		"id": stdjson.Number("9007199254740993"),
		"profile": map[string]any{
			"name": "Ada",
			"scores": []any{
				stdjson.Number("1"),
				stdjson.Number("2.5"),
				map[string]any{
					"recent": []any{
						stdjson.Number("3"),
						stdjson.Number("4.25"),
					},
				},
			},
		},
	}
}

// normalizeJSONRecordCopying gives the benchmark a baseline that copies every
// map and slice while using the same number conversions as the adapter.
func normalizeJSONRecordCopying(value any) (core.Item, error) {
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, errors.New("JSON record must be an object")
	}

	normalized, err := normalizeJSONValueCopying(object)
	if err != nil {
		return nil, err
	}

	result, ok := normalized.(map[string]any)
	if !ok {
		return nil, errors.New("normalized JSON record is not an object")
	}
	return core.Item(result), nil
}

func normalizeJSONValueCopying(value any) (any, error) {
	switch value := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, child := range value {
			normalized, err := normalizeJSONValueCopying(child)
			if err != nil {
				return nil, err
			}
			result[key] = normalized
		}
		return result, nil

	case []any:
		result := make([]any, len(value))
		for i, child := range value {
			normalized, err := normalizeJSONValueCopying(child)
			if err != nil {
				return nil, err
			}
			result[i] = normalized
		}
		return result, nil

	default:
		return normalizeJSONValue(value)
	}
}
