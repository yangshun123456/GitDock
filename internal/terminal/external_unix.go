//go:build !windows

package terminal

import (
	"os/exec"
	"runtime"
)

// OpenExternal opens the repository directory in the host system's external terminal application.
func OpenExternal(repoPath string) error {
	if runtime.GOOS == "darwin" {
		if err := exec.Command("open", "-a", "iTerm", repoPath).Run(); err == nil {
			return nil
		}
		return exec.Command("open", "-a", "Terminal", repoPath).Run()
	}
	if _, err := exec.LookPath("x-terminal-emulator"); err == nil {
		return exec.Command("x-terminal-emulator", "--working-directory", repoPath).Start()
	}
	return exec.Command("xdg-open", repoPath).Start()
}
