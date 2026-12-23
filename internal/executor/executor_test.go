package executor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashscodes/clinq/internal/compiler"
	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/lexer"
	"github.com/ashscodes/clinq/internal/parser/pipeline"
)

type afterItemFailureSource struct {
	cause       error
	waitForStop bool
	exited      chan struct{}
}

func (s afterItemFailureSource) Read(ctx context.Context, emit func(core.Item) error) error {
	defer close(s.exited)

	err := emit(core.Item{"id": int64(1)})
	if err != nil {
		return err
	}

	if s.waitForStop {
		<-ctx.Done()
	}
	return s.cause
}

type beginFailOutput struct {
	recordingOutput
	cause error
}

func (o *beginFailOutput) Begin(_ context.Context, _ core.ResultKind) error {
	o.begins++
	return o.cause
}

func (o *beginFailOutput) End(_ context.Context) error {
	o.ends++
	return nil
}

type blockingOutput struct {
	recordingOutput
	entered chan struct{}
	exited  chan struct{}
}

func (o *blockingOutput) WriteItem(ctx context.Context, _ core.Item) error {
	close(o.entered)
	defer close(o.exited)

	<-ctx.Done()
	return ctx.Err()
}

type blockingSource struct {
	exited  chan struct{}
	started chan struct{}
}

func (s blockingSource) Read(ctx context.Context, _ func(core.Item) error) error {
	close(s.started)
	defer close(s.exited)

	<-ctx.Done()
	return ctx.Err()
}

type blockingValueOutput struct {
	recordingValueOutput
	entered chan struct{}
}

func (o *blockingValueOutput) WriteValue(ctx context.Context, _ any) error {
	select {
	case <-o.sourceExited:
	default:
		return errors.New("source still running during WriteValue")
	}

	close(o.entered)
	<-ctx.Done()
	return ctx.Err()
}

type cancellingBeginOutput struct {
	recordingOutput
	cancel context.CancelFunc
	cause  error
}

func (o *cancellingBeginOutput) Begin(_ context.Context, _ core.ResultKind) error {
	o.begins++
	o.cancel()
	return o.cause
}

func (o *cancellingBeginOutput) End(_ context.Context) error {
	o.ends++
	return nil
}

type completionOutput struct {
	recordingOutput
	cancel   context.CancelFunc
	commit   bool
	endCalls int
}

func (o *completionOutput) End(ctx context.Context) error {
	o.endCalls++

	if o.commit {
		err := o.recordingOutput.End(ctx)
		if err != nil {
			return err
		}

		o.cancel()
		return nil
	}

	o.cancel()
	return ctx.Err()
}

type countingOutput struct {
	count int
}

func (o *countingOutput) Begin(ctx context.Context, _ core.ResultKind) error {
	return ctx.Err()
}

func (o *countingOutput) End(ctx context.Context) error {
	return ctx.Err()
}

func (o *countingOutput) WriteItem(ctx context.Context, _ core.Item) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	o.count++
	return nil
}

func (o *countingOutput) WriteValue(_ context.Context, _ any) error {
	return errors.New("unexpected value write")
}

type countTestSource struct {
	exited chan struct{}
	source core.Source
}

func (s countTestSource) Read(ctx context.Context, emit func(core.Item) error) error {
	defer close(s.exited)
	return s.source.Read(ctx, emit)
}

type endFailOutput struct {
	recordingOutput
	cause    error
	endCalls int
	exited   <-chan struct{}
}

func (o *endFailOutput) End(_ context.Context) error {
	o.endCalls++

	select {
	case <-o.exited:
	default:
		return errors.New("source still running during End")
	}
	return o.cause
}

type exitCheckingOutput struct {
	recordingOutput
	exited <-chan struct{}
}

func (o *exitCheckingOutput) End(ctx context.Context) error {
	select {
	case <-o.exited:
	default:
		return errors.New("source still running during End")
	}
	return o.recordingOutput.End(ctx)
}

type failingCountOutput struct {
	cause    error
	endCalls int
	failAt   string
	recordingValueOutput
}

func (o *failingCountOutput) End(ctx context.Context) error {
	o.endCalls++

	if o.failAt == "end" {
		return o.cause
	}
	return o.recordingValueOutput.End(ctx)
}

func (o *failingCountOutput) WriteValue(ctx context.Context, value any) error {
	err := o.recordingValueOutput.WriteValue(ctx, value)
	if err != nil {
		return err
	}

	if o.failAt == "write" {
		return o.cause
	}
	return nil
}

type joinedErrorOutput struct {
	recordingOutput
	cancel   context.CancelFunc
	cause    error
	endCalls int
	failAt   string
	writes   int
}

func (o *joinedErrorOutput) failure(ctx context.Context) error {
	o.cancel()
	return errors.Join(o.cause, ctx.Err())
}

func (o *joinedErrorOutput) Begin(ctx context.Context, kind core.ResultKind) error {
	if o.failAt == "begin" {
		o.begins++
		return o.failure(ctx)
	}
	return o.recordingOutput.Begin(ctx, kind)
}

func (o *joinedErrorOutput) End(ctx context.Context) error {
	o.endCalls++
	if o.failAt == "end" {
		return o.failure(ctx)
	}
	return o.recordingOutput.End(ctx)
}

func (o *joinedErrorOutput) WriteItem(ctx context.Context, item core.Item) error {
	o.writes++
	if o.failAt == "write" {
		return o.failure(ctx)
	}
	return o.recordingOutput.WriteItem(ctx, item)
}

type missingNameSource struct {
	exited chan struct{}
}

