package version

import (
	"fmt"
	"runtime"
)

// Version is set at build time:
//
//	-ldflags "-X github.com/thomas666-beast/heimisgard/internal/version.Version=v1.2.3"
var Version = "dev"

func Full(name string) string {
	return fmt.Sprintf("%s %s (%s/%s, %s)", name, Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
}
