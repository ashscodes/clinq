package json

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

// cancelOnCommaWriter cancels the query as soon as it writes the comma. This
// lets the test check that the next record is never written.
type cancelOnCommaWriter struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnCommaWriter) Write(data []byte) (int, error) {
	n, err := w.Buffer.Write(data)
	if bytes.Equal(data, []byte(",")) {
		w.cancel()
	}
	return n, err
}

type failingWriter struct {
	calls  int
	err    error
	failAt int
}

func (w *failingWriter) Write(data []byte) (int, error) {
	w.calls++
	if w.calls == w.failAt {
		return 0, w.err
	}
	return len(data), nil
}

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	return len(data) - 1, nil
}

func BenchmarkOutputWriteItem(b *testing.B) {
	items := []struct {
		name string
		item core.Item
	}{
		{
			name: "integer-only-nested",
			item: core.Item{
				"id": int64(1<<53 + 1),
				"profile": map[string]any{
					"scores": []any{
						int64(1),
						map[string]any{"recent": []any{int64(2), int64(3)}},
					},
				},
			},
		},
		{
			name: "float-heavy-nested",
			item: core.Item{
				"id": float64(1 << 53),
				"profile": map[string]any{
					"scores": []any{
						float64(1),
						map[string]any{"recent": []any{float64(2.5), float64(3)}},
					},
				},
			},
		},
		{
			name: "price-only",
			item: core.Item{
				"id":     int64(123),
				"price":  float64(18.95),
				"active": true,
			},
		},
		{
			name: "fractional-only-nested",
			item: core.Item{
				"id": float64(1.25),
				"profile": map[string]any{
					"scores": []any{
						float64(1.5),
						map[string]any{
							"recent": []any{float64(2.5), float64(3.75)},
						},
					},
				},
			},
		},
	}

	for _, tt := range items {
		b.Run(tt.name, func(b *testing.B) {
			output := NewOutput(io.Discard, JSONL)
			ctx := context.Background()

			err := output.Begin(ctx, core.Records)
			if err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			b.ResetTimer()

			for b.Loop() {
				err := output.WriteItem(ctx, tt.item)
				if err != nil {
					b.Fatal(err)
				}
			}

			b.StopTimer()
			err = output.End(ctx)
			if err != nil {
				b.Fatal(err)
			}
		})
	}
}

func FuzzJSONNumericRoundTrip(f *testing.F) {
	f.Add(int64(0), math.Float64bits(1e20))
	f.Add(int64(9007199254740993), math.Float64bits(1000000000000000128.0))
	f.Add(int64(-1<<63), math.Float64bits(math.Copysign(0, -1)))
	f.Add(int64(1<<63-1), math.Float64bits(math.SmallestNonzeroFloat64))
	f.Add(int64(0), math.Float64bits(math.MaxFloat64))
	f.Add(int64(123), math.Float64bits(18.95))

	f.Fuzz(func(t *testing.T, integer int64, floatBits uint64) {
		floatValue := math.Float64frombits(floatBits)
		if math.IsNaN(floatValue) || math.IsInf(floatValue, 0) {
			t.Skip()
		}

		record := fuzzNumberOutputRecord(integer, floatValue)
		want := fuzzNumberOutputRecord(integer, floatValue)
		tests := []struct {
			name   string
			output OutputFormat
			input  InputFormat
		}{
			{
				name:   "JSON",
				output: JSON,
				input:  Array,
			},
			{
				name:   "JSONL",
				output: JSONL,
				input:  Lines,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var buffer bytes.Buffer
				output := NewOutput(&buffer, tt.output)
				ctx := t.Context()

				err := output.Begin(ctx, core.Records)
				if err != nil {
					t.Fatal(err)
				}

				err = output.WriteItem(ctx, record)
				if err != nil {
					t.Fatal(err)
				}

				err = output.End(ctx)
				if err != nil {
					t.Fatal(err)
				}

				var got []core.Item
				err = NewSource(strings.NewReader(buffer.String()), tt.input).Read(
					ctx,
					func(item core.Item) error {
						got = append(got, item)
						return nil
					})

				if err != nil {
					t.Fatalf("reading output back: %v; output: %q", err, buffer.String())
				}

				if len(got) != 1 {
					t.Fatalf("got %d output records, want one", len(got))
				}

				assertOutputJSONValueEqual(t, "output record", got[0], want)
				assertOutputJSONValueEqual(t, "original record", record, want)
			})
		}
	})
}

