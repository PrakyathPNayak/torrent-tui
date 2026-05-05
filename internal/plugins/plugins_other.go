//go:build !linux

package plugins

import "os/exec"

func applyResourceLimits(cmd *exec.Cmd, memMB int) {}
