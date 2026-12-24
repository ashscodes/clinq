package executor

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ashscodes/clinq/internal/core"
	"github.com/ashscodes/clinq/internal/eval"
	"github.com/ashscodes/clinq/internal/token"
)

const (
	fuzzActive byte = 1 << iota
	fuzzMissingName
	fuzzNullActive
	fuzzNonBooleanActive
	fuzzMissingID
	fuzzMissingCity
	fuzzMissingActive
)

var fuzzStages = []string{
	"where(active)",
	"where(!active)",
	"where(id >= 2)",
	"where(true)",
	"select(name)",
	"select(id, active)",
	"select(name, active, id)",
	"select(address.city)",
	"take(0)",
	"take(1)",
	"take(2)",
	"take(32)",
	"take(9223372036854775807)",
	"skip(0)",
	"skip(1)",
	"skip(2)",
	"skip(32)",
	"skip(9223372036854775807)",
	"orderBy(id)",
	"orderByDescending(id)",
	"orderBy(score)",
	"orderByDescending(score)",
}

type referenceExtremaResult struct {
	failure    *referenceFailure
	invalidKey bool
	missingKey bool
	record     int64
	value      any
}

type referenceFailure struct {
	category   string
	cause      error
	record     int64
	span       token.Span
	stage      string
	stageIndex int
}

func (e *referenceFailure) Error() string {
	return e.cause.Error()
}

func (e *referenceFailure) Unwrap() error {
	return e.cause
}

type referenceOrderItem struct {
	item core.Item
	key  referenceOrderedKey
}

type referenceOrderedKey struct {
	number *big.Rat
	text   string
}

type referenceResult struct {
	failure *referenceFailure
	items   []core.Item
}

// referenceRunner works out the expected results without goroutines or
// channels. Each stage asks the previous one for a record only when it needs
// one.
type referenceRunner struct {
	cursor     int
	items      []core.Item
	ordered    [][]referenceOrderItem
	orderIndex []int
	orderReady []bool
	ordinals   []int64
	remaining  []int64
	steps      []core.Step
}

func (r *referenceRunner) next(i int) (core.Item, bool, error) {
	// Stepping back past the first stage takes us to the input records.
	if i < 0 {
		if r.cursor == len(r.items) {
			return nil, false, nil
		}

		item := r.items[r.cursor]
		r.cursor++
		return item, true, nil
	}

	step := r.steps[i]
	if step.Kind == core.SortAscending || step.Kind == core.SortDescending {
		return r.nextOrder(i)
	}

	// Check the limit before asking for another record. Reading one too many
	// could expose an error the query should never see.
	if step.Kind == core.Limit && r.remaining[i] == 0 {
		return nil, false, nil
	}

	for {
		item, ok, err := r.next(i - 1)
		if err != nil || !ok {
			return nil, ok, err
		}

		// Each stage counts the records it receives. After a filter, the
		// first record here might have been the tenth record in the input.
		r.ordinals[i]++

		switch step.Kind {
		case core.Filter:
			value, err := step.Predicate(item)
			if err != nil {
				return nil,
					false,
					makeReferenceFailure(err, "evaluation", step, i+1, r.ordinals[i])
			}

			keep, ok := value.(bool)
			if !ok {
				err := fmt.Errorf("predicate returned %T, want bool", value)
				return nil,
					false,
					makeReferenceFailure(err, "predicate_type", step, i+1, r.ordinals[i])
			}

			if !keep {
				continue
			}
			return item, true, nil

		case core.Offset:
			if r.remaining[i] > 0 {
				r.remaining[i]--
				continue
			}
			return item, true, nil

		case core.Project:
			projected := make(core.Item, len(step.Projection))
			for _, field := range step.Projection {
				value, err := field.Eval(item)
				if err != nil {
					return nil,
						false,
						makeReferenceFailure(err, "evaluation", step, i+1, r.ordinals[i])
				}
				projected[field.Name] = value
			}
			return projected, true, nil

		case core.Limit:
			r.remaining[i]--
			return item, true, nil

		default:
			err := fmt.Errorf("unsupported reference step kind %d", step.Kind)
			return nil,
				false,
				makeReferenceFailure(err, "invalid_plan", step, i+1, r.ordinals[i])
		}
	}
}