func TestOutputChecksCancellationAfterSeparator(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	writer := &cancelOnCommaWriter{cancel: cancel}
	out := NewOutput(writer, JSON)

	err := out.Begin(ctx, core.Records)
	if err != nil {
		t.Fatal(err)
	}

	err = out.WriteItem(ctx, core.Item{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}

	err = out.WriteItem(ctx, core.Item{"name": "B"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}

	want := `[{"name":"A"},`
	got := writer.String()
	if got != want {
		t.Fatalf("got output %q, want %q", got, want)
	}
}

func TestOutputFraming(t *testing.T) {
	tests := []struct {
		name      string
		format    OutputFormat
		items     []core.Item
		beforeEnd string
		afterEnd  string
	}{
		{
			name:      "empty JSON",
			format:    JSON,
			beforeEnd: "[",
			afterEnd:  "[]\n",
		},
		{
			name:   "JSON records",
			format: JSON,
			items: []core.Item{
				{"name": "A"},
				{"name": "B"},
			},
			beforeEnd: `[{"name":"A"},{"name":"B"}`,
			afterEnd:  `[{"name":"A"},{"name":"B"}]` + "\n",
		},
		{
			name:      "empty JSONL",
			format:    JSONL,
			beforeEnd: "",
			afterEnd:  "",
		},
		{
			name:   "JSONL records",
			format: JSONL,
			items: []core.Item{
				{"name": "A"},
				{"name": "B"},
			},
			beforeEnd: "{\"name\":\"A\"}\n{\"name\":\"B\"}\n",
			afterEnd:  "{\"name\":\"A\"}\n{\"name\":\"B\"}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buffer bytes.Buffer
			out := NewOutput(&buffer, tt.format)
			ctx := t.Context()

			err := out.Begin(ctx, core.Records)
			if err != nil {
				t.Fatal(err)
			}

			for _, item := range tt.items {
				err := out.WriteItem(ctx, item)
				if err != nil {
					t.Fatal(err)
				}
			}

			got := buffer.String()
			if got != tt.beforeEnd {
				t.Fatalf("before End: got %q, want %q", got, tt.beforeEnd)
			}

			err = out.End(ctx)
			if err != nil {
				t.Fatal(err)
			}

			got = buffer.String()
			if got != tt.afterEnd {
				t.Fatalf("after End: got %q, want %q", got, tt.afterEnd)
			}
		})
	}
}

func TestOutputMarshalFailureDoesNotWriteSeparator(t *testing.T) {
	var buffer bytes.Buffer
	out := NewOutput(&buffer, JSON)
	ctx := t.Context()

	err := out.Begin(ctx, core.Records)
	if err != nil {
		t.Fatal(err)
	}

	err = out.WriteItem(ctx, core.Item{"name": "A"})
	if err != nil {
		t.Fatal(err)
	}

	before := buffer.String()
	// JSON cannot encode a channel. The writer should discover this before
	// adding a comma after the first record.
	err = out.WriteItem(ctx, core.Item{"invalid": make(chan int)})
	if err == nil {
		t.Fatal("expected marshal error")
	}

	got := buffer.String()
	if got != before {
		t.Fatalf("buffer changed after marshal failure: got %q, want %q", got, before)
	}
}

func TestOutputNestingDepthRoundTrips(t *testing.T) {
	// The record itself counts as one level. JSON adds an outer array, and an
	// empty array at the deepest point also counts as a level.
	for _, format := range []OutputFormat{JSON, JSONL} {
		wrapperDepth := 0
		inputFormat := Lines
		if format == JSON {
			wrapperDepth = 1
			inputFormat = Array
		}

		for _, tt := range []struct {
			name       string
			arrayDepth int
			leaf       any
		}{
			{
				name:       "scalar leaf",
				arrayDepth: maxJSONOutputDepth - wrapperDepth - 1,
				leaf:       float64(1),
			},
			{
				name:       "empty container leaf",
				arrayDepth: maxJSONOutputDepth - wrapperDepth - 2,
				leaf:       []any{},
			},
		} {
			t.Run(fmt.Sprintf("%s/%s", outputFormatName(format), tt.name), func(t *testing.T) {
				record := nestedArrayOutputRecord(tt.arrayDepth, tt.leaf)

				var buffer bytes.Buffer
				output := NewOutput(&buffer, format)
				ctx := t.Context()

				err := output.Begin(ctx, core.Records)
				if err != nil {
					t.Fatal(err)
				}

				err = output.WriteItem(ctx, record)
				if err != nil {
					t.Fatalf("writing maximum-depth record: %v", err)
				}

				err = output.End(ctx)
				if err != nil {
					t.Fatal(err)
				}

				var got []core.Item
				err = NewSource(strings.NewReader(buffer.String()), inputFormat).Read(
					ctx,
					func(item core.Item) error {
						got = append(got, item)
						return nil
					})

				if err != nil {
					t.Fatalf("reading maximum-depth output: %v", err)
				}

				if len(got) != 1 {
					t.Fatalf("got %d records, want one", len(got))
				}
				assertNestedArrayOutputLeaf(t, got[0], tt.arrayDepth, tt.leaf)
			})
		}
	}
}

func TestOutputPreservesNestedFloatKinds(t *testing.T) {
	// Build the expected record separately so a change to the input cannot
	// also change what the test expects.
	record := canonicalNumberOutputRecord()
	want := canonicalNumberOutputRecord()

	tests := []struct {
		name   string
		output OutputFormat
		input  InputFormat
	}{
		{
			name:   "JSON",
			output: JSON,
			input:  Array,
		},
		{
			name:   "JSONL",
			output: JSONL,
			input:  Lines,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buffer bytes.Buffer
			output := NewOutput(&buffer, tt.output)
			ctx := t.Context()

			err := output.Begin(ctx, core.Records)
			if err != nil {
				t.Fatal(err)
			}

			err = output.WriteItem(ctx, record)
			if err != nil {
				t.Fatal(err)
			}

			err = output.End(ctx)
			if err != nil {
				t.Fatal(err)
			}

			var got []core.Item
			err = NewSource(strings.NewReader(buffer.String()), tt.input).Read(ctx, func(item core.Item) error {
				got = append(got, item)
				return nil
			})

			if err != nil {
				t.Fatalf("reading output back: %v; output: %q", err, buffer.String())
			}

			if len(got) != 1 {
				t.Fatalf("got %d output records, want one", len(got))
			}

			assertOutputJSONValueEqual(t, "output record", got[0], want)
			assertOutputJSONValueEqual(t, "original record", record, want)
		})
	}
}

