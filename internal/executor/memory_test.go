package executor

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/ashscodes/clinq/internal/core"
)

type generatedMemorySource struct {
	baselineHeap    uint64
	count           int
	peakHeap        uint64
	totalAllocated  uint64
	totalAllocStart uint64
}

func (s *generatedMemorySource) Read(ctx context.Context, emit func(core.Item) error) error {
	var initial runtime.MemStats
	runtime.ReadMemStats(&initial)

	s.baselineHeap = initial.HeapAlloc
	s.peakHeap = initial.HeapAlloc
	s.totalAllocStart = initial.TotalAlloc

	for i := 0; i < s.count; i++ {
		if i%1000 == 0 {
			s.sample()
		}

		err := ctx.Err()
		if err != nil {
			return err
		}

		item := core.Item{
			"active": i%2 == 0,
			"id":     int64(i),
			"name":   "person",
		}

		err = emit(item)
		if err != nil {
			return err
		}
	}

	s.sample()
	return nil
}

func (s *generatedMemorySource) sample() {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)

	if stats.HeapAlloc > s.peakHeap {
		s.peakHeap = stats.HeapAlloc
	}
	s.totalAllocated = stats.TotalAlloc - s.totalAllocStart
}

func TestGeneratedMemoryRun(t *testing.T) {
	recordText, exists := os.LookupEnv("CLINQ_MEMORY_RECORDS")
	if !exists {
		t.Skip("set CLINQ_MEMORY_RECORDS to run the memory experiment")
	}

	caseName, exists := os.LookupEnv("CLINQ_MEMORY_CASE")
	if !exists {
		t.Skip("set CLINQ_MEMORY_CASE to select the query")
	}

	count, err := strconv.Atoi(recordText)
	if err != nil {
		t.Fatal(err)
	}

	if count <= 0 {
		t.Fatalf("record count must be positive, got %d", count)
	}

	query := ""
	want := count
	switch caseName {
	case "stream":
		query = "where(true)"

	case "project":
		query = "select(name)"

	case "filter-project":
		query = "where(active).select(id, name)"
		want = (count + 1) / 2

	default:
		t.Fatalf("unknown memory case %q", caseName)
	}

	source := &generatedMemorySource{count: count}
	out := &countingOutput{}
	plan := compilePlan(t, query)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	err = Run(ctx, plan, source, out)
	if err != nil {
		t.Fatal(err)
	}

	source.sample()

	if out.count != want {
		t.Fatalf("got %d writes, want %d", out.count, want)
	}

	t.Logf(
		"case=%s records=%d baseline_heap=%d peak_heap=%d peak_growth=%d total_allocated=%d sample_every=1000",
		caseName,
		count,
		source.baselineHeap,
		source.peakHeap,
		source.peakHeap-source.baselineHeap,
		source.totalAllocated,
	)
}
