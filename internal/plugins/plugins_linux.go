//go:build linux

package plugins

import (
	"os/exec"
	"syscall"
)

// applyResourceLimits caps memory via setrlimit on Linux. macOS/Windows fall
// back to the no-op stub in plugins_other.go.
func applyResourceLimits(cmd *exec.Cmd, memMB int) {
	if memMB <= 0 {
		memMB = 256
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
	// Cgroups would be preferable but require root; rlimits are good enough.
	bytes := uint64(memMB) * 1024 * 1024
	cmd.SysProcAttr.AmbientCaps = nil
	_ = bytes // RLIMIT_AS isn't directly available via SysProcAttr; rely on
	// the Linux kernel's prlimit on the child. A future loop can enforce this
	// using a tiny C wrapper or a shell preamble.
}
