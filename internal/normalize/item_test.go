package normalize

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/core"
)

func FuzzNormalizeItem(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6})
	f.Add([]byte{1, 255, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 128 {
			t.Skip()
		}

		values := make([]any, 0, len(data)+1)
		want := make([]any, 0, len(data))

		for _, b := range data {
			switch b % 7 {
			case 0:
				values = append(values, int8(b))
				want = append(want, int64(int8(b)))

			case 1:
				values = append(values, uint16(b))
				want = append(want, int64(b))

			case 2:
				number := float32(b) / 4
				values = append(values, number)
				want = append(want, float64(number))

			case 3:
				values = append(values, json.Number(strconv.Itoa(int(b))))
				want = append(want, int64(b))

			case 4:
				values = append(values, true)
				want = append(want, true)

			case 5:
				values = append(values, nil)
				want = append(want, nil)

			case 6:
				text := strconv.Itoa(int(b))
				values = append(values, text)
				want = append(want, text)
			}
		}

		// An odd first byte adds an invalid value at the end so we also
		// check what happens when earlier values have already been processed.
		overflow := len(data) > 0 && data[0]&1 != 0
		if overflow {
			values = append(values, uint64(math.MaxInt64)+1)
		}

		original := make([]any, len(values))
		copy(original, values)

		stable := map[string]any{"ok": true}
		input := core.Item{"values": values, "stable": stable}

		got, err := Item(input)

		if !reflect.DeepEqual(values, original) {
			t.Fatal("input values were modified")
		}

		if overflow {
			wantPath := fmt.Sprintf("values[%d]", len(values)-1)
			if err == nil || !strings.Contains(err.Error(), wantPath) {
				t.Fatalf("got %v, want error at %s", err, wantPath)
			}

			if got != nil {
				t.Fatalf("got %#v, want nil", got)
			}
			return
		}

		if err != nil {
			t.Fatal(err)
		}

		expected := core.Item{"values": want, "stable": stable}
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("got %#v, want %#v", got, expected)
		}

		again, err := Item(got)
		if err != nil {
			t.Fatal(err)
		}

		if reflect.ValueOf(again).Pointer() != reflect.ValueOf(got).Pointer() {
			t.Fatal("already-normalized record was copied")
		}
	})
}

func TestItemCopyOnWrite(t *testing.T) {
	shared := map[string]any{"city": "Paris"}
	input := core.Item{
		"age":     32,
		"address": shared,
	}

	got, err := Item(input)
	if err != nil {
		t.Fatal(err)
	}

	if got["age"] != int64(32) || input["age"] != int(32) {
		t.Fatalf("got %#v; input %#v", got, input)
	}

	// Converting age requires a new record, but the address can be reused.
	// Comparing pointers catches an unnecessary copy with identical contents.
	gotAddress := got["address"].(map[string]any)
	if reflect.ValueOf(gotAddress).Pointer() != reflect.ValueOf(shared).Pointer() {
		t.Fatal("unchanged branch was copied")
	}

	canonical := core.Item{"age": int64(32)}
	again, err := Item(canonical)
	if err != nil {
		t.Fatal(err)
	}

	if reflect.ValueOf(again).Pointer() != reflect.ValueOf(canonical).Pointer() {
		t.Fatal("unchanged record was copied")
	}
}

func TestItemCyclesAcrossInlineDepth(t *testing.T) {
	// Link the last node back to an earlier one. Node 0 is tracked in
	// the fixed array and node 10 in the map used for deeper records.
	for _, target := range []int{0, 10} {
		nodes := make([]map[string]any, 13)

		for i := range nodes {
			nodes[i] = make(map[string]any)
		}

		for i := 0; i < len(nodes)-1; i++ {
			nodes[i]["next"] = nodes[i+1]
		}

		nodes[len(nodes)-1]["next"] = nodes[target]

		_, err := Item(core.Item{"root": nodes[0]})
		if err == nil || !strings.Contains(err.Error(), "container cycle detected") {
			t.Fatalf("target %d: got %v, want cycle error", target, err)
		}
	}
}

func TestItemCyclesAndSharedBranches(t *testing.T) {
	cycle := map[string]any{}
	cycle["self"] = cycle

	_, err := Item(core.Item{"node": cycle})
	if err == nil || !strings.Contains(err.Error(), "node.self") {
		t.Fatalf("got %v, want cycle error at node.self", err)
	}

	// Two fields can share a map safely. Following either field takes
	// us to the map without leading back to the record.
	shared := map[string]any{"age": int64(32)}
	_, err = Item(core.Item{"a": shared, "b": shared})
	if err != nil {
		t.Fatalf("shared acyclic branch: %v", err)
	}

	// Both slices start at the same element, but the shorter slice
	// contains only "ok". It cannot lead back to itself.
	outer := make([]any, 2)
	outer[0] = "ok"
	outer[1] = outer[:1]

	_, err = Item(core.Item{"views": outer})
	if err != nil {
		t.Fatalf("overlapping acyclic views: %v", err)
	}
}

