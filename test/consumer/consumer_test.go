// This module uses clinq as an application would. Its separate module path
// prevents the tests from relying on clinq's internal packages.
package consumer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

// blockedOutput and blockedSource signal when the call starts and when it
// returns. The tests can cancel during a read or write without using a sleep.
type blockedOutput struct {
	collectingOutput
	exited chan struct{}
	ready  chan struct{}
}

func (o *blockedOutput) WriteItem(ctx context.Context, item clinq.Item) error {
	defer close(o.exited)
	close(o.ready)

	<-ctx.Done()
	return ctx.Err()
}

type blockedSource struct {
	exited chan struct{}
	ready  chan struct{}
}

func (s *blockedSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	defer close(s.exited)
	close(s.ready)

	<-ctx.Done()
	return ctx.Err()
}

type cancellingEndOutput struct {
	collectingOutput
	cancel context.CancelFunc
}

func (o *cancellingEndOutput) End(ctx context.Context) error {
	o.ends++
	o.cancel()
	return nil
}

// collectingOutput counts value writes separately because writing a single
// nil result and writing nothing would otherwise look the same.
type collectingOutput struct {
	begins int
	ends   int
	items  []clinq.Item
	kind   clinq.ResultKind
	value  any
	values int
}

func (o *collectingOutput) Begin(ctx context.Context, kind clinq.ResultKind) error {
	o.begins++
	o.kind = kind
	return nil
}

func (o *collectingOutput) End(ctx context.Context) error {
	o.ends++
	return nil
}

func (o *collectingOutput) WriteItem(ctx context.Context, item clinq.Item) error {
	o.items = append(o.items, item)
	return nil
}

func (o *collectingOutput) WriteValue(ctx context.Context, value any) error {
	o.value = value
	o.values++
	return nil
}

// demandSource sends a fixed set of records, then either waits for the query
// to stop it or reports a late error. This lets us check how much input each
// query needs before it can return a result.
type demandSource struct {
	items       []clinq.Item
	cause       error
	waitForStop bool
	exited      chan struct{}
}

