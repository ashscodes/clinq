//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

type interruptibleStream struct {
	*os.File
	closeErr  error
	closeOnce sync.Once
}

func (s *interruptibleStream) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.File.Close()
	})
	return s.closeErr
}

func duplicateWindowsPipeHandle(handle syscall.Handle, stream string) (*os.File, error) {
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, fmt.Errorf("get current process for %s: %w", stream, err)
	}

	var duplicate syscall.Handle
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
