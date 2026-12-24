package eval

import (
	"math"
	"math/big"
	"testing"
)

func BenchmarkCompareNumbers(b *testing.B) {
	cases := []struct {
		name  string
		left  any
		right any
		want  int
	}{
		{
			"IntInt",
			int64(26),
			int64(18),
			1,
		},
		{
			"FloatFloat",
			26.0,
			18.0,
			1,
		},
		{
			"IntFloat",
			int64(26),
			18.0,
			1,
		},
		{
			"FloatInt",
			26.0,
			int64(18),
			1,
		},
		{
			// Converting the integer to float64 first would round it
			// down and make these two different values compare equal.
			"MixedBoundary",
			int64(9007199254740993),
			9007199254740992.0,
			1,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			got, err := CompareNumbers(tc.left, tc.right)
			if err != nil || got != tc.want {
				b.Fatalf("got %d, %v, want %d", got, err, tc.want)
			}

			b.ReportAllocs()
			for b.Loop() {
				CompareNumbers(tc.left, tc.right)
			}
		})
	}
}

func BenchmarkExactFloat(b *testing.B) {
	cases := []struct {
		name    string
		input   any
		want    float64
		wantErr bool
	}{
		{
			"Float",
			18.5,
			18.5,
			false,
		},
		{
			"SmallInt",
			int64(18),
			18,
			false,
		},
		{
			"NegativeInt",
			int64(-18),
			-18,
			false,
		},
		{
			"Boundary",
			int64(1 << 53),
			1 << 53,
			false,
		},
		{
			"Inexact",
			int64(1<<53 + 1),
			0,
			true,
		},
		{
			"LargeExact",
			int64(1<<53 + 2),
			1<<53 + 2,
			false,
		},
		{
			"Minimum",
			int64(math.MinInt64),
			float64(math.MinInt64),
			false,
		},
		{
			"Maximum",
			int64(math.MaxInt64),
			0,
			true,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			got, err := exactFloat(tc.input)
			if tc.wantErr {
				if err == nil {
					b.Fatal("expected a precision-loss error")
				}
			} else if err != nil || got != tc.want {
				b.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}

			b.ReportAllocs()
			for b.Loop() {
				exactFloat(tc.input)
			}
		})
	}
}

func FuzzCheckedArithmetic(f *testing.F) {
	seeds := [][2]int64{
		{0, 0},
		{1, -1},
		{-7, 3},
		{math.MaxInt64, 1},
		{math.MinInt64, -1},
		{math.MinInt64, 1},
		{math.MaxInt64, -1},
		{math.MinInt64, 0},
		{math.MinInt64, math.MaxInt64},
		{3037000499, 3037000499},
		{3037000500, 3037000500},
		{-3037000500, 3037000500},
		{-3037000500, -3037000500},
	}

	for _, pair := range seeds {
		f.Add(pair[0], pair[1])
	}

	f.Fuzz(func(t *testing.T, x, y int64) {
		// big.Int can hold the full result even when it exceeds the
		// int64 range. This lets us check both the answer and when
		// clinq should report overflow.
		a, b := big.NewInt(x), big.NewInt(y)
		check := func(op string, run func(any, any) (any, error), want *big.Int) {
			t.Helper()
			got, err := run(x, y)
			if !want.IsInt64() {
				if err == nil || got != nil {
					t.Fatalf("%d %s %d: got %v, %v, want nil and overflow", x, op, y, got, err)
				}
				return
			}

			if err != nil || got != want.Int64() {
				t.Fatalf("%d %s %d: got %v (%T), %v, want int64(%s)", x, op, y, got, got, err, want)
			}
		}

		check("+", Add, new(big.Int).Add(a, b))
		check("-", Subtract, new(big.Int).Sub(a, b))
		check("*", Multiply, new(big.Int).Mul(a, b))
	})
}

