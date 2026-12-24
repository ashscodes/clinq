package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashscodes/clinq"
	"github.com/ashscodes/clinq/internal/core"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

type cancelOnReadCloser struct {
	reader io.Reader
	cancel context.CancelFunc
	closed bool
}

func (r *cancelOnReadCloser) Close() error {
	r.closed = true
	return nil
}

func (r *cancelOnReadCloser) Read(data []byte) (int, error) {
	n, err := r.reader.Read(data)
	if n > 0 {
		r.cancel()
	}
	return n, err
}

type cancelOnWriteCloser struct {
	buffer bytes.Buffer
	cancel context.CancelFunc
	closed atomic.Bool
}

func (w *cancelOnWriteCloser) Close() error {
	w.closed.Store(true)
	return nil
}

func (w *cancelOnWriteCloser) Write(data []byte) (int, error) {
	n, err := w.buffer.Write(data)
	if n > 0 {
		w.cancel()
	}
	return n, err
}

type countingReader struct {
	reader io.Reader
	reads  int
}

func (r *countingReader) Read(data []byte) (int, error) {
	r.reads++
	return r.reader.Read(data)
}

type countingWriter struct {
	buffer bytes.Buffer
	writes int
}

func (w *countingWriter) Write(data []byte) (int, error) {
	w.writes++
	return w.buffer.Write(data)
}

type failureWriter struct {
	err    error
	writes int
}

func (w *failureWriter) Write(data []byte) (int, error) {
	w.writes++
	return 0, w.err
}

func TestCLIExecutableSmoke(t *testing.T) {
	executable := buildCLI(t)

	arrayInput, err := os.ReadFile(filepath.Join("testdata", "people.json"))
	if err != nil {
		t.Fatal(err)
	}

	linesInput, err := os.ReadFile(filepath.Join("testdata", "people.jsonl"))
	if err != nil {
		t.Fatal(err)
	}

	const exampleQuery = "where(age >= 18).select(name).take(2)"

	tests := []struct {
		adapterFormat       clinqjson.OutputFormat
		args                []string
		compareAdapter      bool
		input               string
		name                string
		wantCode            int
		wantStdout          string
		wantStderrSubstring string
	}{
		{
			name:       "successful JSON query",
			args:       []string{"select(name)"},
			input:      `[{"name":"Alice"}]`,
			wantCode:   0,
			wantStdout: "[{\"name\":\"Alice\"}]\n",
		},
		{
			name:                "compile failure",
			args:                []string{"where(@)"},
			input:               `[]`,
			wantCode:            2,
			wantStderrSubstring: "lex:",
		},
		{
			name:                "malformed second JSONL record",
			args:                []string{"where(true)"},
			input:               "{\"name\":\"Alice\"}\n{malformed}\n",
			wantCode:            1,
			wantStdout:          `[{"name":"Alice"}`,
			wantStderrSubstring: "line 2",
		},
		{
			name:       "count with JSON output",
			args:       []string{"count()"},
			input:      `[{"id":1},{"id":2}]`,
			wantCode:   0,
			wantStdout: "2\n",
		},
		{
			name:       "count with JSONL output",
			args:       []string{"--output", "jsonl", "skip(1).count()"},
			input:      "{\"id\":1}\n{\"id\":2}\n",
			wantCode:   0,
			wantStdout: "1\n",
		},
		{
			name:           "README array input and JSON output",
			compareAdapter: true,
			adapterFormat:  clinqjson.JSON,
			args:           []string{exampleQuery},
			input:          string(arrayInput),
			wantCode:       0,
			wantStdout:     "[{\"name\":\"Alice\"},{\"name\":\"Charlie\"}]\n",
		},
		{
			name:           "README array input and JSONL output",
			compareAdapter: true,
			adapterFormat:  clinqjson.JSONL,
			args:           []string{"--output", "jsonl", exampleQuery},
			input:          string(arrayInput),
			wantCode:       0,
			wantStdout:     "{\"name\":\"Alice\"}\n{\"name\":\"Charlie\"}\n",
		},
		{
			name:           "README JSONL input and JSON output",
			compareAdapter: true,
			adapterFormat:  clinqjson.JSON,
			args:           []string{exampleQuery},
			input:          string(linesInput),
			wantCode:       0,
			wantStdout:     "[{\"name\":\"Alice\"},{\"name\":\"Charlie\"}]\n",
		},
		{
			name:           "README JSONL input and JSONL output",
			compareAdapter: true,
			adapterFormat:  clinqjson.JSONL,
			args:           []string{"--output", "jsonl", exampleQuery},
			input:          string(linesInput),
			wantCode:       0,
			wantStdout:     "{\"name\":\"Alice\"}\n{\"name\":\"Charlie\"}\n",
		},
		{
			name:                "invalid output argument",
			args:                []string{"--output", "yaml", exampleQuery},
			input:               string(arrayInput),
			wantCode:            2,
			wantStderrSubstring: "unsupported output format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLIExecutable(t, executable, tt.args, tt.input)
			if code != tt.wantCode {
				t.Fatalf("got exit code %d, want %d; stderr: %s", code, tt.wantCode, stderr)
			}

			if tt.wantCode == 0 && stderr != "" {
				t.Fatalf("got stderr %q, want empty", stderr)
			}

			if stdout != tt.wantStdout {
				t.Fatalf("got stdout %q, want %q", stdout, tt.wantStdout)
			}

			if tt.wantStderrSubstring != "" &&
				!strings.Contains(stderr, tt.wantStderrSubstring) {
				t.Fatalf("got stderr %q, want it to contain %q", stderr, tt.wantStderrSubstring)
			}

			if tt.compareAdapter {
				q, err := clinq.Compile(exampleQuery)
				if err != nil {
					t.Fatal(err)
				}

				// Run the same query through the public Go API so we can
				// compare its output with the CLI byte for byte.
				var adapterOutput bytes.Buffer
				src := clinqjson.NewSource(strings.NewReader(tt.input), clinqjson.Auto)
				out := clinqjson.NewOutput(&adapterOutput, tt.adapterFormat)

				err = q.Run(t.Context(), src, out)
				if err != nil {
					t.Fatal(err)
				}

				if stdout != adapterOutput.String() {
					t.Fatalf("CLI output %q differs from adapter output %q",
						stdout, adapterOutput.String())
				}
			}
		})
	}
}