func TestOutputPropagatesWriterErrors(t *testing.T) {
	wantErr := errors.New("injected write failure")

	tests := []struct {
		failAt int
		format OutputFormat
		name   string
		run    func(core.Output, context.Context) error
	}{
		{
			name:   "JSON opening bracket",
			format: JSON,
			failAt: 1,
			run: func(out core.Output, ctx context.Context) error {
				return out.Begin(ctx, core.Records)
			},
		},
		{
			name:   "JSON record",
			format: JSON,
			failAt: 2,
			run: func(out core.Output, ctx context.Context) error {
				err := beginAndWriteOne(out, ctx)
				if err != nil {
					return err
				}
				return out.WriteItem(ctx, core.Item{"name": "B"})
			},
		},
		{
			name:   "JSON separator",
			format: JSON,
			failAt: 3,
			run: func(out core.Output, ctx context.Context) error {
				err := beginAndWriteOne(out, ctx)
				if err != nil {
					return err
				}
				return out.WriteItem(ctx, core.Item{"name": "B"})
			},
		},
		{
			name:   "JSON closing bracket",
			format: JSON,
			failAt: 3,
			run: func(out core.Output, ctx context.Context) error {
				err := beginAndWriteOne(out, ctx)
				if err != nil {
					return err
				}
				return out.End(ctx)
			},
		},
		{
			name:   "JSONL record and newline",
			format: JSONL,
			failAt: 1,
			run: func(out core.Output, ctx context.Context) error {
				err := out.Begin(ctx, core.Records)
				if err != nil {
					return err
				}
				return out.WriteItem(ctx, core.Item{"name": "A"})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writer := &failingWriter{
				failAt: tt.failAt,
				err:    wantErr,
			}

			out := NewOutput(writer, tt.format)

			err := tt.run(out, t.Context())
			if !errors.Is(err, wantErr) {
				t.Fatalf("got error %v, want %v", err, wantErr)
			}
		})
	}
}

