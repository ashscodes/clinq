//go:build unix

package main

import "io"

// newInterruptibleStdout creates a private copy of standard output that the
// command can close to interrupt a blocked write.
//
// On success, the returned boolean is true because the command owns the
// duplicate.
func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	const stdoutFD = 1

	stream, err := duplicateUnixStream(stdoutFD, "stdout")
	if err != nil {
		return nil, false, err
	}
	return stream, true, nil
}
