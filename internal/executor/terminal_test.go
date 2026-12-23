package executor

import (
	"math"
	"testing"
)

func TestIncrementCountOverflow(t *testing.T) {
	count, err := incrementCount(math.MaxInt64 - 1)
	if err != nil || count != math.MaxInt64 {
		t.Fatalf("got count %d and error %v, want MaxInt64 and nil", count, err)
	}

	count, err = incrementCount(count)
	if err == nil {
		t.Fatal("expected overflow error")
	}

	if count != math.MaxInt64 {
		t.Fatalf("got count %d after overflow, want MaxInt64", count)
	}
}
