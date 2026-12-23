//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// interruptibleStream wraps a duplicated Windows pipe handle so that pending
// I/O can be interrupted without closing the original handle.
type interruptibleStream struct {
	*os.File
	closeErr  error
	closeOnce sync.Once
}

// Close closes the duplicated pipe handle.
//
// It is safe to call Close multiple times or concurrently. Subsequent calls
// return the result of the first call.
func (s *interruptibleStream) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.File.Close()
	})
	return s.closeErr
}

// duplicateWindowsPipeHandle creates a duplicate of a Windows pipe handle with
// the same access rights as the original.
//
// The returned file owns the duplicated handle and must be closed by the
// caller. The original handle remains open.
func duplicateWindowsPipeHandle(handle syscall.Handle, stream string) (*os.File, error) {
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, fmt.Errorf("get current process for %s: %w", stream, err)
	}

	var duplicate syscall.Handle

	// Duplicate the handle within the current process, preserving its access
	// rights and preventing inheritance by child processes.
	err = syscall.DuplicateHandle(
		process,
		handle,
		process,
		&duplicate,
		0,
		false,
		syscall.DUPLICATE_SAME_ACCESS)

	if err != nil {
		return nil, fmt.Errorf("duplicate %s handle: %w", stream, err)
	}

	file := os.NewFile(uintptr(duplicate), "clinq "+stream)
	if file == nil {
		// Release the duplicated handle if it cannot be wrapped in an os.File.
		closeErr := syscall.CloseHandle(duplicate)
		if closeErr != nil {
			closeErr = fmt.Errorf("close duplicated %s handle: %w", stream, closeErr)
		}

		return nil, errors.Join(
			fmt.Errorf("wrap duplicated %s handle", stream),
			closeErr)
	}
	return file, nil
}
