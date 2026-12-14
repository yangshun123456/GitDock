//go:build windows

package terminal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

type windowsPTY struct {
	cpty       *conpty.ConPty
	exitCode   int
	waitDone   chan struct{}
	waitCancel context.CancelFunc
	closed     sync.Once
}

func detectAvailableShells() []ShellOption {
	var opts []ShellOption
	addIfFound := func(id, name, pathOrCmd string) {
		if pathOrCmd == "" {
			return
		}
		if lp, err := exec.LookPath(pathOrCmd); err == nil {
			opts = append(opts, ShellOption{ID: id, Name: name, Path: lp})
			return
		}
		if _, err := os.Stat(pathOrCmd); err == nil {
			opts = append(opts, ShellOption{ID: id, Name: name, Path: pathOrCmd})
		}
	}

	addIfFound("pwsh", "PowerShell 7", "pwsh.exe")
	addIfFound("powershell", "PowerShell", "powershell.exe")

	pf := os.Getenv("ProgramFiles")
	if pf != "" {
		addIfFound("gitbash", "Git Bash", filepath.Join(pf, "Git", "bin", "bash.exe"))
	}
	addIfFound("cmd", "CMD", "cmd.exe")
	return opts
}

func startPlatformPTY(repoPath string, shell ShellOption, cols, rows int) (ptySession, error) {
	if !conpty.IsConPtyAvailable() {
		return nil, fmt.Errorf("当前 Windows 版本不支持 ConPTY")
	}

	cmdLine := fmt.Sprintf("\"%s\"", shell.Path)
	if strings.EqualFold(filepath.Base(shell.Path), "bash.exe") {
		cmdLine = fmt.Sprintf("\"%s\" --login -i", shell.Path)
	}

	exePath := ""
	if p, err := os.Executable(); err == nil && p != "" && !strings.HasSuffix(strings.ToLower(p), ".test.exe") {
		exePath = p
	}
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if exePath != "" && (strings.HasPrefix(upper, "CODE_EDITOR=") || strings.HasPrefix(upper, "LAUNCH_EDITOR=")) {
			continue
		}
		env = append(env, kv)
	}
	if exePath != "" {
		env = append(env, "CODE_EDITOR="+exePath, "LAUNCH_EDITOR="+exePath)
	}

	cpty, err := conpty.Start(
		cmdLine,
		conpty.ConPtyWorkDir(repoPath),
		conpty.ConPtyDimensions(cols, rows),
		conpty.ConPtyEnv(env),
	)
	if err != nil {
		return nil, err
	}

	waitCtx, waitCancel := context.WithCancel(context.Background())
	w := &windowsPTY{
		cpty:       cpty,
		waitDone:   make(chan struct{}),
		waitCancel: waitCancel,
	}
	go func() {
		code, _ := cpty.Wait(waitCtx)
		w.exitCode = int(code)
		close(w.waitDone)
	}()
	return w, nil
}

func (w *windowsPTY) Read(p []byte) (int, error) {
	return w.cpty.Read(p)
}

func (w *windowsPTY) Write(p []byte) (int, error) {
	return w.cpty.Write(p)
}

func (w *windowsPTY) Resize(cols, rows int) error {
	return w.cpty.Resize(cols, rows)
}

func (w *windowsPTY) Wait() int {
	<-w.waitDone
	return w.exitCode
}

func (w *windowsPTY) Close() error {
	var err error
	w.closed.Do(func() {
		if w.waitCancel != nil {
			w.waitCancel()
		}
		select {
		case <-w.waitDone:
		case <-time.After(150 * time.Millisecond):
		}
		err = w.cpty.Close()
	})
	return err
}

func (w *windowsPTY) HasForegroundChild() bool {
	select {
	case <-w.waitDone:
		return false
	default:
	}

	pid := w.cpty.Pid()
	if pid <= 0 {
		return false
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return false
	}

	targetParent := uint32(pid)
	for {
		if pe.ParentProcessID == targetParent && pe.ProcessID != targetParent {
			// Ignore conhost.exe spawned by Windows ConPTY infrastructure itself
			exeName := strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
			if exeName != "conhost.exe" && exeName != "openconsole.exe" {
				return true
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return false
}
