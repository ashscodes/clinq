//go:build windows

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// secondReadSignal tells the test when the CLI asks for more data. It
// signals just before the underlying read begins.
type secondReadSignal struct {
	io.ReadCloser
	readCount  int
	secondRead chan struct{}
}

func (s *secondReadSignal) Read(p []byte) (int, error) {
	s.readCount++
	if s.readCount == 2 {
		close(s.secondRead)
	}
	return s.ReadCloser.Read(p)
}

func TestInterruptibleStdinCloseInterruptsBlockedRead(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating pipe: %v", err)
	}

	defer reader.Close()

	var stdin *interruptibleStream

	defer func() {
		_ = writer.Close()
		if stdin != nil {
			_ = stdin.Close()
		}
	}()

	file, err := duplicateWindowsPipeHandle(syscall.Handle(reader.Fd()), "test stdin")
	if err != nil {
		t.Fatalf("duplicating pipe reader: %v", err)
	}

	stdin = &interruptibleStream{File: file}

	readStarted := make(chan struct{})
	readDone := make(chan error, 1)

	go func() {
		close(readStarted)
		_, readErr := stdin.Read(make([]byte, 1))
		readDone <- readErr
	}()

	<-readStarted

	closeDone := make(chan error, 1)

	go func() {
		closeDone <- stdin.Close()
	}()

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	var readErr error
	var closeErr error
	readReturned := false
	closeReturned := false

	// Read and Close can finish in either order. Keep the writer open so the
	// read cannot finish just because it reached the end of the pipe.
	for !readReturned || !closeReturned {
		select {
		case readErr = <-readDone:
			readReturned = true

		case closeErr = <-closeDone:
			closeReturned = true

		case <-timer.C:
			t.Fatalf("timed out waiting for read and close (read returned: %t, close returned: %t)",
				readReturned, closeReturned)
		}
	}

	if closeErr != nil {
		t.Fatalf("closing duplicated stdin: %v", closeErr)
	}

	if readErr == nil {
		t.Fatal("blocked read succeeded after its pipe handle was closed")
	}

	_, err = writer.Write([]byte("x"))
	if err != nil {
		t.Fatalf("writing through original pipe: %v", err)
	}

	got := make([]byte, 1)
	_, err = reader.Read(got)
	if err != nil {
		t.Fatalf("reading through original pipe: %v", err)
	}

	if string(got) != "x" {
		t.Fatalf("got original pipe data %q, want %q", got, "x")
	}
}

func TestInterruptibleStdinCloseKeepsOriginalPipeOpen(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating pipe: %v", err)
	}
	defer reader.Close()
	defer writer.Close()

	file, err := duplicateWindowsPipeHandle(syscall.Handle(reader.Fd()), "test stdin")
	if err != nil {
		t.Fatalf("duplicating pipe reader: %v", err)
	}

	stdin := &interruptibleStream{File: file}

	err = stdin.Close()
	if err != nil {
		t.Fatalf("closing duplicated stdin: %v", err)
	}

	err = stdin.Close()
	if err != nil {
		t.Fatalf("closing duplicated stdin a second time: %v", err)
	}

	_, err = writer.Write([]byte("x"))
	if err != nil {
		t.Fatalf("writing through original pipe: %v", err)
	}

	got := make([]byte, 1)
	_, err = reader.Read(got)
	if err != nil {
		t.Fatalf("reading through original pipe: %v", err)
	}

	if string(got) != "x" {
		t.Fatalf("got original pipe data %q, want %q", got, "x")
	}
}

func TestWindowsCallerCancellationInterruptsIdleFullScan(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating stdin pipe: %v", err)
	}

	defer reader.Close()
	defer writer.Close()

	// Temporarily point the real stdin at our pipe so the CLI prepares it as
	// it would in a child process. This changes process-wide state.
	originalStdin := os.Stdin
	os.Stdin = reader

	stdin, owned, err := newInterruptibleStdin()
	os.Stdin = originalStdin

	if err != nil {
		t.Fatalf("preparing stdin: %v", err)
	}

	if !owned {
		t.Fatal("pipe stdin was not marked as owned")
	}

	signaledStdin := &secondReadSignal{
		ReadCloser: stdin,
		secondRead: make(chan struct{}),
	}

	stdoutReader, stdoutWriter := io.Pipe()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

	var stderr bytes.Buffer
	var exitCode int

	finished := make(chan struct{})

	defer func() {
		cancel()
		_ = writer.Close()
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Error("run did not finish during cleanup")
		}
	}()

	go func() {
		exitCode = runWithStreamFactories(
			ctx,
			[]string{"--output", "jsonl", "where(true)"},
			nil,
			func() (io.ReadCloser, bool, error) {
				return signaledStdin, owned, nil
			},
			nil,
			stdoutWriter,
			&stderr)
		close(finished)
	}()

	type outputResult struct {
		data []byte
		err  error
	}

	firstOutput := make(chan outputResult, 1)

	go func() {
		data := make([]byte, len("{\"id\":1}\n"))
		_, readErr := io.ReadFull(stdoutReader, data)
		firstOutput <- outputResult{data: data, err: readErr}
	}()

	_, err = writer.Write([]byte("{\"id\":1}\n"))
	if err != nil {
		t.Fatalf("writing first stdin record: %v", err)
	}

	select {
	case result := <-firstOutput:
		if result.err != nil {
			t.Fatalf("waiting for first output record: %v", result.err)
		}

		if string(result.data) != "{\"id\":1}\n" {
			t.Fatalf("got first output %q, want %q", result.data, "{\"id\":1}\n")
		}

	case <-finished:
		t.Fatalf("run returned before first output: exit %d, stderr %q", exitCode, stderr.String())

	case <-ctx.Done():
		t.Fatalf("waiting for first output: %v", ctx.Err())
	}

	// The CLI may still be finishing the first write. Wait until it asks
	// for more input before cancelling the scan.
	select {
	case <-signaledStdin.secondRead:

	case <-finished:
		t.Fatalf("run returned before the next stdin read: exit %d, stderr %q", exitCode, stderr.String())

	case <-ctx.Done():
		t.Fatalf("waiting for the next stdin read: %v", ctx.Err())
	}

	cancel()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	select {
	case <-finished:
	case <-timer.C:
		t.Fatal("run did not finish after caller cancellation")
	}

	if exitCode != 1 {
		t.Fatalf("got exit code %d, want 1; stderr: %s", exitCode, stderr.String())
	}

	if !strings.Contains(stderr.String(), "context canceled") {
		t.Fatalf("got stderr %q, want a cancellation diagnostic", stderr.String())
	}

	err = stdoutWriter.Close()
	if err != nil {
		t.Fatalf("closing test stdout pipe: %v", err)
	}

	extra, err := io.ReadAll(stdoutReader)
	if err != nil {
		t.Fatalf("reading remaining stdout: %v", err)
	}

	if len(extra) != 0 {
		t.Fatalf("got unexpected trailing stdout %q", extra)
	}
}
