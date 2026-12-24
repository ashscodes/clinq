package clinq_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

type failingDiagnosticOutput struct {
	at  string
	err error
}

func (o *failingDiagnosticOutput) Begin(ctx context.Context, kind clinq.ResultKind) error {
	if o.at == "begin" {
		return o.err
	}
	return nil
}

func (o *failingDiagnosticOutput) End(ctx context.Context) error {
	if o.at == "end" {
		return o.err
	}
	return nil
}

func (o *failingDiagnosticOutput) WriteItem(ctx context.Context, item clinq.Item) error {
	if o.at == "item" {
		return o.err
	}
	return nil
}

func (o *failingDiagnosticOutput) WriteValue(ctx context.Context, value any) error {
	if o.at == "value" {
		return o.err
	}
	return nil
}

type failingDiagnosticSource struct {
	err error
}

func (s failingDiagnosticSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	return s.err
}

type failOnceArrayReader struct {
	prefix   *strings.Reader
	suffix   *strings.Reader
	cause    error
	withData bool
	failed   bool
}

func (r *failOnceArrayReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	if r.prefix.Len() > 0 {
		n, err := r.prefix.Read(p)
		if r.prefix.Len() == 0 && r.withData {
			r.failed = true
			return n, r.cause
		}
		return n, err
	}

	if !r.failed {
		r.failed = true
		return 0, r.cause
	}

	return r.suffix.Read(p)
}

func TestCompileArityDiagnostic(t *testing.T) {
	_, err := clinq.Compile("take(0).count(1)")

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	want := clinq.Span{
		Start: clinq.Position{
			Offset: 8,
			Line:   1,
			Column: 9,
		},
		End: clinq.Position{
			Offset: 13,
			Line:   1,
			Column: 14,
		},
	}

	if diagnostic.Phase != clinq.PhaseCompile ||
		diagnostic.Stage != "count" ||
		diagnostic.StageIndex != 2 ||
		diagnostic.Span == nil ||
		*diagnostic.Span != want {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}
}

func TestCompileDiagnostics(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		phase      clinq.Phase
		span       clinq.Span
		stage      string
		stageIndex int
	}{
		{
			name:  "lex",
			query: "where(@)",
			phase: clinq.PhaseLex,
			span: clinq.Span{
				Start: clinq.Position{
					Offset: 6,
					Line:   1,
					Column: 7,
				},
				End: clinq.Position{
					Offset: 7,
					Line:   1,
					Column: 8,
				},
			},
		},
		{
			name:  "parse",
			query: "where(age > )",
			phase: clinq.PhaseParse,
			span: clinq.Span{
				Start: clinq.Position{
					Offset: 12,
					Line:   1,
					Column: 13,
				},
				End: clinq.Position{
					Offset: 13,
					Line:   1,
					Column: 14,
				},
			},
		},
		{
			name:       "compile",
			query:      "take(0).where(unknown())",
			phase:      clinq.PhaseCompile,
			stage:      "where",
			stageIndex: 2,
			span: clinq.Span{
				Start: clinq.Position{
					Offset: 14,
					Line:   1,
					Column: 15,
				},
				End: clinq.Position{
					Offset: 21,
					Line:   1,
					Column: 22,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile(tt.query)
			if err == nil || q != nil {
				t.Fatalf("got query %v, error %v", q, err)
			}

			var diagnostic *clinq.Diagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("got %T, want *clinq.Diagnostic", err)
			}

			if diagnostic.Phase != tt.phase ||
				diagnostic.Stage != tt.stage ||
				diagnostic.StageIndex != tt.stageIndex {
				t.Fatalf("unexpected diagnostic: %+v", diagnostic)
			}

			if diagnostic.Span == nil || *diagnostic.Span != tt.span {
				t.Fatalf("got span %+v, want %+v", diagnostic.Span, tt.span)
			}

			if !strings.HasPrefix(err.Error(), string(tt.phase)+": ") {
				t.Fatalf("unexpected error message: %v", err)
			}

			if errors.Unwrap(diagnostic) == nil {
				t.Fatal("expected underlying error")
			}
		})
	}
}

