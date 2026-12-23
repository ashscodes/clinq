package eval

import (
	"fmt"
	"math"
	"strings"
)

// CompareOrdered compares two numbers or two strings. Numbers are compared
// without losing precision, and strings are compared lexicographically by their
// UTF-8 bytes.
//
// It returns -1 if left is smaller, 0 if the values are equal, and 1 if left is
// greater.
func CompareOrdered(left, right any) (int, error) {
	if isFiniteNumber(left) && isFiniteNumber(right) {
		return compareFiniteNumbers(left, right), nil
	}

	err := validateValue(left)
	if err != nil {
		return 0, fmt.Errorf("invalid left operand: %w", err)
	}

	err = validateValue(right)
	if err != nil {
		return 0, fmt.Errorf("invalid right operand: %w", err)
	}

	leftText, isString := left.(string)
	if isString {
		rightText, ok := right.(string)
		if !ok {
			return 0, fmt.Errorf("cannot compare %T with %T", left, right)
		}
		return strings.Compare(leftText, rightText), nil
	}
	return CompareNumbers(left, right)
}

// CompareValidated compares two keys validated for the same sort. Both must be
// strings or both must be finite numbers.
func CompareValidated(left, right any) int {
	if a, ok := left.(string); ok {
		return strings.Compare(a, right.(string))
	}
	return compareFiniteNumbers(left, right)
}

// Equal reports whether two scalar values are equal. Integers and
// floating-point numbers are compared numerically. Objects and arrays cannot be
// compared for equality.
func Equal(left, right any) (any, error) {
	equal, err := equalScalars(left, right)
	if err != nil {
		return nil, err
	}
	return equal, nil
}

// Greater reports whether left is greater than right. Both operands must be
// numbers or both must be strings.
func Greater(left, right any) (any, error) {
	order, err := CompareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order > 0, nil
}

// GreaterEqual reports whether left is greater than or equal to right. Both
// operands must be numbers or both must be strings.
func GreaterEqual(left, right any) (any, error) {
	order, err := CompareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order >= 0, nil
}

// Less reports whether left is less than right. Both operands must be numbers
// or both must be strings.
func Less(left, right any) (any, error) {
	order, err := CompareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order < 0, nil
}

// LessEqual reports whether left is less than or equal to right. Both operands
// must be numbers or both must be strings.
func LessEqual(left, right any) (any, error) {
	order, err := CompareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order <= 0, nil
}

// Negate reverses the sign of an int64 or float64 value. It returns an error if
// the result would overflow or the input is not a finite number.
func Negate(value any) (any, error) {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("number must be finite")
		}
		return -v, nil

	case int64:
		// The positive equivalent of MinInt64 exceeds MaxInt64.
		if v == math.MinInt64 {
			return nil, fmt.Errorf("integer negation overflow")
		}
		return -v, nil

	default:
		return nil, fmt.Errorf("cannot negate %T", value)
	}
}

// Not returns the opposite of a boolean value. It returns an error if the
// supplied value is not a boolean.
func Not(value any) (any, error) {
	boolean, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("cannot apply ! to %T", value)
	}

	return !boolean, nil
}

// NotEqual reports whether two scalar values differ. It follows the same
// comparison rules as Equal.
func NotEqual(left, right any) (any, error) {
	equal, err := equalScalars(left, right)
	if err != nil {
		return nil, err
	}
	return !equal, nil
}

// ValidateOrdered checks whether a value can be used for ordering. Only
// integers, finite floating-point numbers and valid UTF-8 strings are
// supported.
func ValidateOrdered(value any) error {
	err := validateValue(value)
	if err != nil {
		return err
	}

	switch value.(type) {
	case int64, float64, string:
		return nil
	default:
		return fmt.Errorf("cannot order %T", value)
	}
}

// ValidateOrderKey checks one sort key against the first validated key. Pass
// nil for first when validating the first record.
func ValidateOrderKey(key, first any) error {
	err := ValidateOrdered(key)
	if err != nil {
		return err
	}

	if first == nil {
		return nil
	}

	_, keyText := key.(string)
	_, firstText := first.(string)

	if keyText != firstText {
		return fmt.Errorf("cannot compare %T with %T", key, first)
	}
	return nil
}

// equalScalars compares two scalar values for equality.
//
// Integers and floating-point numbers are compared numerically. Strings are
// case-sensitive, and null is equal only to null. Other values of different
// types are considered unequal.
//
// Comparing an object or array returns an error.
func equalScalars(left, right any) (bool, error) {
	err := validateValue(left)
	if err != nil {
		return false, fmt.Errorf("invalid left operand: %w", err)
	}

	err = validateValue(right)
	if err != nil {
		return false, fmt.Errorf("invalid right operand: %w", err)
	}

	for _, value := range []any{left, right} {
		switch value.(type) {
		case map[string]any, []any:
			return false, fmt.Errorf("cannot compare collections for equality")
		}
	}

	switch l := left.(type) {
	case nil:
		return right == nil, nil

	case bool:
		r, ok := right.(bool)
		return ok && l == r, nil

	case string:
		r, ok := right.(string)
		return ok && l == r, nil

	case int64, float64:
		switch right.(type) {
		case int64, float64:
			return compareFiniteNumbers(left, right) == 0, nil

		default:
			return false, nil
		}

	default:
		return false, fmt.Errorf("unsupported equality operand %T", left)
	}
}

// isFiniteNumber reports whether a value is an int64 or a finite float64.
func isFiniteNumber(value any) bool {
	switch v := value.(type) {
	case int64:
		return true

	case float64:
		return isFinite(v)

	default:
		return false
	}
}