func TestOutputRejectsCyclicContainersBeforeWriting(t *testing.T) {
	cyclic := map[string]any{}
	cyclic["self"] = cyclic

	var buffer bytes.Buffer
	output := NewOutput(&buffer, JSON)
	ctx := t.Context()

	err := output.Begin(ctx, core.Records)
	if err != nil {
		t.Fatal(err)
	}

	before := buffer.String()
	err = output.WriteItem(ctx, core.Item{"nested": cyclic})
	if err == nil {
		t.Fatal("expected cyclic record error")
	}

	got := buffer.String()
	if got != before {
		t.Fatalf("output changed after cyclic record error: got %q, want %q", got, before)
	}
}

func TestOutputRejectsNestingBeyondRoundTripDepthBeforeSeparator(t *testing.T) {
	for _, format := range []OutputFormat{JSON, JSONL} {
		wrapperDepth := 0
		if format == JSON {
			wrapperDepth = 1
		}

		for _, tt := range []struct {
			name          string
			maxArrayDepth int
			leaf          any
		}{
			{
				name:          "scalar leaf",
				maxArrayDepth: maxJSONOutputDepth - wrapperDepth - 1,
				leaf:          float64(1),
			},
			{
				name:          "empty container leaf",
				maxArrayDepth: maxJSONOutputDepth - wrapperDepth - 2,
				leaf:          []any{},
			},
		} {
			t.Run(fmt.Sprintf("%s/%s", outputFormatName(format), tt.name), func(t *testing.T) {
				var buffer bytes.Buffer
				output := NewOutput(&buffer, format)
				ctx := t.Context()

				err := output.Begin(ctx, core.Records)
				if err != nil {
					t.Fatal(err)
				}

				err = output.WriteItem(ctx, core.Item{"first": true})
				if err != nil {
					t.Fatal(err)
				}

				before := buffer.String()
				tooDeep := nestedArrayOutputRecord(tt.maxArrayDepth+1, tt.leaf)
				err = output.WriteItem(ctx, tooDeep)
				if err == nil || !strings.Contains(err.Error(), "maximum nesting depth") {
					t.Fatalf("got error %v, want maximum nesting depth error", err)
				}

				got := buffer.String()
				if got != before {
					t.Fatalf("output changed after depth error: got %q, want %q", got, before)
				}
			})
		}
	}
}

func TestOutputRejectsNonFiniteFloatsBeforeSeparator(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value float64
	}{
		{
			name:  "NaN",
			value: math.NaN()},
		{
			name:  "positive infinity",
			value: math.Inf(1),
		},
		{
			name:  "negative infinity",
			value: math.Inf(-1),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buffer bytes.Buffer
			output := NewOutput(&buffer, JSON)
			ctx := t.Context()

			err := output.Begin(ctx, core.Records)
			if err != nil {
				t.Fatal(err)
			}

			err = output.WriteItem(ctx, core.Item{"name": "A"})
			if err != nil {
				t.Fatal(err)
			}

			before := buffer.String()
			err = output.WriteItem(ctx, core.Item{"invalid": tt.value})
			if err == nil {
				t.Fatal("expected non-finite float output error")
			}

			got := buffer.String()
			if got != before {
				t.Fatalf("output changed after marshal error: got %q, want %q", got, before)
			}
		})
	}
}

func TestOutputReturnsShortWrite(t *testing.T) {
	out := NewOutput(shortWriter{}, JSON)

	err := out.Begin(t.Context(), core.Records)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("got error %v, want %v", err, io.ErrShortWrite)
	}
}

