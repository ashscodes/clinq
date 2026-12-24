package core

import (
	"context"
	"reflect"
)

// Output receives the results of a query.
//
// The executor calls Begin before processing records, followed by either
// WriteItem for each record or WriteValue for a single result. End is called
// only after successful processing.
//
// Methods are called one at a time. An output may keep records after receiving
// them but must not modify them or their nested values.
//
// Operations that can block must respond to context cancellation. If a query
// fails, earlier results may already have been written.
type Output interface {
	// Begin prepares the output to receive either a sequence of records or a
	// single value.
	//
	// It is called before the source starts reading records.
	Begin(ctx context.Context, kind ResultKind) error

	// End finalises the output after all execution workers have exited.
	// Returning nil marks the output as complete, even if the context was
	// cancelled during finalisation.
	End(ctx context.Context) error

	// WriteItem writes a single record when the query produces a sequence of
	// records.
	WriteItem(ctx context.Context, item Item) error

	// WriteValue writes the single result of a query after all workers have
	// stopped.
	//
	// The result may be a number, a string, a record or nil.
	WriteValue(ctx context.Context, value any) error
}

// Source supplies records to a query in the order they are read.
type Source interface {
	// Read passes each record to emit in the order it should be processed. Each
	// call to emit must finish before the next begins.
	//
	// Read must not keep a reference to emit after returning.
	//
	// Once a record has been passed to emit, the source must not modify it or
	// any of its nested values.
	//
	// If emit returns an error, Read must stop immediately and return that
	// error unchanged.
	//
	// Read must return promptly when the context is cancelled. Cancelling a
	// context alone cannot interrupt every reader, so sources that can block
	// must provide a way to stop pending reads.
	Read(ctx context.Context, emit func(Item) error) error
}

// IsNilEndpoint reports whether an endpoint is nil or contains a nil pointer.
//
// In Go, an interface containing a nil pointer can still compare unequal to
// nil. Checking the underlying pointer prevents calls through an endpoint that
// could otherwise cause a panic.
func IsNilEndpoint(value any) bool {
	if value == nil {
		return true
	}
	ref := reflect.ValueOf(value)
	return ref.Kind() == reflect.Pointer && ref.IsNil()
}
