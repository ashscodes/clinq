package clinq_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/ashscodes/clinq"

	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

type joinedEOFReader struct {
	data   []byte
	err    error
	offset int
	done   bool
}

func (r *joinedEOFReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.done {
		return 0, io.EOF
	}

	n := copy(data, r.data[r.offset:])
	r.offset += n
	if r.offset == len(r.data) {
		r.done = true
		return n, errors.Join(io.EOF, r.err)
	}
	return n, nil
}

type recordingOutput struct {
	ended bool
	items []clinq.Item
	kind  clinq.ResultKind
}

func (o *recordingOutput) Begin(ctx context.Context, kind clinq.ResultKind) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	o.kind = kind
	o.items = nil
	o.ended = false
	return nil
}

func (o *recordingOutput) End(context.Context) error {
	o.ended = true
	return nil
}

func (o *recordingOutput) WriteItem(ctx context.Context, item clinq.Item) error {
	err := ctx.Err()
	if err != nil {
		return err
	}
	o.items = append(o.items, item)
	return nil
}

func (o *recordingOutput) WriteValue(context.Context, any) error {
	return errors.New("unexpected value result")
}

type sliceSource struct {
	items []clinq.Item
}

func (s sliceSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	for _, item := range s.items {
		err := ctx.Err()
		if err != nil {
			return err
		}

		err = emit(item)
		if err != nil {
			return err
		}
	}
	return nil
}

type valueRecordingOutput struct {
	recordingOutput
	value  any
	writes int
}

func (o *valueRecordingOutput) WriteValue(ctx context.Context, value any) error {
	err := ctx.Err()
	if err != nil {
		return err
	}

	o.value = value
	o.writes++
	return nil
}

func TestCompileErrorPhases(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantPrefix string
	}{
		{
			name:       "lex error",
			query:      "where(@)",
			wantPrefix: "lex: ",
		},
		{
			name:       "parse error",
			query:      "where(age > )",
			wantPrefix: "parse: ",
		},
		{
			name:       "compile error",
			query:      "take(-1)",
			wantPrefix: "compile: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query, err := clinq.Compile(tt.query)
			if err == nil {
				t.Fatal("expected compilation error")
			}

			if query != nil {
				t.Fatal("expected nil query on compilation error")
			}

			if !strings.HasPrefix(err.Error(), tt.wantPrefix) {
				t.Fatalf("got error %q, want prefix %q", err, tt.wantPrefix)
			}
		})
	}
}

func TestCountQueryCanRunInParallel(t *testing.T) {
	query, err := clinq.Compile("where(active).count()")
	if err != nil {
		t.Fatal(err)
	}

	if query.ResultKind() != clinq.Value {
		t.Fatalf("got result kind %v, want Value", query.ResultKind())
	}

	tests := []struct {
		name  string
		items []clinq.Item
		want  int64
	}{
		{
			name: "two matches",
			items: []clinq.Item{
				{"active": true},
				{"active": false},
				{"active": true},
			},
			want: 2,
		},
		{
			name: "no matches",
			items: []clinq.Item{
				{"active": false},
			},
			want: 0,
		},
		{
			name: "empty source",
			want: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			source := sliceSource{items: tt.items}
			out := &valueRecordingOutput{}

			err := query.Run(t.Context(), source, out)
			if err != nil {
				t.Fatal(err)
			}

			if out.kind != clinq.Value || out.value != tt.want ||
				out.writes != 1 || !out.ended || len(out.items) != 0 {
				t.Fatalf("unexpected output: %+v", out)
			}
		})
	}
}

