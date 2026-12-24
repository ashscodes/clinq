package jsonnumber

import (
	"encoding/json"
	"math"
	"testing"
)

func TestConvert(t *testing.T) {
	tests := []struct {
		input string
		want  any
	}{
		{"0", int64(0)},
		{"-9223372036854775808", int64(-9223372036854775808)},
		{"9223372036854775807", int64(9223372036854775807)},
		{"9007199254740993", int64(9007199254740993)},
		{"2.0", float64(2)},
		{"1e2", float64(100)},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := Convert(json.Number(tt.input))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %#v (%T), want %#v (%T)", got, got, tt.want, tt.want)
			}
		})
	}
}

func TestConvertNegativeZero(t *testing.T) {
	// Both an explicit negative zero and a negative number too small to
	// represent as a float64 should preserve the negative sign.
	for _, input := range []string{"-0.0", "-1e-9999"} {
		t.Run(input, func(t *testing.T) {
			got, err := Convert(json.Number(input))
			if err != nil {
				t.Fatal(err)
			}

			number, ok := got.(float64)
			if !ok || number != 0 || !math.Signbit(number) {
				t.Fatalf("got %#v, want negative float64 zero", got)
			}
		})
	}
}

func TestConvertRejectsInvalidNumbers(t *testing.T) {
	inputs := []string{
		"",
		"+1",
		"01",
		"1.",
		"1e",
		" 1",
		"1 ",
		"\"1\"",
		"null",
		"1 2",
		"9223372036854775808",
		"-9223372036854775809",
		"1e309",
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			_, err := Convert(json.Number(input))
			if err == nil {
				t.Fatalf("expected error for %q", input)
			}
		})
	}
}
