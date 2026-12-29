//go:build windows

package svcwrap

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"github.com/jonlabelle/nssm-redux/internal/runtime"
	"github.com/jonlabelle/nssm-redux/internal/support"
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
	cmd, ctx, cancel := h.command(hook, trigger, process)
	if cmd == nil {
		return 0, nil
	}
	defer cancel()
	return h.runHook(ctx, hook, cmd, h.output)
}

func (h *hookRunner) RunAsync(hook config.Hook, trigger string, process *runtime.Process) {
	cmd, ctx, cancel := h.command(hook, trigger, process)
	if cmd == nil {
		return
	}
	output := h.output
	if output != nil {
		h.outputMu.Lock()
		if h.outputHooks == 0 {
			h.outputIdle = make(chan struct{})
		}
		h.outputHooks++
		h.outputMu.Unlock()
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

func (h *hookRunner) prepareOutput() error {
	if !h.cfg.RedirectHook || (h.cfg.StdoutPath == "" && h.cfg.StderrPath == "") {
		return nil
	}
	h.closeOutput()
	output, err := runtime.OpenOutput(h.cfg)
	if err != nil {
		return err
	}
	h.output = output
	return nil
}

func (h *hookRunner) closeOutput() {
	if h.output == nil {
		return
	}
	if idle := h.pendingOutputHooks(); idle != nil {
		<-idle
	}
	if err := h.output.Close(); err != nil {
		h.logger.Warnf("close redirected logs: %v", err)
	}
	h.output = nil
}

func (h *hookRunner) command(hook config.Hook, trigger string, process *runtime.Process) (*exec.Cmd, context.Context, context.CancelFunc) {
	command := h.cfg.Hooks[hook]
	if strings.TrimSpace(command) == "" {
		return nil, nil, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)

	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/s", "/c", command)
	cmd.Dir = h.cfg.Directory
	cmd.Env = append(
		support.MergeEnvironment(os.Environ(), h.cfg.Environment, h.cfg.EnvironmentExtra),
		h.hookEnv(hook, trigger, process)...,
	)
	return cmd, ctx, cancel
}

func (h *hookRunner) runHook(ctx context.Context, hook config.Hook, cmd *exec.Cmd, output *runtime.Output) (int, error) {
	capture, err := output.StartCommand(ctx, cmd)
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
