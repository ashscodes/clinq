//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// The parent and child share the pipe's status flags. Checking both starting
// modes catches a CLI that always resets stdin to blocking mode.
func TestCLIArgumentPathsPreserveInheritedStdinMode(t *testing.T) {
	executable := buildCLI(t)

	tests := []struct {
		name       string
		args       []string
		input      string
		wantStdout string
		wantCode   int
	}{
		{
			name:     "help",
			args:     []string{"--help"},
			wantCode: 0,
		},
		{
			name:     "invalid query",
			args:     []string{"where(@"},
			wantCode: 2,
		},
		{
			name:       "take one while stdin remains open",
			args:       []string{"--output", "jsonl", "take(1)"},
			input:      `[{"id":1},`,
			wantStdout: "{\"id\":1}\n",
			wantCode:   0,
		},
		{
			name:     "malformed JSONL input",
			args:     []string{"--output", "jsonl", "where(true)"},
			input:    "{malformed}\n",
			wantCode: 1,
		},
	}

	for _, initialNonblocking := range []bool{false, true} {
		mode := "blocking"
		if initialNonblocking {
			mode = "nonblocking"
		}

		t.Run(mode, func(t *testing.T) {
			fds := make([]int, 2)
			err := syscall.Pipe(fds)
			if err != nil {
				t.Fatalf("creating stdin pipe: %v", err)
			}

			reader := os.NewFile(uintptr(fds[0]), "stdin")
			writer := os.NewFile(uintptr(fds[1]), "stdin writer")
			if reader == nil || writer == nil {
				t.Fatal("wrapping stdin pipe descriptors")
			}

			t.Cleanup(func() {
				_ = reader.Close()
				_ = writer.Close()
			})

			err = syscall.SetNonblock(fds[0], initialNonblocking)
			if err != nil {
				t.Fatalf("setting initial stdin mode: %v", err)
			}

			before := fdIsNonblocking(t, fds[0])

			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					if tt.input != "" {
						_, err := writer.Write([]byte(tt.input))
						if err != nil {
							t.Fatalf("writing stdin: %v", err)
						}
					}

					var stdout bytes.Buffer

					ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
					defer cancel()

					command := exec.CommandContext(ctx, executable, tt.args...)
					command.Stdin = reader
					command.Stdout = &stdout

					err := command.Run()
					if ctx.Err() != nil {
						t.Fatalf("CLI did not exit before timeout: %v", ctx.Err())
					}

					code := 0
					if err != nil {
						var exitErr *exec.ExitError
						if !errors.As(err, &exitErr) {
							t.Fatalf("running CLI: %v", err)
						}
						code = exitErr.ExitCode()
					}

					if code != tt.wantCode {
						t.Fatalf("got exit code %d, want %d", code, tt.wantCode)
					}

					got := stdout.String()
					if got != tt.wantStdout {
						t.Fatalf("got stdout %q, want %q", got, tt.wantStdout)
					}

					after := fdIsNonblocking(t, fds[0])
					if after != before {
						t.Fatalf(
							"stdin mode changed: before nonblocking=%t, after=%t",
							before,
							after)
					}
				})
			}
		})
	}
}