func TestCLIFirstExitsWhileStdinRemainsOpen(t *testing.T) {
	executable := buildCLI(t)

	tests := []struct {
		name  string
		args  []string
		input string
	}{
		{
			name:  "JSON input and JSON output",
			args:  []string{"first()"},
			input: `[{"id":1},`,
		},
		{
			name:  "JSON input and JSONL output",
			args:  []string{"--output", "jsonl", "first()"},
			input: `[{"id":1},`,
		},
		{
			name:  "JSONL input and JSON output",
			args:  []string{"first()"},
			input: "{\"id\":1}\n",
		},
		{
			name:  "JSONL input and JSONL output",
			args:  []string{"--output", "jsonl", "first()"},
			input: "{\"id\":1}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLIWithOpenStdin(
				t,
				executable,
				tt.args,
				tt.input)

			if code != 0 {
				t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr)
			}

			want := "{\"id\":1}\n"
			if stdout != want {
				t.Fatalf("got stdout %q, want %q", stdout, want)
			}

			if stderr != "" {
				t.Fatalf("got stderr %q, want empty stderr", stderr)
			}
		})
	}
}

func TestCLIInterruptsBlockedFullScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Interrupt is not supported on Windows")
	}

	executable := buildCLI(t)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	stdinReader, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer stdinReader.Close()
	defer stdinWriter.Close()

	command := exec.CommandContext(ctx, executable, "where(true)")
	command.Stdin = stdinReader

	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	stderr, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}

	err = command.Start()
	if err != nil {
		t.Fatal(err)
	}

	waited := false

	defer func() {
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()

	err = stdinReader.Close()
	if err != nil {
		t.Fatal(err)
	}

	_, err = io.WriteString(stdinWriter, "{\"id\":1}\n")
	if err != nil {
		t.Fatal(err)
	}

	// Wait for the first result so we know the CLI has started processing
	// input. Leave stdin open so the scan still needs more data when we
	// interrupt it.
	wantPrefix := `[{"id":1}`
	prefix := make([]byte, len(wantPrefix))
	_, err = io.ReadFull(stdout, prefix)
	if err != nil {
		t.Fatalf("waiting for first output record: %v", err)
	}

	if string(prefix) != wantPrefix {
		t.Fatalf("got output prefix %q, want %q", prefix, wantPrefix)
	}

	err = command.Process.Signal(os.Interrupt)
	if err != nil {
		t.Fatal(err)
	}

	type pipeResult struct {
		data []byte
		err  error
	}

	stdoutDone := make(chan pipeResult, 1)

	go func() {
		data, err := io.ReadAll(stdout)
		stdoutDone <- pipeResult{data: data, err: err}
	}()

	stderrDone := make(chan pipeResult, 1)

	go func() {
		data, err := io.ReadAll(stderr)
		stderrDone <- pipeResult{data: data, err: err}
	}()

	stdoutResult := <-stdoutDone
	if stdoutResult.err != nil {
		t.Fatalf("reading stdout: %v", stdoutResult.err)
	}

	stderrResult := <-stderrDone
	if stderrResult.err != nil {
		t.Fatalf("reading stderr: %v", stderrResult.err)
	}

	waitErr := command.Wait()
	waited = true

	if ctx.Err() != nil {
		t.Fatalf("CLI did not exit after interrupt: %v", ctx.Err())
	}

	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("got wait error %v, want exit status 1", waitErr)
	}

	if exitErr.ExitCode() != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", exitErr.ExitCode(), stderrResult.data)
	}

	if !bytes.Contains(stderrResult.data, []byte("context canceled")) {
		t.Fatalf("got stderr %q, want cancellation diagnostic", stderrResult.data)
	}
}

