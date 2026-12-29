//go:build windows

package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

const (
	outputIdleTimeout = 2 * time.Second
	outputDrainBudget = 5 * time.Second
)

var errOutputDrainBudget = errors.New("post-exit output drain exceeded its time budget")

// OutputCapture contains the readers for one command's piped output.
type OutputCapture struct {
	pipes     []*outputPipe
	hook      bool
	drainOnce sync.Once
	drainErr  error
}

type outputPipe struct {
	sink   *logSink
	reader *os.File
	writer *os.File
	cancel context.CancelCauseFunc
	done   chan struct{}
	err    error

	mu       sync.Mutex
	draining bool
	closed   bool
}

func (c *OutputCapture) addPipe(ctx context.Context, sink *logSink) (*os.File, error) {
	reader, writer, err := newOutputPipe()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	pipe := &outputPipe{sink: sink, reader: reader, writer: writer, cancel: cancel, done: make(chan struct{})}
	c.pipes = append(c.pipes, pipe)
	go pipe.copyOutput(ctx, c.hook)
	return writer, nil
}

func newOutputPipe() (*os.File, *os.File, error) {
	// An overlapped read handle supports deadlines on the minimum Go version.
	// The child receives a normal synchronous write handle.
	name := `\\.\pipe\nssmr-output-` + rand.Text()
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, nil, err
	}
	handle, err := windows.CreateNamedPipe(path,
		windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, 0, 32*1024, 0, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("create output pipe: %w", err)
	}
	reader := os.NewFile(uintptr(handle), name)
	if err := reader.SetReadDeadline(time.Time{}); err != nil {
		_ = reader.Close()
		return nil, nil, fmt.Errorf("configure output pipe deadlines: %w", err)
	}
	writer, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		_ = reader.Close()
		return nil, nil, fmt.Errorf("open output pipe writer: %w", err)
	}
	return reader, writer, nil
}

func (c *OutputCapture) closeWriters() error {
	var err error
	for _, pipe := range c.pipes {
		err = joinRuntimeError(err, pipe.writer.Close())
	}
	return err
}

// Drain flushes pending output after the command exits. It bounds idle reads
// and the total time spent accepting output from surviving descendants.
func (c *OutputCapture) Drain() error {
	if c == nil {
		return nil
	}
	c.drainOnce.Do(func() {
		c.drainErr = c.drain()
	})
	return c.drainErr
}

func (c *OutputCapture) drain() error {
	if len(c.pipes) == 0 {
		return nil
	}
	timer := time.NewTimer(outputDrainBudget)
	defer timer.Stop()

	var err error
	for _, pipe := range c.pipes {
		select {
		case <-pipe.done:
			continue
		default:
		}
		// Wake a rotation on this sink regardless of which command started it.
		pipe.sink.beginDelayBypass()
		defer pipe.sink.endDelayBypass()
		if deadlineErr := pipe.resetIdleDeadline(true); deadlineErr != nil {
			pipe.cancel(deadlineErr)
			err = joinRuntimeError(err, deadlineErr)
		}
	}
	for _, pipe := range c.pipes {
		select {
		case <-pipe.done:
			err = joinRuntimeError(err, pipe.err)
		case <-timer.C:
			// Canceling the reader cannot interrupt a synchronous filesystem call.
			// The worker retains its buffer and sink until that call returns.
			c.abort(errOutputDrainBudget)
			return errors.Join(err, errOutputDrainBudget)
		}
	}
	return err
}

func (c *OutputCapture) abort(cause error) {
	if c != nil {
		for _, pipe := range c.pipes {
			pipe.cancel(cause)
		}
	}
}

func (p *outputPipe) resetIdleDeadline(drain bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.draining = p.draining || drain
	if p.draining && !p.closed {
		return p.reader.SetReadDeadline(time.Now().Add(outputIdleTimeout))
	}
	return nil
}

func (p *outputPipe) closeReader() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		_ = p.reader.Close()
	}
}

func (p *outputPipe) copyOutput(ctx context.Context, hook bool) {
	defer close(p.done)
	defer p.cancel(nil)
	defer p.closeReader()
	stop := context.AfterFunc(ctx, p.closeReader)
	defer stop()

	sink := p.sink
	prepareErr := sink.prepare(ctx, true)
	sink.recordError(prepareErr)
	buffer := make([]byte, 32*1024)
	for {
		if cause := context.Cause(ctx); cause != nil {
			p.err = cause
			return
		}
		// A slow write or rollover must not consume the next read's idle budget.
		if err := p.resetIdleDeadline(false); err != nil {
			p.err = err
			return
		}
		n, err := p.reader.Read(buffer)
		// If opening the log failed, keep draining the pipe without waiting
		// behind a filesystem operation that may still own the sink.
		if n > 0 && prepareErr == nil {
			if writeErr := sink.writeOutput(ctx, buffer[:n], hook); writeErr != nil {
				p.err = context.Cause(ctx)
				if p.err == nil {
					p.err = writeErr
				}
				return
			}
		}
		if err != nil {
			if cause := context.Cause(ctx); cause != nil {
				p.err = cause
			} else if !errors.Is(err, io.EOF) {
				p.err = fmt.Errorf("read output for %s: %w", sink.path, err)
			}
			return
		}
	}
}
