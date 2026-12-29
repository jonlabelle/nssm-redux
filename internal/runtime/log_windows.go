//go:build windows

package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
)

const outputDrainTimeout = 2 * time.Second

// Output owns the redirected logs for a managed process and its hooks.
type Output struct {
	stdout    *logSink
	stderr    *logSink
	sinks     []*logSink
	drainOnce sync.Once
}

type logSink struct {
	path       string
	rotation   config.LogRotationSettings
	reader     *os.File
	pipeWriter *os.File
	drained    chan struct{}

	mu        sync.Mutex
	file      *os.File
	lineStart bool
	size      uint64
	err       error
}

// OpenOutput prepares log files before the first hook runs.
func OpenOutput(service config.Service) (*Output, error) {
	service.Normalize()
	dir, err := expandWindowsString(service.Directory)
	if err != nil {
		return nil, fmt.Errorf("expand startup directory: %w", err)
	}
	return openOutput(service, dir)
}

func openOutput(service config.Service, dir string) (*Output, error) {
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

	output := &Output{}
	piped := service.RedirectHook || service.Logging.TimestampLog || (service.Logging.Enabled && service.Logging.Online)
	if stdout != "" {
		output.stdout, err = openLogSink(stdout, service.Logging, piped)
		if err != nil {
			return nil, fmt.Errorf("open stdout path: %w", err)
		}
		output.sinks = append(output.sinks, output.stdout)
	}
	if stderr != "" {
		if strings.EqualFold(stderr, stdout) {
			output.stderr = output.stdout
		} else {
			output.stderr, err = openLogSink(stderr, service.Logging, piped)
			if err != nil {
				return nil, joinRuntimeError(fmt.Errorf("open stderr path: %w", err), output.Close())
			}
			output.sinks = append(output.sinks, output.stderr)
		}
	}
	return output, nil
}

// AttachHook directs the configured hook streams to the same sinks as the child.
func (o *Output) AttachHook(cmd *exec.Cmd) {
	if o == nil {
		return
	}
	if o.stdout != nil {
		cmd.Stdout = o.stdout
	}
	if o.stderr != nil {
		cmd.Stderr = o.stderr
	}
	cmd.WaitDelay = outputDrainTimeout
}

func (o *Output) attachProcess(cmd *exec.Cmd) {
	if o == nil {
		return
	}
	if o.stdout != nil {
		cmd.Stdout = o.stdout.processWriter()
	}
	if o.stderr != nil {
		cmd.Stderr = o.stderr.processWriter()
	}
}

func (o *Output) releaseProcessHandles() error {
	if o == nil {
		return nil
	}
	var err error
	for _, sink := range o.sinks {
		if sink.reader == nil {
			err = joinRuntimeError(err, sink.close())
		} else if sink.pipeWriter != nil {
			err = joinRuntimeError(err, sink.pipeWriter.Close())
			sink.pipeWriter = nil
		}
	}
	return err
}

func (o *Output) drain() {
	if o == nil {
		return
	}
	o.drainOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), outputDrainTimeout)
		defer cancel()
		for _, sink := range o.sinks {
			if sink.drained == nil {
				continue
			}
			select {
			case <-sink.drained:
			case <-ctx.Done():
				// A descendant may have inherited the pipe after the managed process exited.
				_ = sink.reader.Close()
				<-sink.drained
			}
		}
	})
}

// Close drains redirected child output and closes each log file.
func (o *Output) Close() error {
	if o == nil {
		return nil
	}
	err := o.releaseProcessHandles()
	o.drain()
	for _, sink := range o.sinks {
		if sink.reader != nil {
			err = joinRuntimeError(err, sink.close())
		}
	}
	return err
}

// Rotate rolls over each log with online rotation enabled.
func (o *Output) Rotate() error {
	if o == nil || len(o.sinks) == 0 {
		return fmt.Errorf("rotation is not configured")
	}
	if !o.sinks[0].canRotateOnline() {
		return fmt.Errorf("AppRotateOnline is not enabled")
	}
	var err error
	for _, sink := range o.sinks {
		sink.mu.Lock()
		err = joinRuntimeError(err, sink.rotate())
		sink.mu.Unlock()
	}
	return err
}

func openLogSink(path string, rotation config.LogRotationSettings, piped bool) (*logSink, error) {
	if err := rotateExistingFile(path, rotation); err != nil {
		return nil, err
	}
	file, size, err := openLogFile(path)
	if err != nil {
		return nil, err
	}
	sink := &logSink{path: path, rotation: rotation, file: file, size: size, lineStart: true}
	if !piped {
		return sink, nil
	}
	sink.reader, sink.pipeWriter, err = os.Pipe()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	sink.drained = make(chan struct{})
	go sink.copyOutput()
	return sink, nil
}

func (s *logSink) processWriter() *os.File {
	if s.pipeWriter != nil {
		return s.pipeWriter
	}
	return s.file
}

func (s *logSink) canRotateOnline() bool {
	return s.rotation.Enabled && s.rotation.Online
}

func (s *logSink) copyOutput() {
	defer close(s.drained)
	defer func() { _ = s.reader.Close() }()
	if _, err := io.Copy(s, s.reader); err != nil {
		s.mu.Lock()
		if s.err == nil {
			s.err = err
		}
		s.mu.Unlock()
	}
}

func (s *logSink) Write(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	err := s.write(data)
	if s.file != nil && s.canRotateOnline() && s.rotation.SizeBytes > 0 && s.size >= s.rotation.SizeBytes {
		err = joinRuntimeError(err, s.rotate())
	}
	if s.err == nil {
		s.err = err
	}
	// Keep draining the pipes after a log error so the writing process can continue.
	return len(data), nil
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
func (s *logSink) rotate() error {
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
	if s.rotation.RotateDelay > 0 {
		time.Sleep(s.rotation.RotateDelay)
	}

	file, size, err := openLogFile(s.path)
	if err != nil {
		return err
	}
	s.file = file
	s.size = size
	s.lineStart = true
	return nil
}

func (s *logSink) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.err
	if s.file != nil {
		err = joinRuntimeError(err, s.file.Close())
		s.file = nil
	}
	return err
}

func rotateExistingFile(path string, rotation config.LogRotationSettings) error {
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
	if rotation.RotateDelay > 0 {
		time.Sleep(rotation.RotateDelay)
	}
	return nil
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
