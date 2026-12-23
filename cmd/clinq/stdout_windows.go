//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// newInterruptibleStdout prepares standard output for interruptible writes.
//
// When standard output is a pipe, its handle is duplicated so that cancellation
// can interrupt pending writes without closing the original handle. Other
// output types are returned unchanged.
//
// The returned boolean indicates whether the caller owns the stream and is
// responsible for closing it.
func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	stdoutHandle := syscall.Handle(os.Stdout.Fd())
	fileType, err := syscall.GetFileType(stdoutHandle)
	if err != nil {
		return nil, false, fmt.Errorf("inspect stdout: %w", err)
	}

	if fileType != syscall.FILE_TYPE_PIPE {
		return os.Stdout, false, nil
	}

	file, err := duplicateWindowsPipeHandle(stdoutHandle, "stdout")
	if err != nil {
		return nil, false, err
	}
	return &interruptibleStream{File: file}, true, nil
}