func (r *referenceRunner) nextOrder(index int) (core.Item, bool, error) {
	step := r.steps[index]

	if !r.orderReady[index] {
		var items []referenceOrderItem

		for {
			item, ok, err := r.next(index - 1)
			if err != nil {
				return nil, false, err
			}

			if !ok {
				break
			}

			r.ordinals[index]++
			value, err := step.Key(item)
			if err != nil {
				return nil, false, makeReferenceFailure(
					err,
					"evaluation",
					step,
					index+1,
					r.ordinals[index])
			}

			key, valid := makeReferenceOrderedKey(value)
			if !valid {
				err = fmt.Errorf("invalid ordering key")
				return nil, false, makeReferenceFailure(
					err,
					"invalid_order_key",
					step,
					index+1,
					r.ordinals[index])
			}

			if len(items) > 0 &&
				(key.number == nil) != (items[0].key.number == nil) {
				err = fmt.Errorf("incompatible ordering keys")
				return nil, false, makeReferenceFailure(
					err,
					"invalid_order_key",
					step,
					index+1,
					r.ordinals[index])
			}
			items = append(items, referenceOrderItem{item: item, key: key})
		}

		// Use a simple insertion sort to check the executor's sort
		// independently. Leaving equal neighbours in place preserves the
		// input order.
		for i := 1; i < len(items); i++ {
			for j := i; j > 0; j-- {
				left := items[j].key
				right := items[j-1].key

				var order int
				if left.number != nil {
					order = left.number.Cmp(right.number)
				} else {
					order = strings.Compare(left.text, right.text)
				}

				if step.Kind == core.SortDescending {
					order = -order
				}

				if order >= 0 {
					break
				}
				items[j], items[j-1] = items[j-1], items[j]
			}
		}

		r.ordered[index] = items
		r.orderReady[index] = true
	}

	position := r.orderIndex[index]
	if position == len(r.ordered[index]) {
		return nil, false, nil
	}

	r.orderIndex[index]++
	return r.ordered[index][position].item, true, nil
}

