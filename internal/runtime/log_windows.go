//go:build windows

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"golang.org/x/sys/windows"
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
	closing      chan struct{}
	closeOnce    sync.Once
	closeErr     error

	delayMu          sync.Mutex
	delayBypassCount int
	delayBypassed    chan struct{}

	errMu sync.Mutex
	err   error
}

// A retired sink may still own a Windows file operation. Do not let a restart
// race a late rename or accumulate blocked workers for the same destination.
var retiringLogs sync.Map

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
	// Piped logs open asynchronously. Reject a busy destination before
	// launching the child, not just in the worker that opens the log.
	if output.piped {
		for _, sink := range output.sinks {
			if err := sink.checkAvailable(); err != nil {
				return nil, err
			}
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

// StartHook starts a hook using the configured logs and keeps its writes
// flowing during rollover delays. The caller waits and drains the capture.
func (o *Output) StartHook(ctx context.Context, cmd *exec.Cmd) (*OutputCapture, error) {
	return o.startCommand(ctx, cmd, true)
}

func (o *Output) startCommand(ctx context.Context, cmd *exec.Cmd, hook bool) (*OutputCapture, error) {
	if o == nil {
		return nil, cmd.Start()
	}
	capture := &OutputCapture{hook: hook}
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
		err = errors.Join(err, sink.close())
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
			err = errors.Join(err, prepareErr)
			continue
		}
		err = errors.Join(err, sink.control(ctx, sink.rotate))
	}
	return err
}

func newLogSink(path string, rotation config.LogRotationSettings, stopRotation <-chan struct{}) *logSink {
	return &logSink{
		path:          path,
		rotation:      rotation,
		stopRotation:  stopRotation,
		access:        make(chan struct{}, 1),
		closing:       make(chan struct{}),
		lineStart:     true,
		delayBypassed: make(chan struct{}),
	}
}

// Isolate synchronous opens and manual rotations from the service loop. The
// worker keeps exclusive access even if the caller times out first.
func (s *logSink) control(ctx context.Context, operation func(context.Context, *time.Timer) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.NewTimer(outputDrainBudget)
	defer timer.Stop()
	done := make(chan error, 1)
	go func() {
		if err := s.acquire(ctx); err != nil {
			done <- err
			return
		}
		err := operation(ctx, timer)
		<-s.access
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return fmt.Errorf("log %s: %w", s.path, context.DeadlineExceeded)
	}
}