func (s missingNameSource) Read(ctx context.Context, emit func(core.Item) error) error {
	defer close(s.exited)

	err := emit(core.Item{"active": false})
	if err != nil {
		return err
	}

	for {
		err = ctx.Err()
		if err != nil {
			return err
		}

		err = emit(core.Item{"active": true})
		if err != nil {
			return err
		}
	}
}

type recordingOutput struct {
	begins int
	ends   int
	items  []core.Item
	kind   core.ResultKind
}

func (o *recordingOutput) Begin(ctx context.Context, kind core.ResultKind) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.begins != 0 {
		return errors.New("output already begun")
	}

	o.begins++
	o.kind = kind
	return nil
}

func (o *recordingOutput) End(ctx context.Context) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.begins != 1 || o.ends != 0 {
		return errors.New("invalid output finalisation")
	}

	o.ends++
	return nil
}

func (o *recordingOutput) WriteItem(ctx context.Context, item core.Item) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	if o.begins != 1 || o.ends != 0 {
		return errors.New("write outside output lifecycle")
	}

	o.items = append(o.items, item)
	return nil
}

func (o *recordingOutput) WriteValue(_ context.Context, _ any) error {
	return errors.New("unexpected value write")
}

type recordingValueOutput struct {
	recordingOutput
	sourceExited <-chan struct{}
	value        any
	valueWrites  int
}

func (o *recordingValueOutput) WriteValue(ctx context.Context, value any) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	select {
	case <-o.sourceExited:
	default:
		return errors.New("source still running during WriteValue")
	}

	o.value = value
	o.valueWrites++
	return nil
}

type trackingSource struct {
	started atomic.Bool
}

func (s *trackingSource) Read(_ context.Context, _ func(core.Item) error) error {
	s.started.Store(true)
	return nil
}

type wrappedCancellationOutput struct {
	recordingOutput
	cancel context.CancelFunc
}

func (o *wrappedCancellationOutput) WriteItem(ctx context.Context, _ core.Item) error {
	o.cancel()
	return fmt.Errorf("adapter context: %w", ctx.Err())
}

type writeFailOutput struct {
	recordingOutput
	cause  error
	writes int
}

func (o *writeFailOutput) WriteItem(_ context.Context, _ core.Item) error {
	o.writes++
	return o.cause
}

func BenchmarkProjectionWidths(b *testing.B) {
	const n = 10_000

	items := benchmarkWidthItems(n)
	for _, width := range []int{1, 3, 8, 9, 16, 32} {
		query := benchmarkWidthQuery(width)
		name := fmt.Sprintf("Fields%d", width)

		b.Run(name, func(b *testing.B) {
			b.Run("N=10000", func(b *testing.B) {
				benchmarkPlan(b, query, items, n, true)
			})
		})
	}
}

func BenchmarkRun(b *testing.B) {
	cases := []struct {
		name       string
		query      string
		wantWrites func(int) int
		fullScan   bool
	}{
		{
			name:       "Filter",
			query:      "where(active)",
			wantWrites: benchmarkHalfWrites,
			fullScan:   true,
		},
		{
			name:       "Project",
			query:      "select(name)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "ProjectWide",
			query:      "select(id, name, active)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "Limit",
			query:      "take(9223372036854775807)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "FilterProjectLimit",
			query:      "where(active).select(name).take(9223372036854775807)",
			wantWrites: benchmarkHalfWrites,
			fullScan:   true,
		},
		{
			name:       "FilterAll",
			query:      "where(true)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "FilterFilter",
			query:      "where(true).where(true)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "FilterFilterFilter",
			query:      "where(true).where(true).where(true)",
			wantWrites: benchmarkAllWrites,
			fullScan:   true,
		},
		{
			name:       "EarlyTermination",
			query:      "where(active).take(5).select(name)",
			wantWrites: benchmarkFiveWrites,
		},
		{
			name:       "ZeroLimit",
			query:      "take(0)",
			wantWrites: benchmarkZeroWrites,
		},
	}

	for _, benchmark := range cases {
		b.Run(benchmark.name, func(b *testing.B) {
			for _, n := range []int{100, 1_000, 10_000} {
				b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
					items := benchmarkItems(n)
					want := benchmark.wantWrites(n)
					benchmarkPlan(b, benchmark.query, items, want, benchmark.fullScan)
				})
			}
		})
	}
}

func TestRunBeginFailure(t *testing.T) {
	plan := compilePlan(t, "take(1)")
	src := &trackingSource{}
	cause := errors.New("begin failed")
	out := &beginFailOutput{cause: cause}

	err := Run(t.Context(), plan, src, out)
	if !errors.Is(err, cause) {
		t.Fatalf("got error %v, want begin failure", err)
	}

	var runErr *Error
	if !errors.As(err, &runErr) || runErr.Phase != "output" {
		t.Fatalf("got error %v, want output error", err)
	}

	if src.started.Load() || out.begins != 1 || out.ends != 0 {
		t.Fatal("unexpected source or output lifecycle")
	}
}

