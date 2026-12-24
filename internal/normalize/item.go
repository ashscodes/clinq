package normalize

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/ashscodes/clinq/internal/core"
)

const (
	// inlineDepth is the number of nested objects and arrays that can be
	// tracked without allocating additional storage for ancestors.
	inlineDepth = 8

	// maxDepth limits how deeply objects and arrays can be nested, preventing
	// excessive recursion when processing a record.
	maxDepth = 10000
)

// containerID identifies a particular map or slice while checking a record for
// circular references.
//
// Two slices can start at the same position in an underlying array but contain
// different numbers of elements. Including their length allows them to be
// distinguished.
type containerID struct {
	length  int            // Number of elements in a slice.
	isSlice bool           // Distinguishes slices from maps.
	pointer unsafe.Pointer // Identifies the underlying map or slice data.
}

// normalizer keeps track of the objects and arrays being checked within a
// single record.
//
// It remembers how each value was reached so that circular references can be
// detected and errors can identify the affected field.
//
// Most records are shallow enough to use the fixed array. Additional storage is
// allocated only when deeper nesting is encountered.
type normalizer struct {
	ancestors [inlineDepth]containerID // Objects and arrays at the first few levels.
	active    map[containerID]struct{} // Objects and arrays at deeper levels.
	deepPath  []pathPart               // Reusable storage for longer field paths.
}

// array checks each element of a slice, including nested objects and arrays,
// and converts values where necessary.
//
// The original slice is returned if no values need changing. Otherwise, a copy
// is created when the first change is encountered.
//
// The boolean reports whether a new slice was created.
func (n *normalizer) array(value []any, path []pathPart) ([]any, bool, error) {
	if value == nil {
		return nil, false, errorAtPath(path, errors.New("array must not be nil"))
	}

	id := containerID{
		isSlice: true,
		length:  len(value),
		pointer: unsafe.Pointer(unsafe.SliceData(value)),
	}

	err := n.enter(id, path)
	if err != nil {
		return nil, false, err
	}

	if len(path) >= inlineDepth {
		defer delete(n.active, id)
	}

	var result []any

	for i, child := range value {
		childPath := n.childPath(path, pathPart{index: i, isIndex: true})
		converted, changed, err := n.value(child, childPath)
		if err != nil {
			return nil, false, err
		}

		// Wait until the first change before copying the slice. This avoids
		// allocating a new slice when every element is already supported.
		if changed && result == nil {
			result = append([]any(nil), value...)
		}

		if result != nil {
			result[i] = converted
		}
	}

	if result == nil {
		return value, false, nil
	}
	return result, true, nil
}

// childPath adds a field name or array index to the current path.
//
// For example, visiting the age field of the first user extends users[0] to
// users[0].age.
//
// Storage is reused when moving between fields at the same depth. Longer paths
// use a separate slice that can be reused throughout the record.
func (n *normalizer) childPath(path []pathPart, part pathPart) []pathPart {
	if len(path) < inlineDepth {
		return append(path, part)
	}

	// When the path first exceeds the fixed storage, copy the existing field
	// names and indexes into the longer buffer.
	if len(path) == inlineDepth {
		n.deepPath = append(n.deepPath[:0], path...)
	}

	// Discard the previous field's path beyond the current depth before adding
	// the next field or index.
	n.deepPath = append(n.deepPath[:len(path)], part)
	return n.deepPath
}

// enter records that a map or slice is about to be checked.
//
// A circular reference occurs when the same map or slice is found again within
// its own contents.
//
// Two fields may safely refer to the same object. For example, a person's home
// and work addresses may share the same map. This is allowed because neither
// address contains the other.
//
// Only objects and arrays on the current path are checked for circular
// references.
//
// The caller must remove entries from the active map when it finishes checking
// them.
func (n *normalizer) enter(id containerID, path []pathPart) error {
	depth := len(path)
	if depth >= maxDepth {
		return errorAtPath(path, errors.New("maximum nesting depth exceeded"))
	}

	// Check only the levels above the current value. A previously processed
	// field at the same depth may share this object safely.
	if slices.Contains(n.ancestors[:min(depth, inlineDepth)], id) {
		return errorAtPath(path, errors.New("container cycle detected"))
	}

	// Shallow records can be checked without allocating a map.
	if depth < inlineDepth {
		n.ancestors[depth] = id
		return nil
	}

	// Create the map only when the record exceeds the fixed storage.
	if n.active == nil {
		n.active = make(map[containerID]struct{})
	}

	_, exists := n.active[id]
	if exists {
		return errorAtPath(path, errors.New("container cycle detected"))
	}

	n.active[id] = struct{}{}
	return nil
}

