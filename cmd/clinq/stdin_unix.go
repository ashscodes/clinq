//go:build unix

package main

import "io"

// newInterruptibleStdin prepares standard input for interruptible reads.
// The returned boolean indicates whether the caller owns the stream.
func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	const stdinFD = 0

	stream, err := duplicateUnixStream(stdinFD, "stdin")
	if err != nil {
		return nil, false, err
	}
	return stream, true, nil
}