func TestCLINestedNumberRoundTrip(t *testing.T) {
	executable := buildCLI(t)
	tests := []struct {
		name        string
		input       string
		query       string
		wantNumber  string
		directCheck bool
	}{
		{
			name:       "large exponent",
			input:      "{\"a\":1e20}\n",
			query:      "where(true)",
			wantNumber: "1e20",
		},
		{
			name:        "integral-looking float",
			input:       "{\"a\":1000000000000000128.0}\n",
			query:       "where(a == 1000000000000000128.0)",
			wantNumber:  "1000000000000000128.0",
			directCheck: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			firstCode, secondCode, stdout, firstStderr, secondStderr :=
				runCLINestedNumberPipeline(t, executable, tt.input, tt.query)

			if firstCode != 0 {
				t.Fatalf("first CLI exited %d; stderr: %s", firstCode, firstStderr)
			}

			if secondCode != 0 {
				t.Fatalf("second CLI exited %d; stderr: %s", secondCode, secondStderr)
			}

			if firstStderr != "" || secondStderr != "" {
				t.Fatalf("got first stderr %q and second stderr %q, want both empty",
					firstStderr, secondStderr)
			}

			assertJSONLFloatField(t, stdout, tt.wantNumber)

			if tt.directCheck {
				code, directOutput, stderr := runCLIExecutable(
					t,
					executable,
					[]string{"--output", "jsonl", tt.query},
					tt.input)

				if code != 0 {
					t.Fatalf("direct predicate exited %d; stderr: %s", code, stderr)
				}

				assertJSONLFloatField(t, directOutput, tt.wantNumber)
				if stderr != "" {
					t.Fatalf("got direct predicate stderr %q, want empty", stderr)
				}
			}
		})
	}
}

func TestCLITakeOneExitsWhileStdinRemainsOpen(t *testing.T) {
	executable := buildCLI(t)

	tests := []struct {
		name       string
		args       []string
		input      string
		wantStdout string
	}{
		{
			name:       "JSONL output from open JSON array",
			args:       []string{"--output", "jsonl", "take(1)"},
			input:      `[{"id":1},`,
			wantStdout: "{\"id\":1}\n",
		},
		{
			name:       "JSONL output from open JSONL input",
			args:       []string{"--output", "jsonl", "take(1)"},
			input:      "{\"id\":1}\n",
			wantStdout: "{\"id\":1}\n",
		},
		{
			name:       "JSON output closes array",
			args:       []string{"take(1)"},
			input:      `[{"id":1},`,
			wantStdout: "[{\"id\":1}]\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLIWithOpenStdin(
				t,
				executable,
				tt.args,
				tt.input)

			if code != 0 {
				t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr)
			}

			if stdout != tt.wantStdout {
				t.Fatalf("got stdout %q, want %q", stdout, tt.wantStdout)
			}

			if stderr != "" {
				t.Fatalf("got stderr %q, want empty stderr", stderr)
			}
		})
	}
}

func TestCLITakeZeroExitsWhileStdinRemainsOpen(t *testing.T) {
	executable := buildCLI(t)
	code, stdout, stderr := runCLIWithOpenStdin(
		t,
		executable,
		[]string{"--output", "jsonl", "take(0)"},
		"")

	if code != 0 {
		t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr)
	}

	if stdout != "" {
		t.Fatalf("got stdout %q, want empty stdout", stdout)
	}

	if stderr != "" {
		t.Fatalf("got stderr %q, want empty stderr", stderr)
	}
}

func TestCLIWaitsForAdditionalInput(t *testing.T) {
	executable := buildCLI(t)

	stdinReader, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer stdinReader.Close()
	defer stdinWriter.Close()

	runCLIWaitsForAdditionalInput(t, executable, stdinReader, stdinWriter)
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want parsedArgs
	}{
		{
			name: "query defaults to JSON",
			args: []string{"where(true)"},
			want: parsedArgs{
				query:        "where(true)",
				outputFormat: outputJSON,
			},
		},
		{
			name: "output option before query",
			args: []string{"--output", "jsonl", "where(true)"},
			want: parsedArgs{
				query:        "where(true)",
				outputFormat: outputJSONL,
			},
		},
		{
			name: "output option after query",
			args: []string{"where(true)", "--output", "jsonl"},
			want: parsedArgs{
				query:        "where(true)",
				outputFormat: outputJSONL,
			},
		},
		{
			name: "double dash ends option parsing",
			args: []string{"--", "--output"},
			want: parsedArgs{
				query:        "--output",
				outputFormat: outputJSON,
			},
		},
		{
			name: "short help",
			args: []string{"-h"},
			want: parsedArgs{
				outputFormat: outputJSON,
				help:         true,
			},
		},
		{
			name: "long help",
			args: []string{"--help"},
			want: parsedArgs{
				outputFormat: outputJSON,
				help:         true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseArgs(tt.args)
			if err != nil {
				t.Fatal(err)
			}

			if got != tt.want {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseArgsRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "missing query"},
		{
			name: "empty query",
			args: []string{""},
		},
		{
			name: "extra positional argument",
			args: []string{"query", "extra"},
		},
		{
			name: "unknown option",
			args: []string{"--verbose", "query"},
		},
		{
			name: "missing output value",
			args: []string{"query", "--output"},
		},
		{
			name: "invalid output format",
			args: []string{"--output", "yaml", "query"},
		},
		{
			name: "repeated output option",
			args: []string{"--output", "json", "--output", "jsonl", "query"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseArgs(tt.args)
			if err == nil {
				t.Fatal("expected argument error")
			}
		})
	}
}

func TestRunCompileErrorsDoNotTouchResultEndpoints(t *testing.T) {
	queries := []struct {
		name  string
		query string
	}{
		{
			name:  "lex error",
			query: "where(@)",
		},
		{
			name:  "parse error",
			query: "where(age > )",
		},
		{
			name:  "compile error",
			query: "take(-1)",
		},
	}

	for _, tt := range queries {
		t.Run(tt.name, func(t *testing.T) {
			stdin := &countingReader{
				reader: strings.NewReader(`[{"name":"Alice"}]`),
			}

			stdout := &countingWriter{}

			var stderr bytes.Buffer
			code := run(
				context.Background(),
				[]string{tt.query},
				stdin,
				stdout,
				&stderr)

			if code != 2 {
				t.Fatalf("got exit code %d, want 2; stderr: %s", code, stderr.String())
			}

			if stdin.reads != 0 {
				t.Fatalf("stdin read %d times, want no reads", stdin.reads)
			}

			if stdout.writes != 0 {
				t.Fatalf("stdout written %d times, want no writes", stdout.writes)
			}

			if stderr.Len() == 0 {
				t.Fatal("expected a compilation diagnostic on stderr")
			}
		})
	}
}

func TestRunCountLateInputFailure(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "JSON output",
			args: []string{"count()"},
		},
		{
			name: "JSONL output",
			args: []string{"--output", "jsonl", "count()"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			code := run(
				t.Context(),
				tt.args,
				strings.NewReader("{\"id\":1}\n{\"id\":\n"),
				&stdout,
				&stderr)

			if code != 1 {
				t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
			}

			if stdout.Len() != 0 {
				t.Fatalf("got stdout %q, want no value", stdout.String())
			}

			if !strings.Contains(stderr.String(), "input") {
				t.Fatalf("got stderr %q, want input diagnostic", stderr.String())
			}
		})
	}
}

