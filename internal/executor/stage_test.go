package executor

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/token"
)

func TestFilterStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	var workers sync.WaitGroup
	input := startSource(ctx, &workers, sliceSource{
		{
			"id":     int64(1),
			"active": true,
		},
		{
			"id":     int64(2),
			"active": false,
		},
		{
			"id":     int64(3),
			"active": true,
		},
	})

	calls := 0
	step := core.Step{
		Kind: core.Filter,
		Predicate: func(item core.Item) (any, error) {
			calls++
			return item["active"], nil
		},
	}
	output := startFilter(ctx, &workers, input, step, 1)
	defer func() {
		cancel()
		output.stop()
		workers.Wait()
	}()

	var got []core.Item
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for filter: %v", ctx.Err())

		case result, ok := <-output.events:
			if !ok {
				want := []core.Item{
					{
						"id":     int64(1),
						"active": true,
					},
					{
						"id":     int64(3),
						"active": true,
					},
				}

				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %#v, want %#v", got, want)
				}

				if calls != 3 {
					t.Fatalf("predicate called %d times, want 3", calls)
				}
				return
			}

			if result.err != nil {
				t.Fatal(result.err)
			}
			got = append(got, result.item)
		}
	}
}

func TestFilterStreamErrors(t *testing.T) {
	cause := errors.New("lookup failed")
	stageSpan := token.Span{
		Start: token.Position{
			Offset: 0,
			Line:   1,
			Column: 1,
		},
		End: token.Position{
			Offset: 13,
			Line:   1,
			Column: 14,
		},
	}

	exprSpan := token.Span{
		Start: token.Position{
			Offset: 6,
			Line:   1,
			Column: 7,
		},
		End: token.Position{
			Offset: 12,
			Line:   1,
			Column: 13,
		},
	}

	tests := []struct {
		name        string
		value       any
		cause       error
		wantSpan    token.Span
		wantWrapped bool
	}{
		{
			name: "evaluation error",
			cause: &eval.Error{
				Cause: cause,
				Span:  exprSpan,
			},
			wantSpan:    exprSpan,
			wantWrapped: true,
		},
		{
			name:     "non-boolean result",
			value:    int64(1),
			wantSpan: stageSpan,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

			var workers sync.WaitGroup
			input := startSource(ctx, &workers, sliceSource{
				{"id": int64(1)},
				{"id": int64(2)},
			})

			step := core.Step{
				Kind: core.Filter,
				Predicate: func(item core.Item) (any, error) {
					if item["id"] == int64(1) {
						return false, nil
					}
					return tt.value, tt.cause
				},
				Span: stageSpan,
			}

			output := startFilter(ctx, &workers, input, step, 2)

			defer func() {
				cancel()
				output.stop()
				workers.Wait()
			}()

			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for error: %v", ctx.Err())

			case result, ok := <-output.events:
				if !ok || result.item != nil || result.err == nil {
					t.Fatalf("expected a terminal error, got %+v, open=%v", result, ok)
				}

				var runErr *Error
				if !errors.As(result.err, &runErr) {
					t.Fatalf("got error %v, want *Error", result.err)
				}

				if runErr.Phase != "evaluate" || runErr.Stage != "where" ||
					runErr.StageIndex != 2 || runErr.Record != 2 ||
					runErr.Span == nil || *runErr.Span != tt.wantSpan {
					t.Fatalf("unexpected error context: %+v", runErr)
				}

				if tt.wantWrapped && !errors.Is(result.err, cause) {
					t.Fatal("evaluation cause was not preserved")
				}

				if strings.Count(result.err.Error(), "at line 1, column ") != 1 {
					t.Fatalf("expected one source position: %v", result.err)
				}
			}
		})
	}
}

