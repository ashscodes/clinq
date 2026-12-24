package clinq_test

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/ashscodes/clinq"
)

var normalizedItemSink clinq.Item

// normalizingSource converts each item before emitting it.
type normalizingSource struct {
	items   []clinq.Item
	emitted int
}

func (s *normalizingSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	for _, item := range s.items {
		err := ctx.Err()
		if err != nil {
			return err
		}

		normalized, err := clinq.NormalizeItem(item)
		if err != nil {
			return err
		}

		s.emitted++
		err = emit(normalized)
		if err != nil {
			return err
		}
	}
	return nil
}

func BenchmarkNormalizeItem(b *testing.B) {
	tests := []struct {
		name          string
		changedLeaves int
	}{
		{"Canonical", 0},
		{"OneChangedLeaf", 1},
		{"ManyChangedLeaves", 128},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			item := normalizationFixture(tt.changedLeaves)

			checked, err := clinq.NormalizeItem(item)
			if err != nil {
				b.Fatal(err)
			}

			first := checked["group00"].(map[string]any)["values"].([]any)[0]
			last := checked["group15"].(map[string]any)["values"].([]any)[7]
			if first != int64(0) || last != int64(127) {
				b.Fatalf("unexpected normalized values: first=%#v, last=%#v", first, last)
			}

			b.ReportAllocs()
			for b.Loop() {
				result, err := clinq.NormalizeItem(item)
				if err != nil {
					b.Fatal(err)
				}
				normalizedItemSink = result
			}
		})
	}
}

func TestNormalizeItemWithCustomSource(t *testing.T) {
	q, err := clinq.Compile("where(age >= 18).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	input := clinq.Item{"age": 32, "score": int32(95)}
	src := &normalizingSource{items: []clinq.Item{input}}
	out := &recordingOutput{}

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := []clinq.Item{{"score": int64(95)}}
	if !reflect.DeepEqual(out.items, want) {
		t.Fatalf("got %#v, want %#v", out.items, want)
	}

	if !out.ended || src.emitted != 1 {
		t.Fatalf("ended=%v, emitted=%d", out.ended, src.emitted)
	}

	if input["age"] != int(32) || input["score"] != int32(95) {
		t.Fatalf("input was modified: %#v", input)
	}
}

func TestNormalizeItemFailureBeforeEmit(t *testing.T) {
	q, err := clinq.Compile("where(age >= 18).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	src := &normalizingSource{
		items: []clinq.Item{
			{"age": 32, "score": uint64(math.MaxUint64)},
		},
	}

	out := &recordingOutput{}

	err = q.Run(context.Background(), src, out)
	if err == nil || !strings.Contains(err.Error(), "score") {
		t.Fatalf("got %v, want score error", err)
	}

	if src.emitted != 0 || len(out.items) != 0 || out.ended {
		t.Fatalf("emitted=%d, items=%#v, ended=%v", src.emitted, out.items, out.ended)
	}
}

func TestNormalizeItemNestedItem(t *testing.T) {
	input := clinq.Item{
		"address": clinq.Item{
			"city": "Manchester",
		},
		"profile": clinq.Item{
			"age": int32(32),
		},
	}

	got, err := clinq.NormalizeItem(input)
	if err != nil {
		t.Fatal(err)
	}

	want := clinq.Item{
		"address": map[string]any{
			"city": "Manchester",
		},
		"profile": map[string]any{
			"age": int64(32),
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	// Normalising a nested record must leave the original types intact.
	profile, ok := input["profile"].(clinq.Item)
	if !ok || profile["age"] != int32(32) {
		t.Fatalf("original record changed: %#v", input)
	}
}

func TestNormalizeItemNestedItemCycle(t *testing.T) {
	input := clinq.Item{}
	input["self"] = input

	got, err := clinq.NormalizeItem(input)
	if err == nil {
		t.Fatal("expected a circular reference error")
	}

	if got != nil || !strings.Contains(err.Error(), "self") {
		t.Fatalf("got %#v, error %v", got, err)
	}
}

func TestNormalizeItemNestedItemInArray(t *testing.T) {
	input := clinq.Item{
		"users": []any{
			clinq.Item{"age": 32},
			clinq.Item{"age": 21},
		},
	}

	got, err := clinq.NormalizeItem(input)
	if err != nil {
		t.Fatal(err)
	}

	want := clinq.Item{
		"users": []any{
			map[string]any{"age": int64(32)},
			map[string]any{"age": int64(21)},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestNormalizeItemUnsupportedNumericTypes(t *testing.T) {
	type Age int
	type Price float64

	tests := []struct {
		name  string
		value any
	}{
		{"defined integer", Age(32)},
		{"defined float", Price(19.99)},
		{"uintptr", uintptr(42)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := clinq.NormalizeItem(clinq.Item{
				"value": tt.value,
			})

			if err == nil {
				t.Fatal("expected unsupported numeric type error")
			}

			if got != nil || !strings.Contains(err.Error(), "value") {
				t.Fatalf("got %#v, error %v", got, err)
			}
		})
	}
}

// normalizationFixture creates records with the same shape but differing
// numbers of integer leaves that require conversion.
func normalizationFixture(changedLeaves int) clinq.Item {
	item := make(clinq.Item, 16)

	for group := range 16 {
		values := make([]any, 8)

		for i := range values {
			value := group*len(values) + i
			if value < changedLeaves {
				values[i] = value
			} else {
				values[i] = int64(value)
			}
		}

		item[fmt.Sprintf("group%02d", group)] = map[string]any{
			"values": values,
		}
	}
	return item
}
