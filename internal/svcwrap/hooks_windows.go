//go:build windows

package svcwrap

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"github.com/jonlabelle/nssm-redux/internal/runtime"
	"github.com/jonlabelle/nssm-redux/internal/support"
	"golang.org/x/sys/windows/svc"
)

const (
	hookVersion       = "1"
	hookAbortExitCode = 99
	hookTimeout       = 30 * time.Second
)

type hookRunner struct {
	cfg          config.Service
	serviceStart time.Time
	state        *serviceState
	logger       *serviceLogger
	output       *runtime.Output

	outputMu    sync.Mutex
	outputHooks int
	outputIdle  chan struct{}

	pendingPowerEvents []uint32

	rotationCtx     context.Context
	cancelRotation  context.CancelFunc
	rotationActive  bool
	rotationPending *rotationRequest
}

type rotationRequest struct {
	state   serviceState
	output  *runtime.Output
	process *runtime.Process
}

type serviceState struct {
	lastControl         string
	startRequestedCount int
	startCount          int
	exitCount           int
	throttleCount       int
	lastExitCode        int
	lastRuntime         time.Duration
}

func (h *hookRunner) RunSync(hook config.Hook, trigger string, process *runtime.Process) (int, error) {
	return h.runSync(context.Background(), hook, trigger, process)
}

func (h *hookRunner) runSync(parent context.Context, hook config.Hook, trigger string, process *runtime.Process) (int, error) {
	cmd, ctx, cancel := h.command(parent, hook, trigger, process)
	if cmd == nil {
		return 0, nil
	}
	defer cancel()
	return h.runHook(ctx, hook, cmd, h.output)
}

func (h *hookRunner) RunAsync(hook config.Hook, trigger string, process *runtime.Process) {
	cmd, ctx, cancel := h.command(context.Background(), hook, trigger, process)
	if cmd == nil {
		return
	}
	output := h.output
	if output != nil {
		h.beginOutputHook()
	}
	go func() {
		if output != nil {
			defer h.finishOutputHook()
		}
		defer cancel()
		if exitCode, err := h.runHook(ctx, hook, cmd, output); err != nil {
			h.logger.Warnf("hook %s failed: %v", hook, err)
		} else if exitCode != 0 {
			h.logger.Warnf("hook %s exited with code %d", hook, exitCode)
		}
	}()
}

func (h *hookRunner) beginOutputHook() {
	h.outputMu.Lock()
	defer h.outputMu.Unlock()
	if h.outputHooks == 0 {
		h.outputIdle = make(chan struct{})
	}
	h.outputHooks++
}

func (h *hookRunner) finishOutputHook() {
	h.outputMu.Lock()
	defer h.outputMu.Unlock()
	h.outputHooks--
	if h.outputHooks == 0 {
		close(h.outputIdle)
		h.outputIdle = nil
	}
}

func (h *hookRunner) pendingOutputHooks() <-chan struct{} {
	h.outputMu.Lock()
	defer h.outputMu.Unlock()
	return h.outputIdle
}

func (h *hookRunner) queuePowerEvent(eventType uint32) {
	switch eventType {
	case powerResumeAutoEvent, powerStatusChangeEvent:
		if !slices.Contains(h.pendingPowerEvents, eventType) {
			h.pendingPowerEvents = append(h.pendingPowerEvents, eventType)
		}
	}
}

func (h *hookRunner) deliverPowerEvents(process *runtime.Process) {
	for _, eventType := range h.pendingPowerEvents {
		h.handleRuntimeControl(svc.ChangeRequest{Cmd: svc.PowerEvent, EventType: eventType}, process)
	}
	h.pendingPowerEvents = nil
}

func (h *hookRunner) handleRuntimeControl(request svc.ChangeRequest, process *runtime.Process) {
	h.state.lastControl = controlName(request.Cmd)
	switch request.Cmd {
	case rotateControl:
		h.rotate(process)
	case svc.PowerEvent:
		switch request.EventType {
		case powerResumeAutoEvent:
			h.RunAsync(config.HookPowerResume, h.state.lastControl, process)
		case powerStatusChangeEvent:
			h.RunAsync(config.HookPowerChange, h.state.lastControl, process)
		}
	}
}

func (h *hookRunner) rotate(process *runtime.Process) {
	if h.rotationCtx == nil {
		h.rotationCtx, h.cancelRotation = context.WithCancel(context.Background())
	}
	request := rotationRequest{state: *h.state, output: h.output, process: process}
	h.outputMu.Lock()
	if h.rotationActive {
		h.rotationPending = &request
		h.outputMu.Unlock()
		return
	}
	h.rotationActive = true
	h.outputMu.Unlock()

	h.beginOutputHook()
	go h.runRotations(h.rotationCtx, request)
}

func (h *hookRunner) runRotations(ctx context.Context, request rotationRequest) {
	defer h.finishOutputHook()
	for {
		if ctx.Err() == nil {
			h.runRotation(ctx, request)
		}
		h.outputMu.Lock()
		if h.rotationPending == nil || ctx.Err() != nil {
			h.rotationPending = nil
			h.rotationActive = false
			h.outputMu.Unlock()
			return
		}
		request = *h.rotationPending
		h.rotationPending = nil
		h.outputMu.Unlock()
	}
}

