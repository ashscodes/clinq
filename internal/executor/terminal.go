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

// incrementCount increases the record count by one and returns an error if the
// result would exceed the maximum int64 value.
func incrementCount(count int64) (int64, error) {
	if count == math.MaxInt64 {
		return count, errors.New("count exceeds int64 range")
	}
	return count + 1, nil
}
