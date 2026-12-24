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

// gatedMemorySource pauses after sending the last record. Keeping the stream
// open lets the test measure what the query still needs to hold before it
// can return a result.
type gatedMemorySource struct {
	count   int
	ready   chan struct{}
	release chan struct{}
}

func (s *gatedMemorySource) Read(ctx context.Context, emit func(core.Item) error) error {
	for i := 0; i < s.count; i++ {
		err := ctx.Err()
		if err != nil {
			return err
		}

		item := core.Item{
			"id":    int64(i),
			"score": int64(i % 100),
		}

		err = emit(item)
		if err != nil {
			return err
		}
	}

	close(s.ready)

	select {
	case <-s.release:
		return nil

	case <-ctx.Done():
		return ctx.Err()
	}
}

// generatedMemorySource builds one record at a time so the test itself does
// not keep the whole input in memory.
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

	// The peak is the largest heap size we sampled. TotalAlloc also counts
	// memory that has since been freed.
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
		source.totalAllocated)
}

func TestOrderingLiveHeap(t *testing.T) {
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

	var query string
	switch caseName {
	case "minBy":
		query = "minBy(score)"

	case "orderByFirst":
		query = "orderBy(score).first()"

	default:
		t.Fatalf("unknown memory case %q", caseName)
	}

	compiled := compilePlan(t, query)
	steps := compiled.Steps()

	terminal, ok := compiled.Terminal()
	if !ok {
		t.Fatal("terminal missing")
	}

	key := terminal.Key
	if caseName == "orderByFirst" {
		key = steps[0].Key
	}

	if key == nil {
		t.Fatal("key evaluator missing")
	}

	// Sending the final record and calculating its key happen in different
	// goroutines. Wait for both signals before measuring the heap.
	allEvaluated := make(chan struct{})
	evaluated := 0

	observedKey := func(item core.Item) (any, error) {
		value, err := key(item)
		if err != nil {
			return nil, err
		}

		evaluated++
		if evaluated == count {
			close(allEvaluated)
		}
		return value, nil
	}

	if caseName == "minBy" {
		terminal.Key = observedKey
	} else {
		steps[0].Key = observedKey
	}

	plan := core.NewTerminalPlan(steps, terminal)
	source := &gatedMemorySource{
		count:   count,
		ready:   make(chan struct{}),
		release: make(chan struct{}),
	}

	out := &benchmarkValueOutput{}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	runtime.GC()

	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)

	done := make(chan error, 1)

	go func() {
		done <- Run(ctx, plan, source, out)
	}()

	select {
	case <-source.ready:

	case err := <-done:
		t.Fatalf("Run returned before source was ready: %v", err)

	case <-ctx.Done():
		t.Fatalf("waiting for source: %v", ctx.Err())
	}

	select {
	case <-allEvaluated:

	case err := <-done:
		t.Fatalf("Run returned before all keys were evaluated: %v", err)

	case <-ctx.Done():
		t.Fatalf("waiting for keys: %v", ctx.Err())
	}

	// Collect unused memory while the source is still open. minBy keeps the
	// best match so far, while the sort must hold all the records.
	runtime.GC()

	var held runtime.MemStats
	runtime.ReadMemStats(&held)

	close(source.release)

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}

	case <-ctx.Done():
		t.Fatalf("waiting for Run: %v", ctx.Err())
	}

	item, ok := out.value.(core.Item)
	if !ok || item["id"] != int64(0) || item["score"] != int64(0) ||
		out.writes != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}

	growth := int64(held.HeapAlloc) - int64(baseline.HeapAlloc)
	t.Logf("case=%s records=%d baseline_heap=%d held_heap=%d growth=%d",
		caseName, count, baseline.HeapAlloc, held.HeapAlloc, growth)
}