func FuzzCompareMixedNumbers(f *testing.F) {
	seeds := []struct {
		integer int64
		float   float64
	}{
		{
			0,
			math.Copysign(0, -1),
		},
		{
			18,
			18.5,
		},
		{
			-18,
			-18.5,
		},
		{
			1 << 53,
			1 << 53,
		},
		{
			1<<53 + 1,
			1 << 53,
		},
		{
			-(1<<53 + 1),
			-(1 << 53),
		},
		{
			math.MaxInt64,
			float64(math.MaxInt64),
		},
		{
			math.MinInt64,
			float64(math.MinInt64),
		},
		{
			1,
			math.SmallestNonzeroFloat64,
		},
		{
			1,
			math.MaxFloat64,
		},
	}

	for _, seed := range seeds {
		f.Add(seed.integer, seed.float)
	}

	f.Fuzz(func(t *testing.T, integer int64, floating float64) {
		// Compare the numbers as exact fractions so the expected result
		// never depends on rounding the integer to a float64.
		integerRat := new(big.Rat).SetInt64(integer)
		floatRat := new(big.Rat).SetFloat64(floating)

		intFirst, intErr := CompareNumbers(integer, floating)
		floatFirst, floatErr := CompareNumbers(floating, integer)

		// SetFloat64 returns nil for NaN and either infinity. Both
		// argument orders must reject these values.
		if floatRat == nil {
			if intErr == nil || floatErr == nil {
				t.Fatalf("non-finite float: got errors %v and %v", intErr, floatErr)
			}
			return
		}

		want := integerRat.Cmp(floatRat)
		if intErr != nil || intFirst != want {
			t.Fatalf("int-float: got %d, %v; want %d", intFirst, intErr, want)
		}

		if floatErr != nil || floatFirst != -want {
			t.Fatalf("float-int: got %d, %v; want %d", floatFirst, floatErr, -want)
		}
	})
}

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
		{
			"integer limits",
			int64(math.MinInt64),
			int64(math.MaxInt64),
			-1,
			false,
		},
		{
			"reversed limits",
			int64(math.MaxInt64),
			int64(math.MinInt64),
			1,
			false,
		},
		{
			"equal integers",
			int64(-1),
			int64(-1),
			0,
			false,
		},
		{
			"float ordering",
			-1.5,
			2.5,
			-1,
			false,
		},
		{
			"equal floats",
			1.5,
			1.5,
			0,
			false,
		},
		{
			"float signed zero",
			math.Copysign(0, -1),
			0.0,
			0,
			false,
		},
		{
			"left float infinity",
			math.Inf(1),
			1.0,
			0,
			true,
		},
		{
			"right float infinity",
			1.0,
			math.Inf(-1),
			0,
			true,
		},
		{
			"left float NaN",
			math.NaN(),
			1.0,
			0,
			true,
		},
		{
			"right float NaN",
			1.0,
			math.NaN(),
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

func TestCompareNumbersMixedOrders(t *testing.T) {
	// Swapping the arguments reverses less than and greater than.
	// Equal values still compare as zero in either order.
	tests := []struct {
		name    string
		integer int64
		float   float64
		want    int
		wantErr bool
	}{
		{
			"less",
			18,
			18.5,
			-1,
			false,
		},
		{
			"equal",
			18,
			18.0,
			0,
			false,
		},
		{
			"negative",
			-18,
			-18.5,
			1,
			false,
		},
		{
			"signed zero",
			0,
			math.Copysign(0, -1),
			0,
			false,
		},
		{
			"boundary",
			1 << 53,
			1 << 53,
			0,
			false,
		},
		{
			"inexact beyond",
			1<<53 + 1,
			1 << 53,
			1,
			false,
		},
		{
			"exact beyond",
			1<<53 + 2,
			1 << 53,
			1,
			false,
		},
		{
			"maximum",
			math.MaxInt64,
			float64(math.MaxInt64),
			-1,
			false,
		},
		{
			"NaN",
			1,
			math.NaN(),
			0,
			true,
		},
		{
			"infinity",
			1,
			math.Inf(1),
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orders := []struct {
				name  string
				left  any
				right any
				want  int
			}{
				{
					"int-float",
					tc.integer,
					tc.float,
					tc.want,
				},
				{
					"float-int",
					tc.float,
					tc.integer,
					-tc.want,
				},
			}

			for _, order := range orders {
				t.Run(order.name, func(t *testing.T) {
					got, err := CompareNumbers(order.left, order.right)
					if tc.wantErr {
						if err == nil {
							t.Fatal("expected an error")
						}
						return
					}

					if err != nil {
						t.Fatal(err)
					}

					if got != order.want {
						t.Errorf("got %d, want %d", got, order.want)
					}
				})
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

func TestExactFloatIntegerBoundaries(t *testing.T) {
	// Just above 2^53, consecutive float64 values are two units apart.
	// Adding one loses precision, while adding two is still exact.
	// The same spacing applies on the negative side.
	tests := []struct {
		name    string
		value   int64
		want    float64
		wantErr bool
	}{
		{
			"positive boundary",
			1 << 53,
			1 << 53,
			false,
		},
		{
			"negative boundary",
			-(1 << 53),
			-(1 << 53),
			false,
		},
		{
			"positive inexact",
			1<<53 + 1,
			0,
			true,
		},
		{
			"negative inexact",
			-(1<<53 + 1),
			0,
			true,
		},
		{
			"positive exact beyond",
			1<<53 + 2,
			1<<53 + 2,
			false,
		},
		{
			"negative exact beyond",
			-(1<<53 + 2),
			-(1<<53 + 2),
			false,
		},
		{
			// MinInt64 is exactly -2^63. MaxInt64 is one less than
			// 2^63 and rounds up to 2^63 when converted to float64.
			"minimum",
			math.MinInt64,
			float64(math.MinInt64),
			false,
		},
		{
			"maximum",
			math.MaxInt64,
			0,
			true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := exactFloat(tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected a precision-loss error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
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
	// 3037000499 is the largest integer whose square fits in int64.
	// Try it and its neighbour with different signs to check both
	// ends of the range.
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
