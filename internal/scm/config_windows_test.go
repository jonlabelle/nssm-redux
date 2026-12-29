//go:build windows

package scm

import (
	"crypto/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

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
