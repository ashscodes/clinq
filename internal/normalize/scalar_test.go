package normalize

import (
	"encoding/json"
	"math"
	"testing"
)

func TestNormalizeScalar(t *testing.T) {
	tests := []struct {
		name    string
		input   any
		want    any
		changed bool
	}{
		{
			name:    "nil",
			input:   nil,
			want:    nil,
			changed: false,
		},
		{
			name:    "bool",
			input:   true,
			want:    true,
			changed: false,
		},
		{
			name:    "string",
			input:   "00123",
			want:    "00123",
			changed: false,
		},
		{
			name:    "int",
			input:   int(1),
			want:    int64(1),
			changed: true,
		},
		{
			name:    "int8",
			input:   int8(2),
			want:    int64(2),
			changed: true,
		},
		{
			name:    "int16",
			input:   int16(3),
			want:    int64(3),
			changed: true,
		},
		{
			name:    "int32",
			input:   int32(4),
			want:    int64(4),
			changed: true,
		},
		{
			name:    "int64",
			input:   int64(5),
			want:    int64(5),
			changed: false,
		},
		{
			name:    "uint",
			input:   uint(6),
			want:    int64(6),
			changed: true,
		},
		{
			name:    "uint8",
			input:   uint8(7),
			want:    int64(7),
			changed: true,
		},
		{
			name:    "uint16",
			input:   uint16(8),
			want:    int64(8),
			changed: true,
		},
		{
			name:    "uint32",
			input:   uint32(9),
			want:    int64(9),
			changed: true,
		},
		{
			name:    "uint64 max",
			input:   uint64(math.MaxInt64),
			want:    int64(math.MaxInt64),
			changed: true,
		},
		{
			name:    "float32",
			input:   float32(1.5),
			want:    float64(1.5),
			changed: true,
		},
		{
			name:    "float64",
			input:   float64(2.5),
			want:    float64(2.5),
			changed: false,
		},
		{
			name:    "JSON integer",
			input:   json.Number("42"),
			want:    int64(42),
			changed: true,
		},
		{
			name:    "JSON decimal",
			input:   json.Number("2.0"),
			want:    float64(2),
			changed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed, err := normalizeScalar(tt.input)
			if err != nil {
				t.Fatal(err)
			}

			if got != tt.want || changed != tt.changed {
				t.Fatalf("got %#v, changed=%v; want %#v, changed=%v",
					got, changed, tt.want, tt.changed)
			}
		})
	}
}

func TestNormalizeScalarNegativeZero(t *testing.T) {
	negativeZero := math.Copysign(0, -1)

	for _, input := range []any{negativeZero, float32(negativeZero)} {
		got, _, err := normalizeScalar(input)
		if err != nil {
			t.Fatal(err)
		}

		number, ok := got.(float64)
		if !ok || number != 0 || !math.Signbit(number) {
			t.Fatalf("got %#v, want negative float64 zero", got)
		}
	}
}

func TestNormalizeScalarRejectsInvalidValues(t *testing.T) {
	var pointer *int

	inputs := []any{
		uint64(math.MaxInt64) + 1,
		math.NaN(),
		math.Inf(1),
		math.Inf(-1),
		float32(math.Inf(1)),
		string([]byte{0xff}),
		json.Number("01"),
		pointer,
	}

	for _, input := range inputs {
		_, _, err := normalizeScalar(input)
		if err == nil {
			t.Fatalf("expected error for %#v (%T)", input, input)
		}
	}
}