func TestRunCancellationBlockedOutput(t *testing.T) {
	testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
	defer timeout()

	ctx, cancel := context.WithCancel(testCtx)
	defer cancel()

	src := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &blockingOutput{
		entered: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	plan := compilePlan(t, "where(true)")
	result := make(chan error, 1)

	go func() {
		result <- Run(ctx, plan, src, out)
	}()

	select {
	case <-out.entered:
	case <-testCtx.Done():
		t.Fatalf("output was not called: %v", testCtx.Err())
	}

	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got error %v, want context.Canceled", err)
		}

	case <-testCtx.Done():
		t.Fatalf("Run did not return: %v", testCtx.Err())
	}

	select {
	case <-out.exited:
	default:
		t.Fatal("output has not exited after Run")
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}

	if out.begins != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunCancellationBlockedSource(t *testing.T) {
	testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
	defer timeout()

	ctx, cancel := context.WithCancel(testCtx)
	defer cancel()

	src := blockingSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &recordingOutput{}
	plan := compilePlan(t, "where(true)")
	result := make(chan error, 1)

	go func() {
		result <- Run(ctx, plan, src, out)
	}()

	select {
	case <-src.started:
	case <-testCtx.Done():
		t.Fatalf("source did not start: %v", testCtx.Err())
	}

	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got error %v, want context.Canceled", err)
		}
	case <-testCtx.Done():
		t.Fatalf("Run did not return: %v", testCtx.Err())
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}

	if out.begins != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunCancellationDuringBegin(t *testing.T) {
	failure := errors.New("begin failed")
	tests := []struct {
		name      string
		beginErr  error
		wantError error
	}{
		{
			name:      "begin succeeds",
			wantError: context.Canceled,
		},
		{
			name:      "begin returns cancellation",
			beginErr:  context.Canceled,
			wantError: context.Canceled,
		},
		{
			name:      "begin fails",
			beginErr:  failure,
			wantError: failure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			src := &trackingSource{}
			out := &cancellingBeginOutput{cancel: cancel, cause: tt.beginErr}
			err := Run(ctx, compilePlan(t, "take(1)"), src, out)

			if !errors.Is(err, tt.wantError) {
				t.Fatalf("got error %v, want %v", err, tt.wantError)
			}

			if src.started.Load() || out.begins != 1 || out.ends != 0 {
				t.Fatal("unexpected source or output lifecycle")
			}
		})
	}
}

func TestRunCancelledBeforeBegin(t *testing.T) {
	plan := compilePlan(t, "take(1)")
	src := &trackingSource{}
	out := &recordingOutput{}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := Run(ctx, plan, src, out)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}

	if src.started.Load() || out.begins != 0 || out.ends != 0 {
		t.Fatal("cancelled run touched source or output")
	}
}

func TestRunConcurrentReuse(t *testing.T) {
	plan := compilePlan(t, "where(active).take(1).select(name)")

	for _, name := range []string{"first", "second", "third"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			src := sliceSource{
				{
					"active": false,
					"name":   "skipped",
				},
				{
					"active": true,
					"name":   name,
				},
				{
					"active": true,
					"name":   "later",
				},
			}

			for range 5 {
				out := &recordingOutput{}
				err := Run(ctx, plan, src, out)
				if err != nil {
					t.Fatal(err)
				}

				want := []core.Item{{"name": name}}
				if !reflect.DeepEqual(out.items, want) ||
					out.begins != 1 || out.ends != 1 {
					t.Fatalf("unexpected output: %+v", out)
				}
			}
		})
	}
}

func TestRunCount(t *testing.T) {
	records := sliceSource{
		{"id": int64(1)},
		{"id": int64(2)},
		{"id": int64(3)},
	}

	tests := []struct {
		query string
		items sliceSource
		want  int64
	}{
		{
			query: "count()",
			want:  0,
		},
		{
			query: "count()",
			items: records,
			want:  3,
		},
		{
			query: "skip(1).count()",
			items: records,
			want:  2,
		},
		{
			query: "where(id > 1).count()",
			items: records,
			want:  2,
		},
		{
			query: "take(0).count()",
			items: records,
			want:  0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			source := countTestSource{
				source: tt.items,
				exited: make(chan struct{}),
			}
			out := &recordingValueOutput{
				sourceExited: source.exited,
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			err := Run(ctx, compilePlan(t, tt.query), source, out)
			if err != nil {
				t.Fatal(err)
			}

			if out.value != tt.want || out.valueWrites != 1 {
				t.Fatalf("got value %#v with %d writes, want %d with one write",
					out.value, out.valueWrites, tt.want)
			}

			if out.kind != core.Value || out.begins != 1 || out.ends != 1 ||
				len(out.items) != 0 {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}
		})
	}
}

