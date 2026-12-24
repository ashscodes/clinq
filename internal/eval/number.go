package eval

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
)

// exactIntegerLimit is the largest positive integer up to which every integer
// can be represented exactly by a float64.
//
// A float64 has 53 bits of precision. Beyond 2^53, consecutive integers can be
// rounded to the same floating-point value.
//
// For example, converting 9007199254740993 to float64 produces
// 9007199254740992.
//
// The same limit applies to negative integers.
const exactIntegerLimit = 1 << 53

// Add returns the sum of two numbers. Adding two integers produces an int64. If
// either operand is a float64, the result is a float64.
//
// Add returns an error if the operation overflows or an integer cannot be
// converted to float64 without losing precision.
func Add(left, right any) (any, error) {
	a, leftInt := left.(int64)
	b, rightInt := right.(int64)

	// Check whether the result would exceed the int64 range before performing
	// the addition. An overflowing integer calculation would otherwise produce
	// an incorrect result.
	if leftInt && rightInt {
		if (b > 0 && a > math.MaxInt64-b) ||
			(b < 0 && a < math.MinInt64-b) {
			return nil, fmt.Errorf("integer addition overflow")
		}
		return a + b, nil
	}

	x, err := exactFloat(left)
	if err != nil {
		return nil, fmt.Errorf("cannot add %T and %T: %w", left, right, err)
	}

	y, err := exactFloat(right)
	if err != nil {
		return nil, fmt.Errorf("cannot add %T and %T: %w", left, right, err)
	}

	result := x + y
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil, fmt.Errorf("floating-point addition overflow")
	}
	return result, nil
}

// CompareNumbers compares two int64 or finite float64 values without losing
// precision, even when their types differ.
//
// Values of the same type are compared directly. When comparing an integer with
// a float, the integer is converted to float64 if it falls within the range
// where every integer is represented exactly.
//
// Larger integers are compared using exact arithmetic to avoid rounding errors.
//
// CompareNumbers returns -1 if left is smaller, 0 if the values are equal and 1
// if left is greater.
func CompareNumbers(left, right any) (int, error) {
	switch a := left.(type) {
	case int64:
		switch b := right.(type) {
		case int64:
			return cmp.Compare(a, b), nil

		case float64:
			if !isFinite(b) {
				return 0, fmt.Errorf("number must be finite")
			}

			if a >= -exactIntegerLimit && a <= exactIntegerLimit {
				return cmp.Compare(float64(a), b), nil
			}
			return compareLargeIntFloat(a, b), nil
		}

	case float64:
		if !isFinite(a) {
			return 0, fmt.Errorf("number must be finite")
		}

		switch b := right.(type) {
		case float64:
			if !isFinite(b) {
				return 0, fmt.Errorf("number must be finite")
			}
			return cmp.Compare(a, b), nil

		case int64:
			if b >= -exactIntegerLimit && b <= exactIntegerLimit {
				return cmp.Compare(a, float64(b)), nil
			}

			// The helper expects the integer first. Swap the arguments and
			// reverse the result to preserve the original comparison order.
			return -compareLargeIntFloat(b, a), nil
		}

	default:
		return 0, fmt.Errorf("expected a number, got %T", left)
	}
	return 0, fmt.Errorf("expected a number, got %T", right)
}

// Divide divides left by right and returns a float64.
//
// Division always produces a floating-point result, even when both arguments
// are integers. For example, 5 / 2 produces 2.5.
//
// Divide returns an error for division by zero, overflow or an integer
// conversion that would lose precision.
func Divide(left, right any) (any, error) {
	x, err := exactFloat(left)
	if err != nil {
		return nil, fmt.Errorf("cannot divide %T by %T: %w", left, right, err)
	}

	y, err := exactFloat(right)
	if err != nil {
		return nil, fmt.Errorf("cannot divide %T by %T: %w", left, right, err)
	}

	if y == 0 {
		return nil, fmt.Errorf("division by zero")
	}

	result := x / y
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil, fmt.Errorf("floating-point division overflow")
	}
	return result, nil
}

// Multiply returns the product of two numbers. Multiplying two integers
// produces an int64. If either operand is a float64, the result is a float64.
//
// Multiply returns an error if the operation overflows or an integer cannot be
// converted to float64 without losing precision.
func Multiply(left, right any) (any, error) {
	a, leftInt := left.(int64)
	b, rightInt := right.(int64)

	if leftInt && rightInt {
		var overflow bool

		// Check whether the multiplication would exceed the int64 range before
		// calculating the result.
		//
		// Dividing the appropriate integer limit by one operand tells us how
		// large the other operand can safely be. The signs determine which
		// limit and comparison to use.
		switch {
		case a > 0 && b > 0:
			overflow = a > math.MaxInt64/b

		case a > 0 && b < 0:
			overflow = b < math.MinInt64/a

		case a < 0 && b > 0:
			overflow = a < math.MinInt64/b

		case a < 0 && b < 0:
			overflow = a < math.MaxInt64/b
		}

		if overflow {
			return nil, fmt.Errorf("integer multiplication overflow")
		}
		return a * b, nil
	}

	x, err := exactFloat(left)
	if err != nil {
		return nil, fmt.Errorf("cannot multiply %T and %T: %w", left, right, err)
	}

	y, err := exactFloat(right)
	if err != nil {
		return nil, fmt.Errorf("cannot multiply %T and %T: %w", left, right, err)
	}

	result := x * y
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil, fmt.Errorf("floating-point multiplication overflow")
	}
	return result, nil
}

