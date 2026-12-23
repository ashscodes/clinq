package core

import "context"

// Output receives the results of a query. The executor calls its methods
// sequentially, beginning with Begin and finishing with End on successful
// execution.
//
// Records and their nested values are read-only. An output may retain them
// after a call returns.
//
// Methods that perform blocking operations must respond to context
// cancellation. If execution fails before End, earlier writes may remain
// visible.
type Output interface {
	// Begin prepares the output to receive results of the given kind.
	Begin(ctx context.Context, kind ResultKind) error

	// End finalises the output after all execution workers have exited.
	// Returning nil marks the output as complete, even if the context was
	// cancelled during finalisation.
	End(ctx context.Context) error

	// WriteItem writes a single record when the query produces a sequence of
	// records.
	WriteItem(ctx context.Context, item Item) error

	// WriteValue writes a single query result, which may be a scalar value, a
	// record or nil.
	WriteValue(ctx context.Context, value any) error
}

// Source supplies records to a query in the order they are read.
type Source interface {
	// Read supplies records by calling emit once for each Item. Calls must be
	// sequential, and Read must not retain emit after returning.
	//
	// Once a record has been emitted, the source must not modify it or any of
	// its nested values.
	//
	// If emit returns an error, Read must stop immediately and return that
	// error unchanged.
	//
	// Read must return promptly when the context is cancelled. Sources that
	// perform blocking I/O must arrange to interrupt those operations, as
	// cancelling a context alone cannot unblock an arbitrary io.Reader.
	Read(ctx context.Context, emit func(Item) error) error
}
