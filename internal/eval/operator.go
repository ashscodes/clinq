package eval

import (
	"fmt"
	"math"
	"strings"
)

// Equal compares two scalar values.
func Equal(left, right any) (any, error) {
	equal, err := equalScalars(left, right)
	if err != nil {
		return nil, err
	}
	return equal, nil
}

// Greater reports whether the left number or string is greater than the right.
func Greater(left, right any) (any, error) {
	order, err := compareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order > 0, nil
}

// GreaterEqual reports whether the left value is greater than or equal to the
// right.
func GreaterEqual(left, right any) (any, error) {
	order, err := compareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order >= 0, nil
}

// Less reports whether the left value is less than the right.
func Less(left, right any) (any, error) {
	order, err := compareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order < 0, nil
}

// LessEqual reports whether the left value is less than or equal to the right.
func LessEqual(left, right any) (any, error) {
	order, err := compareOrdered(left, right)
	if err != nil {
		return nil, err
	}
	return order <= 0, nil
}

// Negate negates a number, rejecting overflow and non-finite values.
func Negate(value any) (any, error) {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("number must be finite")
		}
		return -v, nil

	case int64:
		if v == math.MinInt64 {
			return nil, fmt.Errorf("integer negation overflow")
		}
		return -v, nil

	default:
		return nil, fmt.Errorf("cannot negate %T", value)
	}
}

// Not negates a boolean value.
func Not(value any) (any, error) {
	boolean, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("cannot apply ! to %T", value)
	}

	return !boolean, nil
}

// NotEqual compares two scalar values for inequality.
func NotEqual(left, right any) (any, error) {
	equal, err := equalScalars(left, right)
	if err != nil {
		return nil, err
	}
	return !equal, nil
}

// compareOrdered compares numbers exactly or strings lexicographically.
func compareOrdered(left, right any) (int, error) {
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

// equalScalars compares canonical scalar values, rejecting collections.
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
			order, err := CompareNumbers(left, right)
			if err != nil {
				return false, err
			}
			return order == 0, nil

		default:
			return false, nil
		}

	default:
		return false, fmt.Errorf("unsupported equality operand %T", left)
	}
}
