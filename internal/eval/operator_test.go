package eval

import (
	"math"
	"testing"
)

func TestNegate(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		want    any
		wantErr bool
	}{
		{
			"integer",
			int64(5),
			int64(-5),
			false,
		},
		{
			"negative integer",
			int64(-5),
			int64(5),
			false,
		},
		{
			"float",
			1.5,
			-1.5,
			false,
		},
		{
			"minimum integer",
			int64(math.MinInt64),
			nil,
			true,
		},
		{
			"infinity",
			math.Inf(1),
			nil,
			true,
		},
		{
			"NaN",
			math.NaN(),
			nil,
			true,
		},
		{
			"boolean",
			true,
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Negate(tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want %v (%T)", got, got, tc.want, tc.want)
			}
		})
	}
}
