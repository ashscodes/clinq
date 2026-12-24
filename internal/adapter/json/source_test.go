package json

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	stdjson "encoding/json"

	"github.com/ashscodes/clinq/internal/core"
)

type arrayLookaheadReader struct {
	reads    int
	sentinel error
}

func (r *arrayLookaheadReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	r.reads++
	if r.reads == 1 {
		return copy(data, []byte("[{}")), nil
	}
	return 0, r.sentinel
}

// chunkedErrorReader reports its error only once, either with the last bytes
// or on the next read. A decoder that misses it will see only EOF.
type chunkedErrorReader struct {
	data                  []byte
	offset                int
	chunkSize             int
	err                   error
	finalErrorWithData    bool
	finalErrorWasReturned bool
}

func (r *chunkedErrorReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.offset < len(r.data) {
		n := min(len(data), r.chunkSize, len(r.data)-r.offset)
		copy(data, r.data[r.offset:r.offset+n])
		r.offset += n
		if r.offset == len(r.data) && r.finalErrorWithData && r.err != nil {
			r.finalErrorWasReturned = true
			return n, r.err
		}
		return n, nil
	}

	if r.err != nil && !r.finalErrorWasReturned {
		r.finalErrorWasReturned = true
		return 0, r.err
	}
	return 0, io.EOF
}

type dataAndErrorReader struct {
	data []byte
	err  error
	read bool
}

func (r *dataAndErrorReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.read {
		return 0, io.EOF
	}

	r.read = true
	n := copy(data, r.data)
	return n, r.err
}

// sourceGateReader supplies the first part of the input, then signals when the
// decoder asks for more. The test controls when the rest becomes available.
type sourceGateReader struct {
	initial         []byte
	initialOffset   int
	release         chan struct{}
	remainder       []byte
	remainderOffset int
	waiting         chan struct{}
}

func (r *sourceGateReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}

	if r.initialOffset < len(r.initial) {
		n := copy(data, r.initial[r.initialOffset:])
		r.initialOffset += n
		return n, nil
	}

	select {
	case r.waiting <- struct{}{}:
	default:
	}

	<-r.release

	if r.remainderOffset < len(r.remainder) {
		n := copy(data, r.remainder[r.remainderOffset:])
		r.remainderOffset += n
		return n, nil
	}
	return 0, io.EOF
}