func TestRunCountAfterTakeDoesNotDemandLateFailure(t *testing.T) {
	cause := errors.New("undemanded source failure")
	source := afterItemFailureSource{
		cause:       cause,
		waitForStop: true,
		exited:      make(chan struct{}),
	}

	out := &recordingValueOutput{
		sourceExited: source.exited,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := Run(ctx, compilePlan(t, "take(1).count()"), source, out)
	if err != nil {
		t.Fatal(err)
	}

	if out.value != int64(1) || out.valueWrites != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestRunCountCancellationDuringCollection(t *testing.T) {
	testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
	defer timeout()

	ctx, cancel := context.WithCancel(testCtx)
	defer cancel()

	source := blockingSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}
	out := &recordingValueOutput{
		sourceExited: source.exited,
	}

	plan := compilePlan(t, "count()")
	done := make(chan error, 1)

	go func() {
		done <- Run(ctx, plan, source, out)
	}()

	select {
	case <-source.started:
	case <-testCtx.Done():
		t.Fatalf("waiting for source: %v", testCtx.Err())
	}

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got error %v, want context.Canceled", err)
		}

	case <-testCtx.Done():
		t.Fatalf("waiting for Run: %v", testCtx.Err())
	}

	if out.begins != 1 || out.valueWrites != 0 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}

	select {
	case <-source.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunCountPropagatesLateSourceFailure(t *testing.T) {
	cause := errors.New("source failed after one record")
	source := afterItemFailureSource{
		cause:  cause,
		exited: make(chan struct{}),
	}

	out := &recordingValueOutput{
		sourceExited: source.exited,
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := Run(ctx, compilePlan(t, "count()"), source, out)
	if !errors.Is(err, cause) {
		t.Fatalf("got error %v, want %v", err, cause)
	}

	if out.begins != 1 || out.valueWrites != 0 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}

	select {
	case <-source.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunEarlyStop(t *testing.T) {
	plan := compilePlan(t, "take(1).select(name)")
	src := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &exitCheckingOutput{exited: src.exited}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := Run(ctx, plan, src, out)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(out.items, []core.Item{{"name": "Sam"}}) {
		t.Fatalf("unexpected records: %#v", out.items)
	}

	if out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunEndCompletionBoundary(t *testing.T) {
	tests := []struct {
		name      string
		commit    bool
		wantError error
		wantEnds  int
	}{
		{
			name:     "committed",
			commit:   true,
			wantEnds: 1,
		},
		{
			name:      "cancelled before commit",
			wantError: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			ctx, cancel := context.WithCancel(testCtx)
			defer cancel()

			src := signallingSource{
				started: make(chan struct{}),
				exited:  make(chan struct{}),
			}

			out := &completionOutput{
				cancel: cancel,
				commit: tt.commit,
			}

			err := Run(ctx, compilePlan(t, "take(1)"), src, out)
			if !errors.Is(err, tt.wantError) {
				t.Fatalf("got error %v, want %v", err, tt.wantError)
			}

			if out.endCalls != 1 || out.ends != tt.wantEnds {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}
		})
	}
}

func TestRunEndFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cause := errors.New("end failed")
	src := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &endFailOutput{
		cause:  cause,
		exited: src.exited,
	}

	err := Run(ctx, compilePlan(t, "take(1)"), src, out)
	if !errors.Is(err, cause) {
		t.Fatalf("got error %v, want end failure", err)
	}

	var runErr *Error
	if !errors.As(err, &runErr) || runErr.Phase != "output" {
		t.Fatalf("got error %v, want output error", err)
	}

	if out.begins != 1 || out.endCalls != 1 || len(out.items) != 1 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunFilterAfterProjection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	query := "select(name).where(age >= 18)"
	out := &recordingOutput{}
	src := sliceSource{{"name": "Sam", "age": int64(32)}}

	err := Run(ctx, compilePlan(t, query), src, out)
	var runErr *Error
	if !errors.As(err, &runErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	start := strings.Index(query, "age")
	if runErr.Stage != "where" ||
		runErr.StageIndex != 2 ||
		runErr.Record != 1 ||
		runErr.Span == nil ||
		runErr.Span.Start.Offset != start ||
		runErr.Span.End.Offset != start+len("age") {
		t.Fatalf("unexpected error context: %+v", runErr)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunFirstLast(t *testing.T) {
	records := sliceSource{
		{"id": int64(1)},
		{"id": int64(2)},
		{"id": int64(3)},
	}

	tests := []struct {
		name  string
		query string
		items sliceSource
		want  any
	}{
		{
			name:  "first empty",
			query: "first()",
		},
		{
			name:  "last empty",
			query: "last()",
		},
		{
			name:  "first record",
			query: "first()",
			items: records,
			want:  core.Item{"id": int64(1)},
		},
		{
			name:  "last record",
			query: "last()",
			items: records,
			want:  core.Item{"id": int64(3)},
		},
		{
			name:  "first after skip",
			query: "skip(1).first()",
			items: records,
			want:  core.Item{"id": int64(2)},
		},
		{
			name:  "last after filter",
			query: "where(id < 3).last()",
			items: records,
			want:  core.Item{"id": int64(2)},
		},
		{
			name:  "first after take zero",
			query: "take(0).first()",
			items: records,
		},
		{
			name:  "last after take zero",
			query: "take(0).last()",
			items: records,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := countTestSource{
				source: tt.items,
				exited: make(chan struct{}),
			}

			out := &recordingValueOutput{
				sourceExited: source.exited,
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			err := Run(ctx, compilePlan(t, tt.query), source, out)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(out.value, tt.want) || out.valueWrites != 1 {
				t.Fatalf("got value %#v with %d writes, want %#v with one write",
					out.value, out.valueWrites, tt.want)
			}

			if out.kind != core.Value || out.begins != 1 || out.ends != 1 ||
				len(out.items) != 0 {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}
		})
	}
}

func TestRunFirstLastCancellationDuringCollection(t *testing.T) {
	for _, query := range []string{"first()", "last()"} {
		t.Run(query, func(t *testing.T) {
			testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			ctx, cancel := context.WithCancel(testCtx)
			defer cancel()

			source := blockingSource{
				started: make(chan struct{}),
				exited:  make(chan struct{}),
			}

			out := &recordingValueOutput{
				sourceExited: source.exited,
			}

			plan := compilePlan(t, query)
			done := make(chan error, 1)

			go func() {
				done <- Run(ctx, plan, source, out)
			}()

			select {
			case <-source.started:
			case <-testCtx.Done():
				t.Fatalf("waiting for source: %v", testCtx.Err())
			}

			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got error %v, want context.Canceled", err)
				}

			case <-testCtx.Done():
				t.Fatalf("waiting for Run: %v", testCtx.Err())
			}

			if out.begins != 1 || out.valueWrites != 0 || out.ends != 0 {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}

			select {
			case <-source.exited:
			default:
				t.Fatal("source has not exited after Run")
			}
		})
	}
}

func TestRunFirstLastEvaluationDemand(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		items      sliceSource
		want       any
		wantRecord int64
	}{
		{
			name:  "first ignores later error",
			query: "select(name).first()",
			items: sliceSource{
				{"name": "Ada"},
				{"id": int64(2)},
			},
			want: core.Item{"name": "Ada"},
		},
		{
			name:  "first reports demanded error",
			query: "select(name).first()",
			items: sliceSource{
				{"id": int64(1)},
				{"name": "Ada"},
			},
			wantRecord: 1,
		},
		{
			name:  "last reports later error",
			query: "select(name).last()",
			items: sliceSource{
				{"name": "Ada"},
				{"id": int64(2)},
			},
			wantRecord: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := countTestSource{
				source: tt.items,
				exited: make(chan struct{}),
			}
			out := &recordingValueOutput{
				sourceExited: source.exited,
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			err := Run(ctx, compilePlan(t, tt.query), source, out)
			if tt.wantRecord == 0 {
				if err != nil {
					t.Fatal(err)
				}

				if !reflect.DeepEqual(out.value, tt.want) ||
					out.valueWrites != 1 || out.ends != 1 {
					t.Fatalf("unexpected output: %+v", out)
				}
				return
			}

			var runErr *Error
			if !errors.As(err, &runErr) ||
				runErr.Phase != "evaluate" ||
				runErr.Stage != "select" ||
				runErr.Record != tt.wantRecord {
				t.Fatalf("got error %v, want select error on record %d", err, tt.wantRecord)
			}

			if out.valueWrites != 0 || out.ends != 0 {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}
		})
	}
}

func TestRunFirstLastSourceDemand(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		waitForStop bool
		wantError   bool
	}{
		{
			name:        "first stops after one record",
			query:       "first()",
			waitForStop: true,
		},
		{
			name:        "first stops upstream stages",
			query:       "where(true).first()",
			waitForStop: true,
		},
		{
			name:      "last observes late error",
			query:     "last()",
			wantError: true,
		},
		{
			name:      "first observes error while skipping",
			query:     "skip(2).first()",
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cause := errors.New("source failed after one record")
			source := afterItemFailureSource{
				cause:       cause,
				waitForStop: tt.waitForStop,
				exited:      make(chan struct{}),
			}

			out := &recordingValueOutput{
				sourceExited: source.exited,
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			err := Run(ctx, compilePlan(t, tt.query), source, out)
			if tt.wantError {
				if !errors.Is(err, cause) {
					t.Fatalf("got error %v, want %v", err, cause)
				}

				if out.begins != 1 || out.valueWrites != 0 || out.ends != 0 {
					t.Fatalf("unexpected output lifecycle: %+v", out)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}

				want := core.Item{"id": int64(1)}
				if !reflect.DeepEqual(out.value, want) ||
					out.valueWrites != 1 || out.begins != 1 || out.ends != 1 {
					t.Fatalf("unexpected output: %+v", out)
				}
			}

			select {
			case <-source.exited:
			default:
				t.Fatal("source has not exited after Run")
			}
		})
	}
}

func TestRunJoinedOutputFailure(t *testing.T) {
	tests := []struct {
		name      string
		writes    int
		ends      int
		sourceRan bool
	}{
		{
			name: "begin",
		},
		{
			name:      "write",
			writes:    1,
			sourceRan: true,
		},
		{
			name:      "end",
			writes:    1,
			ends:      1,
			sourceRan: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			ctx, cancel := context.WithCancel(testCtx)
			defer cancel()

			cause := errors.New("output failed")
			src := signallingSource{
				started: make(chan struct{}),
				exited:  make(chan struct{}),
			}

			out := &joinedErrorOutput{
				cancel: cancel,
				cause:  cause,
				failAt: tt.name,
			}

			err := Run(ctx, compilePlan(t, "take(1)"), src, out)
			if !errors.Is(err, cause) || !errors.Is(err, context.Canceled) {
				t.Fatalf("got error %v, want both causes", err)
			}

			var runErr *Error
			if !errors.As(err, &runErr) || runErr.Phase != "output" {
				t.Fatalf("got error %v, want output error", err)
			}

			if out.begins != 1 || out.writes != tt.writes || out.endCalls != tt.ends {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}

			select {
			case <-src.started:
				if !tt.sourceRan {
					t.Fatal("source started after Begin failed")
				}

				select {
				case <-src.exited:
				default:
					t.Fatal("source has not exited")
				}

			default:
				if tt.sourceRan {
					t.Fatal("source did not start")
				}
			}
		})
	}
}

