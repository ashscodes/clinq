//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
)

type interruptibleStdout struct {
	*os.File
	closeErr            error
	closeOnce           sync.Once
	originalFD          int
	originalNonblocking bool
	restoreMode         bool
}

func (s *interruptibleStdout) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.File.Close()
		if s.restoreMode {
			err := syscall.SetNonblock(s.originalFD, s.originalNonblocking)
			if err != nil {
				s.closeErr = errors.Join(
					s.closeErr,
					fmt.Errorf("restore stdout mode: %w", err))
			}
		}
	})
	return s.closeErr
}

func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	const stdoutFD = 1

	var stat syscall.Stat_t
	err := syscall.Fstat(stdoutFD, &stat)
	if err != nil {
		return nil, false, fmt.Errorf("stat stdout: %w", err)
	}

	fd, err := syscall.Dup(stdoutFD)
	if err != nil {
		return nil, false, fmt.Errorf("duplicate stdout: %w", err)
	}

	kind := stat.Mode & syscall.S_IFMT
	needsNonblocking := kind == syscall.S_IFIFO ||
		kind == syscall.S_IFSOCK ||
		kind == syscall.S_IFCHR

	originalNonblocking := false
	restoreMode := false
	cleanupFD := func() error {
		var cleanupErr error
		err := syscall.Close(fd)
		if err != nil {
			cleanupErr = errors.Join(
				cleanupErr,
				fmt.Errorf("close duplicated stdout: %w", err))
		}

		if restoreMode {
			err := syscall.SetNonblock(stdoutFD, originalNonblocking)
			if err != nil {
				cleanupErr = errors.Join(
					cleanupErr,
					fmt.Errorf("restore stdout mode: %w", err))
			}
		}
		return cleanupErr
	}

	if needsNonblocking {
		flags, _, errno := syscall.Syscall(
			syscall.SYS_FCNTL,
			uintptr(stdoutFD),
			uintptr(syscall.F_GETFL),
			0)

		if errno != 0 {
			return nil, false, errors.Join(
				fmt.Errorf("get stdout flags: %w", errno),
				cleanupFD())
		}

		originalNonblocking = flags&uintptr(syscall.O_NONBLOCK) != 0
		if !originalNonblocking {
			restoreMode = true
			err := syscall.SetNonblock(fd, true)
			if err != nil {
				return nil, false, errors.Join(
					fmt.Errorf("make duplicated stdout nonblocking: %w", err),
					cleanupFD())
			}
		}
	}

	file := os.NewFile(uintptr(fd), "clinq stdout")
	if file == nil {
		return nil, false, errors.Join(
			errors.New("wrap duplicated stdout"),
			cleanupFD())
	}

	return &interruptibleStdout{
		File:                file,
		originalFD:          stdoutFD,
		originalNonblocking: originalNonblocking,
		restoreMode:         restoreMode,
	}, true, nil
}