func TestRunCountOutputFormats(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		input string
		want  string
	}{
		{
			name:  "JSON array input and JSON output",
			args:  []string{"count()"},
			input: `[{"id":1},{"id":2}]`,
			want:  "2\n",
		},
		{
			name:  "JSONL input and JSONL output",
			args:  []string{"--output", "jsonl", "count()"},
			input: "{\"id\":1}\n{\"id\":2}\n",
			want:  "2\n",
		},
		{
			name:  "empty input",
			args:  []string{"count()"},
			input: "",
			want:  "0\n",
		},
		{
			name:  "skip then count",
			args:  []string{"--output", "jsonl", "skip(1).count()"},
			input: `[{"id":1},{"id":2},{"id":3}]`,
			want:  "2\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			code := run(
				t.Context(),
				tt.args,
				strings.NewReader(tt.input),
				&stdout,
				&stderr)

			if code != 0 {
				t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr.String())
			}

			got := stdout.String()
			if got != tt.want {
				t.Fatalf("got stdout %q, want %q", got, tt.want)
			}

			got = stderr.String()
			if got != "" {
				t.Fatalf("got stderr %q, want empty", got)
			}
		})
	}
}

func TestRunDoesNotCloseBorrowedInputOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	stdin := &cancelOnReadCloser{
		reader: strings.NewReader(`[{"name":"Alice"}]`),
		cancel: cancel,
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	code := run(
		ctx,
		[]string{"where(true)"},
		stdin,
		&stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(stderr.String(), "context canceled") {
		t.Fatalf("got stderr %q, want a cancellation diagnostic", stderr.String())
	}

	if stdin.closed {
		t.Fatal("run closed borrowed stdin")
	}
}

func TestRunDoesNotCloseBorrowedOutputOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	stdout := &cancelOnWriteCloser{cancel: cancel}
	var stderr bytes.Buffer
	code := runWithStreamFactories(
		ctx,
		[]string{"--output", "jsonl", "where(true)"},
		strings.NewReader("{\"name\":\"Alice\"}\n"),
		nil,
		func() (io.WriteCloser, bool, error) {
			// The caller owns this writer, so cancellation must leave it open.
			return stdout, false, nil
		},
		stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(stderr.String(), "context canceled") {
		t.Fatalf("got stderr %q, want a cancellation diagnostic", stderr.String())
	}

	if stdout.closed.Load() {
		t.Fatal("run closed borrowed stdout")
	}
}

func TestRunEvaluationErrorIncludesStageAndRecord(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	code := run(
		context.Background(),
		[]string{"select(missing)"},
		strings.NewReader(`{}`),
		&stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	for _, want := range []string{
		"evaluate",
		"stage 1 (select)",
		"record 1",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("got stderr %q, want it to contain %q", stderr.String(), want)
		}
	}
}

func TestRunHelpAndInvalidArguments(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr []string
	}{
		{
			name:     "help",
			args:     []string{"--help"},
			wantCode: 0,
			wantStderr: []string{
				"Usage:",
				"Description:",
				"Options:",
				"Examples:",
				"json (default)",
				"Output defaults to JSON and can be selected independently",
				"cat users.jsonl | clinq 'where(active).select(name)'",
				"cat users.json | clinq --output jsonl",
				"where(age >= 18).select(name)",
				"where(active).select(name)",
			},
		},
		{
			name:     "invalid option",
			args:     []string{"--unknown"},
			wantCode: 2,
			wantStderr: []string{
				"unknown option",
				"Usage:",
			},
		},
		{
			name:     "terminal followed by stage",
			args:     []string{"count().take(1)"},
			wantCode: 2,
			wantStderr: []string{
				"stage 1 (count)",
				"terminal must be last",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdin := &countingReader{
				reader: strings.NewReader(`[{"name":"Alice"}]`),
			}

			stdout := &countingWriter{}
			var stderr bytes.Buffer

			code := run(
				context.Background(),
				tt.args,
				stdin,
				stdout,
				&stderr)

			if code != tt.wantCode {
				t.Fatalf("got exit code %d, want %d", code, tt.wantCode)
			}

			for _, want := range tt.wantStderr {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("got stderr %q, want it to contain %q", stderr.String(), want)
				}
			}

			if stdin.reads != 0 {
				t.Fatalf("stdin read %d times, want no reads", stdin.reads)
			}

			if stdout.writes != 0 {
				t.Fatalf("stdout written %d times, want no writes", stdout.writes)
			}
		})
	}
}

