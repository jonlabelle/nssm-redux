//go:build windows

package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
)

// Output owns the redirected logs for a managed process and its hooks.
type Output struct {
	stdout           *logSink
	stderr           *logSink
	sinks            []*logSink
	piped            bool
	stopRotation     chan struct{}
	stopRotationOnce sync.Once
}

type logSink struct {
	path         string
	rotation     config.LogRotationSettings
	stopRotation <-chan struct{}
	access       chan struct{}
	file         *os.File
	lineStart    bool
	size         uint64
	prepareOnce  sync.Once
	prepareErr   error

	drainMu      sync.Mutex
	drainCount   int
	drainStarted chan struct{}

	errMu sync.Mutex
	err   error
}

// OpenOutput prepares log files before the first hook runs.
func OpenOutput(ctx context.Context, service config.Service) (*Output, error) {
	return openOutput(ctx, service, true)
}

// OpenOutputForStop opens the configured logs for a stop hook after canceled startup.
func OpenOutputForStop(service config.Service) (*Output, error) {
	return openOutput(context.Background(), service, false)
}

func openOutput(ctx context.Context, service config.Service, rotateOnOpen bool) (*Output, error) {
	service.Normalize()
	dir, err := expandWindowsString(service.Directory)
	if err != nil {
		return nil, fmt.Errorf("expand startup directory: %w", err)
	}
	output, err := configureOutput(service, dir)
	if err != nil {
		return nil, err
	}
	if err := output.prepare(ctx, rotateOnOpen); err != nil {
		return nil, joinRuntimeError(err, output.Close())
	}
	return output, nil
}

func configureOutput(service config.Service, dir string) (*Output, error) {
	stdout, err := resolveIOPath(dir, service.StdoutPath)
	if err != nil {
		return nil, fmt.Errorf("resolve stdout path: %w", err)
	}
	stderr, err := resolveIOPath(dir, service.StderrPath)
	if err != nil {
		return nil, fmt.Errorf("resolve stderr path: %w", err)
	}
	if stdout == "" && stderr == "" {
		return nil, nil
	}

	output := &Output{
		piped:        service.Logging.TimestampLog || (service.Logging.Enabled && service.Logging.Online),
		stopRotation: make(chan struct{}),
	}
	if stdout != "" {
		output.stdout = newLogSink(stdout, service.Logging, output.stopRotation)
		output.sinks = append(output.sinks, output.stdout)
	}
	if stderr != "" {
		if strings.EqualFold(stderr, stdout) {
			output.stderr = output.stdout
		} else {
			output.stderr = newLogSink(stderr, service.Logging, output.stopRotation)
			output.sinks = append(output.sinks, output.stderr)
		}
	}
	return output, nil
}

func (o *Output) prepare(ctx context.Context, rotateOnOpen bool) error {
	if o != nil {
		for _, sink := range o.sinks {
			if err := sink.prepare(ctx, rotateOnOpen); err != nil {
				return err
			}
		}
	}
	return nil
}

// StartCommand starts a child or hook using the configured logs. The caller
// waits for the command and drains its capture independently.
func (o *Output) StartCommand(ctx context.Context, cmd *exec.Cmd) (*OutputCapture, error) {
	if o == nil {
		return nil, cmd.Start()
	}
	capture := &OutputCapture{}
	writer := func(sink *logSink) (*os.File, error) {
		if o.piped {
			return capture.addPipe(ctx, sink)
		}
		return sink.file, nil
	}
	if o.stdout != nil {
		stdout, err := writer(o.stdout)
		if err != nil {
			return nil, err
		}
		cmd.Stdout = stdout
	}
	if o.stderr != nil {
		if o.stderr == o.stdout {
			cmd.Stderr = cmd.Stdout
		} else {
			stderr, err := writer(o.stderr)
			if err != nil {
				err = joinRuntimeError(err, capture.closeWriters())
				return nil, joinRuntimeError(err, capture.Drain())
			}
			cmd.Stderr = stderr
		}
	}

	startErr := cmd.Start()
	if err := capture.closeWriters(); err != nil {
		// Surface a parent-side close error with the rest of the log diagnostics.
		o.sinks[0].recordError(err)
	}
	if startErr != nil {
		return nil, joinRuntimeError(startErr, capture.Drain())
	}
	return capture, nil
}

// SkipRotationDelay lets a pending reopen finish when draining output.
func (o *Output) SkipRotationDelay() {
	if o != nil {
		o.stopRotationOnce.Do(func() { close(o.stopRotation) })
	}
}

func (o *Output) takeErrors() error {
	if o == nil {
		return nil
	}
	var err error
	for _, sink := range o.sinks {
		err = joinRuntimeError(err, sink.takeError())
	}
	return err
}

// Close closes the logs after commands have finished writing to them.
func (o *Output) Close() error {
	if o == nil {
		return nil
	}
	o.SkipRotationDelay()
	var err error
	for _, sink := range o.sinks {
		err = joinRuntimeError(err, sink.close())
	}
	return err
}

// Rotate rolls over each log with online rotation enabled.
func (o *Output) Rotate(ctx context.Context) error {
	if o == nil || len(o.sinks) == 0 {
		return fmt.Errorf("rotation is not configured")
	}
	if !o.sinks[0].canRotateOnline() {
		return fmt.Errorf("AppRotateOnline is not enabled")
	}
	var err error
	for _, sink := range o.sinks {
		if prepareErr := sink.prepare(ctx, true); prepareErr != nil {
			err = joinRuntimeError(err, prepareErr)
			continue
		}
		select {
		case sink.access <- struct{}{}:
		case <-ctx.Done():
			return joinRuntimeError(err, ctx.Err())
		}
		err = joinRuntimeError(err, sink.rotate(ctx))
		<-sink.access
	}
	return err
}

