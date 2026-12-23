package eval

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/core"
)

// Lookup returns the value at a field path within a record. Field names are
// case-sensitive, and each intermediate field must contain an object.
//
// A field containing null returns nil without an error. A missing field or an
// invalid value returns an error.
//
// Only the requested path is examined. Unrelated fields are left unchecked.
func Lookup(item core.Item, parts []string) (any, error) {
	if item == nil {
		return nil, fmt.Errorf("record must not be nil")
	}

	if len(parts) == 0 {
		return nil, fmt.Errorf("field path must not be empty")
	}

	// Treat the record as an ordinary object so that every part of the field
	// path can be resolved in the same way.
	var value any = map[string]any(item)

	for i, part := range parts {
		object, ok := value.(map[string]any)
		if !ok || object == nil {
			return nil, fmt.Errorf(
				"%s: expected %s to be an object, got %s",
				strings.Join(parts, "."),
				strings.Join(parts[:i], "."),
				lookupValueKind(value))
		}

		value, ok = object[part]
		if !ok {
			if len(parts) == 1 {
				return nil, fmt.Errorf("field %q not found", part)
			}
			return nil, fmt.Errorf("%s: field %q not found", strings.Join(parts, "."), part)
		}
	}

	err := validateValue(value)
	if err != nil {
		return nil, fmt.Errorf("field %q: %w", parts[len(parts)-1], err)
	}
	return value, nil
}

// lookupValueKind describes a value's type for error messages without exposing
// its contents.
func lookupValueKind(value any) string {
	switch val := value.(type) {
	case nil:
		return "null"

	case map[string]any:
		if val == nil {
			return "nil object"
		}
		return "object"

	case []any:
		if val == nil {
			return "nil array"
		}
		return "array"

	default:
		return fmt.Sprintf("%T", value)
	}
}

// validateValue checks that a value is supported by clinq. Strings must contain
// valid UTF-8, floating-point numbers must be finite, and objects and arrays
// must be non-nil.
//
// The contents of objects and arrays are not checked recursively.
func validateValue(value any) error {
	switch v := value.(type) {
	case nil, bool, int64:
		return nil

	case string:
		if !utf8.ValidString(v) {
			return fmt.Errorf("string is not valid UTF-8")
		}

	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("number must be finite")
		}

	case map[string]any:
		if v == nil {
			return fmt.Errorf("object must not be nil")
		}

	case []any:
		if v == nil {
			return fmt.Errorf("array must not be nil")
		}

	default:
		return fmt.Errorf("unsupported value type %T", value)
	}

	return nil
}
