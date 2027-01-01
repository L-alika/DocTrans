//go:build !windows

package core

import "os/exec"

func quietComponentProcess(cmd *exec.Cmd) {}
