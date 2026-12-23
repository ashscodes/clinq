//go:build windows

package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestInterruptibleStdinCloseInterruptsBlockedRead(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating pipe: %v", err)
	}

	defer reader.Close()

	var stdin *interruptibleStdin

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

	stdin = &interruptibleStdin{File: file}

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

	stdin := &interruptibleStdin{File: file}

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