func TestItemDepthLimit(t *testing.T) {
	// The record itself counts as one level, leaving room for
	// maxDepth - 1 nested arrays.
	tests := []struct {
		name    string
		arrays  int
		wantErr bool
	}{
		{
			name:    "maximum depth",
			arrays:  maxDepth - 1,
			wantErr: false,
		},
		{
			name:    "too deep",
			arrays:  maxDepth,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nested any = nil
			for i := 0; i < tt.arrays; i++ {
				nested = []any{nested}
			}

			got, err := Item(core.Item{"nested": nested})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "maximum nesting depth") {
					t.Fatalf("got %v, want depth error", err)
				}

				if got != nil {
					t.Fatal("expected nil record on error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestItemDeepPathAfterSiblingGrowth(t *testing.T) {
	// The first branch forces the path buffer to grow. The error in
	// the second branch must still point to branches[1], without any
	// of the extra indexes from the first branch.
	var deep any = int64(1)

	for range 40 {
		deep = []any{deep}
	}

	var nested any = map[string]any{
		"branches": []any{deep, math.Inf(1)},
	}

	for range 9 {
		nested = []any{nested}
	}

	_, err := Item(core.Item{"root": nested})
	wantPath := "root" + strings.Repeat("[0]", 9) + ".branches[1]"

	if err == nil || !strings.Contains(err.Error(), wantPath) {
		t.Fatalf("got %v, want path %q", err, wantPath)
	}
}

func TestItemFailureDoesNotMutateInput(t *testing.T) {
	// A slice guarantees that the first age is converted before the
	// second one fails. The original age must still be an int.
	users := []any{
		map[string]any{"age": 32},
		map[string]any{"age": uint64(math.MaxUint64)},
	}

	input := core.Item{"users": users}

	got, err := Item(input)
	if err == nil || !strings.Contains(err.Error(), "users[1].age") {
		t.Fatalf("got %v, want users[1].age error", err)
	}

	if got != nil {
		t.Fatalf("got %#v, want nil", got)
	}

	if users[0].(map[string]any)["age"] != int(32) {
		t.Fatal("input was modified before failure")
	}
}

func TestItemRejectsInvalidContainersAndPaths(t *testing.T) {
	var nilMap map[string]any
	var nilSlice []any

	cycle := make([]any, 1)
	cycle[0] = map[string]any{"back": cycle}

	tests := []struct {
		name  string
		input core.Item
		path  string
	}{
		{
			name:  "nil record",
			input: nil,
			path:  "record",
		},
		{
			name:  "nil map",
			input: core.Item{"value": nilMap},
			path:  "value",
		},
		{
			name:  "nil slice",
			input: core.Item{"value": nilSlice},
			path:  "value",
		},
		{
			name:  "indirect cycle",
			input: core.Item{"node": cycle},
			path:  "node[0].back",
		},
		{
			name:  "quoted field",
			input: core.Item{"bad.key": math.Inf(1)},
			path:  `["bad.key"]`,
		},
		{
			name:  "invalid field",
			input: core.Item{string([]byte{0xff}): true},
			path:  `["\xff"]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Item(tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.path) {
				t.Fatalf("got error %v, want path %q", err, tt.path)
			}

			if got != nil {
				t.Fatalf("got %#v, want nil", got)
			}
		})
	}
}

func TestItemRepeatedNormalization(t *testing.T) {
	shared := map[string]any{"age": 32}
	input := core.Item{
		"first":  shared,
		"second": shared,
		"empty":  []any{},
		"null":   nil,
	}

	got, err := Item(input)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"first", "second"} {
		branch := got[key].(map[string]any)
		if branch["age"] != int64(32) {
			t.Fatalf("%s: got %#v", key, branch["age"])
		}
	}

	if shared["age"] != int(32) {
		t.Fatal("shared input was modified")
	}

	// Both ages are now int64 values, so a second pass should return
	// the same record without copying it.
	again, err := Item(got)
	if err != nil {
		t.Fatal(err)
	}

	if reflect.ValueOf(again).Pointer() != reflect.ValueOf(got).Pointer() {
		t.Fatal("already-normalized record was copied")
	}
}

func TestItemDeepBranches(t *testing.T) {
	// The outer record occupies depth zero. Wrap the supplied value
	// so it sits at the first depth tracked by the map.
	wrap := func(value any) core.Item {
		for i := 1; i < inlineDepth; i++ {
			value = []any{value}
		}
		return core.Item{"root": value}
	}

	shared := []any{int64(1)}
	input := wrap([]any{shared, shared})
	if _, err := Item(input); err != nil {
		t.Fatalf("shared deep branch: %v", err)
	}

	for _, deep := range []bool{false, true} {
		branch := []any{shared, nil}
		input := wrap(branch)
		if deep {
			branch[1] = branch
		} else {
			branch[1] = map[string]any(input)
		}

		got, err := Item(input)
		want := "root" + strings.Repeat("[0]", inlineDepth-1) + "[1]: container cycle detected"
		if got != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("deep=%t: got %v, want %s and nil record", deep, err, want)
		}
	}
}