func TestCLIInterruptPreservesInheritedStdinMode(t *testing.T) {
	executable := buildCLI(t)

	for _, initialNonblocking := range []bool{false, true} {
		mode := "blocking"
		if initialNonblocking {
			mode = "nonblocking"
		}

		t.Run(mode, func(t *testing.T) {
			fds := make([]int, 2)
			err := syscall.Pipe(fds)
			if err != nil {
				t.Fatalf("creating stdin pipe: %v", err)
			}

			stdinReader := os.NewFile(uintptr(fds[0]), "stdin")
			stdinWriter := os.NewFile(uintptr(fds[1]), "stdin writer")
			if stdinReader == nil || stdinWriter == nil {
				t.Fatal("wrapping stdin pipe descriptors")
			}

			t.Cleanup(func() {
				_ = stdinReader.Close()
				_ = stdinWriter.Close()
			})

			err = syscall.SetNonblock(fds[0], initialNonblocking)
			if err != nil {
				t.Fatalf("setting initial stdin mode: %v", err)
			}

			before := fdIsNonblocking(t, fds[0])

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			command := exec.CommandContext(ctx, executable, "where(true)")
			command.Stdin = stdinReader

			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatalf("creating stdout pipe: %v", err)
			}

			stderr, err := command.StderrPipe()
			if err != nil {
				t.Fatalf("creating stderr pipe: %v", err)
			}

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

			_, err = stdinWriter.Write([]byte("{\"id\":1}\n"))
			if err != nil {
				t.Fatalf("writing stdin: %v", err)
			}

			// Wait for the first record to reach stdout before sending the
			// interrupt. This exercises cleanup after the CLI has used
			// stdin.
			const wantPrefix = `[{"id":1}`
			prefix := make([]byte, len(wantPrefix))
			_, err = io.ReadFull(stdout, prefix)
			if err != nil {
				t.Fatalf("waiting for first output record: %v", err)
			}

			if string(prefix) != wantPrefix {
				t.Fatalf("got output prefix %q, want %q", prefix, wantPrefix)
			}

			err = command.Process.Signal(os.Interrupt)
			if err != nil {
				t.Fatalf("interrupting CLI: %v", err)
			}

			type pipeResult struct {
				err error
			}

			stdoutDone := make(chan pipeResult, 1)

			go func() {
				_, err := io.Copy(io.Discard, stdout)
				stdoutDone <- pipeResult{err: err}
			}()

			var stderrOutput bytes.Buffer

			stderrDone := make(chan pipeResult, 1)

			go func() {
				_, err := io.Copy(&stderrOutput, stderr)
				stderrDone <- pipeResult{err: err}
			}()

			result := <-stdoutDone
			if result.err != nil {
				t.Fatalf("reading stdout: %v", result.err)
			}

			result = <-stderrDone
			if result.err != nil {
				t.Fatalf("reading stderr: %v", result.err)
			}

			waitErr := command.Wait()
			waited = true
			if ctx.Err() != nil {
				t.Fatalf("CLI did not exit after interrupt: %v", ctx.Err())
			}

			var exitErr *exec.ExitError
			if !errors.As(waitErr, &exitErr) {
				t.Fatalf("got wait error %v, want exit status 1", waitErr)
			}

			if exitErr.ExitCode() != 1 {
				t.Fatalf("got exit code %d, want 1", exitErr.ExitCode())
			}

			if !bytes.Contains(stderrOutput.Bytes(), []byte("context canceled")) {
				t.Fatalf("got stderr %q, want cancellation diagnostic", stderrOutput.String())
			}

			after := fdIsNonblocking(t, fds[0])
			if after != before {
				t.Fatalf(
					"stdin mode changed: before nonblocking=%t, after=%t",
					before,
					after)
			}
		})
	}
}

func TestCLIWaitsForAdditionalInputPreservesInheritedStdinMode(t *testing.T) {
	executable := buildCLI(t)

	for _, initialNonblocking := range []bool{false, true} {
		mode := "blocking"
		if initialNonblocking {
			mode = "nonblocking"
		}

		t.Run(mode, func(t *testing.T) {
			fds := make([]int, 2)
			err := syscall.Pipe(fds)
			if err != nil {
				t.Fatalf("creating stdin pipe: %v", err)
			}

			syscall.CloseOnExec(fds[0])
			syscall.CloseOnExec(fds[1])

			reader := os.NewFile(uintptr(fds[0]), "stdin")
			writer := os.NewFile(uintptr(fds[1]), "stdin writer")
			if reader == nil || writer == nil {
				t.Fatal("wrapping stdin pipe descriptors")
			}

			t.Cleanup(func() {
				_ = reader.Close()
				_ = writer.Close()
			})

			err = syscall.SetNonblock(fds[0], initialNonblocking)
			if err != nil {
				t.Fatalf("setting initial stdin mode: %v", err)
			}

			before := fdIsNonblocking(t, fds[0])

			runCLIWaitsForAdditionalInput(t, executable, reader, writer)

			after := fdIsNonblocking(t, fds[0])
			if after != before {
				t.Fatalf(
					"stdin mode changed: before nonblocking=%t, after=%t",
					before,
					after)
			}
		})
	}
}

func fdIsNonblocking(t *testing.T, fd int) bool {
	t.Helper()

	flags, _, errno := syscall.Syscall(
		syscall.SYS_FCNTL,
		uintptr(fd),
		uintptr(syscall.F_GETFL),
		0)

	if errno != 0 {
		t.Fatal(errno)
	}
	return flags&uintptr(syscall.O_NONBLOCK) != 0
}
