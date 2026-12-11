//go:build linux

package provider

import (
	"os"
	"strconv"
	"strings"
)

// badgeParentProcessName is the executable name of the process that started the provider (the engine).
func badgeParentProcessName() string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(os.Getppid()) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
