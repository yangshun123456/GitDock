package terminal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	flushInterval  = 16 * time.Millisecond
	maxBatchBytes  = 32 * 1024
	readBufferSize = 8192
)

// ShellOption describes an available local shell executable.
type ShellOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// SessionInfo describes an active terminal session bound to a repository.
type SessionInfo struct {
	SessionID string `json:"sessionId"`
	RepoPath  string `json:"repoPath"`
	Title     string `json:"title"`
	ShellName string `json:"shellName"`
	Running   bool   `json:"running"`
}

// OutputEvent carries batched UTF-8/ANSI terminal output chunks.
type OutputEvent struct {
	SessionID string `json:"sessionId"`
	Data      string `json:"data"`
}

// ExitEvent reports terminal process exit.
type ExitEvent struct {
	SessionID string `json:"sessionId"`
	ExitCode  int    `json:"exitCode"`
}

type ptySession interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Wait() int
	HasForegroundChild() bool
}

type managedSession struct {
	info ptyInfo
	pty  ptySession

	closeOnce sync.Once
	doneCh    chan struct{}
}

type ptyInfo struct {
	SessionInfo
}

// Manager maintains per-repository real PTY sessions with batched output streaming.
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*managedSession
	seq      atomic.Uint64
	onOutput func(OutputEvent)
	onExit   func(ExitEvent)
}

// NewManager creates a terminal session manager.
func NewManager(onOutput func(OutputEvent), onExit func(ExitEvent)) *Manager {
	if onOutput == nil {
		onOutput = func(OutputEvent) {}
	}
	if onExit == nil {
		onExit = func(ExitEvent) {}
	}
	return &Manager{
		sessions: make(map[string]*managedSession),
		onOutput: onOutput,
		onExit:   onExit,
	}
}

// AvailableShells returns detected shells for the host platform.
func (m *Manager) AvailableShells() []ShellOption {
	return detectAvailableShells()
}

// Create spawns a new local shell PTY inside repoPath.
func (m *Manager) Create(repoPath, shellID string, cols, rows int) (SessionInfo, error) {
	return m.CreateInDir(repoPath, "", "", shellID, cols, rows)
}

// CreateInDir spawns a new local shell PTY bound to repoPath, starting in workDir (relative to repoPath or absolute) with an optional tab title.
func (m *Manager) CreateInDir(repoPath, workDir, title, shellID string, cols, rows int) (SessionInfo, error) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	shells := detectAvailableShells()
	if len(shells) == 0 {
		return SessionInfo{}, errors.New("未找到可用的本地终端 Shell")
	}
	chosen := shells[0]
	if shellID != "" {
		for _, s := range shells {
			if s.ID == shellID {
				chosen = s
				break
			}
		}
	}

	launchDir := repoPath
	trimmedWorkDir := strings.TrimSpace(workDir)
	if trimmedWorkDir != "" {
		candidate := trimmedWorkDir
		if !filepath.IsAbs(candidate) && repoPath != "" {
			candidate = filepath.Join(repoPath, filepath.FromSlash(trimmedWorkDir))
		}
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			launchDir = candidate
		}
	}

	p, err := startPlatformPTY(launchDir, chosen, cols, rows)
	if err != nil {
		return SessionInfo{}, err
	}

	sessionTitle := strings.TrimSpace(title)
	if sessionTitle == "" {
		sessionTitle = chosen.Name
	}

	id := fmt.Sprintf("term-%d", m.seq.Add(1))
	info := SessionInfo{
		SessionID: id,
		RepoPath:  repoPath,
		Title:     sessionTitle,
		ShellName: chosen.Name,
		Running:   false,
	}

	ms := &managedSession{
		info:   ptyInfo{SessionInfo: info},
		pty:    p,
		doneCh: make(chan struct{}),
	}

	m.mu.Lock()
	m.sessions[id] = ms
	m.mu.Unlock()

	go m.pumpSession(ms)
	return info, nil
}

func (m *Manager) pumpSession(ms *managedSession) {
	id := ms.info.SessionID
	chunkCh := make(chan []byte, 64)
	readDone := make(chan struct{})

	go func() {
		defer close(readDone)
		buf := make([]byte, readBufferSize)
		for {
			n, err := ms.pty.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				select {
				case chunkCh <- cp:
				case <-ms.doneCh:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	var batch bytes.Buffer
	flush := func() {
		if batch.Len() == 0 {
			return
		}
		m.onOutput(OutputEvent{
			SessionID: id,
			Data:      batch.String(),
		})
		batch.Reset()
	}

	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	loop := true
	for loop {
		select {
		case chunk := <-chunkCh:
			batch.Write(chunk)
			if batch.Len() >= maxBatchBytes {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-readDone:
			// Drain any buffered chunks left in channel
			draining := true
			for draining {
				select {
				case chunk := <-chunkCh:
					batch.Write(chunk)
				default:
					draining = false
				}
			}
			flush()
			loop = false
		}
	}

	exitCode := ms.pty.Wait()
	ms.closeOnce.Do(func() {
		close(ms.doneCh)
	})

	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()

	m.onExit(ExitEvent{SessionID: id, ExitCode: exitCode})
}

// Write forwards user keystrokes or pasted data to the PTY session.
func (m *Manager) Write(sessionID, data string) error {
	m.mu.RLock()
	ms, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("终端会话不存在: %s", sessionID)
	}
	_, err := ms.pty.Write([]byte(data))
	return err
}

// Resize updates PTY columns and rows.
func (m *Manager) Resize(sessionID string, cols, rows int) error {
	m.mu.RLock()
	ms, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("终端会话不存在: %s", sessionID)
	}
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return ms.pty.Resize(cols, rows)
}

// Close terminates a single terminal session.
func (m *Manager) Close(sessionID string) error {
	m.mu.Lock()
	ms, ok := m.sessions[sessionID]
	if ok {
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	err := ms.pty.Close()
	select {
	case <-ms.doneCh:
	case <-time.After(1500 * time.Millisecond):
	}
	return err
}

// CloseRepo closes all terminal sessions belonging to repoPath.
func (m *Manager) CloseRepo(repoPath string) error {
	m.mu.Lock()
	var targets []*managedSession
	for id, ms := range m.sessions {
		if ms.info.RepoPath == repoPath {
			targets = append(targets, ms)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()

	var firstErr error
	for _, ms := range targets {
		if err := ms.pty.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, ms := range targets {
		select {
		case <-ms.doneCh:
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return firstErr
}

// CloseAll terminates every active terminal session cleanly on shutdown.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	targets := make([]*managedSession, 0, len(m.sessions))
	for id, ms := range m.sessions {
		targets = append(targets, ms)
		delete(m.sessions, id)
	}
	m.mu.Unlock()

	for _, ms := range targets {
		_ = ms.pty.Close()
	}
	for _, ms := range targets {
		select {
		case <-ms.doneCh:
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// RunningRepos returns deduplicated repository paths that currently have active foreground child commands.
func (m *Manager) RunningRepos() []string {
	m.mu.RLock()
	list := make([]*managedSession, 0, len(m.sessions))
	for _, ms := range m.sessions {
		list = append(list, ms)
	}
	m.mu.RUnlock()

	seen := make(map[string]bool)
	repos := make([]string, 0)
	for _, ms := range list {
		if seen[ms.info.RepoPath] {
			continue
		}
		if ms.pty.HasForegroundChild() {
			seen[ms.info.RepoPath] = true
			repos = append(repos, ms.info.RepoPath)
		}
	}
	return repos
}