func TestJSONArrayDiagnosticLocation(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantRecord int64
	}{
		{
			name:       "invalid first record",
			input:      `[{"age":}]`,
			wantRecord: 1,
		},
		{
			name:       "invalid second record",
			input:      `[{"age":1},{"age":}]`,
			wantRecord: 2,
		},
		{
			name:       "out-of-range number in second record",
			input:      `[{"age":1},{"age":9223372036854775808}]`,
			wantRecord: 2,
		},
		{
			name:       "missing closing delimiter",
			input:      `[{"age":1}`,
			wantRecord: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile("take(10)")
			if err != nil {
				t.Fatal(err)
			}

			src := clinqjson.NewSource(strings.NewReader(tt.input), clinqjson.Array)
			out := &recordingOutput{}

			err = q.Run(context.Background(), src, out)

			var diagnostic *clinq.Diagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("got %v, want diagnostic", err)
			}

			if diagnostic.Phase != clinq.PhaseInput ||
				diagnostic.InputRecord != tt.wantRecord ||
				diagnostic.InputLine != 0 {
				t.Fatalf("unexpected diagnostic: %+v", diagnostic)
			}

			if out.ended {
				t.Fatal("output ended after input failure")
			}
		})
	}
}

func TestJSONArrayPreservesEmitError(t *testing.T) {
	cause := errors.New("emit failed")
	src := clinqjson.NewSource(strings.NewReader(`[{"age":1}]`), clinqjson.Array)

	err := src.Read(context.Background(), func(item clinq.Item) error {
		return cause
	})

	if err != cause {
		t.Fatalf("got %v, want original emit error", err)
	}
}

func TestJSONArrayReaderErrorPreservesCause(t *testing.T) {
	cause := errors.New("reader failed")
	reader := &joinedEOFReader{
		data: []byte(`[{"age":1},{"age":`),
		err:  cause,
	}

	q, err := clinq.Compile("take(10)")
	if err != nil {
		t.Fatal(err)
	}

	src := clinqjson.NewSource(reader, clinqjson.Array)
	err = q.Run(context.Background(), src, &recordingOutput{})

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseInput ||
		diagnostic.InputRecord != 2 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}

	if !errors.Is(err, cause) {
		t.Fatalf("reader cause not preserved: %v", err)
	}
}

func TestJSONArrayReaderFailureCannotBeBypassed(t *testing.T) {
	cause := errors.New("reader failure")
	tests := []struct {
		name   string
		prefix string
		suffix string
	}{
		{"before closing", `[{} `, `]`},
		{"after record", "[{}", `]`},
		{"between records", `[{},`, `{}]`},
	}
	formats := []struct {
		name   string
		format clinqjson.InputFormat
	}{
		{"array", clinqjson.Array},
		{"auto", clinqjson.Auto},
	}
	failures := []struct {
		name     string
		withData bool
	}{
		{"error alone", false},
		{"error with data", true},
	}

	for _, tt := range tests {
		for _, format := range formats {
			for _, failure := range failures {
				t.Run(tt.name+"/"+format.name+"/"+failure.name, func(t *testing.T) {
					reader := &failOnceArrayReader{
						prefix:   strings.NewReader(tt.prefix),
						suffix:   strings.NewReader(tt.suffix),
						cause:    cause,
						withData: failure.withData,
					}

					query, err := clinq.Compile("count()")
					if err != nil {
						t.Fatal(err)
					}

					output := &valueRecordingOutput{}
					src := clinqjson.NewSource(reader, format.format)
					err = query.Run(context.Background(), src, output)
					if !errors.Is(err, cause) {
						t.Fatalf("got %v, want reader failure", err)
					}

					var diagnostic *clinq.Diagnostic
					if !errors.As(err, &diagnostic) {
						t.Fatalf("got %v, want diagnostic", err)
					}

					if diagnostic.Phase != clinq.PhaseInput ||
						diagnostic.InputRecord != 2 {
						t.Fatalf("unexpected diagnostic: %+v", diagnostic)
					}

					if output.writes != 0 || output.ended {
						t.Fatal("output completed after reader failure")
					}
				})
			}
		}
	}
}

func TestJSONAutoDetectionDiagnosticLine(t *testing.T) {
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	src := clinqjson.NewSource(strings.NewReader("\n \n?"), clinqjson.Auto)
	err = q.Run(context.Background(), src, &recordingOutput{})

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseInput ||
		diagnostic.InputLine != 3 ||
		diagnostic.InputRecord != 0 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}
}

func TestJSONLinesDiagnosticLocation(t *testing.T) {
	input := "\n{\"age\":1}\n\n{\"age\":}\n"
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)

	q, err := clinq.Compile("take(10)")
	if err != nil {
		t.Fatal(err)
	}

	err = q.Run(context.Background(), src, &recordingOutput{})

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseInput ||
		diagnostic.InputRecord != 2 ||
		diagnostic.InputLine != 4 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}
}

func TestJSONLinesPreservesEmitError(t *testing.T) {
	cause := errors.New("emit failed")
	src := clinqjson.NewSource(strings.NewReader("{\"age\":1}\n"), clinqjson.Lines)

	err := src.Read(context.Background(), func(item clinq.Item) error {
		return cause
	})

	if err != cause {
		t.Fatalf("got %v, want original emit error", err)
	}
}

