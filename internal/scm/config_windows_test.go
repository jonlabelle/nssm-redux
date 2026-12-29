//go:build windows

package scm

import (
	"crypto/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func TestServiceWaitFollowsPendingCheckpoints(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		pending svc.State
		want    svc.State
	}{
		{"start", svc.StartPending, svc.Running},
		{"stop", svc.StopPending, svc.Stopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				err := pollServiceState(tc.want, func(status *windows.SERVICE_STATUS) error {
					status.CurrentState = uint32(tc.pending)
					status.CheckPoint = 1
					status.WaitHint = 40000
					switch elapsed := time.Since(start); {
					case elapsed >= 65*time.Second:
						status.CurrentState = uint32(tc.want)
					case elapsed >= 35*time.Second:
						status.CheckPoint++
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestServiceWaitDoesNotRenewStalledCheckpoint(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := pollServiceState(svc.Stopped, func(status *windows.SERVICE_STATUS) error {
			status.CurrentState = windows.SERVICE_STOP_PENDING
			status.CheckPoint = 1
			status.WaitHint = 40000
			if time.Since(start) > 45*time.Second {
				t.Fatal("repeated checkpoint extended the deadline")
			}
			return nil
		})
		if elapsed := time.Since(start); err == nil || elapsed < 40*time.Second {
			t.Fatalf("wait returned %v after %s, want timeout after the wait hint", err, elapsed)
		}
	})
}

func TestDependencyLockSerializesServiceNameVariants(t *testing.T) {
	t.Parallel()

	name := "nssmr-test-" + rand.Text()
	path := filepath.Join(t.TempDir(), "dependencies.lock")
	unlock, err := lockDependencyFile(path, name)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	acquired := make(chan error, 1)
	go func() {
		release, err := lockDependencyFile(path, strings.ToLower(name))
		if err == nil {
			release()
		}
		acquired <- err
	}()
	select {
	case err := <-acquired:
		t.Fatalf("second update finished while the first held the lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	locked = false
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second update did not acquire the released lock")
	}
}

func TestDependencyBlock(t *testing.T) {
	t.Parallel()

	entries := []string{"+群組𐐀", "Tcpip", "+Network Provider"}
	block, err := encodeDependencies(entries)
	if err != nil {
		t.Fatal(err)
	}
	if decoded := decodeDependencies(&block[0]); !slices.Equal(decoded, entries) {
		t.Fatalf("decodeDependencies() = %q, want %q", decoded, entries)
	}

	clear, err := encodeDependencies(nil)
	if err != nil || !slices.Equal(clear, []uint16{0, 0}) {
		t.Fatalf("encodeDependencies(nil) = %v, %v, want explicit empty list", clear, err)
	}
}