func newLogSink(path string, rotation config.LogRotationSettings, stopRotation <-chan struct{}) *logSink {
	return &logSink{
		path:         path,
		rotation:     rotation,
		stopRotation: stopRotation,
		access:       make(chan struct{}, 1),
		lineStart:    true,
		drainStarted: make(chan struct{}),
	}
}

func (s *logSink) prepare(ctx context.Context, rotateOnOpen bool) error {
	s.prepareOnce.Do(func() {
		if err := ctx.Err(); err != nil {
			s.prepareErr = err
			return
		}
		if rotateOnOpen {
			if err := s.rotateExisting(ctx); err != nil {
				s.prepareErr = fmt.Errorf("rotate existing log %s: %w", s.path, err)
				return
			}
		}
		if err := ctx.Err(); err != nil {
			s.prepareErr = err
			return
		}
		s.access <- struct{}{}
		defer func() { <-s.access }()
		file, size, err := openLogFile(s.path)
		if err != nil {
			s.prepareErr = fmt.Errorf("open log %s: %w", s.path, err)
			return
		}
		s.file = file
		s.size = size
	})
	return s.prepareErr
}

func (s *logSink) canRotateOnline() bool {
	return s.rotation.Enabled && s.rotation.Online
}

func (s *logSink) writeOutput(ctx context.Context, data []byte) error {
	select {
	case s.access <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.access }()
	if err := ctx.Err(); err != nil {
		return err
	}

	err := s.write(data)
	if s.file != nil && s.canRotateOnline() && s.rotation.SizeBytes > 0 && s.size >= s.rotation.SizeBytes {
		err = joinRuntimeError(err, s.rotate(ctx))
	}
	s.recordError(err)
	// Keep reading after a log error so the writing process can continue.
	return nil
}

// write records data while holding the sink lock.
func (s *logSink) write(data []byte) error {
	if s.file == nil {
		return fmt.Errorf("log file is not open")
	}
	if !s.rotation.TimestampLog {
		n, err := s.file.Write(data)
		s.size += uint64(n)
		return err
	}

	for len(data) > 0 {
		if s.lineStart {
			prefix := []byte(time.Now().Format("2006-01-02 15:04:05.000: "))
			n, err := s.file.Write(prefix)
			s.size += uint64(n)
			if err != nil {
				return err
			}
			s.lineStart = false
		}

		index := bytes.IndexByte(data, '\n')
		if index < 0 {
			n, err := s.file.Write(data)
			s.size += uint64(n)
			return err
		}

		chunk := data[:index+1]
		n, err := s.file.Write(chunk)
		s.size += uint64(n)
		if err != nil {
			return err
		}
		s.lineStart = true
		data = data[index+1:]
	}

	return nil
}

// rotate replaces the active log file while holding the sink lock.
func (s *logSink) rotate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.file == nil {
		return fmt.Errorf("log file is not open")
	}
	if err := s.file.Close(); err != nil {
		return err
	}
	s.file = nil

	rotated := rotatedFilename(s.path, time.Now().UTC())
	if err := os.Rename(s.path, rotated); err != nil && !os.IsNotExist(err) {
		file, size, openErr := openLogFile(s.path)
		if openErr == nil {
			s.file = file
			s.size = size
		}
		return fmt.Errorf("rotate %s: %w", s.path, err)
	}
	s.waitForRotation(ctx)

	file, size, err := openLogFile(s.path)
	if err != nil {
		return err
	}
	s.file = file
	s.size = size
	s.lineStart = true
	return nil
}

func (s *logSink) recordError(err error) {
	if err == nil {
		return
	}
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		s.err = fmt.Errorf("log %s: %w", s.path, err)
	}
}

func (s *logSink) takeError() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	err := s.err
	s.err = nil
	return err
}

func (s *logSink) close() error {
	s.access <- struct{}{}
	defer func() { <-s.access }()
	err := s.takeError()
	if s.file != nil {
		err = joinRuntimeError(err, s.file.Close())
		s.file = nil
	}
	return err
}

func (s *logSink) rotateExisting(ctx context.Context) error {
	path := s.path
	rotation := s.rotation
	if !rotation.Enabled {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if rotation.AgeThreshold > 0 && time.Since(info.ModTime()) < rotation.AgeThreshold {
		return nil
	}
	if rotation.SizeBytes > 0 && uint64(info.Size()) < rotation.SizeBytes {
		return nil
	}
	rotated := rotatedFilename(path, info.ModTime().UTC())
	if err := os.Rename(path, rotated); err != nil {
		return err
	}
	s.waitForRotation(ctx)
	return ctx.Err()
}

func (s *logSink) beginDrain() {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if s.drainCount == 0 {
		close(s.drainStarted)
	}
	s.drainCount++
}

func (s *logSink) endDrain() {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	s.drainCount--
	if s.drainCount == 0 {
		s.drainStarted = make(chan struct{})
	}
}

func (s *logSink) waitForRotation(ctx context.Context) {
	if s.rotation.RotateDelay <= 0 {
		return
	}
	s.drainMu.Lock()
	drainStarted := s.drainStarted
	s.drainMu.Unlock()
	timer := time.NewTimer(s.rotation.RotateDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	case <-drainStarted:
	case <-s.stopRotation:
	}
}

func rotatedFilename(path string, now time.Time) string {
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	return fmt.Sprintf("%s-%s%s", base, now.Format("20060102T150405.000"), ext)
}

func openLogFile(path string) (*os.File, uint64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, 0, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, err
	}
	return file, uint64(info.Size()), nil
}
