//go:build windows

package terminal

import (
	"os/exec"
	"syscall"
)

// OpenExternal opens Windows Terminal (or PowerShell) at repoPath.
func OpenExternal(repoPath string) error {
	if _, err := exec.LookPath("wt.exe"); err == nil {
		cmd := exec.Command("wt.exe", "-d", repoPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Start()
	}
	cmd := exec.Command("cmd.exe", "/C", "start", "powershell.exe", "-NoExit", "-Command", "Set-Location -LiteralPath '"+repoPath+"'")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}
