package eval

import (
	"math"
	"testing"
)

func TestAdd(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    int64
		wantErr bool
	}{
		{
			"positive",
			int64(20),
			int64(5),
			25,
			false,
		},
		{
			"negative",
			int64(-20),
			int64(5),
			-15,
			false,
		},
		{
			"maximum",
			int64(math.MaxInt64),
			int64(0),
			math.MaxInt64,
			false,
		},
		{
			"minimum",
			int64(math.MinInt64),
			int64(0),
			math.MinInt64,
			false,
		},
		{
			"positive overflow",
			int64(math.MaxInt64),
			int64(1),
			0,
			true,
		},
		{
			"negative overflow",
			int64(math.MinInt64),
			int64(-1),
			0,
			true,
		},
		{
			"invalid left",
			"20",
			int64(5),
			0,
			true,
		},
		{
			"invalid right",
			int64(20),
			true,
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Add(tc.left, tc.right)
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
				t.Errorf("got %v (%T), want int64(%d)", got, got, tc.want)
			}
		})
	}
}

func TestAddFloat(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    float64
		wantErr bool
	}{
		{
			"floats",
			1.5,
			2.5,
			4,
			false,
		},
		{
			"integer and float",
			int64(2),
			0.5,
			2.5,
			false,
		},
		{
			"float and integer",
			0.5,
			int64(2),
			2.5,
			false,
		},
		{
			"large exact integer",
			int64(9007199254740994),
			0.0,
			9007199254740994,
			false,
		},
		{
			"integer minimum",
			int64(math.MinInt64),
			0.0,
			float64(math.MinInt64),
			false,
		},
		{
			"inexact left",
			int64(9007199254740993),
			0.5,
			0,
			true,
		},
		{
			"inexact right",
			0.5,
			int64(9007199254740993),
			0,
			true,
		},
		{
			"float overflow",
			math.MaxFloat64,
			math.MaxFloat64,
			0,
			true,
		},
		{
			"infinite operand",
			math.Inf(1),
			1.0,
			0,
			true,
		},
		{
			"NaN operand",
			1.0,
			math.NaN(),
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Add(tc.left, tc.right)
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
				t.Errorf("got %v (%T), want float64(%v)", got, got, tc.want)
			}
		})
	}
}

func TestCompareNumbers(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    int
		wantErr bool
	}{
		{
			"integers",
			int64(2),
			int64(3),
			-1,
			false,
		},
		{
			"equal mixed",
			int64(5),
			float64(5),
			0,
			false,
		},
		{
			"mixed precision",
			int64(9007199254740993),
			float64(9007199254740992),
			1,
			false,
		},
		{
			"reversed",
			float64(9007199254740992),
			int64(9007199254740993),
			-1,
			false,
		},
		{
			"integer maximum",
			int64(math.MaxInt64),
			float64(9223372036854775808),
			-1,
			false,
		},
		{
			"signed zero",
			int64(0),
			math.Copysign(0, -1),
			0,
			false,
		},
		{
			"invalid type",
			true,
			int64(1),
			0,
			true,
		},
		{
			"infinity",
			int64(1),
			math.Inf(1),
			0,
			true,
		},
		{
			"NaN",
			math.NaN(),
			int64(1),
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CompareNumbers(tc.left, tc.right)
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
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDivide(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    float64
		wantErr bool
	}{
		{
			"integers",
			int64(5),
			int64(2),
			2.5,
			false,
		},
		{
			"whole result",
			int64(4),
			int64(2),
			2,
			false,
		},
		{
			"minimum integer",
			int64(math.MinInt64),
			int64(-1),
			9223372036854775808.0,
			false,
		},
		{
			"zero divisor",
			int64(1),
			int64(0),
			0,
			true,
		},
		{
			"negative zero divisor",
			1.0,
			math.Copysign(0, -1),
			0,
			true,
		},
		{
			"inexact numerator",
			int64(9007199254740993),
			int64(1),
			0,
			true,
		},
		{
			"inexact divisor",
			int64(1),
			int64(9007199254740993),
			0,
			true,
		},
		{
			"float overflow",
			math.MaxFloat64,
			math.SmallestNonzeroFloat64,
			0,
			true,
		},
		{
			"invalid type",
			true,
			int64(1),
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Divide(tc.left, tc.right)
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
				t.Errorf("got %v (%T), want float64(%v)", got, got, tc.want)
			}
		})
	}
}

