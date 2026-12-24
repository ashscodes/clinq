//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const windowsOutputHelperEnv = "CLINQ_WINDOWS_OUTPUT_HELPER"

func TestWindowsInterruptsBlockedOutputWrite(t *testing.T) {
	command, stdin, stdout, stderr, cancel := startWindowsOutputHelper(t)
	defer cancel()

	prefix := readWindowsOutputPrefix(t, stdout)
	if !bytes.HasPrefix(prefix, []byte(`{"payload":"`)) {
		t.Fatalf("unexpected output prefix %q", prefix)
	}

	// Leave the rest of stdout unread and ask the child to cancel through a
	// separate pipe.
	_, err := stdin.Write([]byte{1})
	if err != nil {
		t.Fatalf("sending cancellation control: %v", err)
	}

	waitErr := waitForWindowsOutputHelper(t, command)
	got := windowsExitCode(waitErr)
	if got != 1 {
		t.Fatalf("got exit code %d, want 1; process state %v, stderr %q",
			got, command.ProcessState, stderr.String())
	}

	if !bytes.Contains(stderr.Bytes(), []byte("context canceled")) {
		t.Fatalf("got stderr %q, want cancellation diagnostic", stderr.String())
	}
}

func TestWindowsOutputCloseKeepsOriginalPipeOpen(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating output pipe: %v", err)
	}

	defer reader.Close()
	defer writer.Close()

	file, err := duplicateWindowsPipeHandle(syscall.Handle(writer.Fd()), "test stdout")
	if err != nil {
		t.Fatalf("duplicating output handle: %v", err)
	}

	output := &interruptibleStream{File: file}

	err = output.Close()
	if err != nil {
		t.Fatalf("closing duplicated output: %v", err)
	}

	err = output.Close()
	if err != nil {
		t.Fatalf("closing duplicated output a second time: %v", err)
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

func TestWindowsOutputHelper(t *testing.T) {
	// Only the child process should run this code and exit with the CLI's
	// status.
	if os.Getenv(windowsOutputHelperEnv) != "1" {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		// The query reads from a string, leaving stdin free for the parent
		// to send a single byte to cancel the command.
		var control [1]byte
		_, err := io.ReadFull(os.Stdin, control[:])
		if err == nil {
			cancel()
		}
	}()

	input := `{"payload":"` + strings.Repeat("x", 2<<20) + "\"}\n"
	exitCode := runWithStreamFactories(
		ctx,
		[]string{"--output", "jsonl", "where(true)"},
		strings.NewReader(input),
		nil,
		func() (io.WriteCloser, bool, error) {
			return newInterruptibleStdout()
		},
		os.Stdout,
		os.Stderr)

	os.Exit(exitCode)
}

func TestWindowsOutputWriteReportsBrokenPipe(t *testing.T) {
	command, _, stdout, stderr, cancel := startWindowsOutputHelper(t)
	defer cancel()

	prefix := readWindowsOutputPrefix(t, stdout)
	if !bytes.HasPrefix(prefix, []byte(`{"payload":"`)) {
		t.Fatalf("unexpected output prefix %q", prefix)
	}

	// Simulate a downstream command exiting early. The CLI should report a
	// write failure even though nobody cancelled the query.
	err := stdout.Close()
	if err != nil {
		t.Fatalf("closing output reader: %v", err)
	}

	waitErr := waitForWindowsOutputHelper(t, command)
	got := windowsExitCode(waitErr)
	if got != 1 {
		t.Fatalf("got exit code %d, want 1; process state %v, stderr %q",
			got,
			command.ProcessState,
			stderr.String())
	}

	if !strings.Contains(stderr.String(), "clinq: output:") {
		t.Fatalf("got stderr %q, want output error diagnostic", stderr.String())
	}

	if strings.Contains(stderr.String(), "context canceled") {
		t.Fatalf("got cancellation diagnostic for an active caller: %q", stderr.String())
	}
}

func TestWindowsOutputWriteResumesWhenPipeIsDrained(t *testing.T) {
	command, _, stdout, stderr, cancel := startWindowsOutputHelper(t)
	defer cancel()

	prefix := readWindowsOutputPrefix(t, stdout)
	// Drain the pipe before waiting for the child. It needs room to finish
	// writing the record before it can exit.
	remainder, err := io.ReadAll(stdout)
	if err != nil {
		t.Fatalf("reading output: %v", err)
	}

	waitErr := command.Wait()
	if waitErr != nil {
		t.Fatalf("helper failed: %v; process state %v, stderr %q",
			waitErr, command.ProcessState, stderr.String())
	}

	if stderr.Len() != 0 {
		t.Fatalf("got stderr %q, want empty stderr", stderr.String())
	}

	want := `{"payload":"` + strings.Repeat("x", 2<<20) + "\"}\n"
	got := append(prefix, remainder...)
	if string(got) != want {
		t.Fatalf("output did not match complete record: got %d bytes, want %d",
			len(got), len(want))
	}
}

// readWindowsOutputPrefix reads just enough to show that output has started.
// The 2 MiB record is too large for the rest to fit in the pipe.
func readWindowsOutputPrefix(t *testing.T, stdout io.ReadCloser) []byte {
	t.Helper()

	const wantPrefixLength = 16

	data := make([]byte, wantPrefixLength)
	done := make(chan error, 1)

	go func() {
		_, err := io.ReadFull(stdout, data)
		done <- err
	}()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waiting for output prefix: %v", err)
		}

	case <-timer.C:
		_ = stdout.Close()
		t.Fatal("timed out waiting for output prefix")
	}
	return data
}

// startWindowsOutputHelper runs this test binary again with only the helper
// enabled, giving it its own Windows stdin and stdout handles.
func startWindowsOutputHelper(t *testing.T) (*exec.Cmd, io.WriteCloser, io.ReadCloser, *bytes.Buffer, context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsOutputHelper$")
	command.Env = append(os.Environ(), windowsOutputHelperEnv+"=1")

	stdin, err := command.StdinPipe()
	if err != nil {
		cancel()
		t.Fatalf("creating helper stdin: %v", err)
	}

	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatalf("creating helper stdout: %v", err)
	}

	var stderr bytes.Buffer
	command.Stderr = &stderr

	err = command.Start()
	if err != nil {
		cancel()
		t.Fatalf("starting helper: %v", err)
	}

	t.Cleanup(func() {
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	return command, stdin, stdout, &stderr, cancel
}

func waitForWindowsOutputHelper(t *testing.T, command *exec.Cmd) error {
	t.Helper()

	done := make(chan error, 1)

	go func() {
		done <- command.Wait()
	}()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	select {
	case err := <-done:
		return err

	case <-timer.C:
		_ = command.Process.Kill()
		err := <-done
		t.Fatalf("helper did not exit promptly: %v; process state %v", err, command.ProcessState)
		return nil
	}
}

func windowsExitCode(err error) int {
	if err == nil {
		return 0
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}