// object checks the field names and values of a map, including nested objects
// and arrays.
//
// The original map is returned if no values need changing. Otherwise, a copy is
// created when the first change is encountered.
//
// The boolean reports whether a new map was created.
func (n *normalizer) object(value map[string]any, path []pathPart) (map[string]any, bool, error) {
	if value == nil {
		return nil, false, errorAtPath(path, errors.New("object must not be nil"))
	}

	// Use the identity of the map to detect circular references. Comparing its
	// contents would not distinguish separate maps containing identical values.
	id := containerID{pointer: reflect.ValueOf(value).UnsafePointer()}
	err := n.enter(id, path)
	if err != nil {
		return nil, false, err
	}

	// Once this object has been checked, other fields may safely refer to it
	// without being treated as circular references.
	if len(path) >= inlineDepth {
		defer delete(n.active, id)
	}

	var result map[string]any

	for key, child := range value {
		childPath := n.childPath(path, pathPart{field: key})

		if !utf8.ValidString(key) {
			err := errorAtPath(childPath, errors.New("field name is not valid UTF-8"))
			return nil, false, err
		}

		converted, changed, err := n.value(child, childPath)
		if err != nil {
			return nil, false, err
		}

		if changed && result == nil {
			result = maps.Clone(value)
		}

		if result != nil {
			result[key] = converted
		}
	}

	if result == nil {
		return value, false, nil
	}
	return result, true, nil
}

// value checks a single value and chooses how to process it based on its type.
//
// Maps and slices are checked recursively. Other values are passed to
// [normalizeScalar].
//
// The boolean reports whether the containing map or slice needs to replace the
// original value.
func (n *normalizer) value(value any, path []pathPart) (any, bool, error) {
	switch v := value.(type) {
	case core.Item:
		// Records nested inside another record are treated as ordinary objects.
		// The parent must replace the Item with a map even when none of its
		// fields need converting.
		result, _, err := n.object(map[string]any(v), path)
		if err != nil {
			return nil, false, err
		}
		return result, true, nil

	case map[string]any:
		return n.object(v, path)

	case []any:
		result, changed, err := n.array(v, path)
		if err != nil {
			return nil, false, err
		}

		// Reuse the original interface value when the slice is unchanged. This
		// avoids converting the slice back to any unnecessarily.
		if !changed {
			return value, false, nil
		}
		return result, true, nil

	default:
		result, changed, err := normalizeScalar(value)
		if err != nil {
			return nil, false, errorAtPath(path, err)
		}
		return result, changed, nil
	}
}

// pathPart represents one field name or array index in a path.
//
// For example, users[2].age consists of three parts: the field "users", the
// index 2 and the field "age".
type pathPart struct {
	field   string
	index   int
	isIndex bool
}

// Item checks a [core.Item] and converts its values into types supported by
// clinq.
//
// The original record is never modified. Maps and slices that do not require
// changes may be shared with the result.
//
// If a value cannot be converted, Item returns nil and an error identifying its
// location within the record.
func Item(item core.Item) (core.Item, error) {
	if item == nil {
		return nil, errors.New("record must not be nil")
	}

	var n normalizer

	result, _, err := n.object(map[string]any(item), make([]pathPart, 0, inlineDepth))
	if err != nil {
		return nil, err
	}
	return core.Item(result), nil
}

// errorAtPath adds the location of an invalid value to an error.
//
// For example, an invalid age in the third user record produces a path of
// users[2].age.
//
// The path is converted to a string only when an error occurs, avoiding
// unnecessary work for valid records.
func errorAtPath(parts []pathPart, err error) error {
	if len(parts) == 0 {
		return fmt.Errorf("record: %w", err)
	}

	var path strings.Builder
	for _, part := range parts {
		if part.isIndex {
			path.WriteByte('[')
			path.WriteString(strconv.Itoa(part.index))
			path.WriteByte(']')
			continue
		}

		if simpleField(part.field) {
			if path.Len() > 0 {
				path.WriteByte('.')
			}
			path.WriteString(part.field)
		} else {
			path.WriteByte('[')
			path.WriteString(strconv.Quote(part.field))
			path.WriteByte(']')
		}
	}
	return fmt.Errorf("%s: %w", path.String(), err)
}

// simpleField reports whether a field name can be written directly in an error
// path without quotes.
//
// For example, age can appear as user.age, while a field containing a dot must
// be written as user["first.name"] to avoid ambiguity.
func simpleField(field string) bool {
	for i := 0; i < len(field); i++ {
		ch := field[i]
		letter := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
		digit := ch >= '0' && ch <= '9'

		if !letter && ch != '_' && (i == 0 || !digit) {
			return false
		}
	}
	return len(field) > 0
}
