//go:build windows

package svcwrap

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"github.com/jonlabelle/nssm-redux/internal/runtime"
	"golang.org/x/sys/windows/svc"
)

func TestSuccessfulHookCanFinishDuringDelayedRotation(t *testing.T) {
	t.Parallel()

	service := config.Default("hook-delay-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "hook.log"
	service.RedirectHook = true
	service.Logging = config.LogRotationSettings{Enabled: true, Online: true, SizeBytes: 1, RotateDelay: time.Hour}
	hooks := &hookRunner{cfg: service, logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)}}
	output, err := runtime.OpenOutput(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	hooks.output = output
	defer hooks.closeOutput()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "echo hook-output")
	type hookResult struct {
		code int
		err  error
	}
	result := make(chan hookResult, 1)
	go func() {
		code, err := hooks.runHook(ctx, config.HookStartPre, cmd, output)
		result <- hookResult{code: code, err: err}
	}()
	select {
	case got := <-result:
		if got.code != 0 || got.err != nil {
			t.Fatalf("hook returned %d, %v, want successful completion", got.code, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rollover delay blocked hook completion")
	}
	archives, err := filepath.Glob(filepath.Join(service.Directory, "hook-*.log"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("hook logs = %q, %v, want one archive", archives, err)
	}
	if data, err := os.ReadFile(archives[0]); err != nil || !strings.Contains(string(data), "hook-output") {
		t.Fatalf("rotated hook log = %q, %v", data, err)
	}
}

func TestVerboseStartPreCanAbortDuringRotation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	service := config.Default("verbose-start-pre-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "hook.log"
	service.RedirectHook = true
	service.Logging = config.LogRotationSettings{Enabled: true, Online: true, SizeBytes: 8192, RotateDelay: time.Hour}
	service.Hooks[config.HookStartPre] = "abort-start.cmd"
	payload := strings.Repeat("x", 256*1024)
	if err := os.WriteFile(filepath.Join(service.Directory, "payload.txt"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "@echo off\r\ntype payload.txt\r\nexit /b 99\r\n"
	if err := os.WriteFile(filepath.Join(service.Directory, "abort-start.cmd"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runtime.OpenOutput(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(), output: output,
		logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	defer hooks.closeOutput()

	// Start the hook while a manual rotation is waiting to reopen the log.
	rotated := make(chan error, 1)
	go func() { rotated <- output.Rotate(ctx) }()
	pattern := filepath.Join(service.Directory, "hook-*.log")
	waitForLogArchive(t, ctx, pattern)
	hookCtx, cancelHook := context.WithTimeout(ctx, 5*time.Second)
	defer cancelHook()
	if code, err := hooks.runSync(hookCtx, config.HookStartPre, "START", nil); err != nil || code != hookAbortExitCode {
		t.Fatalf("Start/Pre returned %d, %v, want abort exit code %d", code, err, hookAbortExitCode)
	}
	select {
	case err := <-rotated:
		if err != nil {
			t.Fatal(err)
		}
	case <-hookCtx.Done():
		t.Fatal("hook output did not release the manual rotation delay")
	}

	archives, err := filepath.Glob(pattern)
	if err != nil || len(archives) < 2 {
		t.Fatalf("archives = %q, %v, want manual and size-triggered rotations", archives, err)
	}
	logged := 0
	for _, path := range append(archives, filepath.Join(service.Directory, service.StdoutPath)) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > len(payload) || string(data) != payload[:len(data)] {
			t.Errorf("unexpected log output in %s", path)
		}
		logged += len(data)
	}
	if logged != len(payload) {
		t.Errorf("logs contain %d of %d hook output bytes", logged, len(payload))
	}
}

func TestRestartAcceptsStopWhileRedirectedHooksFinish(t *testing.T) {
	t.Parallel()

	handler := &serviceHandler{ctx: t.Context()}
	hooks := &hookRunner{outputHooks: 1, outputIdle: make(chan struct{})}
	requests := make(chan svc.ChangeRequest, 1)
	changes := make(chan svc.Status, 1)
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	stopped := make(chan string, 1)
	go func() {
		trigger, _ := handler.waitForRestartWindow(requests, changes, &status, 0, hooks, false, svc.AcceptStop)
		stopped <- trigger
	}()

	requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
	select {
	case got := <-changes:
		if got.State != svc.Running || got.Accepts&svc.AcceptStop == 0 {
			t.Fatalf("restart reported status %+v, want running and accepting Stop", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restart did not answer Interrogate while a hook was pending")
	}
	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	select {
	case trigger := <-stopped:
		if trigger != "STOP" {
			t.Fatalf("restart returned %q, want STOP", trigger)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restart did not honor Stop while a hook was pending")
	}
}

func TestRestartCoalescesRedirectedPowerHooksUntilLaunch(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	service := config.Default("restart-power-test")
	service.Executable = cmd
	service.Arguments = "/d /c exit 0"
	service.NoConsole = true
	service.Directory = t.TempDir()
	service.StdoutPath = "worker.log"
	service.RedirectHook = true
	service.Hooks[config.HookPowerChange] = "echo change-%NSSM_APPLICATION_PID%"
	service.Hooks[config.HookPowerResume] = "echo resume-%NSSM_APPLICATION_PID%"
	output, err := runtime.OpenOutput(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(), output: output,
		logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	defer hooks.closeOutput()
	handler := &serviceHandler{ctx: ctx}
	requests := make(chan svc.ChangeRequest, 4)
	changes := make(chan svc.Status, 1)
	status := svc.Status{State: svc.Running}
	change := svc.ChangeRequest{Cmd: svc.PowerEvent, EventType: powerStatusChangeEvent}
	resume := svc.ChangeRequest{Cmd: svc.PowerEvent, EventType: powerResumeAutoEvent}

	// Keep the old logs busy until the restart loop has seen the burst.
	hooks.beginOutputHook()
	requests <- change
	requests <- resume
	requests <- change
	requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
	go func() {
		defer hooks.finishOutputHook()
		select {
		case <-changes:
		case <-ctx.Done():
		}
	}()
	if stop, _ := handler.waitForRestartWindow(requests, changes, &status, 0, hooks, false, 0); stop != "" {
		t.Fatalf("restart interrupted by %s", stop)
	}
	requests <- change
	if stop, err := handler.prepareHookOutput(requests, changes, &status, hooks); stop != "" || err != nil {
		t.Fatalf("reopening logs returned %q, %v", stop, err)
	}
	requests <- resume
	if stop, _ := handler.waitForRestartWindow(requests, changes, &status, 0, hooks, false, 0); stop != "" {
		t.Fatalf("restart interrupted by %s", stop)
	}
	if hooks.state.lastControl != "" {
		t.Fatalf("handled %s before relaunch", hooks.state.lastControl)
	}

	process, err := runtime.Start(service, nil, hooks.output)
	if err != nil {
		t.Fatal(err)
	}
	hooks.deliverPowerEvents(process)
	select {
	case result := <-process.Wait():
		if result.Err != nil || result.ExitCode != 0 {
			t.Fatalf("managed child returned %+v", result)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for the managed child")
	}
	hooks.closeOutput()
	data, err := os.ReadFile(filepath.Join(service.Directory, service.StdoutPath))
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(process.PID())
	if strings.Count(string(data), "change-"+pid) != 1 || strings.Count(string(data), "resume-"+pid) != 1 {
		t.Fatalf("power hook log = %q, want one change and one resume for PID %s", data, pid)
	}
}

func TestStopCancelsHookLogPreparationDuringRestart(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service := config.Default("cancel-preparation-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "worker.log"
	service.StderrPath = "worker-error.log"
	service.RedirectHook = true
	service.Logging = config.LogRotationSettings{Enabled: true, RotateDelay: time.Hour}
	service.Hooks[config.HookStopPre] = "echo stop output & echo stop error 1>&2"
	if err := os.WriteFile(filepath.Join(service.Directory, service.StdoutPath), []byte("existing output"), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr := filepath.Join(service.Directory, service.StderrPath)
	if err := os.WriteFile(stderr, []byte("existing error log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := &serviceHandler{ctx: ctx}
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(),
		logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	requests := make(chan svc.ChangeRequest, 1)
	changes := make(chan svc.Status, 4)
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	type preparationResult struct {
		stop string
		err  error
	}
	finished := make(chan preparationResult, 1)
	go func() {
		stop, err := handler.prepareHookOutput(requests, changes, &status, hooks)
		finished <- preparationResult{stop, err}
	}()

	archive := waitForLogArchive(t, ctx, filepath.Join(service.Directory, "worker-[0-9]*.log"))

	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	select {
	case result := <-finished:
		if result.stop != "STOP" || result.err != nil || hooks.output != nil {
			t.Fatalf("preparation returned %+v with output %v, want a clean stop", result, hooks.output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel the startup rotation delay")
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		finishService(requests, changes, hooks, nil, "STOP")
	}()
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("stop hook or shutdown did not finish")
	}
	for path, want := range map[string]string{
		archive: "existing output",
		filepath.Join(service.Directory, service.StdoutPath): "stop output",
		stderr: "existing error log\nstop error",
	} {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("log %s = %q, %v, want %q", path, data, err, want)
		}
	}
}

func TestStopReportsProgressAfterFailedLogReopen(t *testing.T) {
	t.Parallel()

	service := config.Default("failed-stop-log-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "stdout.log"
	service.StderrPath = service.Directory // A directory cannot be opened for append.
	service.RedirectHook = true
	service.Hooks[config.HookStopPre] = "echo ran > stop.txt"
	var warnings strings.Builder
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(),
		logger: &serviceLogger{fallback: log.New(&warnings, "", 0)},
	}
	changes := make(chan svc.Status, 4)
	finishService(nil, changes, hooks, nil, "STOP")
	if !strings.Contains(warnings.String(), "open redirected logs for stop hook") {
		t.Fatalf("expected a log reopen warning, got %q", warnings.String())
	}
	if data, err := os.ReadFile(filepath.Join(service.Directory, "stop.txt")); err != nil || strings.TrimSpace(string(data)) != "ran" {
		t.Fatalf("Stop/Pre marker = %q, %v", data, err)
	}
	// Initial stop, log preparation complete, and final hook cleanup.
	for checkpoint := uint32(1); checkpoint <= 3; checkpoint++ {
		select {
		case status := <-changes:
			if status.State != svc.StopPending || status.CheckPoint != checkpoint || status.WaitHint < waitHintFor(hookWaitHint) {
				t.Fatalf("unexpected stop status at checkpoint %d: %+v", checkpoint, status)
			}
		default:
			t.Fatalf("missing stop checkpoint %d", checkpoint)
		}
	}
}

func waitForLogArchive(t *testing.T, ctx context.Context, pattern string) string {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		archives, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(archives) != 0 {
			return archives[0]
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("no log archives matched %q", pattern)
		}
	}
}

func TestRotationRequestsCoalesce(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service := config.Default("coalesced-rotate-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "worker.log"
	service.RedirectHook = true
	service.Logging = config.LogRotationSettings{Enabled: true, Online: true, RotateDelay: time.Hour}
	service.Hooks[config.HookRotatePost] = "echo finished-rotation"
	output, err := runtime.OpenOutput(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(), output: output,
		logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	defer func() {
		hooks.stopRotations()
		hooks.closeOutput()
	}()
	request := svc.ChangeRequest{Cmd: rotateControl}
	hooks.handleRuntimeControl(request, nil)
	pattern := filepath.Join(service.Directory, "worker-*.log")
	waitForLogArchive(t, ctx, pattern)
	for range 50 {
		hooks.handleRuntimeControl(request, nil)
	}
	hooks.outputMu.Lock()
	workers, pending := hooks.outputHooks, hooks.rotationPending != nil
	hooks.outputMu.Unlock()
	if workers != 1 || !pending {
		t.Fatalf("rotation workers = %d, pending = %t, want one worker with one queued rotation", workers, pending)
	}
	output.SkipRotationDelay()
	if idle := hooks.pendingOutputHooks(); idle != nil {
		select {
		case <-idle:
		case <-ctx.Done():
			t.Fatal("coalesced rotation did not finish")
		}
	}
	if archives, err := filepath.Glob(pattern); err != nil || len(archives) != 2 {
		t.Fatalf("archives = %q, %v, want two rotations", archives, err)
	}
}

func TestRotateDuringRestartUsesSharedLogs(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service := config.Default("restart-rotate-test")
	service.Directory = t.TempDir()
	service.StdoutPath = "worker.log"
	service.RedirectHook = true
	service.Logging = config.LogRotationSettings{Enabled: true, Online: true}
	service.Hooks[config.HookRotatePre] = "echo before-rotate"
	service.Hooks[config.HookRotatePost] = "echo after-rotate"
	output, err := runtime.OpenOutput(ctx, service)
	if err != nil {
		t.Fatal(err)
	}
	hooks := &hookRunner{
		cfg: service, state: &serviceState{}, serviceStart: time.Now(), output: output,
		logger: &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	handler := &serviceHandler{ctx: ctx}
	requests := make(chan svc.ChangeRequest, 2)
	changes := make(chan svc.Status, 1)
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	finished := make(chan string, 1)
	go func() {
		defer close(finished)
		stop, _ := handler.waitForRestartWindow(requests, changes, &status, time.Hour, hooks, false, svc.AcceptStop)
		finished <- stop
	}()
	defer func() {
		cancel()
		<-finished
		hooks.stopRotations()
		hooks.closeOutput()
	}()

	requests <- svc.ChangeRequest{Cmd: rotateControl}
	requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
	select {
	case <-changes:
	case <-ctx.Done():
		t.Fatal("restart window stopped responding during rotation")
	}
	if idle := hooks.pendingOutputHooks(); idle != nil {
		select {
		case <-idle:
		case <-ctx.Done():
			t.Fatal("rotation did not finish")
		}
	}
	archives, err := filepath.Glob(filepath.Join(service.Directory, "worker-*.log"))
	if err != nil || len(archives) != 1 {
		t.Fatalf("restart rotation archives = %q, %v, want one archive", archives, err)
	}
	for path, line := range map[string]string{archives[0]: "before-rotate", filepath.Join(service.Directory, service.StdoutPath): "after-rotate"} {
		if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), line) {
			t.Errorf("log %s = %q, %v, want %q", path, data, err, line)
		}
	}
}

func TestRedirectedHookOutput(t *testing.T) {
	t.Parallel()

	cmd, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	service := config.Default("hook-output-test")
	service.Executable = cmd
	service.Arguments = "/d /c echo child-stdout & echo child-stderr 1>&2"
	service.Directory = t.TempDir()
	service.StdoutPath = "worker.log"
	service.StderrPath = `.\WORKER.log`
	service.RedirectHook = true
	service.NoConsole = true
	service.KillProcessTree = false
	service.Logging.Enabled = true
	service.Logging.Online = true
	service.Logging.TimestampLog = true
	service.Hooks[config.HookStartPre] = "echo start-pre-stdout & echo start-pre-stderr 1>&2"
	service.Hooks[config.HookRotatePre] = "echo rotate-pre"
	service.Hooks[config.HookRotatePost] = "echo rotate-post"
	service.Hooks[config.HookExitPost] = "echo exit-post"

	hooks := &hookRunner{
		cfg:          service,
		serviceStart: time.Now(),
		state:        &serviceState{},
		logger:       &serviceLogger{fallback: log.New(io.Discard, "", 0)},
	}
	output, err := runtime.OpenOutput(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	hooks.output = output
	t.Cleanup(hooks.closeOutput)
	if code, err := hooks.RunSync(config.HookStartPre, "START", nil); err != nil || code != 0 {
		t.Fatalf("Start/Pre returned %d, %v", code, err)
	}

	process, err := runtime.Start(service, nil, hooks.output)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-process.Wait():
		if result.Err != nil || result.ExitCode != 0 {
			t.Fatalf("managed child returned %+v", result)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the managed child")
	}

	if code, err := hooks.RunSync(config.HookRotatePre, "ROTATE", nil); err != nil || code != 0 {
		t.Fatalf("Rotate/Pre returned %d, %v", code, err)
	}
	if err := process.Rotate(t.Context()); err != nil {
		t.Fatal(err)
	}
	hooks.RunAsync(config.HookRotatePost, "ROTATE", nil)
	hooks.RunAsync(config.HookExitPost, "", nil)
	hooks.closeOutput()

	archived, err := filepath.Glob(filepath.Join(service.Directory, "worker-*.log"))
	if err != nil || len(archived) != 1 {
		t.Fatalf("rotated logs = %v, %v, want one archive", archived, err)
	}
	for path, messages := range map[string][]string{
		archived[0]: {"start-pre-stdout", "start-pre-stderr", "child-stdout", "child-stderr", "rotate-pre"},
		filepath.Join(service.Directory, service.StdoutPath): {"rotate-post", "exit-post"},
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range messages {
			if !strings.Contains(string(data), ": "+message) {
				t.Errorf("log %s missing timestamped %q in %q", path, message, data)
			}
		}
	}
}