func BenchmarkSourceNestedNormalization(b *testing.B) {
	const record = `{"id":9007199254740993,"profile":{"name":"Ada","flags":[true,false,null],"scores":[1,2.5,3e4]},"events":[{"kind":"view","meta":{"path":"/a"}},{"kind":"click","meta":{"path":"/b"}}]}`

	input := []byte("[" + strings.Repeat(record+",", 99) + record + "]")

	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(input)))

	for b.Loop() {
		source := NewSource(bytes.NewReader(input), Array)
		err := source.Read(ctx, func(core.Item) error {
			return nil
		})

		if err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzJSONReaderChunks(f *testing.F) {
	f.Add("short", uint16(1), uint8(0), uint8(0))
	f.Add(strings.Repeat("y", 4096), uint16(4095), uint8(1), uint8(1))
	f.Add(strings.Repeat("x", 4096), uint16(8192), uint8(2), uint8(0))

	f.Fuzz(func(t *testing.T, value string, chunkSizeInput uint16, failureKind, formatKind uint8) {
		if len(value) > 4096 {
			t.Skip()
		}

		encodedValue, err := stdjson.Marshal(value)
		if err != nil {
			t.Fatalf("encoding fuzz string: %v", err)
		}

		var wantValue string
		err = stdjson.Unmarshal(encodedValue, &wantValue)
		if err != nil {
			t.Fatalf("decoding encoded fuzz string: %v", err)
		}

		data := append([]byte(`[{"before":1},{"value":`), encodedValue...)
		data = append(data, '}', ']')

		chunkSize := int(chunkSizeInput)
		if chunkSize == 0 {
			chunkSize = 1
		}

		if chunkSize > 8192 {
			chunkSize = 8192
		}

		format := Auto
		if formatKind%2 != 0 {
			format = Array
		}

		readerErr := errors.New("injected reader failure")
		var finalErr error

		switch failureKind % 3 {
		case 0:
			finalErr = io.EOF

		case 1:
			finalErr = readerErr

		case 2:
			finalErr = errors.Join(io.EOF, readerErr)
		}

		want := []core.Item{
			{"before": int64(1)},
			{"value": wantValue},
		}

		var deliveryResults [2][]core.Item

		for i, finalErrorWithData := range []bool{false, true} {
			reader := &chunkedErrorReader{
				data:               data,
				chunkSize:          chunkSize,
				err:                finalErr,
				finalErrorWithData: finalErrorWithData,
			}

			var got []core.Item
			err := NewSource(reader, format).Read(t.Context(), func(item core.Item) error {
				got = append(got, item)
				return nil
			})

			if failureKind%3 == 0 {
				if err != nil {
					t.Fatalf("bare EOF returned error %v", err)
				}
			} else if !errors.Is(err, readerErr) {
				t.Fatalf("got error %v, want reader failure %v", err, readerErr)
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got records %#v, want %#v", got, want)
			}
			deliveryResults[i] = got
		}

		if !reflect.DeepEqual(deliveryResults[0], deliveryResults[1]) {
			t.Fatalf("final-byte and separate-read errors differed: %#v vs %#v",
				deliveryResults[0],
				deliveryResults[1])
		}
	})
}

func FuzzJSONSource(f *testing.F) {
	seeds := []struct {
		format InputFormat
		input  string
	}{
		{Auto, `{"id":1}`},
		{Array, `[{"id":1}]`},
		{Array, `[{"id":`},
		{Array, `[{}] trailing`},
		{Lines, "{\"id\":1}\n{malformed}\n"},
		{Array, `[{"id":9223372036854775807},{"id":-9223372036854775808}]`},
		{Lines, "{\"id\":9223372036854775807}\n{\"id\":-9223372036854775808}\n"},
	}

	for _, seed := range seeds {
		f.Add(byte(seed.format), []byte(seed.input))
	}

	f.Fuzz(func(t *testing.T, formatByte byte, input []byte) {
		if len(input) > 64*1024 {
			t.Skip()
		}

		format := InputFormat(formatByte % 3)
		source := NewSource(bytes.NewReader(input), format)

		_ = source.Read(t.Context(), func(item core.Item) error {
			if item == nil {
				t.Fatal("source emitted a nil record")
			}

			for key, value := range item {
				if !isCanonicalJSONValue(value) {
					t.Fatalf("field %q has non-canonical value %T", key, value)
				}
			}
			return nil
		})
	})
}

func TestArrayPreservesFinalReaderErrorsAcrossChunkedReads(t *testing.T) {
	readerErr := errors.New("underlying reader failure")
	// Make the record larger than the biggest chunk so every case needs
	// several reads. The complete record should arrive even when the last read
	// also reports an error.
	value := strings.Repeat("x", 9000)
	data := []byte(`[{"id":"` + value + `"}]`)
	want := []core.Item{{"id": value}}

	formats := []struct {
		name   string
		format InputFormat
	}{
		{
			name:   "auto",
			format: Auto,
		},
		{
			name:   "array",
			format: Array,
		},
	}

	failures := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{
			name: "EOF",
			err:  io.EOF,
		},
		{
			name:    "sentinel",
			err:     readerErr,
			wantErr: true,
		},
		{
			name:    "joined EOF and sentinel",
			err:     errors.Join(io.EOF, readerErr),
			wantErr: true,
		},
	}

	for _, format := range formats {
		for _, chunkSize := range []int{1, 4096, 8192} {
			for _, finalErrorWithData := range []bool{false, true} {
				for _, failure := range failures {
					name := fmt.Sprintf(
						"%s/chunk-%d/final-error-with-data-%t/%s",
						format.name,
						chunkSize,
						finalErrorWithData,
						failure.name)

					t.Run(name, func(t *testing.T) {
						reader := &chunkedErrorReader{
							data:               data,
							chunkSize:          chunkSize,
							err:                failure.err,
							finalErrorWithData: finalErrorWithData,
						}

						var got []core.Item
						err := NewSource(reader, format.format).Read(
							t.Context(),
							func(item core.Item) error {
								got = append(got, item)
								return nil
							})

						if failure.wantErr {
							if !errors.Is(err, readerErr) {
								t.Fatalf("got error %v, want reader failure %v", err, readerErr)
							}
						} else if err != nil {
							t.Fatalf("got error %v, want nil", err)
						}

						if !reflect.DeepEqual(got, want) {
							t.Fatalf("got records %#v, want %#v", got, want)
						}
					})
				}
			}
		}
	}
}