func TestOutputValueChecksCancellation(t *testing.T) {
	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var buffer bytes.Buffer
			out := NewOutput(&buffer, format)

			err := out.Begin(ctx, core.Value)
			if err != nil {
				t.Fatal(err)
			}

			cancel()

			err = out.WriteValue(ctx, int64(1))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got error %v, want context.Canceled", err)
			}

			if buffer.Len() != 0 {
				t.Fatalf("got output %q, want no bytes", buffer.String())
			}
		})
	}
}

func TestOutputValueFraming(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{
			name:  "null",
			value: nil,
			want:  "null\n",
		},
		{
			name:  "count",
			value: int64(0),
			want:  "0\n",
		},
		{
			name:  "string",
			value: "Alice",
			want:  "\"Alice\"\n",
		},
		{
			name:  "integral float",
			value: float64(2),
			want:  "2.0\n",
		},
		{
			name:  "record",
			value: core.Item{"id": int64(1)},
			want:  "{\"id\":1}\n",
		},
		{
			name:  "nested floats",
			value: core.Item{"numbers": []any{float64(2), float64(1.25)}},
			want:  "{\"numbers\":[2.0,1.25]}\n",
		},
	}

	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var buffer bytes.Buffer
					out := NewOutput(&buffer, format)
					ctx := t.Context()

					err := out.Begin(ctx, core.Value)
					if err != nil {
						t.Fatal(err)
					}

					if buffer.Len() != 0 {
						t.Fatalf("Begin wrote %q, want no bytes", buffer.String())
					}

					err = out.WriteValue(ctx, tt.value)
					if err != nil {
						t.Fatal(err)
					}

					got := buffer.String()
					if got != tt.want {
						t.Fatalf("after WriteValue: got %q, want %q", got, tt.want)
					}

					err = out.End(ctx)
					if err != nil {
						t.Fatal(err)
					}

					got = buffer.String()
					if got != tt.want {
						t.Fatalf("after End: got %q, want %q", got, tt.want)
					}
				})
			}
		})
	}
}

func TestOutputValueMarshalFailureDoesNotWrite(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{
			name:  "NaN",
			value: math.NaN(),
		},
		{
			name:  "positive infinity",
			value: math.Inf(1),
		},
		{
			name:  "negative infinity",
			value: math.Inf(-1),
		},
		{
			name:  "nested NaN",
			value: core.Item{"value": math.NaN()},
		},
		{
			name:  "unsupported value",
			value: make(chan int),
		},
	}

	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var buffer bytes.Buffer
					out := NewOutput(&buffer, format)

					err := out.Begin(t.Context(), core.Value)
					if err != nil {
						t.Fatal(err)
					}

					err = out.WriteValue(t.Context(), tt.value)
					if err == nil {
						t.Fatal("expected marshal error")
					}

					if buffer.Len() != 0 {
						t.Fatalf("got output %q, want no bytes", buffer.String())
					}
				})
			}
		})
	}
}

func TestOutputValueNestingDepth(t *testing.T) {
	tests := []struct {
		name       string
		arrayDepth int
		leaf       any
	}{
		{
			name:       "scalar leaf",
			arrayDepth: maxJSONOutputDepth,
			leaf:       float64(1),
		},
		{
			name:       "empty container leaf",
			arrayDepth: maxJSONOutputDepth - 1,
			leaf:       []any{},
		},
	}

	wrap := func(depth int, leaf any) any {
		value := leaf
		for range depth {
			value = []any{value}
		}
		return value
	}

	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var buffer bytes.Buffer
					out := NewOutput(&buffer, format)

					err := out.Begin(t.Context(), core.Value)
					if err != nil {
						t.Fatal(err)
					}

					err = out.WriteValue(t.Context(), wrap(tt.arrayDepth, tt.leaf))
					if err != nil {
						t.Fatalf("writing maximum-depth value: %v", err)
					}

					err = out.End(t.Context())
					if err != nil {
						t.Fatal(err)
					}

					decoder := stdjson.NewDecoder(bytes.NewReader(buffer.Bytes()))
					decoder.UseNumber()

					var decoded any
					err = decoder.Decode(&decoded)
					if err != nil {
						t.Fatalf("reading maximum-depth value: %v", err)
					}

					normalized, err := normalizeJSONValue(decoded)
					if err != nil {
						t.Fatal(err)
					}

					assertNestedArrayOutputLeaf(
						t,
						core.Item{"value": normalized},
						tt.arrayDepth,
						tt.leaf)

					var rejected bytes.Buffer
					tooDeep := NewOutput(&rejected, format)

					err = tooDeep.Begin(t.Context(), core.Value)
					if err != nil {
						t.Fatal(err)
					}

					err = tooDeep.WriteValue(t.Context(), wrap(tt.arrayDepth+1, tt.leaf))
					if err == nil || !strings.Contains(err.Error(), "maximum nesting depth") {
						t.Fatalf("got error %v, want maximum nesting depth error", err)
					}

					if rejected.Len() != 0 {
						t.Fatalf("rejected value wrote %q", rejected.String())
					}
				})
			}
		})
	}
}