func FuzzCountRun(f *testing.F) {
	f.Add([]byte{}, []byte{})
	f.Add([]byte{0, 1, 3}, []byte{14, 9})
	f.Add([]byte{0, fuzzMissingID}, []byte{14, 2})

	f.Fuzz(func(t *testing.T, rows, stages []byte) {
		if len(rows) > 32 {
			rows = rows[:32]
		}

		if len(stages) > 8 {
			stages = stages[:8]
		}

		query := "count()"
		if len(stages) > 0 {
			query = fuzzQuery(stages) + ".count()"
		}

		plan := compilePlan(t, query)
		modelItems := fuzzItems(rows)
		runItems := fuzzItems(rows)
		want := runReference(plan, modelItems)

		source := countTestSource{
			source: sliceSource(runItems),
			exited: make(chan struct{}),
		}

		out := &recordingValueOutput{
			sourceExited: source.exited,
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		err := Run(ctx, plan, source, out)

		if !reflect.DeepEqual(runItems, modelItems) {
			t.Fatal("Run mutated its input records")
		}

		if out.kind != core.Value || out.begins != 1 || len(out.items) != 0 {
			t.Fatalf("unexpected output startup: %+v", out)
		}

		if want.failure == nil {
			if err != nil {
				t.Fatalf("Run returned unexpected error: %v", err)
			}

			wantCount := int64(len(want.items))
			if out.value != wantCount || out.valueWrites != 1 || out.ends != 1 {
				t.Fatalf("got output %+v, want count %d", out, wantCount)
			}
			return
		}

		if out.valueWrites != 0 || out.ends != 0 {
			t.Fatalf("wrote or finalized a value after failure: %+v", out)
		}

		var runErr *Error
		if !errors.As(err, &runErr) {
			t.Fatalf("got error %v, want *Error", err)
		}

		if runErr.Phase != "evaluate" ||
			runErr.Stage != want.failure.stage ||
			runErr.StageIndex != want.failure.stageIndex ||
			runErr.Record != want.failure.record ||
			runErr.Span == nil ||
			*runErr.Span != want.failure.span {
			t.Fatalf("unexpected error context: %+v", runErr)
		}

		var evalErr *eval.Error
		hasEvalError := errors.As(err, &evalErr)

		if want.failure.category == "evaluation" {
			if !hasEvalError || evalErr.Span != want.failure.span {
				t.Fatalf("missing evaluation error or span: %v", err)
			}
		} else if hasEvalError {
			t.Fatalf("unexpected evaluation error: %v", err)
		}
	})
}

func FuzzExtremaRun(f *testing.F) {
	f.Add([]byte{}, []byte{}, byte(0))
	f.Add([]byte{0, 1}, []byte{}, byte(0))
	f.Add([]byte{2, 3}, []byte{}, byte(1))
	f.Add([]byte{0, 5}, []byte{}, byte(2))
	f.Add([]byte{0, 2}, []byte{4}, byte(3))

	terminals := []struct {
		name         string
		minimum      bool
		returnRecord bool
	}{
		{
			name:    "min",
			minimum: true,
		},
		{
			name: "max",
		},
		{
			name:         "minBy",
			minimum:      true,
			returnRecord: true,
		},
		{
			name:         "maxBy",
			returnRecord: true,
		},
	}

	f.Fuzz(func(t *testing.T, rows, stages []byte, choice byte) {
		if len(rows) > 32 {
			rows = rows[:32]
		}

		if len(stages) > 8 {
			stages = stages[:8]
		}

		operation := terminals[int(choice)%len(terminals)]
		query := operation.name + "(score)"
		if len(stages) > 0 {
			query = fuzzQuery(stages) + "." + query
		}

		plan := compilePlan(t, query)
		modelItems := fuzzExtremaItems(rows)
		runItems := fuzzExtremaItems(rows)

		want := runReferenceExtrema(
			plan.Steps(),
			modelItems,
			operation.minimum,
			operation.returnRecord)

		source := countTestSource{
			source: sliceSource(runItems),
			exited: make(chan struct{}),
		}

		out := &recordingValueOutput{
			sourceExited: source.exited,
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		err := Run(ctx, plan, source, out)

		if !reflect.DeepEqual(runItems, modelItems) {
			t.Fatal("Run mutated its input records")
		}

		if out.kind != core.Value || out.begins != 1 || len(out.items) != 0 {
			t.Fatalf("unexpected output startup: %+v", out)
		}

		select {
		case <-source.exited:
		default:
			t.Fatal("source has not exited after Run")
		}

		if want.failure == nil && !want.invalidKey && !want.missingKey {
			if err != nil {
				t.Fatalf("Run returned unexpected error: %v", err)
			}

			if !reflect.DeepEqual(out.value, want.value) ||
				out.valueWrites != 1 || out.ends != 1 {
				t.Fatalf("got output %+v, want value %#v", out, want.value)
			}
			return
		}

		if out.valueWrites != 0 || out.ends != 0 {
			t.Fatalf("wrote or finalized a value after failure: %+v", out)
		}

		var runErr *Error
		if !errors.As(err, &runErr) {
			t.Fatalf("got error %v, want *Error", err)
		}

		if want.failure != nil {
			if want.failure.category == "model" {
				t.Fatalf("reference model failed: %v", want.failure)
			}

			if runErr.Phase != "evaluate" ||
				runErr.Stage != want.failure.stage ||
				runErr.StageIndex != want.failure.stageIndex ||
				runErr.Record != want.failure.record ||
				runErr.Span == nil ||
				*runErr.Span != want.failure.span {
				t.Fatalf("unexpected transformation error: %+v", runErr)
			}
			return
		}

		if runErr.Phase != "evaluate" ||
			runErr.Stage != operation.name ||
			runErr.StageIndex != len(plan.Steps())+1 ||
			runErr.Record != want.record ||
			runErr.Span == nil {
			t.Fatalf("unexpected terminal error: %+v", runErr)
		}

		terminal, ok := plan.Terminal()
		if !ok {
			t.Fatal("terminal missing")
		}

		if want.missingKey {
			start := strings.LastIndex(query, "score")
			if runErr.Span.Start.Offset != start ||
				runErr.Span.End.Offset != start+len("score") {
				t.Fatalf("unexpected missing-key span: %+v", runErr.Span)
			}
		} else if *runErr.Span != terminal.Span {
			t.Fatalf("unexpected invalid-key span: %+v", runErr.Span)
		}
	})
}

func FuzzFirstLastRun(f *testing.F) {
	f.Add([]byte{}, []byte{}, true)
	f.Add([]byte{}, []byte{}, false)
	f.Add([]byte{0, fuzzMissingName}, []byte{4}, true)
	f.Add([]byte{0, fuzzMissingName}, []byte{4}, false)
	f.Add([]byte{0, 1, 3}, []byte{14, 9}, true)
	f.Add([]byte{0, 1, 3}, []byte{14, 9}, false)

	f.Fuzz(func(t *testing.T, rows, stages []byte, first bool) {
		if len(rows) > 32 {
			rows = rows[:32]
		}

		if len(stages) > 8 {
			stages = stages[:8]
		}

		terminal := "last()"
		if first {
			terminal = "first()"
		}

		query := terminal
		if len(stages) > 0 {
			query = fuzzQuery(stages) + "." + terminal
		}

		plan := compilePlan(t, query)
		modelItems := fuzzItems(rows)
		runItems := fuzzItems(rows)

		modelPlan := plan
		if first {
			steps := plan.Steps()
			steps = append(steps, core.Step{Kind: core.Limit, Limit: 1})
			modelPlan = core.NewPlan(steps)
		}

		want := runReference(modelPlan, modelItems)

		source := countTestSource{
			source: sliceSource(runItems),
			exited: make(chan struct{}),
		}
		out := &recordingValueOutput{
			sourceExited: source.exited,
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		err := Run(ctx, plan, source, out)

		if !reflect.DeepEqual(runItems, modelItems) {
			t.Fatal("Run mutated its input records")
		}

		if out.kind != core.Value || out.begins != 1 || len(out.items) != 0 {
			t.Fatalf("unexpected output startup: %+v", out)
		}

		if want.failure == nil {
			if err != nil {
				t.Fatalf("Run returned unexpected error: %v", err)
			}

			var wantValue any
			if len(want.items) > 0 {
				wantValue = want.items[len(want.items)-1]
			}

			if !reflect.DeepEqual(out.value, wantValue) ||
				out.valueWrites != 1 || out.ends != 1 {
				t.Fatalf("got output %+v, want value %#v", out, wantValue)
			}
			return
		}

		if want.failure.category == "model" {
			t.Fatalf("reference model failed: %v", want.failure)
		}

		if out.valueWrites != 0 || out.ends != 0 {
			t.Fatalf("wrote or finalized a value after failure: %+v", out)
		}

		var runErr *Error
		if !errors.As(err, &runErr) {
			t.Fatalf("got error %v, want *Error", err)
		}

		if runErr.Phase != "evaluate" ||
			runErr.Stage != want.failure.stage ||
			runErr.StageIndex != want.failure.stageIndex ||
			runErr.Record != want.failure.record ||
			runErr.Span == nil ||
			*runErr.Span != want.failure.span {
			t.Fatalf("unexpected error context: %+v", runErr)
		}

		var evalErr *eval.Error
		hasEvalError := errors.As(err, &evalErr)

		if want.failure.category == "evaluation" {
			if !hasEvalError || evalErr.Span != want.failure.span {
				t.Fatalf("missing evaluation error or span: %v", err)
			}
		} else if hasEvalError {
			t.Fatalf("unexpected evaluation error: %v", err)
		}
	})
}

func FuzzOrderingRun(f *testing.F) {
	f.Add([]byte{}, []byte{}, []byte{}, false)
	f.Add([]byte{0, 1, 2, 3}, []byte{}, []byte{9}, false)
	f.Add([]byte{0, 5}, []byte{9}, []byte{}, false)
	f.Add([]byte{0, 5}, []byte{}, []byte{9}, false)
	f.Add([]byte{4, 12, 4}, []byte{19}, []byte{18}, true)

	f.Fuzz(func(t *testing.T, rows, before, after []byte, descending bool) {
		if len(rows) > 32 {
			rows = rows[:32]
		}

		if len(before) > 4 {
			before = before[:4]
		}

		if len(after) > 4 {
			after = after[:4]
		}

		query := "orderBy(score)"
		if descending {
			query = "orderByDescending(score)"
		}

		if len(before) > 0 {
			query = fuzzQuery(before) + "." + query
		}

		if len(after) > 0 {
			query += "." + fuzzQuery(after)
		}

		plan := compilePlan(t, query)
		modelItems := fuzzExtremaItems(rows)
		runItems := fuzzExtremaItems(rows)
		want := runReference(plan, modelItems)

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		out := &recordingOutput{}
		err := Run(ctx, plan, sliceSource(runItems), out)

		checkReferenceRun(t, want, out, err)

		if !reflect.DeepEqual(runItems, modelItems) {
			t.Fatal("Run mutated its input records")
		}
	})
}

func FuzzRun(f *testing.F) {
	f.Add([]byte{}, []byte{})
	f.Add([]byte{0, 1, 3}, []byte{0, 10, 4})
	f.Add([]byte{0, 1, 3}, []byte{10, 0, 4})
	f.Add([]byte{0, 1, 3}, []byte{0, 4, 9})
	f.Add([]byte{0, 1, 3}, []byte{4, 0})
	f.Add([]byte{0, 1, 3}, []byte{10, 9, 4})
	f.Add([]byte{fuzzMissingName}, []byte{4, 8})
	f.Add([]byte{fuzzNullActive}, []byte{0})
	f.Add([]byte{fuzzNonBooleanActive}, []byte{0})
	f.Add([]byte{fuzzNullActive}, []byte{5})
	f.Add([]byte{fuzzMissingCity}, []byte{7})
	f.Add([]byte{0, 1, 3}, []byte{1})
	f.Add([]byte{0, 1, 3}, []byte{2})
	f.Add([]byte{0, 1, 3}, []byte{3})
	f.Add([]byte{0, 1, 3}, []byte{6})
	f.Add([]byte{0, 1, 3}, []byte{11})
	f.Add([]byte{0, 1, 3}, []byte{12})
	f.Add([]byte{0, 1, 3}, []byte{3, 3, 3})
	f.Add([]byte{0, 1, 3}, []byte{14, 9})          // skip(1).take(1)
	f.Add([]byte{0, 1, 3}, []byte{9, 14})          // take(1).skip(1)
	f.Add([]byte{0, fuzzMissingID}, []byte{14, 2}) // skip(1).where(id >= 2)
	f.Add([]byte{0, 1, 3}, []byte{18})
	f.Add([]byte{0, 1, 3}, []byte{19, 9})
	f.Add([]byte{0, 1, 3}, []byte{18, 19})

	f.Fuzz(func(t *testing.T, rows, stages []byte) {
		if len(rows) > 32 {
			rows = rows[:32]
		}

		if len(stages) > 8 {
			stages = stages[:8]
		}

		query := fuzzQuery(stages)
		plan := compilePlan(t, query)

		// Give the executor its own records so any changes it makes cannot
		// also change the expected results.
		modelItems := fuzzItems(rows)
		runItems := fuzzItems(rows)
		want := runReference(plan, modelItems)

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		out := &recordingOutput{}
		err := Run(ctx, plan, sliceSource(runItems), out)
		checkReferenceRun(t, want, out, err)

		if !reflect.DeepEqual(runItems, modelItems) {
			t.Fatal("Run mutated its input records")
		}
	})
}

func TestReferenceExtrema(t *testing.T) {
	tests := []struct {
		name         string
		query        string
		items        []core.Item
		minimum      bool
		returnRecord bool
		want         any
		wantStage    string
		wantRecord   int64
		missingKey   bool
		invalidKey   bool
	}{
		{
			name:    "empty",
			query:   "min(score)",
			minimum: true,
		},
		{
			name:    "mixed numeric tie keeps first value",
			query:   "min(score)",
			minimum: true,
			items: []core.Item{
				{"score": float64(2)},
				{"score": int64(2)},
			},
			want: float64(2),
		},
		{
			name:  "large mixed numbers",
			query: "max(score)",
			items: []core.Item{
				{"score": int64(9007199254740993)},
				{"score": float64(9007199254740992)},
			},
			want: int64(9007199254740993),
		},
		{
			name:         "maximum record",
			query:        "maxBy(score)",
			returnRecord: true,
			items: []core.Item{
				{
					"name":  "A",
					"score": int64(1),
				},
				{
					"name":  "B",
					"score": int64(2),
				},
			},
			want: core.Item{
				"name":  "B",
				"score": int64(2),
			},
		},
		{
			name:    "invalid first key",
			query:   "min(score)",
			minimum: true,
			items: []core.Item{
				{"score": nil},
			},
			invalidKey: true,
			wantRecord: 1,
		},
		{
			name:  "mixed key families",
			query: "max(score)",
			items: []core.Item{
				{"score": int64(1)},
				{"score": "two"},
			},
			invalidKey: true,
			wantRecord: 2,
		},
		{
			name:    "key error before later projection error",
			query:   "select(name).min(score)",
			minimum: true,
			items: []core.Item{
				{"name": "A"},
				{"score": int64(2)},
			},
			missingKey: true,
			wantRecord: 1,
		},
		{
			name:    "transformation error before key",
			query:   "where(active).min(score)",
			minimum: true,
			items: []core.Item{
				{"score": int64(1)},
			},
			wantStage:  "where",
			wantRecord: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := compilePlan(t, tt.query)
			got := runReferenceExtrema(
				plan.Steps(),
				tt.items,
				tt.minimum,
				tt.returnRecord)

			if tt.wantStage != "" {
				if got.failure == nil ||
					got.failure.stage != tt.wantStage ||
					got.failure.record != tt.wantRecord {
					t.Fatalf("unexpected reference failure: %+v", got.failure)
				}
				return
			}

			if got.failure != nil {
				t.Fatalf("unexpected reference failure: %v", got.failure)
			}

			if got.missingKey != tt.missingKey ||
				got.invalidKey != tt.invalidKey ||
				got.record != tt.wantRecord {
				t.Fatalf("unexpected reference result: %+v", got)
			}

			if !reflect.DeepEqual(got.value, tt.want) {
				t.Fatalf("got value %#v, want %#v", got.value, tt.want)
			}
		})
	}
}

func TestReferencePipeline(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		items          []core.Item
		wantItems      []core.Item
		wantCategory   string
		wantStage      string
		wantStageIndex int
		wantRecord     int64
	}{
		{
			name:  "filter then limit demands missing projection",
			query: "where(active).take(2).select(name)",
			items: referenceRows(true),
			wantItems: []core.Item{
				{"name": "Bob"},
			},
			wantCategory:   "evaluation",
			wantStage:      "select",
			wantStageIndex: 3,
			wantRecord:     2,
		},
		{
			name:  "limit before filter avoids third record",
			query: "take(2).where(active).select(name)",
			items: referenceRows(true),
			wantItems: []core.Item{
				{"name": "Bob"},
			},
		},
		{
			name:  "downstream limit abandons later projection error",
			query: "where(active).select(name).take(1)",
			items: referenceRows(true),
			wantItems: []core.Item{
				{"name": "Bob"},
			},
		},
		{
			name:           "projection removes a later predicate field",
			query:          "select(name).where(active)",
			items:          referenceRows(false),
			wantCategory:   "evaluation",
			wantStage:      "where",
			wantStageIndex: 2,
			wantRecord:     1,
		},
		{
			name:  "consecutive limits preserve order",
			query: "take(2).take(1).select(name)",
			items: referenceRows(false),
			wantItems: []core.Item{
				{"name": "Alice"},
			},
		},
		{
			name:  "zero limit does not evaluate projection",
			query: "select(name).take(0)",
			items: []core.Item{
				{"active": true},
			},
			wantItems: []core.Item{},
		},
		{
			name:  "null predicate is not boolean",
			query: "where(active)",
			items: []core.Item{
				{
					"active": nil,
					"name":   "Alice",
				},
			},
			wantCategory:   "predicate_type",
			wantStage:      "where",
			wantStageIndex: 1,
			wantRecord:     1,
		},
		{
			name:  "ascending is stable",
			query: "orderBy(score)",
			items: []core.Item{
				{"name": "C", "score": int64(5)},
				{"name": "A", "score": int64(2)},
				{"name": "B", "score": float64(2)},
			},
			wantItems: []core.Item{
				{"name": "A", "score": int64(2)},
				{"name": "B", "score": float64(2)},
				{"name": "C", "score": int64(5)},
			},
		},
		{
			name:  "descending is stable",
			query: "orderByDescending(score)",
			items: []core.Item{
				{"name": "A", "score": int64(2)},
				{"name": "B", "score": float64(2)},
				{"name": "C", "score": int64(5)},
			},
			wantItems: []core.Item{
				{"name": "C", "score": int64(5)},
				{"name": "A", "score": int64(2)},
				{"name": "B", "score": float64(2)},
			},
		},
		{
			name:  "sort demands later invalid key",
			query: "orderBy(score).take(1)",
			items: []core.Item{
				{"score": int64(1)},
				{"score": nil},
			},
			wantCategory:   "invalid_order_key",
			wantStage:      "orderBy",
			wantStageIndex: 1,
			wantRecord:     2,
		},
		{
			name:  "limit before sort avoids later invalid key",
			query: "take(1).orderBy(score)",
			items: []core.Item{
				{"score": int64(1)},
				{"score": nil},
			},
			wantItems: []core.Item{{"score": int64(1)}},
		},
		{
			name:      "zero limit does not demand sort",
			query:     "orderBy(score).take(0)",
			items:     []core.Item{{"score": nil}},
			wantItems: []core.Item{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := compilePlan(t, tt.query)
			want := runReference(plan, tt.items)

			if !equalReferenceItems(want.items, tt.wantItems) {
				t.Fatalf("reference model produced %#v, want %#v", want.items, tt.wantItems)
			}

			if tt.wantCategory == "" {
				if want.failure != nil {
					t.Fatalf("reference model failed unexpectedly: %v", want.failure)
				}
			} else {
				if want.failure == nil {
					t.Fatal("reference model succeeded, want failure")
				}

				if want.failure.category != tt.wantCategory ||
					want.failure.stage != tt.wantStage ||
					want.failure.stageIndex != tt.wantStageIndex ||
					want.failure.record != tt.wantRecord {
					t.Fatalf("unexpected reference failure: %+v", want.failure)
				}
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			out := &recordingOutput{}
			err := Run(ctx, plan, sliceSource(tt.items), out)

			checkReferenceRun(t, want, out, err)
		})
	}
}

func checkReferenceRun(
	t testing.TB,
	want referenceResult,
	out *recordingOutput,
	err error) {
	t.Helper()

	if !equalReferenceItems(out.items, want.items) {
		t.Fatalf("executor produced %#v, want %#v", out.items, want.items)
	}

	if out.kind != core.Records || out.begins != 1 {
		t.Fatalf("unexpected output startup: %+v", out)
	}

	if want.failure == nil {
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}

		if out.ends != 1 {
			t.Fatalf("End called %d times, want once", out.ends)
		}
		return
	}

	if out.ends != 0 {
		t.Fatalf("End called %d times after failure, want zero", out.ends)
	}

	var runErr *Error
	if !errors.As(err, &runErr) {
		t.Fatalf("Run returned %v, want *Error", err)
	}
	if runErr.Phase != "evaluate" ||
		runErr.Stage != want.failure.stage ||
		runErr.StageIndex != want.failure.stageIndex ||
		runErr.Record != want.failure.record ||
		runErr.Span == nil ||
		*runErr.Span != want.failure.span {
		t.Fatalf("unexpected executor error context: %+v", runErr)
	}

	var evalErr *eval.Error
	hasEvalError := errors.As(err, &evalErr)
	if want.failure.category == "evaluation" {
		if !hasEvalError || evalErr.Span != want.failure.span {
			t.Fatalf("missing evaluation error or span: %v", err)
		}
	} else if hasEvalError {
		t.Fatalf("got evaluation error for category %q: %v", want.failure.category, err)
	}
}

func equalReferenceItems(left, right []core.Item) bool {
	if len(left) != len(right) {
		return false
	}

	for i := range left {
		if !reflect.DeepEqual(left[i], right[i]) {
			return false
		}
	}
	return true
}

func fuzzExtremaItems(rows []byte) []core.Item {
	items := fuzzItems(rows)

	for i, bits := range rows {
		switch bits % 8 {
		case 0:
			items[i]["score"] = int64(bits >> 3)

		case 1:
			items[i]["score"] = float64(bits >> 3)

		case 2:
			items[i]["score"] = int64(9007199254740993)

		case 3:
			items[i]["score"] = float64(9007199254740992)

		case 4:
			items[i]["score"] = fmt.Sprintf("key-%d", bits>>3)

		case 5:
			items[i]["score"] = nil

		case 6:
			items[i]["score"] = true

		case 7:
			// Leave score missing.
		}
	}
	return items
}

func fuzzItems(rows []byte) []core.Item {
	items := make([]core.Item, len(rows))
	for i, bits := range rows {
		var active any
		switch {
		case bits&fuzzNonBooleanActive != 0:
			active = fmt.Sprintf("active-%d", i)

		case bits&fuzzNullActive != 0:
			active = nil

		default:
			active = bits&fuzzActive != 0
		}

		address := map[string]any{
			"city": fmt.Sprintf("city-%d", i),
		}

		if bits&fuzzMissingCity != 0 {
			delete(address, "city")
		}

		item := core.Item{
			"active":  active,
			"name":    fmt.Sprintf("name-%d", i),
			"id":      int64(i + 1),
			"address": address,
		}

		if bits&fuzzMissingActive != 0 {
			delete(item, "active")
		}

		if bits&fuzzMissingName != 0 {
			delete(item, "name")
		}

		if bits&fuzzMissingID != 0 {
			delete(item, "id")
		}

		items[i] = item
	}
	return items
}

func fuzzQuery(stages []byte) string {
	if len(stages) == 0 {
		return "where(true)"
	}

	parts := make([]string, len(stages))
	for i, stage := range stages {
		parts[i] = fuzzStages[int(stage)%len(fuzzStages)]
	}
	return strings.Join(parts, ".")
}

func makeReferenceFailure(
	cause error,
	category string,
	step core.Step,
	stageIndex int,
	record int64) *referenceFailure {
	span := step.Span

	evalErr, ok := errors.AsType[*eval.Error](cause)
	if ok {
		span = evalErr.Span
	}

	return &referenceFailure{
		cause:      cause,
		category:   category,
		stage:      referenceStageName(step.Kind),
		stageIndex: stageIndex,
		record:     record,
		span:       span,
	}
}

// makeReferenceOrderedKey uses exact fractions for numeric keys so the
// reference comparison never rounds a large integer to a float.
func makeReferenceOrderedKey(value any) (referenceOrderedKey, bool) {
	switch v := value.(type) {
	case int64:
		return referenceOrderedKey{number: new(big.Rat).SetInt64(v)}, true

	case float64:
		number := new(big.Rat).SetFloat64(v)
		if number == nil {
			return referenceOrderedKey{}, false
		}
		return referenceOrderedKey{number: number}, true

	case string:
		if !utf8.ValidString(v) {
			return referenceOrderedKey{}, false
		}
		return referenceOrderedKey{text: v}, true

	default:
		return referenceOrderedKey{}, false
	}
}

func newReferenceRunner(steps []core.Step, items []core.Item) referenceRunner {
	runner := referenceRunner{
		items:      items,
		ordered:    make([][]referenceOrderItem, len(steps)),
		orderIndex: make([]int, len(steps)),
		orderReady: make([]bool, len(steps)),
		ordinals:   make([]int64, len(steps)),
		remaining:  make([]int64, len(steps)),
		steps:      steps,
	}

	for i, step := range steps {
		if step.Kind == core.Limit || step.Kind == core.Offset {
			runner.remaining[i] = step.Limit
		}
	}

	return runner
}

func referenceRows(missingCharlieName bool) []core.Item {
	items := []core.Item{
		{
			"active": false,
			"name":   "Alice",
			"id":     int64(1),
		},
		{
			"active": true,
			"name":   "Bob",
			"id":     int64(2),
		},
		{
			"active": true,
			"name":   "Charlie",
			"id":     int64(3),
		},
	}

	if missingCharlieName {
		delete(items[2], "name")
	}
	return items
}

func referenceStageName(kind core.StepKind) string {
	switch kind {
	case core.Filter:
		return "where"

	case core.Offset:
		return "skip"

	case core.Project:
		return "select"

	case core.Limit:
		return "take"

	case core.SortAscending:
		return "orderBy"

	case core.SortDescending:
		return "orderByDescending"

	default:
		return "unknown"
	}
}

func runReference(plan *core.Plan, items []core.Item) referenceResult {
	steps := plan.Steps()
	runner := newReferenceRunner(steps, items)

	var result referenceResult
	for {
		item, ok, err := runner.next(len(steps) - 1)
		if err != nil {
			var failure *referenceFailure
			if !errors.As(err, &failure) {
				result.failure = &referenceFailure{
					cause:    err,
					category: "model",
				}
				return result
			}

			result.failure = failure
			return result
		}

		if !ok {
			return result
		}
		result.items = append(result.items, item)
	}
}

func runReferenceExtrema(
	steps []core.Step,
	items []core.Item,
	minimum bool,
	returnRecord bool) referenceExtremaResult {
	runner := newReferenceRunner(steps, items)

	var result referenceExtremaResult
	var bestKey referenceOrderedKey
	var bestValue any
	var bestItem core.Item
	var found bool
	var record int64

	for {
		item, ok, err := runner.next(len(steps) - 1)
		if err != nil {
			var failure *referenceFailure
			if !errors.As(err, &failure) {
				failure = &referenceFailure{cause: err, category: "model"}
			}
			result.failure = failure
			return result
		}

		if !ok {
			if found {
				result.value = bestValue
				if returnRecord {
					result.value = bestItem
				}
			}
			return result
		}

		record++
		value, exists := item["score"]
		if !exists {
			result.record = record
			result.missingKey = true
			return result
		}

		key, valid := makeReferenceOrderedKey(value)
		if !valid {
			result.record = record
			result.invalidKey = true
			return result
		}

		if !found {
			bestKey = key
			bestValue = value
			bestItem = item
			found = true
			continue
		}

		if (key.number == nil) != (bestKey.number == nil) {
			result.record = record
			result.invalidKey = true
			return result
		}

		var order int
		if key.number != nil {
			order = key.number.Cmp(bestKey.number)
		} else {
			order = strings.Compare(key.text, bestKey.text)
		}

		if (minimum && order < 0) || (!minimum && order > 0) {
			bestKey = key
			bestValue = value
			bestItem = item
		}
	}
}
