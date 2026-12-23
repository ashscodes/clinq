package main

import (
	"context"
	"fmt"
	"io"

	"github.com/ashscodes/clinq"

	jsonadapter "github.com/ashscodes/clinq/internal/adapter/json"
)

func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer) int {
	return runWithInputFactory(ctx, args, stdin, nil, nil, stdout, stderr)
}

func runWithInputFactory(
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
	if closeOnCancel {
		output = interruptibleOutput{
			output: output,
		}
		stopOutputCancellation = watchOutputCancellation(ctx, outputCloser)
		defer stopOutputCancellation()
	}

	err = query.Run(ctx, source, output)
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
