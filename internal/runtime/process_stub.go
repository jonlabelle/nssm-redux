//go:build !windows

package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
)

// Logger is the logging interface used by the runtime package.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Result describes a completed process run.
type Result struct {
	ExitCode int
	Runtime  time.Duration
	Err      error
}

// Process is a platform-specific managed process.
type Process struct{}

// Output is a platform-specific set of redirected logs.
type Output struct{}

// ErrUnsupported indicates the runtime can only run on Windows.
var ErrUnsupported = errors.New("nssmr runtime is only available on windows")

// Start returns an unsupported error on non-Windows platforms.
func Start(_ config.Service, _ Logger, _ *Output) (*Process, error) {
	return nil, ErrUnsupported
}

// Wait returns a closed channel on non-Windows platforms.
func (p *Process) Wait() <-chan Result {
	ch := make(chan Result)
	close(ch)
	return ch
}

func (p *Process) PID() int {
	return 0
}

func (p *Process) StartedAt() time.Time {
	return time.Time{}
}

// Stop returns an unsupported error on non-Windows platforms.
func (p *Process) Stop() (bool, error) {
	return false, ErrUnsupported
}

// Rotate returns an unsupported error on non-Windows platforms.
func (p *Process) Rotate(_ context.Context) error {
	return ErrUnsupported
}
