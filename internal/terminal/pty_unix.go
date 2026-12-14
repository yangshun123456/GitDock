//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

type unixPTY struct {
	cmd      *exec.Cmd
	ptmx     *os.File
	exitCode int
	waitDone chan struct{}
	closed   sync.Once
}

func detectAvailableShells() []ShellOption {
	candidates := make([]string, 0, 4)
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" {
		candidates = append(candidates, envShell)
	}
	candidates = append(candidates, "/bin/zsh", "/bin/bash", "/bin/sh")

	seen := make(map[string]bool)
	opts := make([]ShellOption, 0, len(candidates))
	for _, p := range candidates {
		if seen[p] {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			seen[p] = true
			base := filepath.Base(p)
			opts = append(opts, ShellOption{
				ID:   base,
				Name: base,
				Path: p,
			})
		}
	}
	return opts
}

func startPlatformPTY(repoPath string, shell ShellOption, cols, rows int) (ptySession, error) {
	cmd := exec.Command(shell.Path, "-l")
	cmd.Dir = repoPath

	exePath := ""
	if p, err := os.Executable(); err == nil && p != "" && !strings.HasSuffix(p, ".test") {
		exePath = p
	}

	env := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TERM=") || strings.HasPrefix(kv, "COLORTERM=") {
			continue
		}
		if exePath != "" && (strings.HasPrefix(kv, "CODE_EDITOR=") || strings.HasPrefix(kv, "LAUNCH_EDITOR=")) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	if exePath != "" {
		env = append(env, "CODE_EDITOR="+exePath, "LAUNCH_EDITOR="+exePath)
	}
	cmd.Env = env

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
	if err != nil {
		return nil, err
	}

	u := &unixPTY{
		cmd:      cmd,
		ptmx:     ptmx,
		waitDone: make(chan struct{}),
	}
	go u.waitLoop()
	return u, nil
}

func (u *unixPTY) waitLoop() {
	err := u.cmd.Wait()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			u.exitCode = exitErr.ExitCode()
		} else {
			u.exitCode = -1
		}
	} else {
		u.exitCode = 0
	}
	close(u.waitDone)
}

func (u *unixPTY) Read(p []byte) (int, error) {
	return u.ptmx.Read(p)
}

func (u *unixPTY) Write(p []byte) (int, error) {
	return u.ptmx.Write(p)
}

func (u *unixPTY) Resize(cols, rows int) error {
	return pty.Setsize(u.ptmx, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
}

func (u *unixPTY) Wait() int {
	<-u.waitDone
	return u.exitCode
}

func (u *unixPTY) Close() error {
	var closeErr error
	u.closed.Do(func() {
		if u.cmd.Process != nil {
			pid := u.cmd.Process.Pid
			_ = syscall.Kill(-pid, syscall.SIGHUP)
			_ = syscall.Kill(-pid, syscall.SIGTERM)
			go func() {
				select {
				case <-u.waitDone:
				case <-time.After(300 * time.Millisecond):
					_ = syscall.Kill(-pid, syscall.SIGKILL)
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}()
		}
		closeErr = u.ptmx.Close()
	})
	return closeErr
}

func (u *unixPTY) HasForegroundChild() bool {
	if u.cmd.Process == nil {
		return false
	}
	select {
	case <-u.waitDone:
		return false
	default:
	}
	out, err := exec.Command("pgrep", "-P", strconv.Itoa(u.cmd.Process.Pid)).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}
