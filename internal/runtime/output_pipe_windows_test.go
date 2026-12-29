//go:build windows

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"golang.org/x/sys/windows"
)

func TestOutputDrainAfterEOF(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "output.log")
	sink := newLogSink(path, config.LogRotationSettings{}, nil)
	if err := sink.prepare(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	capture := &OutputCapture{}
	writer, err := capture.addPipe(ctx, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-capture.pipes[0].done:
	case <-ctx.Done():
		t.Fatal("output pipe did not finish reading EOF")
	}
	if err := capture.Drain(); err != nil {
		t.Fatalf("Drain() after EOF = %v", err)
	}
}

func TestOutputDrainFlushesBufferedWritesBeforeTimingOut(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "output.log")
	sink := newLogSink(path, config.LogRotationSettings{}, nil)
	if err := sink.prepare(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.close() }()
	sink.access <- struct{}{}
	blocked := true
	defer func() {
		if blocked {
			<-sink.access
		}
	}()

	capture := &OutputCapture{}
	writer, err := capture.addPipe(ctx, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	data := append(bytes.Repeat([]byte{'x'}, 32*1024), "buffered tail"...)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- capture.Drain() }()
	// Simulate a log write that takes longer than the read's idle budget.
	time.Sleep(outputIdleTimeout + 100*time.Millisecond)
	<-sink.access
	blocked = false

	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("Drain() = %v, want an idle read timeout", err)
		}
	case <-ctx.Done():
		t.Fatal("drain did not finish with an idle writer still open")
	}
	log, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(log, data) {
		t.Fatalf("log has %d of %d bytes after drain, read error = %v", len(log), len(data), err)
	}
}

func TestOutputDrainAndCloseBoundBlockedLogWrite(t *testing.T) {
	t.Parallel()

	// A synchronous destination with a small buffer stalls inside WriteFile,
	// not just while waiting to acquire the sink.
	var read, write windows.Handle
	if err := windows.CreatePipe(&read, &write, nil, 4096); err != nil {
		t.Fatal(err)
	}
	reader := os.NewFile(uintptr(read), "slow-log-reader")
	defer func() { _ = reader.Close() }()
	path := filepath.Join(t.TempDir(), "slow.log")
	sink := newLogSink(path, config.LogRotationSettings{}, nil)
	sink.prepareOnce.Do(func() { sink.file = os.NewFile(uintptr(write), "slow-log-writer") })
	output := &Output{sinks: []*logSink{sink}, stopRotation: make(chan struct{})}
	defer func() { _ = output.Close() }()
	capture := &OutputCapture{}
	writer, err := capture.addPipe(t.Context(), sink)
	if err != nil {
		t.Fatal(err)
	}
	const size = 32 * 1024
	if _, err := writer.Write(bytes.Repeat([]byte{'x'}, size)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(reader, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		err := capture.Drain()
		done <- errors.Join(err, output.Close())
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errOutputDrainBudget) {
			t.Fatalf("cleanup returned %v, want the drain budget error", err)
		}
	case <-time.After(outputDrainBudget + 2*time.Second):
		t.Fatal("cleanup waited on the blocked destination after the drain deadline")
	}

	next := newLogSink(path, config.LogRotationSettings{}, nil)
	defer func() { _ = next.close() }()
	if err := next.prepare(t.Context(), true); err == nil {
		t.Fatal("reopened a destination still owned by a timed-out writer")
	}

	cmd, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	service := config.Default("blocked-restart-test")
	service.Executable = cmd
	service.Arguments = "/d /c exit 0"
	service.Directory = filepath.Dir(path)
	service.NoConsole = true
	service.StdoutPath = "stdout.log"
	service.StderrPath = "SLOW.log"
	service.Logging.TimestampLog = true
	if process, err := Start(service, nil, nil); process != nil {
		<-process.Wait()
		t.Fatal("launched a child while its piped stderr log was still busy")
	} else if err == nil || !strings.Contains(err.Error(), service.StderrPath) {
		t.Fatalf("Start() error = %v, want the busy stderr path", err)
	}

	// Releasing the write must let the worker close its handle and produce EOF.
	go func() {
		n, err := io.Copy(io.Discard, reader)
		if err == nil && n != size-1 {
			err = fmt.Errorf("read %d remaining bytes, want %d", n, size-1)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the recovered destination was not closed")
	}
}

func TestOutputDrainReleasesManualRotation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service := config.Default("manual-rollover-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "child.log"
	service.Logging = config.LogRotationSettings{Enabled: true, Online: true, RotateDelay: time.Hour}
	output, err := OpenOutput(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	capture := &OutputCapture{}
	writer, err := capture.addPipe(ctx, output.stdout)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	rotated := make(chan error, 1)
	go func() { rotated <- output.Rotate(ctx) }()

	path := filepath.Join(service.Directory, service.StdoutPath)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, err := os.Stat(path)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-ticker.C:
		case err := <-rotated:
			t.Fatalf("manual rotation returned before reaching its delay: %v", err)
		case <-ctx.Done():
			t.Fatal("manual rotation did not reach its delay")
		}
	}
	const tail = "buffered during manual rotation\n"
	if _, err := writer.WriteString(tail); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := capture.Drain(); err != nil {
		t.Fatalf("drain while a manual rotation was delayed: %v", err)
	}
	if err := <-rotated; err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != tail {
		t.Fatalf("active log = %q, %v, want %q", data, err, tail)
	}
}

