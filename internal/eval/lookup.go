package eval

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/core"
)

// Lookup follows a field path through a [core.Item] and returns the value it
// finds.
//
// For example, the path address.city first reads the address object and then
// looks for its city field.
//
// Field names are case-sensitive. Every field before the final part of the path
// must contain an object.
//
// A final field containing null returns nil without an error.
//
// A missing field or an unsupported value returns an error.
//
// Only the requested path is checked. Unrelated fields are left untouched.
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

		// A missing field and a field containing null both produce a nil value.
		// The second return value tells us whether the field exists.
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

// validateValue checks that a value can be used by clinq.
//
// Strings must contain valid UTF-8, floating-point numbers must be finite, and
// maps and slices must not be nil.
//
// Only the supplied value is checked. Looking up an object or array does not
// cause every value inside it to be checked.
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
