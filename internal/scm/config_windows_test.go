//go:build windows

package scm

import (
	"slices"
	"testing"
)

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
