//go:build unix

package main

import "io"

// newInterruptibleStdin creates a private copy of standard input that the
// command can close to interrupt a blocked read.
//
// On success, the returned boolean is true because the command owns the
// duplicate.
func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	const stdinFD = 0

	stream, err := duplicateUnixStream(stdinFD, "stdin")
	if err != nil {
		return nil, false, err
	}
	return stream, true, nil
}
