//go:build windows

package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/config"
)

func TestStartupRotationPreservesExistingArchives(t *testing.T) {
	t.Parallel()

	// Exercise the no-replace move beyond the default Windows path limit.
	dir := t.TempDir()
	for range 5 {
		dir = filepath.Join(dir, strings.Repeat("d", 60))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "worker.log")
	base := filepath.Join(dir, "worker-20250102T030405.006")
	for name, data := range map[string]string{
		path:            "active log",
		base + ".log":   "first archive",
		base + "-1.log": "second archive",
	} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	timestamp := time.Date(2025, time.January, 2, 3, 4, 5, 6*int(time.Millisecond), time.UTC)
	if err := os.Chtimes(path, timestamp, timestamp); err != nil {
		t.Fatal(err)
	}
	sink := newLogSink(path, config.LogRotationSettings{Enabled: true}, nil)
	if err := sink.prepare(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.close() }()
	for name, want := range map[string]string{
		path:            "",
		base + ".log":   "first archive",
		base + "-1.log": "second archive",
		base + "-2.log": "active log",
	} {
		data, err := os.ReadFile(name)
		if err != nil || string(data) != want {
			t.Errorf("%s = %q, %v, want %q", filepath.Base(name), data, err, want)
		}
	}
}
