package core

import "context"

// Output receives execution results through serial callbacks. Records and
// nested values are read-only and may be retained by the output. Methods that
// block must cooperate with context cancellation. A failure before finalisation
// may leave earlier writes visible; End is not called.
type Output interface {
	// Begin starts output for the given result kind.
	Begin(ctx context.Context, kind ResultKind) error

	// End finalises successful output after workers have exited. A nil return
	// marks output complete even if the context was cancelled.
	End(ctx context.Context) error

	// WriteItem writes a single record.
	WriteItem(ctx context.Context, item Item) error

	// WriteValue writes a value result, which may be a scalar, record or nil.
	WriteValue(ctx context.Context, value any) error
}

// Source supplies read-only records to an execution.
type Source interface {
	// Read calls emit sequentially with canonical records and must not retain
	// it. It must stop and return the first emit error unchanged. Emitted
	// records remain read-only. Read must return promptly after cancellation;
	// checking ctx before a blocking read is insufficient because cancellation
	// cannot unblock an arbitrary io.Reader.
	Read(ctx context.Context, emit func(Item) error) error
}
