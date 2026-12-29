//go:build windows

package svcwrap

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
	if err := hooks.prepareOutput(); err != nil {
		t.Fatal(err)
	}
	defer hooks.closeOutput()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "echo hook-output")
	type hookResult struct {
		code int
		err  error
	}
	result := make(chan hookResult, 1)
	output := hooks.output
	go func() {
		code, err := hooks.runHook(ctx, config.HookStartPre, cmd, output)
		result <- hookResult{code: code, err: err}
	}()
	select {
	case got := <-result:
		if got.code != 0 || got.err != nil {
			t.Fatalf("hook returned %d, %v, want successful completion", got.code, got.err)
		}
	case <-time.After(10 * time.Second):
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
	if err := hooks.prepareOutput(); err != nil {
		t.Fatal(err)
	}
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
	if err := process.Rotate(); err != nil {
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
