// Package core defines the shared types and interfaces used to compile and
// execute clinq queries.
//
// It describes records, expression evaluators, execution plans and the
// contracts for reading input and writing results.
package core

// EvalFunc evaluates a record without mutating it. A compiled evaluator may be
// called concurrently with read-only records.
type EvalFunc func(Item) (any, error)

// Item is a non-nil, read-only record.
//
// Values are nil, bool, valid UTF-8 string, int64, finite float64, non-nil
// map[string]any, or non-nil []any. Nested values follow the same contract.
// Returned objects and arrays remain shared and read-only.
type Item map[string]any