func TestRunNilSliceSource(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var src sliceSource
	out := &recordingOutput{}

	err := Run(ctx, compilePlan(t, "take(1)"), src, out)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestRunNonBooleanPredicate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	plan := compilePlan(t, "where(age)")
	out := &recordingOutput{}
	err := Run(ctx, plan, sliceSource{{"age": int64(1)}}, out)

	var runErr *Error
	if !errors.As(err, &runErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	if runErr.Phase != "evaluate" ||
		runErr.Stage != "where" ||
		runErr.StageIndex != 1 ||
		runErr.Record != 1 ||
		runErr.Span == nil ||
		*runErr.Span != plan.Steps()[0].Span {
		t.Fatalf("unexpected error context: %+v", runErr)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunPipeline(t *testing.T) {
	plan := compilePlan(t, "where(age >= 18).select(name).take(2)")

	src := sliceSource{
		{
			"name": "A",
			"age":  int64(32),
		},
		{
			"name": "B",
			"age":  int64(16),
		},
		{
			"name": "C",
			"age":  int64(24),
		},
		{
			"name": "D",
			"age":  int64(41),
		},
	}

	out := &recordingOutput{}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := Run(ctx, plan, src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := []core.Item{
		{"name": "A"},
		{"name": "C"},
	}

	if !reflect.DeepEqual(out.items, want) {
		t.Fatalf("got %#v, want %#v", out.items, want)
	}

	if out.kind != core.Records || out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}
}

func TestRunPipelineEndlessSource(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	src := repeatingSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &exitCheckingOutput{exited: src.exited}
	plan := compilePlan(t, "where(age >= 18).select(name).take(2)")

	err := Run(ctx, plan, src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := []core.Item{{"name": "A"}, {"name": "C"}}
	if !reflect.DeepEqual(out.items, want) || out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunProjectionFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	query := "where(active).select(name).take(1)"
	src := missingNameSource{exited: make(chan struct{})}
	out := &recordingOutput{}

	err := Run(ctx, compilePlan(t, query), src, out)

	var runErr *Error
	if !errors.As(err, &runErr) {
		t.Fatalf("got error %v, want *Error", err)
	}

	start := strings.Index(query, "name")
	if runErr.Phase != "evaluate" ||
		runErr.Stage != "select" ||
		runErr.StageIndex != 2 ||
		runErr.Record != 1 ||
		runErr.Span == nil ||
		runErr.Span.Start.Offset != start ||
		runErr.Span.End.Offset != start+len("name") {
		t.Fatalf("unexpected error context: %+v", runErr)
	}

	var evalErr *eval.Error
	if !errors.As(err, &evalErr) || evalErr.Span != *runErr.Span {
		t.Fatalf("missing underlying evaluation error: %v", err)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunProjectionNull(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	item := core.Item{
		"name": "Sam",
		"address": map[string]any{
			"city": nil,
		},
		"extra": true,
	}

	out := &recordingOutput{}

	err := Run(ctx, compilePlan(t, "select(name, address.city)"), sliceSource{item}, out)
	if err != nil {
		t.Fatal(err)
	}

	want := []core.Item{{"name": "Sam", "city": nil}}
	if !reflect.DeepEqual(out.items, want) {
		t.Fatalf("got %#v, want %#v", out.items, want)
	}

	if item["extra"] != true {
		t.Fatal("input record was changed")
	}
}

func TestRunRecordCases(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		source sliceSource
		want   []core.Item
	}{
		{
			name:   "empty",
			query:  "where(true)",
			source: sliceSource{},
		},
		{
			name:  "all filtered",
			query: "where(active)",
			source: sliceSource{
				{"active": false},
			},
		},
		{
			name:  "limit counts matches",
			query: "where(active).take(2)",
			source: sliceSource{
				{
					"id":     int64(1),
					"active": false,
				},
				{
					"id":     int64(2),
					"active": true,
				},
				{
					"id":     int64(3),
					"active": true,
				},
				{
					"id":     int64(4),
					"active": true,
				},
			},
			want: []core.Item{
				{
					"id":     int64(2),
					"active": true,
				},
				{
					"id":     int64(3),
					"active": true,
				},
			},
		},
		{
			name:  "maximum limit",
			query: "take(9223372036854775807)",
			source: sliceSource{
				{
					"id": int64(1),
				},
				{
					"id": int64(2),
				},
			},
			want: []core.Item{
				{"id": int64(1)},
				{"id": int64(2)},
			},
		},
		{
			name:  "chained limits",
			query: "take(2).take(1).select(name)",
			source: sliceSource{
				{"name": "A"},
				{"name": "B"},
				{"name": "C"},
			},
			want: []core.Item{
				{"name": "A"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			out := &recordingOutput{}
			err := Run(ctx, compilePlan(t, tt.query), tt.source, out)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(out.items, tt.want) || out.begins != 1 || out.ends != 1 {
				t.Fatalf("unexpected output: %+v", out)
			}
		})
	}
}

func TestRunRejectsInvalidPlans(t *testing.T) {
	evaluate := func(core.Item) (any, error) {
		return nil, nil
	}

	tests := []struct {
		name string
		plan *core.Plan
	}{
		{
			name: "nil",
		},
		{
			name: "empty",
			plan: core.NewPlan(nil),
		},
		{
			name: "unknown step",
			plan: core.NewPlan([]core.Step{
				{Kind: core.StepKind(255)},
			}),
		},
		{
			name: "missing predicate",
			plan: core.NewPlan([]core.Step{
				{Kind: core.Filter},
			}),
		},
		{
			name: "empty projection",
			plan: core.NewPlan([]core.Step{
				{Kind: core.Project},
			}),
		},
		{
			name: "missing projection evaluator",
			plan: core.NewPlan([]core.Step{
				{
					Kind: core.Project,
					Projection: []core.Projection{
						{Name: "name"},
					},
				},
			}),
		},
		{
			name: "empty projection name",
			plan: core.NewPlan([]core.Step{
				{
					Kind:       core.Project,
					Projection: []core.Projection{{Eval: evaluate}},
				},
			}),
		},
		{
			name: "duplicate projection name",
			plan: core.NewPlan([]core.Step{
				{
					Kind: core.Project,
					Projection: []core.Projection{
						{
							Name: "name",
							Eval: evaluate,
						},
						{
							Name: "name",
							Eval: evaluate,
						},
					},
				},
			}),
		},
		{
			name: "negative limit",
			plan: core.NewPlan([]core.Step{
				{
					Kind:  core.Limit,
					Limit: -1,
				},
			}),
		},
		{
			name: "negative offset",
			plan: core.NewPlan([]core.Step{
				{
					Kind:  core.Offset,
					Limit: -1,
				},
			}),
		},
		{
			name: "unknown terminal",
			plan: core.NewTerminalPlan(nil, core.Terminal{
				Kind: core.TerminalKind(255),
			}),
		},
		{
			name: "count with key",
			plan: core.NewTerminalPlan(nil, core.Terminal{
				Kind: core.Count,
				Key:  evaluate,
			}),
		},
		{
			name: "first with key",
			plan: core.NewTerminalPlan(nil, core.Terminal{
				Kind: core.First,
				Key:  evaluate,
			}),
		},
		{
			name: "last with key",
			plan: core.NewTerminalPlan(nil, core.Terminal{
				Kind: core.Last,
				Key:  evaluate,
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &trackingSource{}
			out := &recordingOutput{}

			err := Run(t.Context(), tt.plan, src, out)
			if err == nil {
				t.Fatal("expected a validation error")
			}

			if src.started.Load() || out.begins != 0 {
				t.Fatal("invalid plan started output or source")
			}
		})
	}
}

func TestRunRejectsNilInputs(t *testing.T) {
	plan := compilePlan(t, "take(1)")
	src := &trackingSource{}
	out := &recordingOutput{}

	var nilSource *trackingSource
	var nilOutput *recordingOutput

	tests := []struct {
		name string
		ctx  context.Context
		src  core.Source
		out  core.Output
	}{
		{
			name: "nil context",
			src:  src,
			out:  out,
		},
		{
			name: "nil source",
			ctx:  t.Context(),
			out:  out,
		},
		{
			name: "nil source pointer",
			ctx:  t.Context(),
			src:  nilSource,
			out:  out,
		},
		{
			name: "nil output",
			ctx:  t.Context(),
			src:  src,
		},
		{
			name: "nil output pointer",
			ctx:  t.Context(),
			src:  src,
			out:  nilOutput,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Run(tt.ctx, plan, tt.src, tt.out)
			if err == nil {
				t.Fatal("expected an error")
			}

			if src.started.Load() || out.begins != 0 {
				t.Fatal("invalid input started source or output")
			}
		})
	}
}

func TestRunSourceContextErrors(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			out := &recordingOutput{}
			err := Run(ctx, compilePlan(t, "take(1)"), failingSource{err: cause}, out)
			if !errors.Is(err, cause) {
				t.Fatalf("got error %v, want %v", err, cause)
			}

			var runErr *Error
			if !errors.As(err, &runErr) || runErr.Phase != "input" {
				t.Fatalf("got error %v, want input error", err)
			}

			if ctx.Err() != nil || out.begins != 1 || out.ends != 0 {
				t.Fatalf("unexpected context or output lifecycle: %v, %+v", ctx.Err(), out)
			}
		})
	}
}

func TestRunSourceFailureDemand(t *testing.T) {
	cause := errors.New("source failed")
	tests := []struct {
		name        string
		query       string
		waitForStop bool
		wantError   bool
		wantEnds    int
	}{
		{
			name:      "demanded",
			query:     "take(2)",
			wantError: true,
		},
		{
			name:        "after limit",
			query:       "take(1)",
			waitForStop: true,
			wantEnds:    1,
		},
		{
			name:     "immediate failure after last item",
			query:    "take(1)",
			wantEnds: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			src := afterItemFailureSource{
				cause:       cause,
				waitForStop: tt.waitForStop,
				exited:      make(chan struct{}),
			}

			out := &recordingOutput{}

			err := Run(ctx, compilePlan(t, tt.query), src, out)
			if tt.wantError {
				if !errors.Is(err, cause) {
					t.Fatalf("got error %v, want source failure", err)
				}

				var runErr *Error
				if !errors.As(err, &runErr) || runErr.Phase != "input" {
					t.Fatalf("got error %v, want input error", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(out.items, []core.Item{{"id": int64(1)}}) ||
				out.begins != 1 ||
				out.ends != tt.wantEnds {
				t.Fatalf("unexpected output: %+v", out)
			}

			select {
			case <-src.exited:
			default:
				t.Fatal("source has not exited after Run")
			}
		})
	}
}

func TestRunTerminalCancellationDuringValueWrite(t *testing.T) {
	for _, query := range []string{"count()", "first()", "last()"} {
		t.Run(query, func(t *testing.T) {
			testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			ctx, cancel := context.WithCancel(testCtx)
			defer cancel()

			source := countTestSource{
				source: sliceSource{{"id": int64(1)}},
				exited: make(chan struct{}),
			}

			out := &blockingValueOutput{
				recordingValueOutput: recordingValueOutput{
					sourceExited: source.exited,
				},
				entered: make(chan struct{}),
			}

			plan := compilePlan(t, query)
			done := make(chan error, 1)

			go func() {
				done <- Run(ctx, plan, source, out)
			}()

			select {
			case <-out.entered:
			case <-testCtx.Done():
				t.Fatalf("waiting for WriteValue: %v", testCtx.Err())
			}

			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got error %v, want context.Canceled", err)
				}

			case <-testCtx.Done():
				t.Fatalf("waiting for Run: %v", testCtx.Err())
			}

			if out.kind != core.Value || out.begins != 1 || out.ends != 0 {
				t.Fatalf("unexpected output lifecycle: %+v", out)
			}
		})
	}
}

func TestRunTerminalOutputFailures(t *testing.T) {
	queries := []struct {
		query string
		want  any
	}{
		{
			query: "count()",
			want:  int64(1),
		},
		{
			query: "first()",
			want:  core.Item{"id": int64(1)},
		},
		{
			query: "last()",
			want:  core.Item{"id": int64(1)},
		},
	}

	failures := []struct {
		failAt       string
		wantEndCalls int
	}{
		{
			failAt: "write",
		},
		{
			failAt:       "end",
			wantEndCalls: 1,
		},
	}

	for _, query := range queries {
		for _, failure := range failures {
			t.Run(query.query+"/"+failure.failAt, func(t *testing.T) {
				cause := errors.New("injected output failure")
				source := countTestSource{
					source: sliceSource{{"id": int64(1)}},
					exited: make(chan struct{}),
				}

				out := &failingCountOutput{
					recordingValueOutput: recordingValueOutput{
						sourceExited: source.exited,
					},
					cause:  cause,
					failAt: failure.failAt,
				}

				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()

				err := Run(ctx, compilePlan(t, query.query), source, out)
				if !errors.Is(err, cause) {
					t.Fatalf("got error %v, want %v", err, cause)
				}

				var runErr *Error
				if !errors.As(err, &runErr) || runErr.Phase != "output" {
					t.Fatalf("got error %v, want output error", err)
				}

				if !reflect.DeepEqual(out.value, query.want) ||
					out.valueWrites != 1 ||
					out.endCalls != failure.wantEndCalls ||
					out.ends != 0 {
					t.Fatalf("unexpected output lifecycle: %+v", out)
				}
			})
		}
	}
}

func TestRunWrappedOutputCancellation(t *testing.T) {
	testCtx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
	defer timeout()

	ctx, cancel := context.WithCancel(testCtx)
	defer cancel()

	src := signallingSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &wrappedCancellationOutput{cancel: cancel}

	err := Run(ctx, compilePlan(t, "take(1)"), src, out)
	var runErr *Error
	if !errors.As(err, &runErr) || runErr.Phase != "output" {
		t.Fatalf("got error %v, want output error", err)
	}

	if !errors.Is(err, context.Canceled) ||
		!strings.Contains(err.Error(), "adapter context") {
		t.Fatalf("wrapped cancellation was not preserved: %v", err)
	}
}

func TestRunWriteFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cause := errors.New("write failed")
	src := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &writeFailOutput{cause: cause}

	err := Run(ctx, compilePlan(t, "where(true)"), src, out)
	if !errors.Is(err, cause) {
		t.Fatalf("got error %v, want write failure", err)
	}

	var runErr *Error
	if !errors.As(err, &runErr) || runErr.Phase != "output" {
		t.Fatalf("got error %v, want output error", err)
	}

	if out.begins != 1 || out.writes != 1 || out.ends != 0 {
		t.Fatalf("unexpected output lifecycle: %+v", out)
	}

	select {
	case <-src.exited:
	default:
		t.Fatal("source has not exited after Run")
	}
}

func TestRunZeroLimit(t *testing.T) {
	plan := compilePlan(t, "take(0).take(2)")
	out := &recordingOutput{}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := Run(ctx, plan, sliceSource{{"name": "A"}}, out)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestRunZeroLimitEndlessSource(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	src := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	out := &recordingOutput{}

	err := Run(ctx, compilePlan(t, "take(0)"), src, out)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.items) != 0 || out.begins != 1 || out.ends != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}

	select {
	case <-src.started:
		select {
		case <-src.exited:
		default:
			t.Fatal("started source has not exited after Run")
		}

	default:
		// A future implementation may avoid starting the source.
	}
}

func TestValidateCountPlan(t *testing.T) {
	tests := []struct {
		name      string
		plan      *core.Plan
		wantSteps int
	}{
		{
			name: "terminal only",
			plan: core.NewTerminalPlan(nil, core.Terminal{
				Kind: core.Count,
			}),
		},
		{
			name: "offset then terminal",
			plan: core.NewTerminalPlan(
				[]core.Step{
					{Kind: core.Offset, Limit: 1},
				},
				core.Terminal{Kind: core.Count}),
			wantSteps: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			steps, err := validatePlan(tt.plan)
			if err != nil {
				t.Fatal(err)
			}

			if len(steps) != tt.wantSteps {
				t.Fatalf("got %d steps, want %d", len(steps), tt.wantSteps)
			}
		})
	}
}

