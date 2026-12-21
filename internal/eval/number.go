package eval

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
)

const exactIntegerLimit = 1 << 53

// Add adds numbers, rejecting overflow and inexact integer promotion.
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

// CompareNumbers compares int64 and finite float64 values without losing
// precision. It returns -1, 0, or 1 according to their ordering.
func CompareNumbers(left, right any) (int, error) {
	switch a := left.(type) {
	case int64:
		switch b := right.(type) {
		case int64:
			return cmp.Compare(a, b), nil

		case float64:
			if a >= -exactIntegerLimit && a <= exactIntegerLimit {
				if math.IsNaN(b) || math.IsInf(b, 0) {
					return 0, fmt.Errorf("number must be finite")
				}
				return cmp.Compare(float64(a), b), nil
			}
		}

	case float64:
		switch b := right.(type) {
		case float64:
			if math.IsNaN(a) || math.IsInf(a, 0) ||
				math.IsNaN(b) || math.IsInf(b, 0) {
				return 0, fmt.Errorf("number must be finite")
			}
			return cmp.Compare(a, b), nil

		case int64:
			if b >= -exactIntegerLimit && b <= exactIntegerLimit {
				if math.IsNaN(a) || math.IsInf(a, 0) {
					return 0, fmt.Errorf("number must be finite")
				}
				return cmp.Compare(a, float64(b)), nil
			}
		}
	}

	a, err := numberRat(left)
	if err != nil {
		return 0, err
	}

	b, err := numberRat(right)
	if err != nil {
		return 0, err
	}
	return a.Cmp(b), nil
}

// Divide divides numbers, rejecting zero, overflow and inexact integer
// promotion.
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

// Multiply multiplies numbers, rejecting overflow and inexact integer
// promotion.
func Multiply(left, right any) (any, error) {
	a, leftInt := left.(int64)
	b, rightInt := right.(int64)

	if leftInt && rightInt {
		var overflow bool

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

// Remainder returns the integer remainder, rejecting zero divisors.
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

// Subtract subtracts numbers, rejecting overflow and inexact integer promotion.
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

// exactFloat converts a number to float64 without losing integer precision.
func exactFloat(value any) (float64, error) {
	switch v := value.(type) {
	case int64:
		converted := float64(v)
		if v >= -exactIntegerLimit && v <= exactIntegerLimit {
			return converted, nil
		}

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

// numberRat converts a finite number to its exact rational value.
func numberRat(value any) (*big.Rat, error) {
	switch v := value.(type) {
	case int64:
		return new(big.Rat).SetInt64(v), nil

	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("number must be finite")
		}
		return new(big.Rat).SetFloat64(v), nil

	default:
		return nil, fmt.Errorf("expected a number, got %T", value)
	}
}
