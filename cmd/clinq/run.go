package main

import (
	"context"
	"fmt"
	"io"

	"github.com/ashscodes/clinq"

	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

// run executes the command using the supplied arguments and streams, returning
// the process exit code.
//
// The caller retains ownership of the supplied streams.
func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer) int {
	return runWithStreamFactories(ctx, args, stdin, nil, nil, stdout, stderr)
}

// runWithStreamFactories validates the command-line arguments, compiles the query
// and executes it against the supplied streams.
//
// Optional preparation functions provide platform-specific input and output
// streams. Each reports whether the command owns the returned stream and is
// responsible for closing it.
//
// Arguments and query syntax are validated before preparing input or output,
// preventing invalid queries from consuming records.
//
// The function returns 0 on success, 1 for execution or I/O failures, and 2 for
// invalid arguments or query compilation errors.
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

	// Only streams owned by the command may be closed to interrupt blocking
	// operations or release resources after execution.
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

		// A failure to close an owned stream must also be reflected in the
		// final exit code.
		if preparedOwned {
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

	// Watch the command's context so that cancellation can interrupt blocked
	// writes without closing output when input finishes early.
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
