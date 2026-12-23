package json

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/ashscodes/clinq/internal/core"
)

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
	err = out.WriteItem(ctx, core.Item{"invalid": make(chan int)})
	if err == nil {
		t.Fatal("expected marshal error")
	}

	got := buffer.String()
	if got != before {
		t.Fatalf("buffer changed after marshal failure: got %q, want %q", got, before)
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

func TestOutputReturnsShortWrite(t *testing.T) {
	out := NewOutput(shortWriter{}, JSON)

	err := out.Begin(t.Context(), core.Records)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("got error %v, want %v", err, io.ErrShortWrite)
	}
}

func TestOutputWriteValueIsUnsupported(t *testing.T) {
	var buffer bytes.Buffer
	out := NewOutput(&buffer, JSON)

	err := out.WriteValue(t.Context(), "value")
	if err == nil {
		t.Fatal("expected unsupported-operation error")
	}

	if !strings.Contains(err.Error(), "does not support value results") {
		t.Fatalf("got error %v, want unsupported value-results error", err)
	}

	got := buffer.String()
	if got != "" {
		t.Fatalf("WriteValue wrote %q, want no output", got)
	}
}

func beginAndWriteOne(out core.Output, ctx context.Context) error {
	err := out.Begin(ctx, core.Records)
	if err != nil {
		return err
	}
	return out.WriteItem(ctx, core.Item{"name": "A"})
}
