package executor

import (
	"context"
	"errors"
	"math"

	"github.com/ashscodes/clinq/internal/core"
)

// consumeCount counts all records in the stream, preserving upstream errors.
func consumeCount(
	ctx context.Context,
	input stream,
	terminal core.Terminal,
	stageIndex int) (int64, error) {
	var count int64

	for {
		result, open, err := receive(ctx, input.events)
		if err != nil {
			return 0, err
		}

		if !open {
			return count, nil
		}

		if result.err != nil {
			return 0, result.err
		}

		count, err = incrementCount(count)
		if err != nil {
			return 0, evaluationError(err, "count", stageIndex, 0, terminal.Span)
		}
	}
}

// consumeFirst returns the first record received from the stream without
// waiting for the remaining input.
//
// An empty stream returns nil.
func consumeFirst(ctx context.Context, input stream) (any, error) {
	result, open, err := receive(ctx, input.events)
	if err != nil {
		return nil, err
	}

	if !open {
		return nil, nil
	}

	if result.err != nil {
		return nil, result.err
	}
	return result.item, nil
}

// consumeLast reads the entire stream, retaining only the most recent record.
// An upstream error prevents a result from being returned.
//
// An empty stream returns nil.
func consumeLast(ctx context.Context, input stream) (any, error) {
	var last any

	for {
		result, open, err := receive(ctx, input.events)
		if err != nil {
			return nil, err
		}

		if !open {
			return last, nil
		}

		if result.err != nil {
			return nil, result.err
		}
		last = result.item
	}
}

// incrementCount increases the record count by one and returns an error if the
// result would exceed the maximum int64 value.
func incrementCount(count int64) (int64, error) {
	if count == math.MaxInt64 {
		return count, errors.New("count exceeds int64 range")
	}
	return count + 1, nil
}
