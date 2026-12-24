// Package core defines the types shared by the compiler, executor and adapters.
//
// The compiler builds an execution plan using these types. The executor follows
// that plan, reading records from a source and writing results to an output.
//
// Keeping these definitions together allows each package to work with the same
// types without depending on how the others are implemented.
package core

// EvalFunc evaluates an expression against a single record and returns its
// result.
//
// For example, evaluating age >= 18 against a record containing age: 21 returns
// true.
//
// An EvalFunc must not modify the record. Compiled functions may be called
// concurrently by multiple queries.
type EvalFunc func(Item) (any, error)

// Item represents a single record containing named values. An Item must not be
// nil.
//
// Supported values are nil, bool, valid UTF-8 strings, int64, finite float64,
// non-nil map[string]any and non-nil []any.
//
// The same rules apply to nested objects and arrays. These may be shared
// between records and must be treated as read-only.
type Item map[string]any

// InputError adds a record number or line number to an error that occurred
// while reading input.
//
// These numbers can differ. For example, a JSON Lines file may contain blank
// lines between records.
//
// Both numbers start at one. A zero value means the location is unknown.
type InputError struct {
	Err    error // The underlying error.
	Record int64 // The record being read when the error occurred.
	Line   int64 // The physical line in the input.
}

// Error returns the original source message.
func (e *InputError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the underlying source error.
func (e *InputError) Unwrap() error {
	return e.Err
}
