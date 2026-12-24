package json_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

type collectingOutput struct {
	kind  clinq.ResultKind
	items []clinq.Item
	ends  int
}

func (o *collectingOutput) Begin(ctx context.Context, kind clinq.ResultKind) error {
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
	return errors.New("unexpected value result")
}

type itemSource struct {
	items []clinq.Item
}

func (s *itemSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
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

type nilSliceReader []byte

func (nilSliceReader) Read([]byte) (int, error) {
	return 0, io.EOF
}

type nilSliceWriter []byte

func (nilSliceWriter) Write(data []byte) (int, error) {
	return len(data), nil
}

type trackingSource struct {
	started bool
}

func (s *trackingSource) Read(ctx context.Context, emit func(clinq.Item) error) error {
	s.started = true
	return nil
}

func FuzzPublicJSONRoundTrip(f *testing.F) {
	f.Add("Alice", int64(9007199254740993), math.Float64bits(2.0))
	f.Add("", int64(-1), math.Float64bits(math.Copysign(0, -1)))
	f.Add("é", int64(0), math.Float64bits(math.SmallestNonzeroFloat64))

	f.Fuzz(func(t *testing.T, name string, id int64, bits uint64) {
		if len(name) > 128 || !utf8.ValidString(name) {
			t.Skip()
		}

		score := math.Float64frombits(bits)
		if math.IsNaN(score) || math.IsInf(score, 0) {
			t.Skip()
		}

		encodedName, err := json.Marshal(name)
		if err != nil {
			t.Fatal(err)
		}

		number := strconv.FormatFloat(score, 'g', -1, 64)
		if !strings.ContainsAny(number, ".eE") {
			number += ".0"
		}

		record := fmt.Sprintf(
			`{"name":%s,"id":%d,"score":%s}`,
			encodedName,
			id,
			number,
		)

		inputs := []struct {
			name   string
			data   string
			format clinqjson.InputFormat
		}{
			{
				name:   "auto array",
				data:   "[" + record + "]",
				format: clinqjson.Auto,
			},
			{
				name:   "explicit array",
				data:   "[" + record + "]",
				format: clinqjson.Array,
			},
			{
				name:   "auto lines",
				data:   record + "\n",
				format: clinqjson.Auto,
			},
			{
				name:   "explicit lines",
				data:   record + "\n",
				format: clinqjson.Lines,
			},
		}

		outputs := []struct {
			name       string
			format     clinqjson.OutputFormat
			readFormat clinqjson.InputFormat
		}{
			{
				name:       "JSON",
				format:     clinqjson.JSON,
				readFormat: clinqjson.Array,
			},
			{
				name:       "JSONL",
				format:     clinqjson.JSONL,
				readFormat: clinqjson.Lines,
			},
		}

		q, err := clinq.Compile("where(true)")
		if err != nil {
			t.Fatal(err)
		}

		for _, input := range inputs {
			for _, output := range outputs {
				var buf bytes.Buffer

				src := clinqjson.NewSource(strings.NewReader(input.data), input.format)
				out := clinqjson.NewOutput(&buf, output.format)

				err = q.Run(context.Background(), src, out)
				if err != nil {
					t.Fatalf("%s to %s: %v", input.name, output.name, err)
				}
				if !strings.HasSuffix(buf.String(), "\n") {
					t.Fatalf("%s to %s: missing newline", input.name, output.name)
				}

				readBack := clinqjson.NewSource(bytes.NewReader(buf.Bytes()), output.readFormat)
				var records []clinq.Item

				err = readBack.Read(context.Background(), func(item clinq.Item) error {
					records = append(records, item)
					return nil
				})
				if err != nil {
					t.Fatalf("%s to %s readback: %v", input.name, output.name, err)
				}
				if len(records) != 1 {
					t.Fatalf("%s to %s: got %d records", input.name, output.name, len(records))
				}

				item := records[0]
				gotID, idOK := item["id"].(int64)
				gotScore, scoreOK := item["score"].(float64)

				if item["name"] != name || !idOK || gotID != id ||
					!scoreOK || math.Float64bits(gotScore) != bits {
					t.Fatalf("%s to %s: got %#v", input.name, output.name, item)
				}
			}
		}
	})
}

func TestCustomSourceWithJSONOutput(t *testing.T) {
	q, err := clinq.Compile("where(active).select(name)")
	if err != nil {
		t.Fatal(err)
	}

	src := &itemSource{
		items: []clinq.Item{
			{
				"name":   "Alice",
				"active": true,
			},
			{
				"name":   "Bob",
				"active": false,
			},
		},
	}

	var buf bytes.Buffer
	out := clinqjson.NewOutput(&buf, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := "{\"name\":\"Alice\"}\n"
	if buf.String() != want {
		t.Fatalf("got %q, want %q", buf.String(), want)
	}
}

func TestInvalidFormatsAndDemand(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		invalidOutput bool
		wantOutput    string
		wantError     string
	}{
		{
			name:       "zero record demand ignores input error",
			query:      "take(0)",
			wantOutput: "[]\n",
		},
		{
			name:       "zero value demand ignores input error",
			query:      "take(0).count()",
			wantOutput: "0\n",
		},
		{
			name:       "demanded input reports error",
			query:      "take(1)",
			wantOutput: "[",
			wantError:  "unknown JSON input format",
		},
		{
			name:          "invalid output stops before source starts",
			query:         "take(0)",
			invalidOutput: true,
			wantError:     "unknown JSON output format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile(tt.query)
			if err != nil {
				t.Fatal(err)
			}

			var buf bytes.Buffer
			var src clinq.Source
			var out clinq.Output
			tracked := &trackingSource{}

			if tt.invalidOutput {
				src = tracked
				out = clinqjson.NewOutput(&buf, clinqjson.OutputFormat(255))
			} else {
				src = clinqjson.NewSource(strings.NewReader("[]"), clinqjson.InputFormat(255))
				out = clinqjson.NewOutput(&buf, clinqjson.JSON)
			}

			err = q.Run(context.Background(), src, out)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("got error %v, want %q", err, tt.wantError)
				}
			}

			if buf.String() != tt.wantOutput {
				t.Fatalf("got output %q, want %q", buf.String(), tt.wantOutput)
			}

			if tt.invalidOutput && tracked.started {
				t.Fatal("source started after output Begin failed")
			}
		})
	}
}