func TestOutputValuePreservesNestedNumbers(t *testing.T) {
	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			record := canonicalNumberOutputRecord()
			want := canonicalNumberOutputRecord()

			var buffer bytes.Buffer
			out := NewOutput(&buffer, format)

			err := out.Begin(t.Context(), core.Value)
			if err != nil {
				t.Fatal(err)
			}

			err = out.WriteValue(t.Context(), record)
			if err != nil {
				t.Fatal(err)
			}

			err = out.End(t.Context())
			if err != nil {
				t.Fatal(err)
			}

			decoder := stdjson.NewDecoder(bytes.NewReader(buffer.Bytes()))
			decoder.UseNumber()

			var decoded any
			err = decoder.Decode(&decoded)
			if err != nil {
				t.Fatal(err)
			}

			normalized, err := normalizeJSONValue(decoded)
			if err != nil {
				t.Fatal(err)
			}
			assertOutputJSONValueEqual(t, "output", normalized, want)
			assertOutputJSONValueEqual(t, "original", record, want)
		})
	}
}

func TestOutputValueWriterErrors(t *testing.T) {
	cause := errors.New("injected write failure")

	tests := []struct {
		name      string
		newWriter func() io.Writer
		want      error
	}{
		{
			name: "writer failure",
			newWriter: func() io.Writer {
				return &failingWriter{err: cause, failAt: 1}
			},
			want: cause,
		},
		{
			name: "short write",
			newWriter: func() io.Writer {
				return shortWriter{}
			},
			want: io.ErrShortWrite,
		},
	}

	for _, format := range []OutputFormat{JSON, JSONL} {
		t.Run(outputFormatName(format), func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					out := NewOutput(tt.newWriter(), format)

					err := out.Begin(t.Context(), core.Value)
					if err != nil {
						t.Fatal(err)
					}

					err = out.WriteValue(t.Context(), int64(1))
					if !errors.Is(err, tt.want) {
						t.Fatalf("got error %v, want %v", err, tt.want)
					}
				})
			}
		})
	}
}

func TestOutputWriteValueRequiresValueMode(t *testing.T) {
	var buffer bytes.Buffer
	out := NewOutput(&buffer, JSON)
	ctx := t.Context()

	err := out.Begin(ctx, core.Records)
	if err != nil {
		t.Fatal(err)
	}

	before := buffer.String()
	err = out.WriteValue(ctx, "value")
	if err == nil {
		t.Fatal("expected value-mode error")
	}

	got := buffer.String()
	if got != before {
		t.Fatalf("output changed: got %q, want %q", got, before)
	}
}

func assertNestedArrayOutputLeaf(
	t *testing.T,
	record core.Item,
	arrayDepth int,
	want any) {
	t.Helper()

	value, ok := record["value"]
	if !ok {
		t.Fatal("round-tripped record is missing value")
	}

	for i := range arrayDepth {
		values, ok := value.([]any)
		if !ok || len(values) != 1 {
			t.Fatalf("nested value at depth %d is %#v, want one-element array", i, value)
		}
		value = values[0]
	}

	switch want := want.(type) {
	case float64:
		got, ok := value.(float64)
		if !ok {
			t.Fatalf("leaf has type %T, want float64", value)
		}
		if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("leaf is %v, want %v", got, want)
		}

	case []any:
		got, ok := value.([]any)
		if !ok || len(got) != len(want) {
			t.Fatalf("leaf is %#v, want empty array", value)
		}

	default:
		t.Fatalf("unsupported test leaf type %T", want)
	}
}