func benchmarkAllWrites(n int) int {
	return n
}

func benchmarkFiveWrites(int) int {
	return 5
}

func benchmarkHalfWrites(n int) int {
	return n / 2
}

func benchmarkItems(n int) sliceSource {
	items := make(sliceSource, n)
	for i := range items {
		items[i] = core.Item{
			"active": i%2 == 0,
			"id":     int64(i),
			"name":   fmt.Sprintf("name-%d", i),
		}
	}
	return items
}

func benchmarkPlan(
	b *testing.B,
	query string,
	items sliceSource,
	want int,
	fullScan bool) {
	b.Helper()

	plan := compilePlan(b, query)
	ctx := b.Context()
	b.ReportAllocs()

	for b.Loop() {
		out := &countingOutput{}
		err := Run(ctx, plan, items, out)
		if err != nil {
			b.Fatal(err)
		}

		if out.count != want {
			b.Fatalf("got %d writes, want %d", out.count, want)
		}
	}

	if fullScan {
		records := float64(b.N) * float64(len(items))
		b.ReportMetric(records/b.Elapsed().Seconds(), "records/s")
	}
}

func benchmarkWidthFields() []string {
	fields := []string{
		"id", "name", "active", "age", "city", "department", "score", "tag", "status",
	}

	for i := 10; i <= 32; i++ {
		fields = append(fields, fmt.Sprintf("field%d", i))
	}
	return fields
}

func benchmarkWidthItems(n int) sliceSource {
	fields := benchmarkWidthFields()
	items := make(sliceSource, n)

	for i := range items {
		item := make(core.Item, len(fields))
		for _, field := range fields {
			switch field {
			case "id":
				item[field] = int64(i)
			case "name":
				item[field] = "person"
			case "active":
				item[field] = i%2 == 0
			case "age":
				item[field] = int64(20 + i%50)
			case "score":
				item[field] = float64(i) / 10
			default:
				item[field] = "value"
			}
		}
		items[i] = item
	}
	return items
}

func benchmarkWidthQuery(width int) string {
	if width == 1 {
		return "select(name)"
	}

	fields := benchmarkWidthFields()
	return "select(" + strings.Join(fields[:width], ", ") + ")"
}

func benchmarkZeroWrites(int) int {
	return 0
}

func compilePlan(t testing.TB, query string) *core.Plan {
	t.Helper()

	tokens, err := lexer.Lex(query)
	if err != nil {
		t.Fatal(err)
	}

	tree, err := pipeline.Parse(tokens)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := compiler.CompilePipeline(tree)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