func TestInvalidFormatsAreDeferred(t *testing.T) {
	src := clinqjson.NewSource(strings.NewReader("[]"), clinqjson.InputFormat(255))

	emitted := false
	err := src.Read(context.Background(), func(item clinq.Item) error {
		emitted = true
		return nil
	})

	if err == nil {
		t.Fatal("expected invalid input format error")
	}
	if emitted {
		t.Fatal("source emitted a record")
	}

	var buf bytes.Buffer
	out := clinqjson.NewOutput(&buf, clinqjson.OutputFormat(255))

	err = out.Begin(context.Background(), clinq.Records)
	if err == nil {
		t.Fatal("expected invalid output format error")
	}

	if buf.Len() != 0 {
		t.Fatalf("unexpected output: %q", buf.String())
	}
}

func TestJSONSourceWithCustomOutput(t *testing.T) {
	q, err := clinq.Compile("where(active).select(name, age)")
	if err != nil {
		t.Fatal(err)
	}

	input := `[
        {"name":"Alice","age":32,"active":true},
        {"name":"Bob","age":17,"active":false}
    ]`

	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := &collectingOutput{}

	err = q.Run(context.Background(), src, out)
	if err != nil {
		t.Fatal(err)
	}

	want := []clinq.Item{
		{"name": "Alice", "age": int64(32)},
	}

	if out.kind != clinq.Records {
		t.Fatalf("got result kind %v, want %v", out.kind, clinq.Records)
	}

	if !reflect.DeepEqual(out.items, want) {
		t.Fatalf("got items %#v, want %#v", out.items, want)
	}

	if out.ends != 1 {
		t.Fatalf("got %d End calls, want 1", out.ends)
	}
}

func TestNilNonPointerIOEndpoints(t *testing.T) {
	var reader nilSliceReader
	src := clinqjson.NewSource(reader, clinqjson.Auto)

	err := src.Read(context.Background(), func(item clinq.Item) error {
		t.Fatal("unexpected record")
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}

	var writer nilSliceWriter
	out := clinqjson.NewOutput(writer, clinqjson.JSON)

	err = out.Begin(context.Background(), clinq.Records)
	if err != nil {
		t.Fatal(err)
	}

	err = out.End(context.Background())
	if err != nil {
		t.Fatal(err)
	}
}

func TestPublicFormats(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		in     clinqjson.InputFormat
		out    clinqjson.OutputFormat
		expect string
	}{
		{
			name:   "zero values",
			input:  `[{"age":21}]`,
			expect: "[{\"age\":21}]\n",
		},
		{
			name:   "explicit array to JSONL",
			input:  `[{"age":21}]`,
			in:     clinqjson.Array,
			out:    clinqjson.JSONL,
			expect: "{\"age\":21}\n",
		},
		{
			name:   "explicit lines to JSON",
			input:  "{\"age\":21}\n",
			in:     clinqjson.Lines,
			out:    clinqjson.JSON,
			expect: "[{\"age\":21}]\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := clinq.Compile("take(1)")
			if err != nil {
				t.Fatal(err)
			}

			var buf bytes.Buffer
			src := clinqjson.NewSource(strings.NewReader(tt.input), tt.in)
			out := clinqjson.NewOutput(&buf, tt.out)

			err = q.Run(context.Background(), src, out)
			if err != nil {
				t.Fatal(err)
			}

			if buf.String() != tt.expect {
				t.Fatalf("got %q, want %q", buf.String(), tt.expect)
			}
		})
	}
}

func TestTypedNilReader(t *testing.T) {
	var reader *strings.Reader
	src := clinqjson.NewSource(reader, clinqjson.Auto)

	emitted := false
	err := src.Read(context.Background(), func(item clinq.Item) error {
		emitted = true
		return nil
	})

	if err == nil || !strings.Contains(err.Error(), "JSON reader is nil") {
		t.Fatalf("got %v, want nil reader error", err)
	}

	if emitted {
		t.Fatal("source emitted a record")
	}
}

func TestTypedNilWriter(t *testing.T) {
	var writer *bytes.Buffer
	out := clinqjson.NewOutput(writer, clinqjson.JSON)
	ctx := context.Background()

	checks := []struct {
		name string
		run  func() error
	}{
		{
			name: "Begin",
			run: func() error {
				return out.Begin(ctx, clinq.Records)
			},
		},
		{
			name: "WriteItem",
			run: func() error {
				return out.WriteItem(ctx, clinq.Item{})
			},
		},
		{
			name: "WriteValue",
			run: func() error {
				return out.WriteValue(ctx, nil)
			},
		},
		{
			name: "End",
			run: func() error {
				return out.End(ctx)
			},
		},
	}

	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			err := check.run()
			if err == nil || !strings.Contains(err.Error(), "JSON writer is nil") {
				t.Fatalf("got %v, want nil writer error", err)
			}
		})
	}

	q, err := clinq.Compile("take(0)")
	if err != nil {
		t.Fatal(err)
	}

	src := &trackingSource{}
	err = q.Run(ctx, src, out)
	if err == nil || src.started {
		t.Fatalf("got error %v and source started %t", err, src.started)
	}
}