func (s *demandSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	defer close(s.exited)

	for _, item := range s.items {
		err := emit(item)
		if err != nil {
			return err
		}
	}

	if s.waitForStop {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.cause
}

type exitCheckingOutput struct {
	collectingOutput
	sourceExited <-chan struct{}
}

func (o *exitCheckingOutput) WriteValue(ctx context.Context, value any) error {
	// Waiting here would hide a result written too early. The source must
	// already have stopped by the time we receive the final value.
	select {
	case <-o.sourceExited:
		return o.collectingOutput.WriteValue(ctx, value)

	default:
		return errors.New("value written before source exited")
	}
}

type failingReader struct {
	err error
}

func (r failingReader) Read(p []byte) (int, error) {
	return 0, r.err
}

type itemSource struct {
	items   []clinq.Item
	emitted int
}

func (s *itemSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	for _, item := range s.items {
		err := ctx.Err()
		if err != nil {
			return err
		}

		// A custom source can accept ordinary Go types such as int and
		// int32. Convert them before handing the record to the query.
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

type joinedFailureOutput struct {
	collectingOutput
	at     string
	cancel context.CancelFunc
	cause  error
}

func (o *joinedFailureOutput) failure(ctx context.Context) error {
	// If cancellation and an output failure happen together, callers
	// should still be able to find both causes with errors.Is.
	o.cancel()
	return errors.Join(o.cause, ctx.Err())
}

func (o *joinedFailureOutput) Begin(ctx context.Context, kind clinq.ResultKind) error {
	if o.at == "begin" {
		return o.failure(ctx)
	}
	return o.collectingOutput.Begin(ctx, kind)
}

func (o *joinedFailureOutput) End(ctx context.Context) error {
	if o.at == "end" {
		return o.failure(ctx)
	}
	return o.collectingOutput.End(ctx)
}

func (o *joinedFailureOutput) WriteItem(ctx context.Context, item clinq.Item) error {
	if o.at == "item" {
		return o.failure(ctx)
	}
	return o.collectingOutput.WriteItem(ctx, item)
}

func (o *joinedFailureOutput) WriteValue(ctx context.Context, value any) error {
	if o.at == "value" {
		return o.failure(ctx)
	}
	return o.collectingOutput.WriteValue(ctx, value)
}

type trackedReader struct {
	closed bool
	reader *strings.Reader
}

func (r *trackedReader) Close() error {
	r.closed = true
	return nil
}

func (r *trackedReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, errors.New("reader is closed")
	}
	return r.reader.Read(p)
}

type trackedWriter struct {
	buffer bytes.Buffer
	closed bool
}

func (w *trackedWriter) Close() error {
	w.closed = true
	return nil
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, errors.New("writer is closed")
	}
	return w.buffer.Write(p)
}

func TestCustomSourceRejectsOverflowBeforeEmit(t *testing.T) {
	q, err := clinq.Compile("where(age >= 18).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	// The score is one above the largest int64. Reject the whole record
	// before the query can use any of its fields.
	src := &itemSource{items: []clinq.Item{
		{
			"age":   32,
			"score": uint64(1) << 63,
		},
	}}

	out := &collectingOutput{}

	err = q.Run(context.Background(), src, out)
	if err == nil {
		t.Fatal("expected normalization error")
	}

	if src.emitted != 0 || len(out.items) != 0 || out.ends != 0 {
		t.Fatalf("emitted=%d, items=%#v, ends=%d", src.emitted, out.items, out.ends)
	}
}

func TestCustomSourceWithJSONOutput(t *testing.T) {
	q, err := clinq.Compile("where(age >= 18).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	src := &itemSource{items: []clinq.Item{
		{
			"age":   32,
			"score": int32(95),
		},
	}}

	var output bytes.Buffer
	out := clinqjson.NewOutput(&output, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := "{\"score\":95}\n"
	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func TestJSONEndpointsLeaveStreamsOpen(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{
			name:    "success",
			input:   `[{"age":21}]`,
			wantErr: false,
		},
		{
			name:    "failure",
			input:   `[{"age":}]`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile("take(10)")
			if err != nil {
				t.Fatal(err)
			}

			reader := &trackedReader{reader: strings.NewReader(tt.input)}
			writer := &trackedWriter{}

			src := clinqjson.NewSource(reader, clinqjson.Array)
			out := clinqjson.NewOutput(writer, clinqjson.JSONL)

			err = q.Run(context.Background(), src, out)
			if (err != nil) != tt.wantErr {
				t.Fatalf("got error %v, want error=%v", err, tt.wantErr)
			}

			if reader.closed || writer.closed {
				t.Fatalf("reader closed=%v, writer closed=%v", reader.closed, writer.closed)
			}

			// The caller owns both streams and can reuse them even after
			// a failed query. Give the reader fresh data to read.
			reader.reader.Reset("r")
			data, err := io.ReadAll(reader)
			if err != nil || string(data) != "r" {
				t.Fatalf("reader reuse: data=%q, error=%v", data, err)
			}

			_, err = writer.Write([]byte("still open"))
			if err != nil {
				t.Fatalf("writer reuse: %v", err)
			}
		})
	}
}

func TestJSONSourceWithCustomOutput(t *testing.T) {
	q, err := clinq.Compile("where(age >= 18).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	src := clinqjson.NewSource(
		strings.NewReader(`[{"age":32,"score":95}]`),
		clinqjson.Array,
	)
	out := &collectingOutput{}

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	if out.kind != clinq.Records || len(out.items) != 1 {
		t.Fatalf("kind=%v, items=%#v", out.kind, out.items)
	}

	score, ok := out.items[0]["score"].(int64)
	if !ok || score != 95 {
		t.Fatalf("got score %#v, want int64(95)", out.items[0]["score"])
	}

	if out.begins != 1 || out.ends != 1 {
		t.Fatalf("begins=%d, ends=%d", out.begins, out.ends)
	}
}

func TestProjectedNestedValuesRemainAvailable(t *testing.T) {
	q, err := clinq.Compile("select(address)")
	if err != nil {
		t.Fatal(err)
	}

	input := "{\"address\":{\"city\":\"Paris\"}}\n" +
		"{\"address\":{\"city\":\"Lyon\"}}\n"

	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Lines)
	out := &collectingOutput{}

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.items) != 2 {
		t.Fatalf("got %d items, want 2", len(out.items))
	}

	// Check both addresses after the run. If the source reused the same
	// nested map for each record, Lyon could have overwritten Paris.
	first, ok := out.items[0]["address"].(map[string]any)
	if !ok || first["city"] != "Paris" {
		t.Fatalf("unexpected first address: %#v", out.items[0]["address"])
	}

	second, ok := out.items[1]["address"].(map[string]any)
	if !ok || second["city"] != "Lyon" {
		t.Fatalf("unexpected second address: %#v", out.items[1]["address"])
	}
}

func TestPublicCancellationDuringInput(t *testing.T) {
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	src := &blockedSource{
		ready:  make(chan struct{}),
		exited: make(chan struct{}),
	}

	writer := &trackedWriter{}
	out := clinqjson.NewOutput(writer, clinqjson.JSON)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)

	go func() {
		result <- q.Run(ctx, src, out)
	}()

	waitForSignal(t, src.ready)
	cancel()

	err = waitForRun(t, result)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}

	waitForSignal(t, src.exited)

	// Begin has already opened the array. Cancellation skips End, so the
	// caller sees the opening bracket without a closing one.
	if writer.closed || writer.buffer.String() != "[" {
		t.Fatalf("closed=%v, output=%q", writer.closed, writer.buffer.String())
	}

	_, err = writer.Write([]byte("still open"))
	if err != nil {
		t.Fatalf("writer reuse: %v", err)
	}
}