func TestOutputDrainBoundsContinuousWrites(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	sink := newLogSink(filepath.Join(t.TempDir(), "output.log"), config.LogRotationSettings{}, nil)
	defer func() { _ = sink.close() }()
	capture := &OutputCapture{}
	writer, err := capture.addPipe(ctx, sink)
	if err != nil {
		t.Fatal(err)
	}
	writes := make(chan struct{})
	go func() {
		defer close(writes)
		defer func() { _ = writer.Close() }()
		ticker := time.NewTicker(30 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := writer.WriteString("descendant output\n"); err != nil {
				return
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	if err := capture.Drain(); !errors.Is(err, errOutputDrainBudget) {
		t.Fatalf("Drain() = %v, want the post-exit budget error", err)
	}
	<-writes
}

func TestProcessRuntimeExcludesOutputDrain(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sink := newLogSink(filepath.Join(t.TempDir(), "output.log"), config.LogRotationSettings{}, nil)
	defer func() { _ = sink.close() }()
	capture := &OutputCapture{}
	writer, err := capture.addPipe(ctx, sink)
	if err != nil {
		t.Fatal(err)
	}
	// Retain the writer to simulate a descendant that inherited stdout.
	defer func() { _ = writer.Close() }()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "exit", "0")
	cmd.Stdout = writer
	process := &Process{cmd: cmd, done: make(chan Result, 1), capture: capture, started: time.Now()}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go process.wait()
	select {
	case result := <-process.Wait():
		if result.ExitCode != 0 || !errors.Is(result.Err, os.ErrDeadlineExceeded) {
			t.Fatalf("managed child returned %+v, want a successful child and an idle drain error", result)
		}
		if cleanup := time.Since(process.started) - result.Runtime; cleanup < outputIdleTimeout/2 {
			t.Fatalf("reported child runtime %s includes the output drain", result.Runtime)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for the child result")
	}
}

func TestPipedStartupRotationDoesNotDelayLaunch(t *testing.T) {
	t.Parallel()

	executable, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	service := config.Default("startup-log-test")
	service.Executable = executable
	service.Arguments = "/d /c echo child-output"
	service.Directory = t.TempDir()
	service.StdoutPath = "child.log"
	service.NoConsole = true
	service.KillProcessTree = false
	service.Logging = config.LogRotationSettings{Enabled: true, TimestampLog: true, RotateDelay: 15 * time.Second}
	logPath := filepath.Join(service.Directory, service.StdoutPath)
	if err := os.WriteFile(logPath, []byte("old log"), 0o600); err != nil {
		t.Fatal(err)
	}
	type startResult struct {
		process *Process
		err     error
	}
	started := make(chan startResult, 1)
	go func() {
		process, err := Start(service, nil, nil)
		started <- startResult{process, err}
	}()
	var process *Process
	select {
	case result := <-started:
		if result.err != nil {
			t.Fatal(result.err)
		}
		process = result.process
	case <-time.After(5 * time.Second):
		t.Fatal("startup rotation delay blocked the piped child launch")
	}
	select {
	case result := <-process.Wait():
		if result.ExitCode != 0 || result.Err != nil {
			t.Fatalf("managed child returned %+v", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for child output")
	}
	archives, err := filepath.Glob(filepath.Join(service.Directory, "child-*.log"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("startup archives = %q, %v, want one", archives, err)
	}
	if data, err := os.ReadFile(logPath); err != nil || !strings.Contains(string(data), "child-output") {
		t.Fatalf("current child log = %q, %v", data, err)
	}
}

func TestDetachedChildKeepsDirectOutput(t *testing.T) {
	const signalEnv = "NSSMR_TEST_DETACH_SIGNAL"
	if signal := os.Getenv(signalEnv); signal != "" {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(signal); err == nil {
				fmt.Println("output after detaching")
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("parent did not signal the detached child")
	}
	t.Parallel()

	dir := t.TempDir()
	signal := filepath.Join(dir, "detached")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	service := config.Default("detach-test")
	service.Directory = dir
	service.Executable = executable
	service.Arguments = "-test.run=^TestDetachedChildKeepsDirectOutput$"
	service.EnvironmentExtra = []string{signalEnv + "=" + signal}
	service.RedirectHook = true
	service.NoConsole = true
	service.KillProcessTree = false
	service.StopMethodSkip = config.StopMethodAll
	service.StdoutPath = "child.log"
	output, err := OpenOutput(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	process, err := Start(service, nil, output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(signal, nil, 0o600) })
	if detached, err := process.Stop(); err != nil || !detached {
		t.Fatalf("Stop() = %t, %v, want detached child", detached, err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signal, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-process.Wait():
		if result.ExitCode != 0 || result.Err != nil {
			t.Fatalf("detached child returned %+v", result)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for detached child")
	}
	data, err := os.ReadFile(filepath.Join(dir, service.StdoutPath))
	if err != nil || !strings.Contains(string(data), "output after detaching") {
		t.Fatalf("detached child log = %q, %v", data, err)
	}
}
