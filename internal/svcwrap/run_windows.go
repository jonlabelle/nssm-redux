//go:build windows

package svcwrap

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"github.com/jonlabelle/nssm-redux/internal/runtime"
	"github.com/jonlabelle/nssm-redux/internal/scm"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/debug"
	"golang.org/x/sys/windows/svc/eventlog"
)

const (
	rotateControl          = svc.Cmd(128)
	powerStatusChangeEvent = 0x000A
	powerResumeAutoEvent   = 0x0012
	hookWaitHint           = hookTimeout + 5*time.Second
)

// Run starts the SCM-facing service host.
func Run(ctx context.Context, name string) error {
	handler := &serviceHandler{ctx: ctx, name: name}

	isService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("detect service session: %w", err)
	}
	if !isService {
		return debug.Run(name, handler)
	}
	return svc.Run(name, handler)
}

type serviceHandler struct {
	ctx  context.Context
	name string
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	logger := newLogger()
	defer logger.Close()

	cfg, err := scm.Load(h.name)
	if err != nil {
		logger.Errorf("load service configuration: %v", err)
		return false, 1
	}
	if err := cfg.Validate(); err != nil {
		logger.Errorf("validate service configuration: %v", err)
		return false, 2
	}

	state := &serviceState{}
	hooks := &hookRunner{
		cfg:          cfg,
		serviceStart: time.Now(),
		state:        state,
		logger:       logger,
	}

	accepts := svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent
	status := svc.Status{State: svc.StartPending}
	changes <- status

	defer func() {
		hooks.stopRotations()
		hooks.closeOutput()
	}()
	if stop, err := h.prepareHookOutput(requests, changes, &status, hooks); err != nil {
		logger.Errorf("open redirected logs: %v", err)
		return false, 3
	} else if stop != "" {
		finishService(requests, changes, hooks, nil, stop)
		return false, 0
	}

	if hooks.output != nil {
		status.CheckPoint++
		status.WaitHint = waitHintFor(hookWaitHint)
		changes <- status
	}
	state.startRequestedCount++
	if exitCode, err := hooks.RunSync(config.HookStartPre, "START", nil); err != nil {
		logger.Errorf("start pre-hook failed: %v", err)
		return false, 3
	} else if exitCode == hookAbortExitCode {
		logger.Errorf("start pre-hook aborted service start")
		return false, 5
	} else if exitCode != 0 {
		logger.Warnf("start pre-hook exited with code %d", exitCode)
	}

	process, err := runtime.Start(cfg, logger, hooks.output)
	if err != nil {
		logger.Errorf("start managed process: %v", err)
		return false, 3
	}
	state.startCount++
	state.throttleCount = 0

	status = svc.Status{State: svc.Running, Accepts: accepts}
	changes <- status
	hooks.RunAsync(config.HookStartPost, "START", process)

	results := process.Wait()
	consecutiveFast := 0

	for {
		select {
		case <-h.ctx.Done():
			logger.Infof("service context cancelled")
			finishService(requests, changes, hooks, process, "STOP")
			return false, 0

		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- status

			case svc.Stop, svc.Shutdown:
				logger.Infof("service stop received")
				finishService(requests, changes, hooks, process, controlName(request.Cmd))
				return false, 0

			case rotateControl, svc.PowerEvent:
				hooks.handleRuntimeControl(request, process)
			}

		case result, ok := <-results:
			if !ok {
				return false, 0
			}

			if result.Err != nil {
				logger.Warnf("managed process exited with error: %v", result.Err)
			}
			state.exitCount++
			state.lastExitCode = result.ExitCode
			state.lastRuntime = result.Runtime
			hooks.RunAsync(config.HookExitPost, "", nil)

			decision := runtime.DecideRestart(cfg, result.Runtime, consecutiveFast, result.ExitCode)
			consecutiveFast = decision.ConsecutiveFast
			state.throttleCount = consecutiveFast

			switch decision.Action {
			case config.ExitActionIgnore:
				logger.Warnf("managed process exited with code %d; leaving service running", result.ExitCode)
				process = nil
				results = nil

			case config.ExitActionExit:
				logger.Infof("managed process exited with code %d; stopping service", result.ExitCode)
				if hooks.output != nil || hooks.pendingOutputHooks() != nil {
					finishService(requests, changes, hooks, nil, "")
				}
				if result.ExitCode < 0 {
					return false, 1
				}
				return false, uint32(result.ExitCode)

			case config.ExitActionRestart:
				logger.Infof("managed process exited with code %d; restarting after %s", result.ExitCode, decision.Delay.Truncate(time.Millisecond))
				stop, resetThrottle := h.waitForRestartWindow(requests, changes, &status, decision.Delay, hooks, decision.ConsecutiveFast > 0, accepts)
				if resetThrottle {
					consecutiveFast = 0
					state.throttleCount = 0
				}
				if stop != "" {
					logger.Infof("service stop received before child restart")
					finishService(requests, changes, hooks, nil, stop)
					return false, 0
				}

				if stop, err := h.prepareHookOutput(requests, changes, &status, hooks); err != nil {
					logger.Errorf("reopen redirected logs: %v", err)
					return false, 4
				} else if stop != "" {
					finishService(requests, changes, hooks, nil, stop)
					return false, 0
				}
				state.startRequestedCount++
				if exitCode, err := hooks.RunSync(config.HookStartPre, "START", nil); err != nil {
					logger.Errorf("start pre-hook failed: %v", err)
					return false, 4
				} else if exitCode == hookAbortExitCode {
					logger.Errorf("start pre-hook aborted service restart")
					return false, 5
				} else if exitCode != 0 {
					logger.Warnf("start pre-hook exited with code %d", exitCode)
				}
				if stop, _ := h.waitForRestartWindow(requests, changes, &status, 0, hooks, false, accepts); stop != "" {
					finishService(requests, changes, hooks, nil, stop)
					return false, 0
				}
				process, err = runtime.Start(cfg, logger, hooks.output)
				if err != nil {
					logger.Errorf("restart managed process: %v", err)
					return false, 4
				}
				state.startCount++
				state.throttleCount = 0
				results = process.Wait()
				status = svc.Status{State: svc.Running, Accepts: accepts}
				changes <- status
				hooks.RunAsync(config.HookStartPost, "START", process)
				hooks.deliverPowerEvents(process)
			}
		}
	}
}