func TestPublicCancellationDuringOutput(t *testing.T) {
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	reader := &trackedReader{
		reader: strings.NewReader(`[{"age":21}]`),
	}

	src := clinqjson.NewSource(reader, clinqjson.Array)
	out := &blockedOutput{
		ready:  make(chan struct{}),
		exited: make(chan struct{}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)

	go func() {
		result <- q.Run(ctx, src, out)
	}()

	waitForSignal(t, out.ready)
	cancel()

	err = waitForRun(t, result)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}

	waitForSignal(t, out.exited)

	if out.begins != 1 || out.ends != 0 || reader.closed {
		t.Fatalf("begins=%d, ends=%d, reader closed=%v", out.begins, out.ends, reader.closed)
	}

	reader.reader.Reset("r")
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "r" {
		t.Fatalf("reader reuse: data=%q, error=%v", data, err)
	}
}

func TestPublicDemandAndLifecycle(t *testing.T) {
	// take(2) before sorting limits the input to two records. With sorting
	// first, a later record could still change which two come first.
	tests := []struct {
		name        string
		query       string
		items       []clinq.Item
		waitForStop bool
		wantError   bool
		wantValue   bool
	}{
		{
			name:  "first stops open source",
			query: "first()",
			items: []clinq.Item{
				{"age": int64(32)},
			},
			waitForStop: true,
			wantValue:   true,
		},
		{
			name:  "last observes late failure",
			query: "last()",
			items: []clinq.Item{
				{"age": int64(32)},
			},
			wantError: true,
		},
		{
			name:  "take before ordering stops early",
			query: "take(2).orderBy(age)",
			items: []clinq.Item{
				{"age": int64(32)},
				{"age": int64(21)},
			},
			waitForStop: true,
		},
		{
			name:  "ordering before take observes late failure",
			query: "orderBy(age).take(2)",
			items: []clinq.Item{
				{"age": int64(32)},
				{"age": int64(21)},
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile(tt.query)
			if err != nil {
				t.Fatal(err)
			}

			cause := errors.New("late source failure")
			src := &demandSource{
				items:       tt.items,
				cause:       cause,
				waitForStop: tt.waitForStop,
				exited:      make(chan struct{}),
			}

			out := &exitCheckingOutput{sourceExited: src.exited}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			err = q.Run(ctx, src, out)

			select {
			case <-src.exited:
			default:
				t.Fatal("source has not exited after Run")
			}

			if tt.wantError {
				if !errors.Is(err, cause) {
					t.Fatalf("got %v, want late source failure", err)
				}

				if out.begins != 1 || out.ends != 0 ||
					len(out.items) != 0 || out.values != 0 {
					t.Fatalf("unexpected output: %+v", out.collectingOutput)
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if out.begins != 1 || out.ends != 1 {
				t.Fatalf("unexpected lifecycle: %+v", out.collectingOutput)
			}

			if tt.wantValue {
				record, ok := out.value.(clinq.Item)
				if !ok || record["age"] != int64(32) ||
					out.kind != clinq.Value || out.values != 1 || len(out.items) != 0 {
					t.Fatalf("unexpected value output: %+v", out.collectingOutput)
				}
				return
			}

			if out.kind != clinq.Records || out.values != 0 || len(out.items) != 2 {
				t.Fatalf("unexpected record output: %+v", out.collectingOutput)
			}

			if out.items[0]["age"] != int64(21) || out.items[1]["age"] != int64(32) {
				t.Fatalf("unexpected ordering: %#v", out.items)
			}
		})
	}
}

func TestPublicDiagnosticPreservesCause(t *testing.T) {
	cause := errors.New("reader failed")
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	src := clinqjson.NewSource(failingReader{err: cause}, clinqjson.Lines)
	out := clinqjson.NewOutput(io.Discard, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if !errors.Is(err, cause) {
		t.Fatalf("got %v, want reader cause", err)
	}

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) || diagnostic.Phase != clinq.PhaseInput {
		t.Fatalf("got %v, want input diagnostic", err)
	}
}

func TestPublicExample(t *testing.T) {
	q, err := clinq.Compile("where(active).select(name, age).minBy(age)")
	if err != nil {
		t.Fatal(err)
	}

	input := `[
        {"name":"Alice","age":32,"active":true},
        {"name":"Bob","age":17,"active":false},
        {"name":"Dan","age":21,"active":true}
    ]`

	var output bytes.Buffer
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(&output, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := "{\"age\":21,\"name\":\"Dan\"}\n"
	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func TestPublicInputDiagnostic(t *testing.T) {
	q, err := clinq.Compile("take(10)")
	if err != nil {
		t.Fatal(err)
	}

	// Blank lines count towards the line number but contain no records.
	// The malformed record is the second record on line four.
	input := "\n{\"age\":1}\n\n{\"age\":}\n"
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(io.Discard, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want public diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseInput ||
		diagnostic.InputRecord != 2 ||
		diagnostic.InputLine != 4 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}
}

func TestPublicJoinedOutputFailure(t *testing.T) {
	tests := []struct {
		at    string
		query string
	}{
		{"begin", "take(1)"},
		{"item", "take(1)"},
		{"value", "count()"},
		{"end", "take(1)"},
	}

	for _, tt := range tests {
		t.Run(tt.at, func(t *testing.T) {
			q, err := clinq.Compile(tt.query)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			cause := errors.New("output failed")
			src := &itemSource{items: []clinq.Item{{"age": int64(21)}}}
			out := &joinedFailureOutput{
				at:     tt.at,
				cancel: cancel,
				cause:  cause,
			}

			err = q.Run(ctx, src, out)
			if !errors.Is(err, cause) || !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want both causes", err)
			}

			var diagnostic *clinq.Diagnostic
			if !errors.As(err, &diagnostic) || diagnostic.Phase != clinq.PhaseOutput {
				t.Fatalf("got %v, want output diagnostic", err)
			}
		})
	}
}

func TestPublicQueryReuse(t *testing.T) {
	q, err := clinq.Compile("where(active).select(name)")
	if err != nil {
		t.Fatal(err)
	}

	if q.ResultKind() != clinq.Records {
		t.Fatalf("got result kind %v", q.ResultKind())
	}

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "alice",
			input: `[{"name":"Alice","active":true}]`,
			want:  "[{\"name\":\"Alice\"}]\n",
		},
		{
			name:  "empty",
			input: `[]`,
			want:  "[]\n",
		},
		{
			name:  "bob",
			input: `[{"name":"Bob","active":true}]`,
			want:  "[{\"name\":\"Bob\"}]\n",
		},
	}

	t.Run("sequential", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				assertQueryOutput(t, q, tt.input, tt.want)
			})
		}
	})

	// Share only the compiled query. Each run creates its own reader,
	// writer and JSON adapters.
	t.Run("concurrent", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				assertQueryOutput(t, q, tt.input, tt.want)
			})
		}
	})
}