// Remainder returns the remainder after dividing left by right.
//
// Both arguments must be int64 values, and right must not be zero.
//
// A non-zero result has the same sign as left. For example, 7 % 3 returns 1 and
// -7 % 3 returns -1.
func Remainder(left, right any) (any, error) {
	a, leftOK := left.(int64)
	b, rightOK := right.(int64)
	if !leftOK || !rightOK {
		return nil, fmt.Errorf("cannot calculate remainder of %T and %T", left, right)
	}

	if b == 0 {
		return nil, fmt.Errorf("remainder by zero")
	}
	return a % b, nil
}

// Subtract returns the result of subtracting right from left. Subtracting two
// integers produces an int64. If either operand is a float64, the result is a
// float64.
//
// Subtract returns an error if the operation overflows or an integer cannot be
// converted to float64 without losing precision.
func Subtract(left, right any) (any, error) {
	a, leftInt := left.(int64)
	b, rightInt := right.(int64)

	// Check whether the result would exceed the int64 range before performing
	// the addition. An overflowing integer calculation would otherwise produce
	// an incorrect result.
	if leftInt && rightInt {
		if (b > 0 && a < math.MinInt64+b) ||
			(b < 0 && a > math.MaxInt64+b) {
			return nil, fmt.Errorf("integer subtraction overflow")
		}
		return a - b, nil
	}

	x, err := exactFloat(left)
	if err != nil {
		return nil, fmt.Errorf("cannot subtract %T and %T: %w", left, right, err)
	}

	y, err := exactFloat(right)
	if err != nil {
		return nil, fmt.Errorf("cannot subtract %T and %T: %w", left, right, err)
	}

	result := x - y
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil, fmt.Errorf("floating-point subtraction overflow")
	}
	return result, nil
}

// compareFiniteNumbers compares two numbers that have already been checked by
// the caller.
//
// Both values must be int64 or finite float64 values. Skipping repeated
// validation reduces the work needed when comparing numbers during sorting and
// expression evaluation.
func compareFiniteNumbers(left, right any) int {
	if a, ok := left.(int64); ok {
		if b, ok := right.(int64); ok {
			return cmp.Compare(a, b)
		}
		return compareIntFloat(a, right.(float64))
	}

	a := left.(float64)
	if b, ok := right.(int64); ok {
		return -compareIntFloat(b, a)
	}
	return cmp.Compare(a, right.(float64))
}

// compareIntFloat compares an integer with a finite floating-point number.
//
// Integers within the range defined by exactIntegerLimit can be converted
// directly to float64 without losing precision.
//
// Larger integers require an exact comparison to ensure that rounding cannot
// change the result.
func compareIntFloat(i int64, f float64) int {
	if i >= -exactIntegerLimit && i <= exactIntegerLimit {
		return cmp.Compare(float64(i), f)
	}
	return compareLargeIntFloat(i, f)
}

// compareLargeIntFloat compares an integer and a floating-point number using
// [big.Rat].
//
// Both values are represented as exact fractions so that the integer does not
// have to be rounded to a float64.
//
// This comparison requires additional work and is reserved for integers outside
// the range where every integer can be converted to float64 exactly.
func compareLargeIntFloat(i int64, f float64) int {
	var a, b big.Rat
	a.SetInt64(i)
	b.SetFloat64(f)
	return a.Cmp(&b)
}

// exactFloat converts a number to a finite float64 without changing its value.
//
// Some large integers can be represented exactly as a float64, while others
// would be rounded. An error is returned if the conversion would change the
// original integer.
func exactFloat(value any) (float64, error) {
	switch v := value.(type) {
	case int64:
		converted := float64(v)
		if v >= -exactIntegerLimit && v <= exactIntegerLimit {
			return converted, nil
		}

		// Beyond 2^53, some integers are still represented exactly. For
		// example, 2^53 + 2 can be represented, while 2^53 + 1 cannot. Compare
		// the converted value with the original integer to check.
		order, err := CompareNumbers(v, converted)
		if err != nil {
			return 0, err
		}

		if order != 0 {
			return 0, fmt.Errorf("int64 loses precision when converted to float64")
		}
		return converted, nil

	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("number must be finite")
		}
		return v, nil

	default:
		return 0, fmt.Errorf("expected a number, got %T", value)
	}
}

// isFinite reports whether f is neither infinite nor NaN.
func isFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