func TestRunInputErrorReturnsOne(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	code := run(
		context.Background(),
		[]string{"select(name)"},
		strings.NewReader("["),
		&stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if stderr.Len() == 0 {
		t.Fatal("expected an input diagnostic on stderr")
	}
}

func TestRunMalformedSecondJSONLRecordReturnsPartialJSON(t *testing.T) {
	input := "{\"name\":\"Alice\"}\n{malformed}\n"

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	code := run(
		context.Background(),
		[]string{"where(true)"},
		strings.NewReader(input),
		&stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(stderr.String(), "line 2") {
		t.Fatalf("got stderr %q, want a line 2 diagnostic", stderr.String())
	}

	got := stdout.String()
	// The first record has already reached stdout. The missing closing
	// bracket tells the reader the array is incomplete.
	want := `[{"name":"Alice"}`
	if got != want {
		t.Fatalf("got partial stdout %q, want %q", got, want)
	}

	if strings.HasSuffix(got, "]\n") {
		t.Fatalf("stdout unexpectedly has a closing JSON bracket: %q", got)
	}
}

func TestRunNullableTerminalOutputFormats(t *testing.T) {
	terminals := []struct {
		query string
		want  string
	}{
		{
			query: "first()",
			want:  "{\"id\":1}\n",
		},
		{
			query: "last()",
			want:  "{\"id\":2}\n",
		},
		{
			query: "max(id)",
			want:  "2\n",
		},
		{
			query: "maxBy(id)",
			want:  "{\"id\":2}\n",
		},
		{
			query: "min(id)",
			want:  "1\n",
		},
		{
			query: "minBy(id)",
			want:  "{\"id\":1}\n",
		},
	}

	inputs := []struct {
		name  string
		input string
		empty bool
	}{
		{
			name:  "JSON",
			input: `[{"id":1},{"id":2}]`,
		},
		{
			name:  "JSONL",
			input: "{\"id\":1}\n{\"id\":2}\n",
		},
		{
			name:  "empty",
			empty: true,
		},
	}

	outputs := []struct {
		name string
		args []string
	}{
		{name: "JSON"},
		{
			name: "JSONL",
			args: []string{"--output", "jsonl"},
		},
	}

	for _, terminal := range terminals {
		for _, input := range inputs {
			for _, output := range outputs {
				name := terminal.query + "/" + input.name + "/" + output.name
				t.Run(name, func(t *testing.T) {
					args := append([]string{}, output.args...)
					args = append(args, terminal.query)

					want := terminal.want
					if input.empty {
						want = "null\n"
					}

					var stdout bytes.Buffer
					var stderr bytes.Buffer

					code := run(
						t.Context(),
						args,
						strings.NewReader(input.input),
						&stdout,
						&stderr)

					if code != 0 {
						t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr.String())
					}

					if stdout.String() != want {
						t.Fatalf("got stdout %q, want %q", stdout.String(), want)
					}

					if stderr.Len() != 0 {
						t.Fatalf("got stderr %q, want empty", stderr.String())
					}
				})
			}
		}
	}
}

// Ordering needs all the keys before it can emit the first record. A bad key
// later in the input should leave no records on stdout.
func TestRunOrderingFailureDoesNotEmitRecords(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantStderr string
	}{
		{
			name:       "late input error",
			input:      "{\"id\":1}\n{\"id\":\n",
			wantStderr: "input",
		},
		{
			name:       "late key error",
			input:      "{\"id\":1}\n{\"id\":null}\n",
			wantStderr: "evaluate",
		},
	}

	outputs := []struct {
		name       string
		args       []string
		wantStdout string
	}{
		{
			name:       "JSON",
			wantStdout: "[",
		},
		{
			name: "JSONL",
			args: []string{"--output", "jsonl"},
		},
	}

	for _, query := range []string{"orderBy(id)", "orderByDescending(id)"} {
		for _, tt := range tests {
			for _, output := range outputs {
				t.Run(query+"/"+tt.name+"/"+output.name, func(t *testing.T) {
					args := append([]string{}, output.args...)
					args = append(args, query)

					var stdout bytes.Buffer
					var stderr bytes.Buffer

					code := run(t.Context(), args, strings.NewReader(tt.input), &stdout, &stderr)
					if code != 1 {
						t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
					}

					if stdout.String() != output.wantStdout {
						t.Fatalf("got stdout %q, want %q", stdout.String(), output.wantStdout)
					}

					if !strings.Contains(stderr.String(), tt.wantStderr) {
						t.Fatalf("got stderr %q, want %q", stderr.String(), tt.wantStderr)
					}
				})
			}
		}
	}
}