func TestArrayReadChecksCancellationBeforeLookahead(t *testing.T) {
	// The first read ends just after the object. Checking for another array
	// element would require a second read, which could block after
	// cancellation.
	sentinel := errors.New("unexpected second read")
	reader := &arrayLookaheadReader{sentinel: sentinel}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	emitted := 0
	err := NewSource(reader, Array).Read(ctx, func(core.Item) error {
		emitted++
		cancel()
		return nil
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}

	if reader.reads != 1 {
		t.Fatalf("got %d reads, want 1", reader.reads)
	}

	if emitted != 1 {
		t.Fatalf("got %d emissions, want 1", emitted)
	}
}

func TestSourceAutoDetection(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		want      []core.Item
		wantError bool
	}{
		{name: "empty"},
		{
			name:  "whitespace only",
			input: " \t\r\n",
		},
		{
			name:  "empty array",
			input: " [] ",
		},
		{
			name:  "single object",
			input: `{"id":1}`,
			want: []core.Item{
				{"id": int64(1)},
			},
		},
		{
			name:      "NUL byte",
			input:     "\x00",
			wantError: true,
		},
		{
			name:      "BOM",
			input:     "\xef\xbb\xbf[]",
			wantError: true,
		},
		{
			name:      "primitive",
			input:     "true",
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), Auto)

			var got []core.Item
			err := src.Read(t.Context(), func(item core.Item) error {
				got = append(got, item)
				return nil
			})

			if tt.wantError {
				if err == nil {
					t.Fatal("expected input error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestSourceCancellationReleasesGatedRead(t *testing.T) {
	tests := []struct {
		name      string
		initial   string
		remainder string
	}{
		{
			name:      "array",
			initial:   `[{"id":1},`,
			remainder: `{"id":2}]`,
		},
		{
			name:      "JSONL",
			initial:   "{\"id\":1}\n",
			remainder: "{\"id\":2}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

			reader := &sourceGateReader{
				initial:   []byte(tt.initial),
				remainder: []byte(tt.remainder),
				release:   make(chan struct{}),
				waiting:   make(chan struct{}, 1),
			}

			emitted := make(chan core.Item, 2)
			done := make(chan error, 1)

			go func() {
				err := NewSource(reader, Auto).Read(ctx, func(item core.Item) error {
					emitted <- item
					return nil
				})
				done <- err
			}()

			gateOpen := false
			readerJoined := false
			openGate := func() {
				if gateOpen {
					return
				}

				close(reader.release)
				gateOpen = true
			}

			defer func() {
				cancel()
				openGate()

				if readerJoined {
					return
				}

				select {
				case <-done:
				case <-time.After(time.Second):
					t.Error("source reader did not stop")
				}
			}()

			select {
			case <-emitted:

			case err := <-done:
				readerJoined = true
				t.Fatalf("source returned before the first record: %v", err)

			case <-ctx.Done():
				t.Fatalf("timed out waiting for first record: %v", ctx.Err())
			}

			select {
			case <-reader.waiting:

			case err := <-done:
				readerJoined = true
				t.Fatalf("source returned before waiting for input: %v", err)

			case <-ctx.Done():
				t.Fatalf("source did not wait for input: %v", ctx.Err())
			}

			// Cancelling the context alone cannot unblock this reader. Release
			// it so the source can observe cancellation before passing on
			// another record.
			cancel()
			openGate()

			select {
			case err := <-done:
				readerJoined = true
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("got error %v, want context.Canceled", err)
				}

				select {
				case item := <-emitted:
					t.Fatalf("source emitted a record after cancellation: %#v", item)
				default:
				}

			case <-time.After(time.Second):
				t.Fatal("source did not stop after the gated read was released")
			}
		})
	}
}

func TestSourceDoesNotEmitIncompleteMultilineJSONLObject(t *testing.T) {
	input := `{
"id":1
}
`
	src := NewSource(strings.NewReader(input), Lines)

	var got []core.Item
	err := src.Read(t.Context(), func(item core.Item) error {
		got = append(got, item)
		return nil
	})

	if err == nil {
		t.Fatal("expected malformed JSONL error")
	}

	if len(got) != 0 {
		t.Fatalf("got emitted records %#v, want none", got)
	}
}

func TestSourceEquivalentFormats(t *testing.T) {
	const (
		first  = `{"id":9007199254740993,"data":{"values":[1,2.5,null]}}`
		second = `{"id":-9223372036854775808,"active":true}`
		third  = `{"id":9223372036854775807}`
	)

	want := []core.Item{
		{
			"id": int64(9007199254740993),
			"data": map[string]any{
				"values": []any{
					int64(1),
					float64(2.5),
					nil,
				},
			},
		},
		{
			"id":     int64(-9223372036854775808),
			"active": true,
		},
		{"id": int64(9223372036854775807)},
	}

	for _, tt := range []struct {
		name  string
		input string
	}{
		{"array", " [\n" + first + ",\n" + second + ",\n" + third + "\n]"},
		{"lines", "\r\n" + first + "\r\n\n" + second + "\r\n" + third},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), Auto)

			var got []core.Item
			err := src.Read(t.Context(), func(item core.Item) error {
				got = append(got, item)
				return nil
			})

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestSourceKeepsPreviouslyEmittedNestedRecords(t *testing.T) {
	input := `[{"id":1,"nested":{"values":[{"n":2}]}},{"id":3,"nested":{"values":[{"n":4}]}}]`

	// Keep the first record without copying it. Reusing its nested maps or
	// slices for the second record would change what the caller sees.
	var first core.Item
	emitted := 0
	err := NewSource(strings.NewReader(input), Array).Read(
		t.Context(),
		func(item core.Item) error {
			emitted++
			if emitted == 1 {
				first = item
			}
			return nil
		})

	if err != nil {
		t.Fatal(err)
	}

	if emitted != 2 {
		t.Fatalf("got %d records, want 2", emitted)
	}

	want := core.Item{
		"id": int64(1),
		"nested": map[string]any{
			"values": []any{
				map[string]any{
					"n": int64(2),
				},
			},
		},
	}

	if !reflect.DeepEqual(first, want) {
		t.Fatalf("first record changed: got %#v, want %#v", first, want)
	}
}

func TestSourceLineNumbersIncludeDetectionWhitespace(t *testing.T) {
	input := "\r\n" +
		`{"id":1}` +
		"\r\n\n" +
		`{"id":`

	src := NewSource(strings.NewReader(input), Auto)

	var got []core.Item
	err := src.Read(t.Context(), func(item core.Item) error {
		got = append(got, item)
		return nil
	})

	if err == nil {
		t.Fatal("expected malformed JSONL error")
	}

	if !strings.Contains(err.Error(), "line 4") {
		t.Fatalf("got error %v, want line 4", err)
	}

	if !reflect.DeepEqual(got, []core.Item{{"id": int64(1)}}) {
		t.Fatalf("got emitted records %#v", got)
	}
}

func TestSourcePreservesJoinedEOFReaderErrors(t *testing.T) {
	// An error can include both EOF and a reader failure. Treating every match
	// for EOF as success would hide that failure.
	readerErr := errors.New("underlying reader failure")

	tests := []struct {
		name   string
		format InputFormat
		data   []byte
	}{
		{
			name:   "auto detection",
			format: Auto,
		},
		{
			name:   "array tail",
			format: Array,
			data:   []byte(`[]`),
		},
		{
			name:   "JSONL final read",
			format: Lines,
			data:   []byte("{\"id\":1}\n"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &dataAndErrorReader{
				data: tt.data,
				err:  errors.Join(io.EOF, readerErr),
			}

			err := NewSource(reader, tt.format).Read(
				t.Context(),
				func(core.Item) error { return nil })

			if !errors.Is(err, readerErr) {
				t.Fatalf("got error %v, want it to preserve %v", err, readerErr)
			}
		})
	}
}

func TestSourceProcessesFinalJSONLRecordWithEOF(t *testing.T) {
	reader := &dataAndErrorReader{
		data: []byte(`{"id":1}`),
		err:  io.EOF,
	}

	var got []core.Item
	err := NewSource(reader, Lines).Read(t.Context(), func(item core.Item) error {
		got = append(got, item)
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}

	want := []core.Item{{"id": int64(1)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got records %#v, want %#v", got, want)
	}
}

func TestSourcePropagatesEmitError(t *testing.T) {
	wantErr := errors.New("stop reading")

	for _, tt := range []struct {
		name   string
		format InputFormat
		input  string
	}{
		{
			name:   "array",
			format: Array,
			input:  `[{"id":1},{"id":2}]`,
		},
		{
			name:   "lines",
			format: Lines,
			input:  "{\"id\":1}\n{\"id\":2}\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), tt.format)
			emitted := 0

			err := src.Read(t.Context(), func(core.Item) error {
				emitted++
				return wantErr
			})

			if !errors.Is(err, wantErr) {
				t.Fatalf("got error %v, want %v", err, wantErr)
			}

			if emitted != 1 {
				t.Fatalf("got %d emitted records, want 1", emitted)
			}
		})
	}
}

func TestSourcePropagatesReaderErrorWithData(t *testing.T) {
	wantErr := errors.New("injected reader failure")
	reader := &dataAndErrorReader{
		data: []byte(`{"id":1}`),
		err:  wantErr,
	}

	var got []core.Item
	err := NewSource(reader, Lines).Read(t.Context(), func(item core.Item) error {
		got = append(got, item)
		return nil
	})

	if !errors.Is(err, wantErr) {
		t.Fatalf("got error %v, want %v", err, wantErr)
	}

	if len(got) != 0 {
		t.Fatalf("got records %#v, want none after a reader failure", got)
	}
}

func TestSourceReadsLongJSONLine(t *testing.T) {
	longValue := strings.Repeat("x", 70*1024)
	input := `{"text":"` + longValue + `"}`

	src := NewSource(strings.NewReader(input), Lines)

	var got core.Item
	err := src.Read(t.Context(), func(item core.Item) error {
		got = item
		return nil
	})

	if err != nil {
		t.Fatal(err)
	}

	if got["text"] != longValue {
		t.Fatalf("got text length %d, want %d", len(got["text"].(string)), len(longValue))
	}
}

func TestSourceRejectsInvalidInputShapes(t *testing.T) {
	tests := []struct {
		name   string
		format InputFormat
		input  string
	}{
		{
			name:   "array format rejects an object",
			format: Array,
			input:  `{"id":1}`,
		},
		{
			name:   "lines format rejects an array",
			format: Lines,
			input:  `[{"id":1}]`,
		},
		{
			name:   "array rejects trailing data",
			format: Array,
			input:  `[] {}`,
		},
		{
			name:   "lines rejects multiple values on one line",
			format: Lines,
			input:  `{"id":1} {"id":2}`,
		},
		{
			name:   "lines rejects trailing junk",
			format: Lines,
			input:  `{"id":1} trailing`,
		},
		{
			name:   "array rejects null record",
			format: Array,
			input:  `[null]`,
		},
		{
			name:   "array rejects primitive record",
			format: Array,
			input:  `[1]`,
		},
		{
			name:   "array rejects nested array record",
			format: Array,
			input:  `[[]]`,
		},
		{
			name:   "array rejects trailing comma",
			format: Array,
			input:  `[{},]`,
		},
		{
			name:   "array rejects missing closing bracket",
			format: Array,
			input:  `[{} `,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), tt.format)
			err := src.Read(t.Context(), func(core.Item) error {
				return nil
			})

			if err == nil {
				t.Fatal("expected input error")
			}
		})
	}
}