func TestMultiply(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    any
		wantErr bool
	}{
		{
			"integers",
			int64(-3),
			int64(4),
			int64(-12),
			false,
		},
		{
			"zero",
			int64(0),
			int64(math.MinInt64),
			int64(0),
			false,
		},
		{
			"minimum",
			int64(math.MinInt64),
			int64(1),
			int64(math.MinInt64),
			false,
		},
		{
			"positive overflow",
			int64(math.MaxInt64),
			int64(2),
			nil,
			true,
		},
		{
			"negative overflow",
			int64(math.MinInt64),
			int64(2),
			nil,
			true,
		},
		{
			"minimum times minus one",
			int64(math.MinInt64),
			int64(-1),
			nil,
			true,
		},
		{
			"minus one times minimum",
			int64(-1),
			int64(math.MinInt64),
			nil,
			true,
		},
		{
			"mixed",
			int64(3),
			0.5,
			1.5,
			false,
		},
		{
			"inexact promotion",
			int64(9007199254740993),
			1.0,
			nil,
			true,
		},
		{
			"float overflow",
			math.MaxFloat64,
			2.0,
			nil,
			true,
		},
		{
			"invalid type",
			true,
			int64(1),
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Multiply(tc.left, tc.right)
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

func TestMultiplySignedBoundaries(t *testing.T) {
	tests := []struct {
		name    string
		left    int64
		right   int64
		want    int64
		wantErr bool
	}{
		{
			"positive inside",
			3037000499,
			3037000499,
			9223372030926249001,
			false,
		},
		{
			"negative left inside",
			-3037000499,
			3037000499,
			-9223372030926249001,
			false,
		},
		{
			"negative right inside",
			3037000499,
			-3037000499,
			-9223372030926249001,
			false,
		},
		{
			"both negative inside",
			-3037000499,
			-3037000499,
			9223372030926249001,
			false,
		},
		{
			"mixed magnitudes",
			3037000499,
			3037000500,
			9223372033963249500,
			false,
		},
		{
			"negative mixed magnitudes",
			-3037000500,
			3037000499,
			-9223372033963249500,
			false,
		},
		{
			"positive overflow",
			3037000500,
			3037000500,
			0,
			true,
		},
		{
			"negative left overflow",
			-3037000500,
			3037000500,
			0,
			true,
		},
		{
			"negative right overflow",
			3037000500,
			-3037000500,
			0,
			true,
		},
		{
			"both negative overflow",
			-3037000500,
			-3037000500,
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Multiply(tc.left, tc.right)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an overflow error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v (%T), want int64(%d)", got, got, tc.want)
			}
		})
	}
}

func TestRemainder(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    int64
		wantErr bool
	}{
		{
			"positive",
			int64(5),
			int64(2),
			1,
			false,
		},
		{
			"negative dividend",
			int64(-5),
			int64(2),
			-1,
			false,
		},
		{
			"negative divisor",
			int64(5),
			int64(-2),
			1,
			false,
		},
		{
			"minimum integer",
			int64(math.MinInt64),
			int64(-1),
			0,
			false,
		},
		{
			"zero divisor",
			int64(1),
			int64(0),
			0,
			true,
		},
		{
			"float operand",
			1.0,
			int64(2),
			0,
			true,
		},
		{
			"invalid type",
			int64(1),
			true,
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Remainder(tc.left, tc.right)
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
				t.Errorf("got %v (%T), want int64(%d)", got, got, tc.want)
			}
		})
	}
}

func TestSubtract(t *testing.T) {
	tests := []struct {
		name    string
		left    any
		right   any
		want    any
		wantErr bool
	}{
		{
			"integers",
			int64(20),
			int64(5),
			int64(15),
			false,
		},
		{
			"minimum boundary",
			int64(math.MinInt64),
			int64(math.MinInt64),
			int64(0),
			false,
		},
		{
			"negative overflow",
			int64(math.MinInt64),
			int64(1),
			nil,
			true,
		},
		{
			"positive overflow",
			int64(math.MaxInt64),
			int64(-1),
			nil,
			true,
		},
		{
			"mixed",
			1.5,
			int64(2),
			-0.5,
			false,
		},
		{
			"inexact promotion",
			int64(9007199254740993),
			0.5,
			nil,
			true,
		},
		{
			"float overflow",
			math.MaxFloat64,
			-math.MaxFloat64,
			nil,
			true,
		},
		{
			"invalid type",
			true,
			int64(1),
			nil,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Subtract(tc.left, tc.right)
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