func TestRunOrderingWorkedExample(t *testing.T) {
	inputs := []struct {
		name  string
		value string
	}{
		{
			name: "JSON",
			value: `[{"name":"Ada","age":32,"active":true},` +
				`{"name":"Bob","age":21,"active":true},` +
				`{"name":"Cat","age":21,"active":true},` +
				`{"name":"Dan","age":20,"active":false}]`,
		},
		{
			name: "JSONL",
			value: "{\"name\":\"Ada\",\"age\":32,\"active\":true}\n" +
				"{\"name\":\"Bob\",\"age\":21,\"active\":true}\n" +
				"{\"name\":\"Cat\",\"age\":21,\"active\":true}\n" +
				"{\"name\":\"Dan\",\"age\":20,\"active\":false}\n",
		},
	}

	queries := []struct {
		name      string
		query     string
		wantJSON  string
		wantJSONL string
	}{
		{
			name:      "ascending",
			query:     "where(age >= 18 && active).select(name, age).orderBy(age).take(1)",
			wantJSON:  "[{\"age\":21,\"name\":\"Bob\"}]\n",
			wantJSONL: "{\"age\":21,\"name\":\"Bob\"}\n",
		},
		{
			name:      "descending",
			query:     "where(active).select(name, age).orderByDescending(age).take(1)",
			wantJSON:  "[{\"age\":32,\"name\":\"Ada\"}]\n",
			wantJSONL: "{\"age\":32,\"name\":\"Ada\"}\n",
		},
		{
			name:      "minimum record",
			query:     "where(age >= 18 && active).select(name, age).minBy(age)",
			wantJSON:  "{\"age\":21,\"name\":\"Bob\"}\n",
			wantJSONL: "{\"age\":21,\"name\":\"Bob\"}\n",
		},
	}

	for _, input := range inputs {
		for _, query := range queries {
			for _, jsonl := range []bool{false, true} {
				name := input.name + "/" + query.name + "/JSON"
				args := []string{query.query}
				want := query.wantJSON

				if jsonl {
					name += "L"
					args = []string{"--output", "jsonl", query.query}
					want = query.wantJSONL
				}

				t.Run(name, func(t *testing.T) {
					var stdout bytes.Buffer
					var stderr bytes.Buffer

					code := run(t.Context(), args, strings.NewReader(input.value), &stdout, &stderr)
					if code != 0 {
						t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr.String())
					}

					if stdout.String() != want {
						t.Fatalf("got stdout %q, want %q", stdout.String(), want)
					}

					if stderr.Len() != 0 {
						t.Fatalf("got stderr %q, want empty", stderr.String())
					}
				})
			}
		}
	}
}

func TestRunOutputWriterFailureReturnsOne(t *testing.T) {
	stdin := strings.NewReader(`[{"name":"Alice"}]`)
	stdout := &failureWriter{
		err: errors.New("injected output failure"),
	}

	var stderr bytes.Buffer

	code := run(
		context.Background(),
		[]string{"select(name)"},
		stdin,
		stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(stderr.String(), "injected output failure") {
		t.Fatalf("got stderr %q, want the writer error", stderr.String())
	}

	if stdout.writes != 1 {
		t.Fatalf("stdout write called %d times, want 1", stdout.writes)
	}
}

func TestRunPreCanceledContextReturnsOne(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stdin := &countingReader{
		reader: strings.NewReader(`[{"name":"Alice"}]`),
	}

	stdout := &countingWriter{}
	var stderr bytes.Buffer

	code := run(
		ctx,
		[]string{"select(name)"},
		stdin,
		stdout,
		&stderr)

	if code != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(stderr.String(), "context canceled") {
		t.Fatalf("got stderr %q, want a cancellation diagnostic", stderr.String())
	}

	if stdin.reads != 0 {
		t.Fatalf("stdin read %d times, want no reads", stdin.reads)
	}

	if stdout.writes != 0 {
		t.Fatalf("stdout written %d times, want no writes", stdout.writes)
	}
}

func TestRunSuccessfulOutputFormats(t *testing.T) {
	tests := []struct {
		args       []string
		input      string
		name       string
		wantOutput string
	}{
		{
			name:       "array input to JSON output",
			args:       []string{"select(name)"},
			input:      `[{"name":"Alice"},{"name":"Bob"}]`,
			wantOutput: "[{\"name\":\"Alice\"},{\"name\":\"Bob\"}]\n",
		},
		{
			name:       "array input to JSONL output",
			args:       []string{"--output", "jsonl", "select(name)"},
			input:      `[{"name":"Alice"},{"name":"Bob"}]`,
			wantOutput: "{\"name\":\"Alice\"}\n{\"name\":\"Bob\"}\n",
		},
		{
			name:       "JSONL input to JSON output",
			args:       []string{"select(name)"},
			input:      "{\"name\":\"Alice\"}\n{\"name\":\"Bob\"}\n",
			wantOutput: "[{\"name\":\"Alice\"},{\"name\":\"Bob\"}]\n",
		},
		{
			name:       "JSONL input to JSONL output",
			args:       []string{"--output", "jsonl", "select(name)"},
			input:      "{\"name\":\"Alice\"}\n{\"name\":\"Bob\"}\n",
			wantOutput: "{\"name\":\"Alice\"}\n{\"name\":\"Bob\"}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			code := run(
				context.Background(),
				tt.args,
				strings.NewReader(tt.input),
				&stdout,
				&stderr)

			if code != 0 {
				t.Fatalf("got exit code %d, want 0; stderr: %s", code, stderr.String())
			}

			got := stdout.String()
			if got != tt.wantOutput {
				t.Fatalf("got stdout %q, want %q", got, tt.wantOutput)
			}

			got = stderr.String()
			if got != "" {
				t.Fatalf("got stderr %q, want empty", got)
			}
		})
	}
}