func TestSourceRejectsOutOfRangeNumbers(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantMessage string
	}{
		{
			name:        "integer outside int64 range",
			input:       `[{"id":9223372036854775808}]`,
			wantMessage: "outside int64 range",
		},
		{
			name:        "decimal outside finite float64 range",
			input:       `[{"value":1e1000}]`,
			wantMessage: "outside finite float64 range",
		},
		{
			name:        "integer below int64 range",
			input:       `[{"id":-9223372036854775809}]`,
			wantMessage: "outside int64 range",
		},
		{
			name:        "integer overflow inside nested object",
			input:       `[{"metadata":{"id":9223372036854775808}}]`,
			wantMessage: "outside int64 range",
		},
		{
			name:        "decimal overflow inside nested object",
			input:       `[{"metadata":{"value":1e309}}]`,
			wantMessage: "outside finite float64 range",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), Array)
			err := src.Read(t.Context(), func(core.Item) error {
				return nil
			})

			if err == nil {
				t.Fatal("expected number range error")
			}

			if !strings.Contains(err.Error(), tt.wantMessage) {
				t.Fatalf("got error %v, want it to contain %q", err, tt.wantMessage)
			}
		})
	}
}

func TestSourceStreamsFirstRecordBeforeRemainder(t *testing.T) {
	tests := []struct {
		name      string
		initial   string
		remainder string
	}{
		{
			name:      "array",
			initial:   `[{"id":1},`,
			remainder: `{"id":2}]`,
		},
		{
			name:      "JSONL",
			initial:   "{\"id\":1}\n",
			remainder: "{\"id\":2}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			reader := &sourceGateReader{
				initial:   []byte(tt.initial),
				remainder: []byte(tt.remainder),
				release:   make(chan struct{}),
				waiting:   make(chan struct{}, 1),
			}

			emitted := make(chan core.Item, 2)
			done := make(chan error, 1)

			go func() {
				err := NewSource(reader, Auto).Read(ctx, func(item core.Item) error {
					emitted <- item
					return nil
				})
				done <- err
			}()

			gateOpen := false
			readerJoined := false
			openGate := func() {
				if gateOpen {
					return
				}

				close(reader.release)
				gateOpen = true
			}

			defer func() {
				cancel()
				openGate()

				if readerJoined {
					return
				}

				select {
				case <-done:
				case <-time.After(time.Second):
					t.Error("source reader did not stop")
				}
			}()

			// The first record must arrive while the rest of the input is
			// still blocked. Waiting for the full input would cause this check
			// to time out.
			select {
			case got := <-emitted:
				want := core.Item{"id": int64(1)}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got first record %#v, want %#v", got, want)
				}

			case err := <-done:
				readerJoined = true
				t.Fatalf("source returned before emitting the first record: %v", err)

			case <-ctx.Done():
				t.Fatalf("timed out waiting for first record: %v", ctx.Err())
			}

			select {
			case <-reader.waiting:

			case err := <-done:
				readerJoined = true
				t.Fatalf("source returned before the remainder was released: %v", err)

			case <-ctx.Done():
				t.Fatalf("source did not wait for the remainder: %v", ctx.Err())
			}

			openGate()

			select {
			case got := <-emitted:
				want := core.Item{"id": int64(2)}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got second record %#v, want %#v", got, want)
				}

			case err := <-done:
				readerJoined = true
				t.Fatalf("source returned before the second record: %v", err)

			case <-ctx.Done():
				t.Fatalf("timed out waiting for second record: %v", ctx.Err())
			}

			select {
			case err := <-done:
				readerJoined = true
				if err != nil {
					t.Fatal(err)
				}

			case <-ctx.Done():
				t.Fatalf("source did not finish: %v", ctx.Err())
			}
		})
	}
}