func assertOutputJSONMapEqual(
	t *testing.T,
	path string,
	got, want map[string]any) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%s has %d fields, want %d", path, len(got), len(want))
	}

	for key, wantValue := range want {
		gotValue, ok := got[key]
		if !ok {
			t.Fatalf("%s is missing field %q", path, key)
		}
		assertOutputJSONValueEqual(t, path+"."+key, gotValue, wantValue)
	}
}

func assertOutputJSONValueEqual(t *testing.T, path string, got, want any) {
	t.Helper()

	switch want := want.(type) {
	case core.Item:
		gotMap, ok := outputJSONTestMap(got)
		if !ok {
			t.Fatalf("%s has type %T, want a record map", path, got)
		}
		assertOutputJSONMapEqual(t, path, gotMap, map[string]any(want))

	case map[string]any:
		gotMap, ok := outputJSONTestMap(got)
		if !ok {
			t.Fatalf("%s has type %T, want map[string]any", path, got)
		}
		assertOutputJSONMapEqual(t, path, gotMap, want)

	case []any:
		gotSlice, ok := got.([]any)
		if !ok || len(gotSlice) != len(want) {
			t.Fatalf("%s has value %#v, want a slice of length %d", path, got, len(want))
		}

		for i, wantValue := range want {
			assertOutputJSONValueEqual(t, fmt.Sprintf("%s[%d]", path, i), gotSlice[i], wantValue)
		}

	case float64:
		gotFloat, ok := got.(float64)
		if !ok {
			t.Fatalf("%s has type %T, want float64", path, got)
		}

		// Positive and negative zero compare equal. Comparing their bits also
		// checks that the sign survived writing and reading the number.
		if math.Float64bits(gotFloat) != math.Float64bits(want) {
			t.Fatalf("%s is %v (%#x), want %v (%#x)",
				path, gotFloat, math.Float64bits(gotFloat), want, math.Float64bits(want))
		}

	case int64:
		gotInt, ok := got.(int64)
		if !ok || gotInt != want {
			t.Fatalf("%s is %#v, want int64(%d)", path, got, want)
		}

	case string:
		gotString, ok := got.(string)
		if !ok || gotString != want {
			t.Fatalf("%s is %#v, want %q", path, got, want)
		}

	default:
		if got != want {
			t.Fatalf("%s is %#v, want %#v", path, got, want)
		}
	}
}

func beginAndWriteOne(out core.Output, ctx context.Context) error {
	err := out.Begin(ctx, core.Records)
	if err != nil {
		return err
	}
	return out.WriteItem(ctx, core.Item{"name": "A"})
}

func canonicalNumberOutputRecord() core.Item {
	return core.Item{
		"integers": []any{
			int64(-1 << 63),
			int64(1<<63 - 1),
			int64(9007199254740993),
		},
		"nested": map[string]any{
			"numbers": []any{
				float64(1e20),
				map[string]any{
					"integral": float64(1000000000000000128.0),
				},
				float64(2),
				float64(1.25),
				math.Copysign(0, -1),
				math.SmallestNonzeroFloat64,
				math.MaxFloat64,
			},
			"text": "1000000000000000128.0",
		},
	}
}

func fuzzNumberOutputRecord(integer int64, floatValue float64) core.Item {
	return core.Item{
		"integer": integer,
		"float":   floatValue,
		"nested": map[string]any{
			"integer": integer,
			"values": []any{
				floatValue,
				map[string]any{
					"integer": integer,
					"float":   floatValue,
				},
			},
		},
	}
}

func nestedArrayOutputRecord(arrayDepth int, leaf any) core.Item {
	value := leaf
	for range arrayDepth {
		value = []any{value}
	}
	return core.Item{"value": value}
}

func outputFormatName(format OutputFormat) string {
	switch format {
	case JSON:
		return "JSON"

	case JSONL:
		return "JSONL"

	default:
		return "unknown"
	}
}

func outputJSONTestMap(value any) (map[string]any, bool) {
	switch value := value.(type) {
	case core.Item:
		return map[string]any(value), true

	case map[string]any:
		return value, true

	default:
		return nil, false
	}
}
