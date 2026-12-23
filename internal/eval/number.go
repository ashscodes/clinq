package eval

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
)

// exactIntegerLimit is the largest positive integer up to which every integer
// can be represented exactly as a float64. Beyond this limit, some integers
// lose precision during conversion.
const exactIntegerLimit = 1 << 53

// Add returns the sum of two numbers. Adding two integers produces an int64. If
// either operand is a float64, the result is a float64.
//
// Add returns an error if the operation overflows or an integer cannot be
// converted to float64 without losing precision.
func Add(left, right any) (any, error) {
	a, leftInt := left.(int64)
	b, rightInt := right.(int64)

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
// precision, including when their types differ.
//
// It returns -1 if left is smaller, 0 if the values are equal, and 1 if left is
// greater.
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
			return -compareLargeIntFloat(b, a), nil
		}

	default:
		return 0, fmt.Errorf("expected a number, got %T", left)
	}
	return 0, fmt.Errorf("expected a number, got %T", right)
}

// Divide returns the result of dividing left by right as a float64, even when
// both operands are integers.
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

		// Check for overflow before multiplying. The appropriate boundary
		// depends on the signs of both operands.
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

// Remainder returns the remainder of dividing left by right. Both operands must
// be int64 values, and the divisor must be non-zero.
//
// A non-zero remainder has the same sign as the dividend.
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

// compareFiniteNumbers compares two previously validated numbers.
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

// compareIntFloat compares an integer with a finite float without rounding
// integers outside the exact float64 range.
func compareIntFloat(i int64, f float64) int {
	if i >= -exactIntegerLimit && i <= exactIntegerLimit {
		return cmp.Compare(float64(i), f)
	}
	return compareLargeIntFloat(i, f)
}

// compareLargeIntFloat uses exact rationals for integers outside the fast path.
func compareLargeIntFloat(i int64, f float64) int {
	var a, b big.Rat
	a.SetInt64(i)
	b.SetFloat64(f)
	return a.Cmp(&b)
}

// exactFloat returns a finite float64 representation of a number. It returns an
// error if converting an integer would change its value.
func exactFloat(value any) (float64, error) {
	switch v := value.(type) {
	case int64:
		converted := float64(v)
		if v >= -exactIntegerLimit && v <= exactIntegerLimit {
			return converted, nil
		}

		// Some integers beyond the exact range are still representable. Compare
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