func TestOrderingQueriesCanRunInParallel(t *testing.T) {
	records := []clinq.Item{
		{
			"name":  "C",
			"score": int64(5),
		},
		{
			"name":  "A",
			"score": int64(2),
		},
		{
			"name":  "B",
			"score": int64(2),
		},
	}

	other := []clinq.Item{
		{
			"name":  "X",
			"score": int64(9),
		},
		{
			"name":  "Y",
			"score": int64(3),
		},
	}

	queries := []struct {
		text       string
		wantFirst  []clinq.Item
		wantSecond []clinq.Item
	}{
		{
			text:       "orderBy(score)",
			wantFirst:  []clinq.Item{records[1], records[2], records[0]},
			wantSecond: []clinq.Item{other[1], other[0]},
		},
		{
			text:       "orderByDescending(score)",
			wantFirst:  []clinq.Item{records[0], records[1], records[2]},
			wantSecond: []clinq.Item{other[0], other[1]},
		},
	}

	for _, tt := range queries {
		t.Run(tt.text, func(t *testing.T) {
			query, err := clinq.Compile(tt.text)
			if err != nil {
				t.Fatal(err)
			}

			runs := []struct {
				name  string
				items []clinq.Item
				want  []clinq.Item
			}{
				{
					name:  "first source",
					items: records,
					want:  tt.wantFirst,
				},
				{
					name:  "second source",
					items: other,
					want:  tt.wantSecond,
				},
				{
					name: "empty source",
				},
			}

			for _, run := range runs {
				t.Run(run.name, func(t *testing.T) {
					t.Parallel()

					out := runAndCollect(t, query, run.items)
					if !reflect.DeepEqual(out.items, run.want) {
						t.Fatalf("got %#v, want %#v", out.items, run.want)
					}
				})
			}
		})
	}
}

func TestQueryCanBeReused(t *testing.T) {
	query, err := clinq.Compile("where(active).select(name).take(1)")
	if err != nil {
		t.Fatal(err)
	}

	got := query.ResultKind()
	if got != clinq.Records {
		t.Fatalf("got result kind %v, want %v", got, clinq.Records)
	}

	first := runAndCollect(t, query, []clinq.Item{
		{
			"active": true,
			"name":   "Alice",
		},
		{
			"active": true,
			"name":   "Bob",
		},
	})

	wantFirst := []clinq.Item{
		{"name": "Alice"},
	}

	if !reflect.DeepEqual(first.items, wantFirst) {
		t.Fatalf("first run got %#v, want %#v", first.items, wantFirst)
	}

	second := runAndCollect(t, query, []clinq.Item{
		{
			"active": false,
			"name":   "Ignored",
		},
		{
			"active": true,
			"name":   "Carol",
		},
		{
			"active": true,
			"name":   "Dana",
		},
	})

	wantSecond := []clinq.Item{
		{"name": "Carol"},
	}

	if !reflect.DeepEqual(second.items, wantSecond) {
		t.Fatalf("second run got %#v, want %#v", second.items, wantSecond)
	}
}

func TestQueryCanRunInParallel(t *testing.T) {
	query, err := clinq.Compile("where(active).select(name).take(1)")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		input []clinq.Item
		want  []clinq.Item
	}{
		{
			name: "first endpoint",
			input: []clinq.Item{
				{
					"active": true,
					"name":   "Alice",
				},
				{
					"active": true,
					"name":   "Bob",
				},
			},
			want: []clinq.Item{
				{"name": "Alice"},
			},
		},
		{
			name: "second endpoint",
			input: []clinq.Item{
				{
					"active": false,
					"name":   "Ignored",
				},
				{
					"active": true,
					"name":   "Carol",
				},
				{
					"active": true,
					"name":   "Dana",
				},
			},
			want: []clinq.Item{
				{"name": "Carol"},
			},
		},
	}

	for _, tt := range tests {
		test := tt
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := runAndCollect(t, query, test.input)
			if !reflect.DeepEqual(got.items, test.want) {
				t.Fatalf("got %#v, want %#v", got.items, test.want)
			}
		})
	}
}

