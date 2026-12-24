//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCLIInterruptsBlockedOutputWrite(t *testing.T) {
	executable := buildCLI(t)

	for _, initialNonblocking := range []bool{false, true} {
		mode := "blocking"
		if initialNonblocking {
			mode = "nonblocking"
		}

		t.Run(mode, func(t *testing.T) {
			runCLIInterruptsBlockedOutputWrite(t, executable, initialNonblocking)
		})
	}
}

// hasFD checks the bit for one descriptor. The integers holding those bits
// can differ in size and signedness across platforms.
func hasFD(set *syscall.FdSet, fd int) bool {
	bits := reflect.ValueOf(set).Elem().FieldByName("Bits")
	wordBits := bits.Type().Elem().Bits()
	word := bits.Index(fd / wordBits)
	mask := uint64(1) << uint(fd%wordBits)

	switch word.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return uint64(word.Int())&mask != 0

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return word.Uint()&mask != 0

	default:
		panic("unsupported fd_set word type")
	}
}

func runCLIInterruptsBlockedOutputWrite(
	t *testing.T,
	executable string,
	initialNonblocking bool) {
	inputFile, err := os.CreateTemp(t.TempDir(), "large-input-*.jsonl")
	if err != nil {
		t.Fatalf("creating input file: %v", err)
	}

	defer inputFile.Close()

	// Give the child enough input to fill the output pipe without waiting
	// for the parent to supply another record.
	input := strings.Repeat("{\"id\":1}\n", 200_000)
	_, err = io.WriteString(inputFile, input)
	if err != nil {
		t.Fatalf("writing input file: %v", err)
	}

	_, err = inputFile.Seek(0, io.SeekStart)
	if err != nil {
		t.Fatalf("rewinding input file: %v", err)
	}

	fds := make([]int, 2)
	err = syscall.Pipe(fds)
	if err != nil {
		t.Fatalf("creating stdout pipe: %v", err)
	}

	syscall.CloseOnExec(fds[0])
	syscall.CloseOnExec(fds[1])

	stdoutReader := os.NewFile(uintptr(fds[0]), "stdout reader")
	stdoutWriter := os.NewFile(uintptr(fds[1]), "stdout writer")
	if stdoutReader == nil || stdoutWriter == nil {
		t.Fatal("wrapping stdout pipe descriptors")
	}

	t.Cleanup(func() {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
	})

	stdoutFD := fds[1]
	err = syscall.SetNonblock(stdoutFD, initialNonblocking)
	if err != nil {
		t.Fatalf("setting initial stdout mode: %v", err)
	}

	before := fdIsNonblocking(t, stdoutFD)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	command := exec.CommandContext(
		ctx,
		executable,
		"--output",
		"jsonl",
		"where(true)")

	command.Stdin = inputFile
	command.Stdout = stdoutWriter

	var stderr bytes.Buffer
	command.Stderr = &stderr
	err = command.Start()
	if err != nil {
		t.Fatalf("starting CLI: %v", err)
	}

	waited := false

	defer func() {
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()

	err = waitForFullPipe(t, stdoutReader, stdoutWriter)
	if err != nil {
		killErr := command.Process.Kill()
		waitErr := command.Wait()
		waited = true
		t.Fatalf(
			"waiting for full stdout pipe: %v (kill: %v, wait: %v, process state: %v, stderr: %q)",
			err,
			killErr,
			waitErr,
			command.ProcessState,
			stderr.String())
	}

	err = command.Process.Signal(os.Interrupt)
	if err != nil {
		killErr := command.Process.Kill()
		waitErr := command.Wait()
		waited = true
		t.Fatalf(
			"interrupting CLI: %v (kill: %v, wait: %v, process state: %v, stderr: %q)",
			err,
			killErr,
			waitErr,
			command.ProcessState,
			stderr.String())
	}

	waitErr := command.Wait()
	waited = true

	if ctx.Err() != nil {
		t.Fatalf(
			"CLI did not exit after interrupt: %v (process state: %v, stderr: %q)",
			ctx.Err(),
			command.ProcessState,
			stderr.String())
	}

	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf(
			"got wait error %v, want exit status 1 (process state: %v, stderr: %q)",
			waitErr,
			command.ProcessState,
			stderr.String())
	}

	if exitErr.ExitCode() != 1 {
		t.Fatalf(
			"got exit code %d, want 1 (process state: %v, stderr: %q)",
			exitErr.ExitCode(),
			command.ProcessState,
			stderr.String())
	}

	if !bytes.Contains(stderr.Bytes(), []byte("context canceled")) {
		t.Fatalf(
			"got stderr %q, want cancellation diagnostic (process state: %v)",
			stderr.String(),
			command.ProcessState)
	}

	// The child inherited this end of the pipe, so any change it leaves
	// behind is visible to the parent too.
	after := fdIsNonblocking(t, stdoutFD)
	if after != before {
		t.Fatalf(
			"stdout mode changed: before nonblocking=%t, after=%t",
			before,
			after)
	}
}

func setFD(t *testing.T, set *syscall.FdSet, fd int) {
	t.Helper()

	bits := reflect.ValueOf(set).Elem().FieldByName("Bits")
	wordBits := bits.Type().Elem().Bits()
	if fd < 0 || fd >= bits.Len()*wordBits {
		t.Fatalf("file descriptor %d exceeds select capacity", fd)
	}

	word := bits.Index(fd / wordBits)
	mask := uint64(1) << uint(fd%wordBits)

	switch word.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		word.SetInt(word.Int() | int64(mask))

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		word.SetUint(word.Uint() | mask)

	default:
		t.Fatalf("unsupported fd_set word type %s", word.Kind())
	}
}

// waitForFullPipe leaves stdout unread so the pipe can fill up. Once data
// arrives, we wait for a full 40 ms interval with no room to write.
func waitForFullPipe(t *testing.T, reader, writer *os.File) error {
	readFD := int(reader.Fd())
	writeFD := int(writer.Fd())
	deadline := time.Now().Add(3 * time.Second)
	readable := false

	for time.Now().Before(deadline) {
		timeout := syscall.Timeval{Usec: 40_000}
		if !readable {
			readSet := syscall.FdSet{}
			setFD(t, &readSet, readFD)

			err := selectFDs(readFD+1, &readSet, nil, &timeout)
			if err != nil {
				if errors.Is(err, syscall.EINTR) {
					continue
				}
				return fmt.Errorf("waiting for stdout readability: %w", err)
			}

			readable = hasFD(&readSet, readFD)
			continue
		}

		// Select changes the set to show which descriptors are ready, so
		// each attempt needs a fresh set.
		writeSet := syscall.FdSet{}
		setFD(t, &writeSet, writeFD)
		err := selectFDs(writeFD+1, nil, &writeSet, &timeout)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return fmt.Errorf("waiting for stdout writability: %w", err)
		}

		if !hasFD(&writeSet, writeFD) {
			return nil
		}
		time.Sleep(2 * time.Millisecond)
	}
	return errors.New("stdout pipe did not become readable and remain non-writable for 40ms before deadline")
}
