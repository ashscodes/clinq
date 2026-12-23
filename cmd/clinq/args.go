package main

import (
	"errors"
	"fmt"
	"strings"
)

type outputFormat uint8

const (
	outputJSON outputFormat = iota
	outputJSONL
)

type parsedArgs struct {
	help         bool
	outputFormat outputFormat
	query        string
}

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

	if strings.TrimSpace(positionals[0]) == "" {
		return parsedArgs{}, errors.New("query cannot be empty")
	}

	result.query = positionals[0]
	return result, nil
}
