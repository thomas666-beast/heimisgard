package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestFull(t *testing.T) {
	got := Full("heimisgard-relay")
	for _, want := range []string{"heimisgard-relay", Version, runtime.GOOS, runtime.GOARCH} {
		if !strings.Contains(got, want) {
			t.Errorf("Full() = %q, missing %q", got, want)
		}
	}
	if Version == "" {
		t.Fatal("Version must never be empty")
	}
}
