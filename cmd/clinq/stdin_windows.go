//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// newInterruptibleStdin prepares standard input for interruptible reads.
//
// When standard input is a pipe, its handle is duplicated so that cancellation
// can interrupt pending reads without closing the original handle. Other input
// types are returned unchanged.
//
// The returned boolean indicates whether the caller owns the stream and is
// responsible for closing it.
func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	stdinHandle := syscall.Handle(os.Stdin.Fd())
	fileType, err := syscall.GetFileType(stdinHandle)
	if err != nil {
		return nil, false, fmt.Errorf("inspect stdin: %w", err)
	}

	if fileType != syscall.FILE_TYPE_PIPE {
		return os.Stdin, false, nil
	}

	file, err := duplicateWindowsPipeHandle(stdinHandle, "stdin")
	if err != nil {
		return nil, false, err
	}
	return &interruptibleStream{File: file}, true, nil
}