func TestJSONLinesReaderErrorLocation(t *testing.T) {
	cause := errors.New("reader failed")
	reader := &joinedEOFReader{
		data: []byte("\n{\"age\":1}\n"),
		err:  cause,
	}

	src := clinqjson.NewSource(reader, clinqjson.Lines)

	q, err := clinq.Compile("take(10)")
	if err != nil {
		t.Fatal(err)
	}

	err = q.Run(context.Background(), src, &recordingOutput{})

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseInput ||
		diagnostic.InputRecord != 0 ||
		diagnostic.InputLine != 3 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}

	if !errors.Is(err, cause) {
		t.Fatalf("reader cause not preserved: %v", err)
	}
}

func TestRunCancellationPreservesCause(t *testing.T) {
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = q.Run(ctx, sliceSource{}, &recordingOutput{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context cancellation", err)
	}
}

func TestRunEvaluationDiagnostic(t *testing.T) {
	q, err := clinq.Compile("where(active).select(score)")
	if err != nil {
		t.Fatal(err)
	}

	src := sliceSource{items: []clinq.Item{
		{"active": false},
		{"active": true},
	}}

	out := &recordingOutput{}

	err = q.Run(context.Background(), src, out)

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	if diagnostic.Phase != clinq.PhaseEvaluate ||
		diagnostic.Stage != "select" ||
		diagnostic.StageIndex != 2 ||
		diagnostic.Record != 1 {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}

	want := clinq.Span{
		Start: clinq.Position{
			Offset: 21,
			Line:   1,
			Column: 22,
		},
		End: clinq.Position{
			Offset: 26,
			Line:   1,
			Column: 27,
		},
	}

	if diagnostic.Span == nil || *diagnostic.Span != want {
		t.Fatalf("got span %+v, want %+v", diagnostic.Span, want)
	}

	if diagnostic.InputRecord != 0 || diagnostic.InputLine != 0 {
		t.Fatalf("unexpected input location: %+v", diagnostic)
	}
}

func TestRunInputDiagnosticPreservesCause(t *testing.T) {
	cause := errors.New("source failed")
	q, err := clinq.Compile("take(1)")
	if err != nil {
		t.Fatal(err)
	}

	err = q.Run(context.Background(),
		failingDiagnosticSource{err: cause},
		&recordingOutput{})

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) || diagnostic.Phase != clinq.PhaseInput {
		t.Fatalf("got %v, want input diagnostic", err)
	}

	if !errors.Is(err, cause) {
		t.Fatalf("error does not preserve cause: %v", err)
	}
}

func TestRunInvalidKeyAfterFilterDiagnostic(t *testing.T) {
	q, err := clinq.Compile("where(active).minBy(score)")
	if err != nil {
		t.Fatal(err)
	}

	src := sliceSource{items: []clinq.Item{
		{"active": false},
		{"active": true, "score": true},
	}}

	out := &valueRecordingOutput{}

	err = q.Run(context.Background(), src, out)

	var diagnostic *clinq.Diagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("got %v, want diagnostic", err)
	}

	want := clinq.Span{
		Start: clinq.Position{
			Offset: 14,
			Line:   1,
			Column: 15,
		},
		End: clinq.Position{
			Offset: 26,
			Line:   1,
			Column: 27,
		},
	}

	if diagnostic.Phase != clinq.PhaseEvaluate ||
		diagnostic.Stage != "minBy" ||
		diagnostic.StageIndex != 2 ||
		diagnostic.Record != 1 ||
		diagnostic.Span == nil ||
		*diagnostic.Span != want {
		t.Fatalf("unexpected diagnostic: %+v", diagnostic)
	}

	if out.writes != 0 || out.ended {
		t.Fatal("output completed after invalid key")
	}
}

func TestRunOutputDiagnosticPreservesCause(t *testing.T) {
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
			cause := errors.New("output failed")
			q, err := clinq.Compile(tt.query)
			if err != nil {
				t.Fatal(err)
			}

			src := sliceSource{
				items: []clinq.Item{
					{"age": int64(21)},
				},
			}

			out := &failingDiagnosticOutput{at: tt.at, err: cause}

			err = q.Run(context.Background(), src, out)

			var diagnostic *clinq.Diagnostic
			if !errors.As(err, &diagnostic) || diagnostic.Phase != clinq.PhaseOutput {
				t.Fatalf("got %v, want output diagnostic", err)
			}

			if !errors.Is(err, cause) {
				t.Fatalf("error does not preserve cause: %v", err)
			}
		})
	}
}
