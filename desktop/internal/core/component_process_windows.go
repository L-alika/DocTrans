package core

import (
	"os/exec"
	"syscall"
)

// The desktop app is a GUI. A version probe/resident Python process should
// not interrupt the user with a new console window; stdout/stderr stay
// connected to the existing pipes. This is process-local, not a setting.
func quietComponentProcess(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
