package executor

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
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

// consumeExtrema finds the smallest or largest key in the stream.
//
// min and max return the key itself, while minBy and maxBy return the record
// containing the winning key. If multiple keys are equal, the first occurrence
// wins.
//
// An empty stream returns nil.
func consumeExtrema(
	ctx context.Context,
	input stream,
	terminal core.Terminal,
	stageIndex int) (any, error) {
	var name string
	var minimum bool
	var returnRecord bool

	switch terminal.Kind {
	case core.Max:
		name = "max"

	case core.MaxBy:
		name = "maxBy"
		returnRecord = true

	case core.Min:
		name = "min"
		minimum = true

	case core.MinBy:
		name = "minBy"
		minimum = true
		returnRecord = true

	default:
		return nil, fmt.Errorf("unsupported terminal kind %v", terminal.Kind)
	}

	var bestKey any
	var bestItem core.Item
	var found bool
	var record int64

	for {
		result, open, err := receive(ctx, input.events)
		if err != nil {
			return nil, err
		}

		if !open {
			if !found {
				return nil, nil
			}

			if returnRecord {
				return bestItem, nil
			}
			return bestKey, nil
		}

		if result.err != nil {
			return nil, result.err
		}

		record++
		key, err := terminal.Key(result.item)
		if err != nil {
			return nil, evaluationError(err, name, stageIndex, record, terminal.Span)
		}

		if !found {
			err = eval.ValidateOrdered(key)
			if err != nil {
				return nil, evaluationError(err, name, stageIndex, record, terminal.Span)
			}

			bestKey = key
			if returnRecord {
				bestItem = result.item
			}
			found = true
			continue
		}

		order, err := eval.CompareOrdered(key, bestKey)
		if err != nil {
			return nil, evaluationError(err, name, stageIndex, record, terminal.Span)
		}

		if (minimum && order < 0) || (!minimum && order > 0) {
			bestKey = key
			if returnRecord {
				bestItem = result.item
			}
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