func TestRunTerminalLateInputFailure(t *testing.T) {
	tests := []struct {
		query      string
		wantCode   int
		wantStdout string
	}{
		{
			query:      "first()",
			wantStdout: "{\"id\":1}\n",
		},
		{
			query:    "last()",
			wantCode: 1,
		},
		{
			query:    "max(id)",
			wantCode: 1,
		},
		{
			query:    "maxBy(id)",
			wantCode: 1,
		},
		{
			query:    "min(id)",
			wantCode: 1,
		},
		{
			query:    "minBy(id)",
			wantCode: 1,
		},
	}

	outputs := []struct {
		name string
		args []string
	}{
		{name: "JSON"},
		{
			name: "JSONL",
			args: []string{"--output", "jsonl"},
		},
	}

	for _, tt := range tests {
		for _, output := range outputs {
			t.Run(tt.query+"/"+output.name, func(t *testing.T) {
				args := append([]string{}, output.args...)
				args = append(args, tt.query)

				var stdout bytes.Buffer
				var stderr bytes.Buffer

				code := run(
					t.Context(),
					args,
					strings.NewReader("{\"id\":1}\n{\"id\":\n"),
					&stdout,
					&stderr)

				if code != tt.wantCode {
					t.Fatalf("got exit code %d, want %d; stderr: %s",
						code, tt.wantCode, stderr.String())
				}

				if stdout.String() != tt.wantStdout {
					t.Fatalf("got stdout %q, want %q", stdout.String(), tt.wantStdout)
				}

				if tt.wantCode == 0 && stderr.Len() != 0 {
					t.Fatalf("got stderr %q, want empty", stderr.String())
				}

				if tt.wantCode != 0 && !strings.Contains(stderr.String(), "input") {
					t.Fatalf("got stderr %q, want input diagnostic", stderr.String())
				}
			})
		}
	}
}

func assertJSONLFloatField(t *testing.T, data, want string) {
	t.Helper()

	// Read the result as the next clinq command would. A value such as 1.0
	// must still be a float when it reaches the next query.
	src := jsonadapter.NewSource(strings.NewReader(data), jsonadapter.Lines)

	var items []core.Item
	err := src.Read(t.Context(), func(item core.Item) error {
		items = append(items, item)
		return nil
	})

	if err != nil {
		t.Fatalf("reading CLI output: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("got %d output records, want one; output %q", len(items), data)
	}

	got, ok := items[0]["a"].(float64)
	if !ok {
		t.Fatalf("got output number with type %T, want float64", items[0]["a"])
	}

	wantFloat, err := strconv.ParseFloat(want, 64)
	if err != nil {
		t.Fatalf("parsing expected float %q: %v", want, err)
	}

	// Comparing the bits also catches a change from negative zero to
	// positive zero.
	if math.Float64bits(got) != math.Float64bits(wantFloat) {
		t.Fatalf("got float %v (%#x), want %v (%#x)",
			got,
			math.Float64bits(got),
			wantFloat,
			math.Float64bits(wantFloat))
	}
}

func buildCLI(t *testing.T) string {
	t.Helper()

	name := "clinq"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	executable := filepath.Join(t.TempDir(), name)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "build", "-o", executable, ".")
	var stderr bytes.Buffer
	command.Stderr = &stderr

	err := command.Run()
	if err != nil {
		t.Fatalf("building CLI: %v\n%s", err, stderr.String())
	}
	return executable
}

func commandExitCode(t *testing.T, err error) int {
	t.Helper()

	if err == nil {
		return 0
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("running CLI: %v", err)
	}
	return exitErr.ExitCode()
}

func runCLIExecutable(
	t *testing.T,
	executable string,
	args []string,
	input string) (int, string, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	command := exec.CommandContext(ctx, executable, args...)
	command.Stdin = strings.NewReader(input)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	err := command.Run()
	if ctx.Err() != nil {
		t.Fatalf("CLI command timed out: %v", ctx.Err())
	}

	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running CLI: %v; stderr: %s", err, stderr.String())
		}
		code = exitErr.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