func finishService(requests <-chan svc.ChangeRequest, changes chan<- svc.Status, hooks *hookRunner, process *runtime.Process, trigger string) {
	status := svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: waitHintFor(hookWaitHint)}
	changes <- status
	hooks.stopRotations()

	progress := make(chan time.Duration)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if trigger != "" && hooks.prepareStopOutput() {
			// Even a failed reopen consumes time before Stop/Pre starts.
			progress <- hookWaitHint
		}
		hooks.output.SkipRotationDelay()
		if trigger != "" {
			hooks.state.lastControl = trigger
			if exitCode, err := hooks.RunSync(config.HookStopPre, trigger, process); err != nil {
				hooks.logger.Warnf("stop pre-hook failed: %v", err)
			} else if exitCode != 0 {
				hooks.logger.Warnf("stop pre-hook exited with code %d", exitCode)
			}
		}
		if process != nil {
			// Include the pipe drain and closing two child-owned log files.
			progress <- hooks.cfg.StopWaitHint() + 15*time.Second
			detached, err := process.Stop()
			if err != nil {
				hooks.logger.Warnf("stop managed process: %v", err)
			}
			if detached {
				hooks.logger.Warnf("managed process is still running because AppStopMethodSkip disables terminate")
			}
		}
		progress <- hookWaitHint
		hooks.closeOutput()
	}()

	for {
		select {
		case <-done:
			return
		case wait := <-progress:
			status.CheckPoint++
			status.WaitHint = waitHintFor(wait)
			changes <- status
		case request, ok := <-requests:
			if !ok {
				requests = nil
			} else if request.Cmd == svc.Interrogate {
				changes <- status
			}
		}
	}
}