func TestSourceUnexpectedByteReportsPhysicalLine(t *testing.T) {
	src := NewSource(strings.NewReader("\n\n!"), Auto)
	err := src.Read(t.Context(), func(core.Item) error {
		return nil
	})

	if err == nil {
		t.Fatal("expected input error")
	}

	if !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("got error %v, want it to report line 3", err)
	}
}

func TestSourceUsesStandardJSONStringAndDuplicateKeyBehavior(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  core.Item
	}{
		{
			name:  "later duplicate key wins",
			input: `{"name":"first","name":"last"}`,
			want:  core.Item{"name": "last"},
		},
		{
			name:  "invalid UTF-8 is replaced",
			input: "{\"text\":\"\xff\"}",
			want:  core.Item{"text": "\ufffd"},
		},
		{
			name:  "unpaired surrogate is replaced",
			input: "{\"text\":\"\\ud800\"}",
			want:  core.Item{"text": "\ufffd"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := NewSource(strings.NewReader(tt.input), Lines)

			var got []core.Item
			err := src.Read(t.Context(), func(item core.Item) error {
				got = append(got, item)
				return nil
			})

			if err != nil {
				t.Fatal(err)
			}

			if len(got) != 1 {
				t.Fatalf("got %d records, want 1", len(got))
			}

			if !reflect.DeepEqual(got[0], tt.want) {
				t.Fatalf("got record %#v, want %#v", got[0], tt.want)
			}
		})
	}
}

func isCanonicalJSONValue(value any) bool {
	switch value := value.(type) {
	case nil, bool, string, int64:
		return true

	case float64:
		return !math.IsNaN(value) && !math.IsInf(value, 0)

	case map[string]any:
		for _, child := range value {
			if !isCanonicalJSONValue(child) {
				return false
			}
		}
		return true

	case []any:
		for _, child := range value {
			if !isCanonicalJSONValue(child) {
				return false
			}
		}
		return true

	default:
		return false
	}
}