func TestQueryPreservesJoinedEOFReaderErrorAndSkipsEnd(t *testing.T) {
	readerErr := errors.New("underlying reader failure")
	query, err := clinq.Compile("where(true)")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		data []byte
		want []clinq.Item
	}{
		{
			name: "JSONL",
			data: []byte("{\"id\":1}\n"),
			want: []clinq.Item{{"id": int64(1)}},
		},
	}

	for _, size := range []int{20, 4000, 5000, 8000, 9000, 12000, 20000, 50000} {
		value := strings.Repeat("x", size)
		tests = append(tests, struct {
			name string
			data []byte
			want []clinq.Item
		}{
			name: fmt.Sprintf("JSON array string length %d", size),
			data: []byte(`[{"id":"` + value + `"}]`),
			want: []clinq.Item{{"id": value}},
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &joinedEOFReader{
				data: tt.data,
				err:  readerErr,
			}

			source := jsonadapter.NewSource(reader, jsonadapter.Auto)
			out := &recordingOutput{}

			err := query.Run(context.Background(), source, out)
			if !errors.Is(err, readerErr) {
				t.Fatalf("got error %v, want the reader failure preserved", err)
			}

			if out.ended {
				t.Fatal("End called after source returned a joined EOF error")
			}

			if !reflect.DeepEqual(out.items, tt.want) {
				t.Fatalf("got emitted items %#v, want %#v", out.items, tt.want)
			}
		})
	}
}

func TestResultKindForNilOrUninitializedQuery(t *testing.T) {
	var nilQuery *clinq.Query

	for _, query := range []*clinq.Query{nilQuery, {}} {
		got := query.ResultKind()
		if got != 0 {
			t.Fatalf("got result kind %v, want zero", got)
		}
	}
}

func TestRunRejectsNilOrUninitializedQuery(t *testing.T) {
	var nilQuery *clinq.Query
	zeroQuery := &clinq.Query{}

	tests := []struct {
		name  string
		query *clinq.Query
	}{
		{
			name:  "nil query",
			query: nilQuery,
		},
		{
			name:  "uninitialized query",
			query: zeroQuery,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.query.Run(t.Context(), nil, nil)
			if err == nil {
				t.Fatal("expected query error")
			}
		})
	}
}

func TestTerminalQueriesCanRunInParallel(t *testing.T) {
	queries := []struct {
		query string
		want  any
	}{
		{
			query: "where(active).first()",
			want: clinq.Item{
				"id":     int64(1),
				"active": true,
			},
		},
		{
			query: "where(active).last()",
			want: clinq.Item{
				"id":     int64(3),
				"active": true,
			},
		},
		{
			query: "where(active).min(id)",
			want:  int64(1),
		},
		{
			query: "where(active).max(id)",
			want:  int64(3),
		},
		{
			query: "where(active).minBy(id)",
			want:  clinq.Item{"id": int64(1), "active": true},
		},
		{
			query: "where(active).maxBy(id)",
			want:  clinq.Item{"id": int64(3), "active": true},
		},
	}

	for _, tt := range queries {
		t.Run(tt.query, func(t *testing.T) {
			query, err := clinq.Compile(tt.query)
			if err != nil {
				t.Fatal(err)
			}

			if query.ResultKind() != clinq.Value {
				t.Fatalf("got result kind %v, want Value", query.ResultKind())
			}

			runs := []struct {
				name  string
				items []clinq.Item
				want  any
			}{
				{
					name: "matches",
					items: []clinq.Item{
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
					},
					want: tt.want,
				},
				{
					name:  "no matches",
					items: []clinq.Item{{"active": false}},
				},
				{
					name: "empty source",
				},
			}

			for _, run := range runs {
				t.Run(run.name, func(t *testing.T) {
					t.Parallel()

					source := sliceSource{items: run.items}
					out := &valueRecordingOutput{}

					err := query.Run(t.Context(), source, out)
					if err != nil {
						t.Fatal(err)
					}

					if out.kind != clinq.Value ||
						!reflect.DeepEqual(out.value, run.want) ||
						out.writes != 1 || !out.ended || len(out.items) != 0 {
						t.Fatalf("unexpected output: %+v", out)
					}
				})
			}
		})
	}
}

func runAndCollect(t *testing.T, query *clinq.Query, items []clinq.Item) *recordingOutput {
	t.Helper()

	out := &recordingOutput{}
	source := sliceSource{items: items}

	err := query.Run(t.Context(), source, out)
	if err != nil {
		t.Fatal(err)
	}

	if out.kind != clinq.Records {
		t.Fatalf("got output kind %v, want %v", out.kind, clinq.Records)
	}

	if !out.ended {
		t.Fatal("output End was not called")
	}
	return out
}
