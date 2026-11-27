package proto

import "testing"

func TestVersion(t *testing.T) {
	if Version != 1 {
		t.Fatalf("expected version 1, got %d", Version)
	}
}
