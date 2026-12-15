//go:build windows

package netprobe

import (
	"os/exec"
	"syscall"
)

func configureProbeCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