func runCLINestedNumberPipeline(
	t *testing.T,
	executable string,
	input string,
	secondQuery string) (int, int, string, string, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating CLI pipeline: %v", err)
	}

	first := exec.CommandContext(
		ctx,
		executable,
		"--output",
		"jsonl",
		"where(true)")

	first.Stdin = strings.NewReader(input)
	first.Stdout = writer

	var firstStderr bytes.Buffer
	first.Stderr = &firstStderr

	second := exec.CommandContext(
		ctx,
		executable,
		"--output",
		"jsonl",
		secondQuery)

	second.Stdin = reader

	var secondStdout bytes.Buffer
	var secondStderr bytes.Buffer

	second.Stdout = &secondStdout
	second.Stderr = &secondStderr

	err = second.Start()
	if err != nil {
		_ = reader.Close()
		_ = writer.Close()
		t.Fatalf("starting second CLI: %v", err)
	}

	err = first.Start()
	if err != nil {
		_ = reader.Close()
		_ = writer.Close()
		_ = second.Process.Kill()
		_ = second.Wait()
		t.Fatalf("starting first CLI: %v", err)
	}

	_ = reader.Close()
	_ = writer.Close()

	firstErr := first.Wait()
	secondErr := second.Wait()
	if ctx.Err() != nil {
		t.Fatalf("CLI pipeline timed out: %v (first process: %v, second process: %v)",
			ctx.Err(), first.ProcessState, second.ProcessState)
	}

	return commandExitCode(t, firstErr),
		commandExitCode(t, secondErr),
		secondStdout.String(),
		firstStderr.String(),
		secondStderr.String()
}

func runCLIWaitsForAdditionalInput(
	t *testing.T,
	executable string,
	stdinReader, stdinWriter *os.File) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	command := exec.CommandContext(
		ctx,
		executable,
		"--output",
		"jsonl",
		"where(true)")

	command.Stdin = stdinReader

	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("creating stdout pipe: %v", err)
	}

	var stderr bytes.Buffer
	command.Stderr = &stderr

	err = command.Start()
	if err != nil {
		t.Fatalf("starting CLI: %v", err)
	}

	waited := false

	defer func() {
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()

	_, err = io.WriteString(stdinWriter, "{\"id\":1}\n")
	if err != nil {
		t.Fatalf("writing first input record: %v", err)
	}

	// Withhold the second record until the first result arrives. This
	// catches a CLI that waits for the whole input before writing anything.
	const firstOutput = "{\"id\":1}\n"
	first := make([]byte, len(firstOutput))
	_, err = io.ReadFull(stdout, first)
	if err != nil {
		t.Fatalf("waiting for first output record: %v", err)
	}

	if string(first) != firstOutput {
		t.Fatalf("got first output %q, want %q", first, firstOutput)
	}

	_, err = io.WriteString(stdinWriter, "{\"id\":2}\n")
	if err != nil {
		t.Fatalf("writing second input record: %v", err)
	}

	const secondOutput = "{\"id\":2}\n"
	second := make([]byte, len(secondOutput))
	_, err = io.ReadFull(stdout, second)
	if err != nil {
		t.Fatalf("waiting for second output record: %v", err)
	}

	if string(second) != secondOutput {
		t.Fatalf("got second output %q, want %q", second, secondOutput)
	}

	err = stdinWriter.Close()
	if err != nil {
		t.Fatalf("closing stdin writer: %v", err)
	}

	remaining, err := io.ReadAll(stdout)
	if err != nil {
		t.Fatalf("reading remaining stdout: %v", err)
	}

	if len(remaining) != 0 {
		t.Fatalf("got unexpected extra stdout %q", remaining)
	}

	waitErr := command.Wait()
	waited = true
	if ctx.Err() != nil {
		t.Fatalf("CLI did not exit before timeout: %v", ctx.Err())
	}

	if waitErr != nil {
		t.Fatalf("CLI exited with error: %v; stderr: %s", waitErr, stderr.String())
	}

	if stderr.Len() != 0 {
		t.Fatalf("got stderr %q, want empty", stderr.String())
	}
}

func runCLIWithOpenStdin(
	t *testing.T,
	executable string,
	args []string,
	input string) (int, string, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	stdinReader, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer stdinReader.Close()
	defer stdinWriter.Close()

	command := exec.CommandContext(ctx, executable, args...)
	command.Stdin = stdinReader

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr

	err = command.Start()
	if err != nil {
		t.Fatal(err)
	}

	err = stdinReader.Close()
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Fatal(err)
	}

	_, err = io.WriteString(stdinWriter, input)
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Fatalf("writing initial stdin: %v", err)
	}

	// Keep the write end open while we wait. Closing it here would let the
	// CLI exit on end of input and hide a failure to stop early.
	waitDone := make(chan error, 1)

	go func() {
		waitDone <- command.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-ctx.Done():
		_ = stdinWriter.Close()
		waitErr = <-waitDone
		t.Fatalf(
			"CLI did not exit while stdin remained open: context %v, wait %v, process state %v, stdout %q, stderr %q",
			ctx.Err(),
			waitErr,
			command.ProcessState,
			stdout.String(),
			stderr.String())
	}

	code := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			t.Fatalf("running CLI: %v; stderr: %s", waitErr, stderr.String())
		}
		code = exitErr.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}
