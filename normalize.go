package clinq

import "github.com/ashscodes/clinq/internal/normalize"

// NormalizeItem checks a record and converts its values into types supported by
// clinq.
//
// For example, an age supplied as int(32) becomes int64(32). Strings remain
// strings, even when they contain numbers.
//
// Signed and unsigned integers must fit within the int64 range. Finite float32
// values become float64.
//
// An [encoding/json.Number] such as 42 becomes an int64, while 42.0 and
// 4.2e1 become float64 values.
//
// Nested maps and slices are checked recursively. Only those that need changing
// are copied. The original record is never modified, although the result may
// share some of its maps and slices.
//
// Invalid values, circular references and excessive nesting return a nil record
// and an error identifying where the problem occurred.
//
// Custom sources can call NormalizeItem before passing records to emit. The
// JSON adapter already performs the necessary conversions.
func NormalizeItem(item Item) (Item, error) {
	return normalize.Item(item)
}
