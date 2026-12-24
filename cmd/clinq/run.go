package main

import (
	"context"
	"fmt"
	"io"

	"github.com/ashscodes/clinq"

	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

// run executes the command using the supplied arguments, input and output
// streams, and returns the process exit code.
//
// The caller remains responsible for the supplied streams. They are never
// closed by the command.
func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer) int {
	return runWithStreamFactories(ctx, args, stdin, nil, nil, stdout, stderr)
}

// runWithStreamFactories checks the command-line arguments, compiles the query
// and runs it against the supplied streams.
//
// Optional preparation functions allow each operating system to provide streams
// that support interruption during cancellation.
//
// Each preparation function reports whether the command owns the returned
// stream. Only owned streams may be closed by the command.
//
// Arguments and queries are checked before preparing either stream, so invalid
// queries cannot consume input records.
//
// The returned exit code indicates the outcome:
//
//	0  Success or help displayed
//	1  Execution, input or output failure
//	2  Invalid arguments or query
func runWithStreamFactories(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	prepareInput func() (io.ReadCloser, bool, error),
	prepareOutput func() (io.WriteCloser, bool, error),
	stdout, stderr io.Writer) (exitCode int) {
	parsed, err := parseArgs(args)
	if err != nil {
		_, writeErr := fmt.Fprintf(stderr, "clinq: %v\n%s", err, usage)
		if writeErr != nil {
			return 1
		}

		return 2
	}

	if parsed.help {
		_, err := fmt.Fprint(stderr, usage)
		if err != nil {
			return 1
		}

		return 0
	}

	// Compile the query before preparing either stream so that invalid queries
	// cannot consume input or produce partial results.
	query, err := clinq.Compile(parsed.query)
	if err != nil {
		_, writeErr := fmt.Fprintf(stderr, "clinq: %v\n", err)
		if writeErr != nil {
			return 1
		}

		return 2
	}

	format := jsonadapter.JSON
	switch parsed.outputFormat {
	case outputJSON:
		format = jsonadapter.JSON

	case outputJSONL:
		format = jsonadapter.JSONL

	default:
		_, writeErr := fmt.Fprintln(stderr, "clinq: unsupported output format")
		if writeErr != nil {
			return 1
		}
		return 2
	}

	// A prepared stream may be a private copy or the original stream supplied
	// by the caller. Only private copies owned by the command may be closed
	// during cancellation or cleanup.
	var owned bool
	if prepareInput != nil {
		preparedInput, preparedOwned, prepareErr := prepareInput()
		if prepareErr != nil {
			_, writeErr := fmt.Fprintf(stderr, "clinq: prepare stdin: %v\n", prepareErr)
			if writeErr != nil {
				return 1
			}
			return 1
		}

		stdin = preparedInput
		owned = preparedOwned

		if preparedOwned {
			// exitCode is a named return value so that a failure during
			// deferred cleanup can still change a successful exit into a
			// failure.
			defer func() {
				err := preparedInput.Close()
				if err != nil {
					fmt.Fprintf(stderr, "clinq: close stdin: %v\n", err)
					exitCode = 1
				}
			}()
		}
	}

	source := jsonadapter.NewSource(stdin, jsonadapter.Auto)

	// A reader that also supports Close can potentially be interrupted while
	// waiting for input. The wrapper closes it only when the command owns it.
	input, ok := stdin.(io.ReadCloser)
	if ok {
		source = interruptibleInputSource{
			closeInput: owned,
			input:      input,
			source:     source,
		}
	}

	var outputCloser io.Closer
	var closeOnCancel bool

	if prepareOutput != nil {
		preparedOutput, preparedOwned, prepareErr := prepareOutput()
		if prepareErr != nil {
			fmt.Fprintf(stderr, "clinq: prepare stdout: %v\n", prepareErr)
			return 1
		}

		stdout = preparedOutput
		closeOnCancel = preparedOwned

		if preparedOwned {
			outputCloser = preparedOutput
			defer func() {
				err := preparedOutput.Close()
				if err != nil {
					fmt.Fprintf(stderr, "clinq: close stdout: %v\n", err)
					exitCode = 1
				}
			}()
		}
	}

	output := jsonadapter.NewOutput(stdout, format)
	var stopOutputCancellation func()

	// Watch the command's context rather than the source worker's context. A
	// query such as take(5) can stop reading input while it still needs to
	// write the remaining results.
	//
	// Only cancellation of the command should interrupt those writes.
	if closeOnCancel {
		output = interruptibleOutput{
			commandErr: ctx.Err,
			output:     output,
		}
		stopOutputCancellation = watchOutputCancellation(ctx, outputCloser)
		defer stopOutputCancellation()
	}

	err = query.Run(ctx, source, output)

	// Stop watching for cancellation as soon as execution finishes, before
	// reporting errors or closing owned streams.
	if stopOutputCancellation != nil {
		stopOutputCancellation()
	}

	if err != nil {
		_, writeErr := fmt.Fprintf(stderr, "clinq: %v\n", err)
		if writeErr != nil {
			return 1
		}
		return 1
	}
	return 0
}
