//go:build unix

package main

import "io"

// newInterruptibleStdout prepares standard output for interruptible writes.
// The returned boolean indicates whether the caller owns the stream.
func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	const stdoutFD = 1

	stream, err := duplicateUnixStream(stdoutFD, "stdout")
	if err != nil {
		return nil, false, err
	}
	return stream, true, nil
}