func (h *serviceHandler) waitForRestartWindow(
	requests <-chan svc.ChangeRequest,
	changes chan<- svc.Status,
	status *svc.Status,
	delay time.Duration,
	hooks *hookRunner,
	throttled bool,
	baseAccepts svc.Accepted,
) (string, bool) {
	var restart <-chan time.Time
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		restart = timer.C
		if throttled {
			*status = svc.Status{State: svc.Paused, Accepts: baseAccepts | svc.AcceptPauseAndContinue}
			changes <- *status
		}
	}

	resetThrottle := false
	cleanupRotationQueued := false
	readyChecks := 0
	for {
		idle := hooks.pendingOutputHooks()
		var request svc.ChangeRequest
		var ok bool
		if restart == nil && idle == nil {
			if h.ctx.Err() != nil {
				return "STOP", resetThrottle
			}
			// Drain at most one buffer plus a waiting sender, even if controls keep arriving.
			if readyChecks > cap(requests) {
				return "", resetThrottle
			}
			readyChecks++
			select {
			case request, ok = <-requests:
			default:
				return "", resetThrottle
			}
		} else {
			readyChecks = 0
			select {
			case <-h.ctx.Done():
				return "STOP", resetThrottle
			case request, ok = <-requests:
			case <-restart:
				restart = nil
				continue
			case <-idle:
				continue
			}
		}
		if !ok {
			return "STOP", resetThrottle
		}
		switch request.Cmd {
		case svc.Interrogate, svc.Pause:
			changes <- *status
		case svc.Continue:
			if throttled && restart != nil {
				hooks.state.lastControl = controlName(request.Cmd)
				hooks.logger.Infof("service continue received during restart delay")
				*status = svc.Status{State: svc.Running, Accepts: baseAccepts}
				changes <- *status
				restart = nil
				resetThrottle = true
			}
		case svc.Stop, svc.Shutdown:
			return controlName(request.Cmd), resetThrottle
		case rotateControl:
			// Once eligible to restart, coalesce further requests into the same
			// cleanup rotation so sustained requests cannot prevent a launch.
			if !cleanupRotationQueued {
				cleanupRotationQueued = restart == nil
				hooks.handleRuntimeControl(request, nil)
			}
		case svc.PowerEvent:
			if restart == nil && hooks.output != nil {
				// New redirected hooks must not extend the restart wait.
				hooks.queuePowerEvent(request.EventType)
			} else {
				hooks.handleRuntimeControl(request, nil)
			}
		}
	}
}

type serviceLogger struct {
	event    *eventlog.Log
	fallback *log.Logger
}

func newLogger() *serviceLogger {
	eventLog, err := eventlog.Open("nssmr")
	if err != nil {
		eventLog = nil
	}
	return &serviceLogger{
		event:    eventLog,
		fallback: log.New(os.Stderr, "nssmr: ", log.LstdFlags),
	}
}

func (l *serviceLogger) Close() {
	if l.event != nil {
		_ = l.event.Close()
	}
}

func (l *serviceLogger) Infof(format string, args ...any) {
	l.logf("info", format, args...)
}

func (l *serviceLogger) Warnf(format string, args ...any) {
	l.logf("warn", format, args...)
}

func (l *serviceLogger) Errorf(format string, args ...any) {
	l.logf("error", format, args...)
}

func (l *serviceLogger) logf(level, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	switch level {
	case "info":
		if l.event != nil {
			_ = l.event.Info(1, message)
			return
		}
	case "warn":
		if l.event != nil {
			_ = l.event.Warning(1, message)
			return
		}
	case "error":
		if l.event != nil {
			_ = l.event.Error(1, message)
			return
		}
	}
	l.fallback.Printf("%s: %s", level, message)
}

func waitHintFor(delay time.Duration) uint32 {
	if delay <= 0 {
		return 1000
	}
	if delay > time.Duration(math.MaxUint32)*time.Millisecond {
		return math.MaxUint32
	}
	return uint32(delay.Milliseconds())
}

func controlName(cmd svc.Cmd) string {
	switch cmd {
	case svc.Stop:
		return "STOP"
	case svc.Shutdown:
		return "SHUTDOWN"
	case svc.Pause:
		return "PAUSE"
	case svc.Continue:
		return "CONTINUE"
	case svc.PowerEvent:
		return "POWEREVENT"
	case rotateControl:
		return "ROTATE"
	default:
		return fmt.Sprintf("CONTROL_%d", uint32(cmd))
	}
}