func (h *hookRunner) runRotation(ctx context.Context, request rotationRequest) {
	rotation := hookRunner{cfg: h.cfg, serviceStart: h.serviceStart, state: &request.state, logger: h.logger, output: request.output}
	trigger := request.state.lastControl
	if code, err := rotation.runSync(ctx, config.HookRotatePre, trigger, request.process); err != nil && ctx.Err() == nil {
		h.logger.Warnf("rotate pre-hook failed: %v", err)
	} else if code != 0 && ctx.Err() == nil {
		h.logger.Warnf("rotate pre-hook exited with code %d", code)
	}
	if ctx.Err() != nil {
		return
	}
	var err error
	if request.process != nil {
		err = request.process.Rotate(ctx)
	} else if rotation.output != nil {
		err = rotation.output.Rotate(ctx)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		h.logger.Warnf("rotate managed logs: %v", err)
	}
	if code, err := rotation.runSync(ctx, config.HookRotatePost, trigger, request.process); err != nil && ctx.Err() == nil {
		h.logger.Warnf("rotate post-hook failed: %v", err)
	} else if code != 0 && ctx.Err() == nil {
		h.logger.Warnf("rotate post-hook exited with code %d", code)
	}
}

func (h *hookRunner) stopRotations() {
	if h.cancelRotation != nil {
		h.cancelRotation()
	}
}

func (h *hookRunner) redirectsOutput() bool {
	return h.cfg.RedirectHook && (h.cfg.StdoutPath != "" || h.cfg.StderrPath != "")
}

func (h *hookRunner) prepareStopOutput() (attempted bool) {
	if h.output != nil || !h.redirectsOutput() || strings.TrimSpace(h.cfg.Hooks[config.HookStopPre]) == "" {
		return false
	}
	output, err := runtime.OpenOutputForStop(h.cfg)
	if err != nil {
		h.logger.Warnf("open redirected logs for stop hook: %v", err)
	} else {
		h.output = output
	}
	return true
}

func (h *hookRunner) closeOutput() {
	if idle := h.pendingOutputHooks(); idle != nil {
		<-idle
	}
	if err := h.output.Close(); err != nil {
		h.logger.Warnf("close redirected logs: %v", err)
	}
	h.output = nil
}

func (h *hookRunner) command(parent context.Context, hook config.Hook, trigger string, process *runtime.Process) (*exec.Cmd, context.Context, context.CancelFunc) {
	command := h.cfg.Hooks[hook]
	if strings.TrimSpace(command) == "" {
		return nil, nil, nil
	}

	ctx, cancel := context.WithTimeout(parent, hookTimeout)

	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/s", "/c", command)
	cmd.Dir = h.cfg.Directory
	cmd.Env = append(
		support.MergeEnvironment(os.Environ(), h.cfg.Environment, h.cfg.EnvironmentExtra),
		h.hookEnv(hook, trigger, process)...,
	)
	return cmd, ctx, cancel
}

func (h *hookRunner) runHook(ctx context.Context, hook config.Hook, cmd *exec.Cmd, output *runtime.Output) (int, error) {
	capture, err := output.StartHook(ctx, cmd)
	if err != nil {
		return 0, fmt.Errorf("start hook %s: %w", hook, err)
	}

	waitErr := cmd.Wait()
	if err := capture.Drain(); err != nil {
		h.logger.Warnf("hook %s output may be incomplete: %v", hook, err)
	}
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			return exitErr.ExitCode(), nil
		}
		return 0, fmt.Errorf("wait for hook %s: %w", hook, waitErr)
	}
	return 0, nil
}

func (h *hookRunner) hookEnv(hook config.Hook, trigger string, process *runtime.Process) []string {
	info := hook.Info()
	self, _ := os.Executable()
	appPID := ""
	appRuntime := ""
	if process != nil && process.PID() != 0 {
		appPID = strconv.Itoa(process.PID())
		appRuntime = strconv.FormatInt(time.Since(process.StartedAt()).Milliseconds(), 10)
	} else if h.state.lastRuntime > 0 {
		appRuntime = strconv.FormatInt(h.state.lastRuntime.Milliseconds(), 10)
	}
	exitCode := ""
	if process == nil && h.state.exitCount > 0 {
		exitCode = strconv.Itoa(h.state.lastExitCode)
	}

	commandLine := support.JoinCommandLine([]string{h.cfg.Executable})
	if strings.TrimSpace(h.cfg.Arguments) != "" {
		commandLine += " " + h.cfg.Arguments
	}

	env := []string{
		"NSSM_HOOK_VERSION=" + hookVersion,
		"NSSM_EXE=" + self,
		"NSSM_CONFIGURATION=",
		"NSSM_VERSION=dev",
		"NSSM_BUILD_DATE=",
		"NSSM_PID=" + strconv.Itoa(os.Getpid()),
		"NSSM_DEADLINE=" + strconv.FormatInt(hookTimeout.Milliseconds(), 10),
		"NSSM_SERVICE_NAME=" + h.cfg.Name,
		"NSSM_SERVICE_DISPLAYNAME=" + h.cfg.DisplayName,
		"NSSM_COMMAND_LINE=" + commandLine,
		"NSSM_APPLICATION_PID=" + appPID,
		"NSSM_EVENT=" + info.Event,
		"NSSM_ACTION=" + info.Action,
		"NSSM_TRIGGER=" + trigger,
		"NSSM_LAST_CONTROL=" + h.state.lastControl,
		"NSSM_START_REQUESTED_COUNT=" + strconv.Itoa(h.state.startRequestedCount),
		"NSSM_START_COUNT=" + strconv.Itoa(h.state.startCount),
		"NSSM_THROTTLE_COUNT=" + strconv.Itoa(h.state.throttleCount),
		"NSSM_EXIT_COUNT=" + strconv.Itoa(h.state.exitCount),
		"NSSM_EXITCODE=" + exitCode,
		"NSSM_RUNTIME=" + strconv.FormatInt(time.Since(h.serviceStart).Milliseconds(), 10),
		"NSSM_APPLICATION_RUNTIME=" + appRuntime,
	}
	return env
}
