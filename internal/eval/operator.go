package eval

import (
	"fmt"
	"math"
	"strings"
)

// CompareOrdered compares two numbers or two strings.
//
// Numbers are compared without losing precision. Strings are compared using
// their UTF-8 bytes, with case-sensitive ordering. For example, "Apple" sorts
// before "apple".
//
// CompareOrdered returns -1 if left is smaller, 0 if the values are equal and 1
// if left is greater.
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

// CompareValidated compares two sort keys that have already been checked using
// [ValidateOrderKey].
//
// Both keys must be strings or both must be finite numbers.
//
// Sorting can compare the same keys many times. Validating them once before
// sorting avoids repeating those checks during every comparison.
//
// Calling CompareValidated with unsupported or incompatible types may cause a
// panic.
func CompareValidated(left, right any) int {
	if a, ok := left.(string); ok {
		return strings.Compare(a, right.(string))
	}
	return compareFiniteNumbers(left, right)
}

// Equal reports whether two values are equal.
//
// Integers and floating-point numbers are compared numerically, so 42 and 42.0
// are equal. Strings are case-sensitive, and null is equal only to null.
//
// Objects and arrays cannot be compared for equality.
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

// Negate reverses the sign of an int64 or float64 value.
//
// The smallest int64 value cannot be negated because its positive equivalent is
// outside the int64 range.
//
// Negate returns an error if the result would overflow or the supplied value is
// not a finite number.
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

// ValidateOrdered checks whether a value can be used for sorting or finding a
// minimum or maximum.
//
// Supported values are int64, finite float64 and valid UTF-8 strings.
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

// ValidateOrderKey checks that a sort key is supported and can be compared with
// the other keys in the same sort.
//
// The first key determines whether the remaining keys must be numbers or
// strings. Integers and floating-point numbers can be mixed, but numbers and
// strings cannot.
//
// Pass nil for first when checking the first record.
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