func TestLimitStream(t *testing.T) {
	records := sliceSource{
		{"id": int64(1)},
		{"id": int64(2)},
		{"id": int64(3)},
	}
	tests := []struct {
		name  string
		limit int64
		want  []core.Item
	}{
		{name: "zero", limit: 0},
		{
			name:  "two",
			limit: 2,
			want: []core.Item{
				{"id": int64(1)},
				{"id": int64(2)},
			},
		},
		{
			name:  "more than input",
			limit: 5,
			want: []core.Item{
				{"id": int64(1)},
				{"id": int64(2)},
				{"id": int64(3)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

			var workers sync.WaitGroup
			input := startSource(ctx, &workers, records)

			output := startLimit(
				ctx,
				&workers,
				input,
				core.Step{
					Kind:  core.Limit,
					Limit: tt.limit,
				})

			defer func() {
				cancel()
				output.stop()
				workers.Wait()
			}()

			var got []core.Item

			for {
				result, open, err := receive(ctx, output.events)
				if err != nil {
					t.Fatal(err)
				}

				if !open {
					workers.Wait()
					if !reflect.DeepEqual(got, tt.want) {
						t.Fatalf("got %#v, want %#v", got, tt.want)
					}
					return
				}

				if result.err != nil {
					t.Fatal(result.err)
				}
				got = append(got, result.item)
			}
		})
	}
}

func TestLimitStreamPreservesDownstreamRecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	source := endlessSource{
		started: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	var workers sync.WaitGroup
	input := startSource(ctx, &workers, source)

	limited := startLimit(ctx, &workers, input, core.Step{
		Kind:  core.Limit,
		Limit: 1,
	})

	output := startProject(ctx,
		&workers,
		limited, core.Step{
			Kind: core.Project,
			Projection: []core.Projection{
				{
					Name: "name",
					Eval: func(item core.Item) (any, error) {
						return item["name"], nil
					},
				},
			},
		},
		2)

	defer func() {
		cancel()
		output.stop()
	}()

	result, open, err := receive(ctx, output.events)
	if err != nil || !open || result.err != nil {
		t.Fatalf("got %+v, open=%v, error=%v", result, open, err)
	}

	if !reflect.DeepEqual(result.item, core.Item{"name": "Sam"}) {
		t.Fatalf("unexpected projected record: %#v", result.item)
	}

	_, open, err = receive(ctx, output.events)
	if err != nil || open {
		t.Fatalf("expected closure, got open=%v, error=%v", open, err)
	}

	done := make(chan struct{})

	go func() {
		workers.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("workers did not exit: %v", ctx.Err())
	}

	select {
	case <-source.exited:
	default:
		t.Fatal("source has not exited")
	}
}

func TestLimitStreamZeroDoesNotReceive(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	events := make(chan event, 1)
	events <- event{item: core.Item{"id": int64(1)}}
	stopped := make(chan struct{})

	input := stream{
		events: events,
		stop: func() {
			close(stopped)
		},
	}

	var workers sync.WaitGroup
	output := startLimit(ctx, &workers, input, core.Step{
		Kind:  core.Limit,
		Limit: 0,
	})

	defer output.stop()

	_, open, err := receive(ctx, output.events)
	if err != nil || open {
		t.Fatalf("expected closure, got open=%v, error=%v", open, err)
	}

	workers.Wait()

	if len(events) != 1 {
		t.Fatal("zero limit consumed an input event")
	}

	select {
	case <-stopped:
	default:
		t.Fatal("zero limit did not stop its input")
	}
}

func TestProjectStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	original := core.Item{
		"name": "Sam",
		"address": map[string]any{
			"city": nil,
		},
		"extra": true,
	}

	var workers sync.WaitGroup
	input := startSource(ctx, &workers, sliceSource{original})

	step := core.Step{
		Kind: core.Project,
		Projection: []core.Projection{
			{
				Name: "name",
				Eval: func(item core.Item) (any, error) {
					return item["name"], nil
				},
			},
			{
				Name: "city",
				Eval: func(item core.Item) (any, error) {
					address := item["address"].(map[string]any)
					return address["city"], nil
				},
			},
		},
	}

	output := startProject(ctx, &workers, input, step, 2)

	defer func() {
		cancel()
		output.stop()
		workers.Wait()
	}()

	result, open, err := receive(ctx, output.events)
	if err != nil || !open || result.err != nil {
		t.Fatalf("got %+v, open=%v, error=%v", result, open, err)
	}

	want := core.Item{"name": "Sam", "city": nil}
	if !reflect.DeepEqual(result.item, want) {
		t.Fatalf("got %#v, want %#v", result.item, want)
	}

	_, open, err = receive(ctx, output.events)
	if err != nil || open {
		t.Fatalf("expected closure, got open=%v, error=%v", open, err)
	}

	workers.Wait()

	result.item["name"] = "changed"
	if original["name"] != "Sam" {
		t.Fatal("projection shared its top-level map with the input")
	}
}

func TestProjectStreamError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	cause := errors.New("missing city")
	fieldSpan := token.Span{
		Start: token.Position{
			Offset: 27,
			Line:   1,
			Column: 28,
		},
		End: token.Position{
			Offset: 39,
			Line:   1,
			Column: 40,
		},
	}

	var workers sync.WaitGroup
	input := startSource(ctx, &workers, sliceSource{
		{
			"active": false,
			"name":   "First",
		},
		{
			"active": true,
			"name":   "Second",
		},
	})

	filter := startFilter(ctx, &workers, input, core.Step{
		Kind: core.Filter,
		Predicate: func(item core.Item) (any, error) {
			return item["active"], nil
		},
	}, 1)

	var calls []string
	project := startProject(
		ctx,
		&workers,
		filter,
		core.Step{
			Kind: core.Project,
			Projection: []core.Projection{
				{
					Name: "name",
					Eval: func(item core.Item) (any, error) {
						calls = append(calls, "name")
						return item["name"], nil
					},
				},
				{
					Name: "city",
					Eval: func(item core.Item) (any, error) {
						calls = append(calls, "city")
						return nil, &eval.Error{Cause: cause, Span: fieldSpan}
					},
				},
			},
		},
		2)

	defer func() {
		cancel()
		project.stop()
		workers.Wait()
	}()

	result, open, err := receive(ctx, project.events)
	if err != nil ||
		!open ||
		result.item != nil ||
		result.err == nil {
		t.Fatalf("expected a terminal error, got %+v, open=%v, error=%v", result, open, err)
	}

	var runErr *Error
	if !errors.As(result.err, &runErr) {
		t.Fatalf("got error %v, want *Error", result.err)
	}

	if runErr.Stage != "select" ||
		runErr.StageIndex != 2 ||
		runErr.Record != 1 ||
		runErr.Span == nil ||
		*runErr.Span != fieldSpan {
		t.Fatalf("unexpected error context: %+v", runErr)
	}

	if !errors.Is(result.err, cause) {
		t.Fatal("projection cause was not preserved")
	}

	if !reflect.DeepEqual(calls, []string{"name", "city"}) {
		t.Fatalf("unexpected evaluation order: %v", calls)
	}
}
