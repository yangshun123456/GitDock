//go:build !windows

package env

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// HydrateLoginShellEnv imports PATH and SSH_AUTH_SOCK from the user's login shell on macOS
// so GUI launches from Finder/Spotlight retain Homebrew git tools and ssh-agent access.
func HydrateLoginShellEnv() {
	if runtime.GOOS != "darwin" {
		return
	}
	if os.Getenv("SSH_AUTH_SOCK") != "" && strings.Contains(os.Getenv("PATH"), "/homebrew/bin") {
		return
	}

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Use printenv in an interactive login shell? Avoid -i to prevent slow prompt plugins; -l loads ~/.zprofile / /etc/zprofile
	cmd := exec.CommandContext(ctx, shell, "-l", "-c", "printf '__PATH__=%s\n__SOCK__=%s\n' \"$PATH\" \"$SSH_AUTH_SOCK\"")
	out, err := cmd.Output()
	if err != nil {
		return
	}

	for _, line := range strings.Split(string(out), "\n") {
		if val, ok := strings.CutPrefix(line, "__PATH__="); ok && val != "" {
			_ = os.Setenv("PATH", val)
		} else if val, ok := strings.CutPrefix(line, "__SOCK__="); ok && val != "" && os.Getenv("SSH_AUTH_SOCK") == "" {
			_ = os.Setenv("SSH_AUTH_SOCK", val)
		}
	}
}
