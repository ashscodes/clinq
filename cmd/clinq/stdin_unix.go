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

type interruptibleStdin struct {
	*os.File
	originalFD          int
	originalNonblocking bool
	restoreMode         bool
	closeOnce           sync.Once
	closeErr            error
}

func (s *interruptibleStdin) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.File.Close()
		if s.restoreMode {
			err := syscall.SetNonblock(s.originalFD, s.originalNonblocking)
			if err != nil {
				s.closeErr = errors.Join(
					s.closeErr,
					fmt.Errorf("restore stdin mode: %w", err))
			}
		}
	})
	return s.closeErr
}

func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	const stdinFD = 0

	var stat syscall.Stat_t
	err := syscall.Fstat(stdinFD, &stat)
	if err != nil {
		return nil, false, fmt.Errorf("stat stdin: %w", err)
	}

	fd, err := syscall.Dup(stdinFD)
	if err != nil {
		return nil, false, fmt.Errorf("duplicate stdin: %w", err)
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
				fmt.Errorf("close duplicated stdin: %w", err))
		}

		if restoreMode {
			err := syscall.SetNonblock(stdinFD, originalNonblocking)
			if err != nil {
				cleanupErr = errors.Join(
					cleanupErr,
					fmt.Errorf("restore stdin mode: %w", err))
			}
		}
		return cleanupErr
	}

	if needsNonblocking {
		flags, _, errno := syscall.Syscall(
			syscall.SYS_FCNTL,
			uintptr(stdinFD),
			uintptr(syscall.F_GETFL),
			0)

		if errno != 0 {
			return nil, false, errors.Join(
				fmt.Errorf("get stdin flags: %w", errno),
				cleanupFD())
		}

		originalNonblocking = flags&uintptr(syscall.O_NONBLOCK) != 0
		if !originalNonblocking {
			restoreMode = true
			err := syscall.SetNonblock(fd, true)
			if err != nil {
				return nil, false, errors.Join(
					fmt.Errorf("make duplicated stdin nonblocking: %w", err),
					cleanupFD())
			}
		}
	}

	file := os.NewFile(uintptr(fd), "clinq stdin")
	if file == nil {
		return nil, false, errors.Join(
			errors.New("wrap duplicated stdin"),
			cleanupFD())
	}

	return &interruptibleStdin{
		File:                file,
		originalFD:          stdinFD,
		originalNonblocking: originalNonblocking,
		restoreMode:         restoreMode,
	}, true, nil
}
