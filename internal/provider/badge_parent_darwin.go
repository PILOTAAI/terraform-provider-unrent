//go:build darwin

package provider

import (
	"os"

	"golang.org/x/sys/unix"
)

// badgeParentProcessName is the executable name of the process that started the provider (the engine).
func badgeParentProcessName() string {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getppid())
	if err != nil {
		return ""
	}
	b := make([]byte, 0, len(k.Proc.P_comm))
	for _, c := range k.Proc.P_comm {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}