func (s *logSink) acquire(ctx context.Context) error {
	select {
	case s.access <- struct{}{}:
	case <-s.closing:
		return os.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	// Closing can race acquisition. Never reopen a retired sink.
	select {
	case <-s.closing:
		<-s.access
		return os.ErrClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		<-s.access
		return err
	}
	return nil
}

func (s *logSink) checkAvailable() error {
	if _, busy := retiringLogs.Load(strings.ToUpper(s.path)); busy {
		return fmt.Errorf("previous log operation still pending for %s", s.path)
	}
	return nil
}

func (s *logSink) prepare(ctx context.Context, rotateOnOpen bool) error {
	s.prepareOnce.Do(func() {
		s.prepareErr = s.control(ctx, func(ctx context.Context, timer *time.Timer) error {
			if err := s.checkAvailable(); err != nil {
				return err
			}
			if rotateOnOpen {
				if err := s.rotateExisting(ctx, timer); err != nil {
					return fmt.Errorf("rotate existing log %s: %w", s.path, err)
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			file, size, err := openLogFile(s.path)
			if err != nil {
				return fmt.Errorf("open log %s: %w", s.path, err)
			}
			s.file = file
			s.size = size
			return nil
		})
	})
	return s.prepareErr
}

func (s *logSink) canRotateOnline() bool {
	return s.rotation.Enabled && s.rotation.Online
}

func (s *logSink) writeOutput(ctx context.Context, data []byte, hook bool) error {
	if hook && s.rotation.RotateDelay > 0 {
		// Wake a pending rollover before waiting for the sink. A full pipe
		// can keep the hook from reaching its exit while the log reopens.
		s.beginDelayBypass()
		defer s.endDelayBypass()
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.access }()

	err := s.write(ctx, data)
	if s.file != nil && s.canRotateOnline() && s.rotation.SizeBytes > 0 && s.size >= s.rotation.SizeBytes {
		err = joinRuntimeError(err, s.rotate(ctx, nil))
	}
	s.recordError(err)
	// Keep reading after a log error so the writing process can continue.
	return nil
}

// write records data while holding the sink lock.
func (s *logSink) write(ctx context.Context, data []byte) error {
	if s.file == nil {
		return fmt.Errorf("log file is not open")
	}
	if !s.rotation.TimestampLog {
		n, err := s.file.Write(data)
		s.size += uint64(n)
		return err
	}

	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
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
func (s *logSink) rotate(ctx context.Context, timer *time.Timer) error {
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

	var rotateErr error
	if err := archiveLog(ctx, s.path, time.Now().UTC()); err != nil && !os.IsNotExist(err) {
		rotateErr = fmt.Errorf("rotate %s: %w", s.path, err)
	} else {
		s.waitForRotation(ctx, timer)
	}
	select {
	case <-s.closing:
		return errors.Join(rotateErr, os.ErrClosed)
	default:
	}

	file, size, err := openLogFile(s.path)
	if err != nil {
		return errors.Join(rotateErr, err)
	}
	s.file = file
	s.size = size
	if rotateErr == nil {
		s.lineStart = true
	}
	return rotateErr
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
	s.closeOnce.Do(func() {
		close(s.closing)
		key := strings.ToUpper(s.path)
		retiringLogs.LoadOrStore(key, s)
		busy := false
		select {
		case s.access <- struct{}{}:
		default:
			busy = true
		}
		done := make(chan error, 1)
		go func() {
			if busy {
				s.access <- struct{}{}
			}
			var err error
			if s.file != nil {
				err = s.file.Close()
				s.file = nil
			}
			<-s.access
			retiringLogs.CompareAndDelete(key, s)
			done <- err
		}()
		s.closeErr = s.takeError()
		// A timed-out drain must not start another wait for the same operation.
		if busy {
			s.closeErr = errors.Join(s.closeErr, fmt.Errorf("log %s: close deferred until pending I/O finishes", s.path))
			return
		}
		select {
		case err := <-done:
			s.closeErr = errors.Join(s.closeErr, err)
		case <-time.After(outputDrainBudget):
			s.closeErr = errors.Join(s.closeErr, fmt.Errorf("close log %s: %w", s.path, context.DeadlineExceeded))
		}
	})
	return s.closeErr
}

func (s *logSink) rotateExisting(ctx context.Context, timer *time.Timer) error {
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
	if err := archiveLog(ctx, path, info.ModTime().UTC()); err != nil {
		return err
	}
	s.waitForRotation(ctx, timer)
	return ctx.Err()
}

func (s *logSink) beginDelayBypass() {
	s.delayMu.Lock()
	defer s.delayMu.Unlock()
	if s.delayBypassCount == 0 {
		close(s.delayBypassed)
	}
	s.delayBypassCount++
}

func (s *logSink) endDelayBypass() {
	s.delayMu.Lock()
	defer s.delayMu.Unlock()
	s.delayBypassCount--
	if s.delayBypassCount == 0 {
		s.delayBypassed = make(chan struct{})
	}
}

func (s *logSink) waitForRotation(ctx context.Context, budget *time.Timer) {
	if s.rotation.RotateDelay <= 0 {
		return
	}
	// A configured delay is not a stalled filesystem call.
	if budget != nil && budget.Stop() {
		defer budget.Reset(outputDrainBudget)
	}
	s.delayMu.Lock()
	delayBypassed := s.delayBypassed
	s.delayMu.Unlock()
	timer := time.NewTimer(s.rotation.RotateDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	case <-delayBypassed:
	case <-s.stopRotation:
	}
}

func archiveLog(ctx context.Context, path string, timestamp time.Time) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	source, err := windows.UTF16PtrFromString(logMovePath(path))
	if err != nil {
		return err
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext) + "-" + timestamp.Format("20060102T150405.000")
	for suffix := 0; ; suffix++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := base + ext
		if suffix > 0 {
			target = fmt.Sprintf("%s-%d%s", base, suffix, ext)
		}
		destination, err := windows.UTF16PtrFromString(logMovePath(target))
		if err != nil {
			return err
		}
		// Leave the existing archive in place if another rollover used this name.
		switch err := windows.MoveFileEx(source, destination, 0); err {
		case nil:
			return nil
		case windows.ERROR_ALREADY_EXISTS, windows.ERROR_FILE_EXISTS:
			continue
		default:
			return &os.LinkError{Op: "rename", Old: path, New: target, Err: err}
		}
	}
}

// logMovePath preserves long path support for the direct Windows API call.
func logMovePath(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) || strings.HasPrefix(path, `\??\`) {
		return path
	}
	if unc, ok := strings.CutPrefix(path, `\\`); ok {
		return `\\?\UNC\` + unc
	}
	return `\\?\` + path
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
