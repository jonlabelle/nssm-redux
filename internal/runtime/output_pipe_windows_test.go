//go:build windows

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
)

func TestOutputDrainAfterEOF(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "output.log")
	sink, err := openLogSink(path, config.LogRotationSettings{}, nil)
	if err != nil {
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
	sink, err := openLogSink(path, config.LogRotationSettings{}, nil)
	if err != nil {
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
	output, err := OpenOutput(service)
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
