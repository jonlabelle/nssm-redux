//go:build windows

package svcwrap

import (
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
)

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