func TestPublicSuccessfulEndCommitsRun(t *testing.T) {
	q, err := clinq.Compile("count()")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	src := clinqjson.NewSource(strings.NewReader("[]"), clinqjson.Array)
	// Cancel inside End so the timing is predictable. Once End returns
	// nil, the caller can rely on the result being complete.
	out := &cancellingEndOutput{cancel: cancel}

	err = q.Run(ctx, src, out)
	if err != nil {
		t.Fatalf("successful End should commit the run: %v", err)
	}

	if ctx.Err() != context.Canceled {
		t.Fatal("End did not cancel the caller")
	}

	if out.begins != 1 || out.ends != 1 ||
		out.kind != clinq.Value || out.values != 1 || out.value != int64(0) {
		t.Fatalf("unexpected output: %+v", out.collectingOutput)
	}
}

func TestUninitializedPublicQueries(t *testing.T) {
	var nilQuery *clinq.Query
	var zeroQuery clinq.Query

	for _, q := range []*clinq.Query{nilQuery, &zeroQuery} {
		if q.ResultKind() != 0 {
			t.Fatalf("got result kind %v, want zero", q.ResultKind())
		}

		src := clinqjson.NewSource(strings.NewReader("[]"), clinqjson.Auto)
		out := clinqjson.NewOutput(io.Discard, clinqjson.JSON)

		err := q.Run(context.Background(), src, out)
		if err == nil {
			t.Fatal("expected uninitialized query error")
		}
	}
}

func TestZeroFormats(t *testing.T) {
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	// Leave both formats at their zero values. The source should detect
	// JSON Lines and the output should still default to a JSON array.
	var inputFormat clinqjson.InputFormat
	var outputFormat clinqjson.OutputFormat
	var output bytes.Buffer

	src := clinqjson.NewSource(strings.NewReader("{\"age\":21}\n"), inputFormat)
	out := clinqjson.NewOutput(&output, outputFormat)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := "[{\"age\":21}]\n"
	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func assertQueryOutput(t *testing.T, q *clinq.Query, input, want string) {
	t.Helper()

	var output bytes.Buffer
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(&output, clinqjson.JSON)

	err := q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func waitForRun(t *testing.T, result <-chan error) error {
	t.Helper()

	select {
	case err := <-result:
		return err

	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Run")
		return nil
	}
}

func waitForSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()

	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for signal")
	}
}
