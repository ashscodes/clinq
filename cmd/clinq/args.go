package main

import (
	"errors"
	"fmt"
	"strings"
)

// outputFormat identifies the output format selected through the command-line
// arguments.
//
// Queries returning a single value use the same JSON representation in both
// formats.
type outputFormat uint8

const (
	// outputJSON writes a sequence of records as a JSON array.
	outputJSON outputFormat = iota

	// outputJSONL writes each record on a separate line.
	outputJSONL
)

// parsedArgs holds the validated command-line arguments.
type parsedArgs struct {
	help         bool
	outputFormat outputFormat
	query        string
}

// parseArgs checks the command-line arguments and returns the requested query
// and output format.
//
// The --output option may appear before or after the query. JSON is the default
// output format.
//
// A double dash (--) ends option processing. Any arguments that follow are
// treated as ordinary values.
//
// Exactly one non-empty query is required unless help is requested. Help must
// be supplied without any other arguments.
func parseArgs(args []string) (parsedArgs, error) {
	result := parsedArgs{
		outputFormat: outputJSON,
	}

	positionals := make([]string, 0, 1)
	optionsEnded := false
	outputSeen := false
	helpSeen := false

	for index := 0; index < len(args); index++ {
		arg := args[index]

		// Treat subsequent arguments as positional values, even when they begin
		// with a hyphen.
		if !optionsEnded && arg == "--" {
			optionsEnded = true
			continue
		}

		if !optionsEnded {
			switch arg {
			case "-h", "--help":
				helpSeen = true
				continue

			case "--output":
				if outputSeen {
					return parsedArgs{}, errors.New("--output may only be specified once")
				}

				outputSeen = true

				index++

				if index >= len(args) {
					return parsedArgs{}, errors.New("missing value for --output")
				}

				switch args[index] {
				case "json":
					result.outputFormat = outputJSON

				case "jsonl":
					result.outputFormat = outputJSONL

				default:
					return parsedArgs{}, fmt.Errorf("unsupported output format %q", args[index])
				}
				continue

			default:
				if strings.HasPrefix(arg, "-") {
					return parsedArgs{}, fmt.Errorf("unknown option %q", arg)
				}
			}
		}
		positionals = append(positionals, arg)
	}

	if helpSeen {
		if len(args) != 1 {
			return parsedArgs{}, errors.New("help cannot be combined with other arguments")
		}
		result.help = true
		return result, nil
	}

	if len(positionals) != 1 {
		return parsedArgs{}, errors.New("expected exactly one query")
	}

	// Reject empty queries while preserving the original whitespace so that
	// error locations match the text supplied by the user.
	if strings.TrimSpace(positionals[0]) == "" {
		return parsedArgs{}, errors.New("query cannot be empty")
	}

	result.query = positionals[0]
	return result, nil
}
