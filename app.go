package main

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	"gitdock/internal/ai"
	"gitdock/internal/fs"
	"gitdock/internal/git"
	"gitdock/internal/ipc"
	"gitdock/internal/netprobe"
	"gitdock/internal/proxy"
	"gitdock/internal/state"
	"gitdock/internal/terminal"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// EnvInfo describes host OS, git availability, detected shells, and suggested workspace directory.
type EnvInfo struct {
	OS             string                 `json:"os"`
	GitVersion     string                 `json:"gitVersion"`
	GitError       string                 `json:"gitError"`
	DefaultScanDir string                 `json:"defaultScanDir"`
	Shells         []terminal.ShellOption `json:"shells"`
}

// WorkspaceDirInfo describes a validated local folder or Git repository root.
type WorkspaceDirInfo struct {
	Path         string `json:"path"`
	IsGitRepo    bool   `json:"isGitRepo"`
	MainRepoPath string `json:"mainRepoPath"`
}

// App exposes Go backend operations to the Wails frontend.
type App struct {
	ctxMu              sync.RWMutex
	ctx                context.Context
	store              *state.Store
	termMgr            *terminal.Manager
	ipcSrv             *ipc.Server
	proxyMgr           *proxy.Manager
	proxyInitErr       string
	proxyRecoveredMu   sync.Mutex
	proxyRecoveredNote string
	pendingMu          sync.Mutex
	pendingOpens       []ipc.OpenFileRequest
	frontendReady      bool
}

func (a *App) setCtx(ctx context.Context) {
	a.ctxMu.Lock()
	a.ctx = ctx
	a.ctxMu.Unlock()
}

func (a *App) getCtx() context.Context {
	a.ctxMu.RLock()
	defer a.ctxMu.RUnlock()
	return a.ctx
}

func (a *App) contextOrBackground() context.Context {
	if ctx := a.getCtx(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func (a *App) emitEvent(eventName string, data ...interface{}) {
	if ctx := a.getCtx(); ctx != nil {
		wailsruntime.EventsEmit(ctx, eventName, data...)
	}
}

// NewApp constructs the root Wails application controller.
func NewApp() *App {
	cfgPath, err := state.DefaultConfigPath()
	if err != nil {
		cfgPath = "gitdock-state.json"
	}
	a := &App{
		store: state.NewStore(cfgPath),
	}
	a.termMgr = terminal.NewManager(
		func(ev terminal.OutputEvent) {
			a.emitEvent("terminal:output", ev)
		},
		func(ev terminal.ExitEvent) {
			a.emitEvent("terminal:exit", ev)
		},
	)
	git.SetCommandLogListener(func(entry git.CommandLogEntry) {
		a.emitEvent("git:command-log", entry)
	})
	proxyDir, pErr := proxy.DefaultProxyDir()
	if pErr != nil {
		proxyDir = "gitdock-proxy"
	}
	if pm, pmErr := proxy.NewManager(proxyDir, proxy.ManagerCallbacks{
		OnEntriesBatch: func(entries []proxy.EntrySummary) {
			a.emitEvent("proxy:entries-batch", entries)
		},
		OnStatusChanged: func(status proxy.ProxyStatus) {
			a.emitEvent("proxy:status-changed", status)
		},
		OnBreakpointHit: func(item proxy.BreakpointItem) {
			a.emitEvent("proxy:breakpoint-hit", item)
		},
		OnBreakpointResolved: func(id string) {
			a.emitEvent("proxy:breakpoint-resolved", id)
		},
		OnWSFrame: func(entryID string, frame proxy.WSFrame) {
			a.emitEvent("proxy:ws-frame", map[string]any{
				"entryId": entryID,
				"frame":   frame,
			})
		},
		OnSysProxyRecovered: func(message string) {
			a.proxyRecoveredMu.Lock()
			a.proxyRecoveredNote = message
			a.proxyRecoveredMu.Unlock()
			a.emitEvent("proxy:sysproxy-recovered", message)
		},
	}); pmErr == nil {
		a.proxyMgr = pm
	} else {
		a.proxyInitErr = pmErr.Error()
		println("Proxy init error:", pmErr.Error())
	}
	return a
}

func (a *App) SetInitialOpenFile(req ipc.OpenFileRequest) {
	if strings.TrimSpace(req.FilePath) == "" {
		return
	}
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	for _, existing := range a.pendingOpens {
		if existing.FilePath == req.FilePath && existing.Line == req.Line && existing.Col == req.Col {
			return
		}
	}
	a.pendingOpens = append(a.pendingOpens, req)
}

func (a *App) ConsumePendingOpenFile() *ipc.OpenFileRequest {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	a.frontendReady = true
	if len(a.pendingOpens) == 0 {
		return nil
	}
	res := a.pendingOpens[0]
	a.pendingOpens = a.pendingOpens[1:]
	if len(a.pendingOpens) == 0 {
		a.pendingOpens = nil
	}
	return &res
}

// ConsumePendingOpenFiles returns and clears all queued external open requests captured before frontend readiness.
func (a *App) ConsumePendingOpenFiles() []ipc.OpenFileRequest {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	a.frontendReady = true
	if len(a.pendingOpens) == 0 {
		return []ipc.OpenFileRequest{}
	}
	res := make([]ipc.OpenFileRequest, len(a.pendingOpens))
	copy(res, a.pendingOpens)
	a.pendingOpens = nil
	return res
}

// IsDirectory reports whether absPath exists and points to a directory on disk.
func (a *App) IsDirectory(absPath string) bool {
	cleaned := strings.TrimSpace(absPath)
	if cleaned == "" {
		return false
	}
	info, err := os.Stat(cleaned)
	return err == nil && info.IsDir()
}

func (a *App) GetEditorCLIPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

func findMacAppBundlePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	cur := exe
	for {
		if strings.HasSuffix(cur, ".app") {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func (a *App) activateMainWindow() {
	ctx := a.getCtx()
	if ctx == nil {
		return
	}
	wailsruntime.WindowUnminimise(ctx)
	wailsruntime.WindowShow(ctx)
	if goruntime.GOOS == "darwin" {
		if bundle := findMacAppBundlePath(); bundle != "" {
			_ = exec.Command("open", "-a", bundle).Start()
		}
	}
}

func (a *App) handleExternalOpenFile(req ipc.OpenFileRequest) {
	if strings.TrimSpace(req.FilePath) == "" {
		return
	}
	a.pendingMu.Lock()
	ctx := a.getCtx()
	ready := a.frontendReady && ctx != nil
	if !ready {
		dup := false
		for _, existing := range a.pendingOpens {
			if existing.FilePath == req.FilePath && existing.Line == req.Line && existing.Col == req.Col {
				dup = true
				break
			}
		}
		if !dup {
			a.pendingOpens = append(a.pendingOpens, req)
		}
	}
	a.pendingMu.Unlock()

	if ctx != nil {
		a.activateMainWindow()
	}
	if ready {
		a.emitEvent("app:open-file-location", req)
	}
}

func (a *App) startup(ctx context.Context) {
	a.setCtx(ctx)
	if a.proxyMgr != nil {
		a.proxyMgr.StartupRecover()
	}
	if srv, err := ipc.StartServer(a.handleExternalOpenFile); err == nil {
		a.ipcSrv = srv
	}
}

func (a *App) shutdown(ctx context.Context) {
	if a.proxyMgr != nil {
		a.proxyMgr.Shutdown()
	}
	if a.ipcSrv != nil {
		a.ipcSrv.Close()
		a.ipcSrv = nil
	}
	if a.termMgr != nil {
		a.termMgr.CloseAll()
	}
}

// =========================================================================
// Environment & Persisted State
// =========================================================================

// GetEnvironmentInfo returns host OS, git CLI status, available shells, and default workspace root.
func (a *App) GetEnvironmentInfo() EnvInfo {
	ver, err := git.DetectGitVersion(a.getCtx())
	gitErr := ""
	if err != nil {
		gitErr = "未检测到可用的 git 命令行工具，请先安装 Git (>= 2.25) 并重启应用"
	}

	scanDir := ""
	if home, hErr := os.UserHomeDir(); hErr == nil {
		ws := filepath.Join(home, "WebstormProjects")
		if info, sErr := os.Stat(ws); sErr == nil && info.IsDir() {
			scanDir = ws
		} else {
			scanDir = home
		}
	}

	return EnvInfo{
		OS:             goruntime.GOOS,
		GitVersion:     ver,
		GitError:       gitErr,
		DefaultScanDir: scanDir,
		Shells:         a.termMgr.AvailableShells(),
	}
}

// LoadAppState loads persisted workspace state from disk.
func (a *App) LoadAppState() (state.AppState, error) {
	return a.store.Load()
}

// SaveAppState persists workspace state to disk.
func (a *App) SaveAppState(st state.AppState) error {
	return a.store.Save(st)
}

// PickRepoDirectory opens a native directory chooser accepting either a Git repository or a plain folder.
func (a *App) PickRepoDirectory() (string, error) {
	dir, err := wailsruntime.OpenDirectoryDialog(a.getCtx(), wailsruntime.OpenDialogOptions{
		Title: "选择本地 Git 仓库或普通文件夹",
	})
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", nil
	}
	resolved, _, err := git.ResolveWorkspaceDir(dir)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// PickScanDirectory opens a native directory chooser for scanning multiple repositories.
func (a *App) PickScanDirectory() (string, error) {
	return wailsruntime.OpenDirectoryDialog(a.getCtx(), wailsruntime.OpenDialogOptions{
		Title: "选择要扫描的工作区根目录",
	})
}

// PickCloneDirectory opens a native directory chooser for picking where to clone a remote Git repository.
func (a *App) PickCloneDirectory() (string, error) {
	return wailsruntime.OpenDirectoryDialog(a.getCtx(), wailsruntime.OpenDialogOptions{
		Title: "选择克隆仓库的存放目录",
	})
}

// CloneRepository clones a Git URL into parentDir/folderName and streams real-time progress events.
func (a *App) CloneRepository(repoURL, parentDir, folderName, branch string) git.CloneResult {
	return git.CloneRepositoryWithProgress(a.getCtx(), repoURL, parentDir, folderName, branch, func(ev git.CloneProgressEvent) {
		a.emitEvent("git:clone-progress", ev)
	})
}

// ValidateRepoRoot verifies dir belongs to a Git repository and returns its top-level root.
func (a *App) ValidateRepoRoot(dir string) (string, error) {
	return git.ValidateRepoRoot(dir)
}

// ResolveWorkspaceDir validates dir exists and returns either its Git repository root or the plain folder path.
func (a *App) ResolveWorkspaceDir(dir string) (WorkspaceDirInfo, error) {
	resolved, isGit, err := git.ResolveWorkspaceDir(dir)
	if err != nil {
		return WorkspaceDirInfo{}, err
	}
	mainRepoPath := resolved
	if isGit {
		mainRepoPath, err = git.ResolveMainRepoPath(a.contextOrBackground(), resolved)
		if err != nil {
			return WorkspaceDirInfo{}, err
		}
	}
	return WorkspaceDirInfo{
		Path:         resolved,
		IsGitRepo:    isGit,
		MainRepoPath: mainRepoPath,
	}, nil
}

// InitRepository runs `git init` in dir to turn a plain folder into a Git repository.
func (a *App) InitRepository(dir string) (git.OpResult, error) {
	return git.InitRepo(a.getCtx(), dir)
}

// ScanWorkspaceRepos lists immediate subdirectories under baseDir containing a Git repository.
func (a *App) ScanWorkspaceRepos(baseDir string) ([]git.RepoBrief, error) {
	return git.ScanWorkspaceRepos(baseDir)
}

// =========================================================================
// Git Read & Graph Queries
// =========================================================================

// GetRepoSnapshot loads full repository status, refs, stashes, and initial commit graph page.
func (a *App) GetRepoSnapshot(repoPath string, filter git.GraphFilter) (git.RepoSnapshot, error) {
	return git.GetRepoSnapshot(a.getCtx(), repoPath, filter)
}

// GetCommitGraphPage fetches paginated, optionally branch-filtered or keyword-searched commit nodes.
func (a *App) GetCommitGraphPage(repoPath string, filter git.GraphFilter) (git.GraphPageResult, error) {
	return git.GetCommitGraphPage(a.getCtx(), repoPath, filter)
}

// GetCommitFiles returns all modified file entries for a commit hash.
func (a *App) GetCommitFiles(repoPath, hash string) ([]git.ChangedFile, error) {
	return git.GetCommitFiles(a.getCtx(), repoPath, hash)
}

// GetDiff parses unified diff data for unstaged, staged, or historical commit files.
func (a *App) GetDiff(repoPath, filePath, mode, commitHash string) (git.FileDiffResult, error) {
	return git.GetDiff(a.getCtx(), repoPath, filePath, mode, commitHash)
}

// GetDiffWithContext parses unified diff data with configurable context lines (use a large value for full file context).
func (a *App) GetDiffWithContext(repoPath, filePath, mode, commitHash string, contextLines int) (git.FileDiffResult, error) {
	return git.GetDiffWithContext(a.getCtx(), repoPath, filePath, mode, commitHash, contextLines)
}

// GetFileBlame returns per-line Git blame attribution for filePath (supporting unsaved editor buffers).
func (a *App) GetFileBlame(repoPath, filePath, unsavedContent string, hasUnsaved bool) ([]git.BlameLine, error) {
	return git.GetFileBlame(a.getCtx(), repoPath, filePath, unsavedContent, hasUnsaved)
}

// GetFileHistory returns paginated commit history for filePath (following renames).
func (a *App) GetFileHistory(repoPath, filePath string, limit, skip int) (git.FileHistoryResult, error) {
	return git.GetFileHistory(a.getCtx(), repoPath, filePath, limit, skip)
}

// GetLineRangeHistory returns paginated commit history and patches for lines [startLine, endLine] of filePath.
func (a *App) GetLineRangeHistory(repoPath, filePath string, startLine, endLine, limit, skip int) (git.FileHistoryResult, error) {
	return git.GetLineRangeHistory(a.getCtx(), repoPath, filePath, startLine, endLine, limit, skip)
}

// PreviewPush inspects local commits, remote target, and push command before running Push.
func (a *App) PreviewPush(repoPath, remote string) (git.PushPreview, error) {
	return git.PreviewPush(a.getCtx(), repoPath, remote)
}

// PreviewMerge inspects incoming commits, merge mode, and affected files before running MergeBranch.
func (a *App) PreviewMerge(repoPath, sourceBranch string) (git.MergePreview, error) {
	return git.PreviewMerge(a.getCtx(), repoPath, sourceBranch)
}

// GetConflictDetail inspects a conflicted file's base/ours/theirs index stages and working tree text.
func (a *App) GetConflictDetail(repoPath, filePath string) (git.ConflictFileDetail, error) {
	return git.GetConflictDetail(a.getCtx(), repoPath, filePath)
}

// SaveResolvedConflict writes resolved content to disk and stages the file to mark the conflict resolved.
func (a *App) SaveResolvedConflict(repoPath, filePath, content string) git.OpResult {
	return git.SaveResolvedConflict(a.getCtx(), repoPath, filePath, content)
}

// ResolveConflictWithSide resolves a conflicted file by adopting ours, theirs, or deleting the file.
func (a *App) ResolveConflictWithSide(repoPath, filePath, side string) git.OpResult {
	return git.ResolveConflictWithSide(a.getCtx(), repoPath, filePath, side)
}

// =========================================================================
// Git Write & Sync Operations
// =========================================================================

func (a *App) StageFiles(repoPath string, paths []string) git.OpResult {
	return git.StageFiles(a.getCtx(), repoPath, paths)
}

func (a *App) UnstageFiles(repoPath string, paths []string) git.OpResult {
	return git.UnstageFiles(a.getCtx(), repoPath, paths)
}

func (a *App) DiscardFiles(repoPath string, paths []string) git.OpResult {
	return git.DiscardFiles(a.getCtx(), repoPath, paths)
}

func (a *App) Commit(repoPath, summary, description string, amend bool) git.OpResult {
	return git.Commit(a.getCtx(), repoPath, summary, description, amend)
}

func (a *App) UndoLastCommitSoft(repoPath string) git.OpResult {
	return git.UndoLastCommitSoft(a.getCtx(), repoPath)
}

func (a *App) CheckoutBranch(repoPath, branch string) git.OpResult {
	return git.CheckoutBranch(a.getCtx(), repoPath, branch)
}

func (a *App) CreateBranch(repoPath, name, startPoint string) git.OpResult {
	return git.CreateBranch(a.getCtx(), repoPath, name, startPoint)
}

func (a *App) DeleteBranch(repoPath, name string, force bool) git.OpResult {
	return git.DeleteBranch(a.getCtx(), repoPath, name, force)
}

func (a *App) RenameBranch(repoPath, oldName, newName string) git.OpResult {
	return git.RenameBranch(a.getCtx(), repoPath, oldName, newName)
}

func (a *App) RebaseBranch(repoPath, targetBranch string) git.OpResult {
	return git.RebaseBranch(a.getCtx(), repoPath, targetBranch)
}

func (a *App) CheckoutRemoteBranch(repoPath, remoteRef string) git.OpResult {
	return git.CheckoutRemoteBranch(a.getCtx(), repoPath, remoteRef)
}

func (a *App) DeleteRemoteBranch(repoPath, remoteRef string) git.OpResult {
	return git.DeleteRemoteBranch(a.getCtx(), repoPath, remoteRef)
}

func (a *App) CreateTag(repoPath, name, target, message string) git.OpResult {
	return git.CreateTag(a.getCtx(), repoPath, name, target, message)
}

func (a *App) PushTag(repoPath, name, remote string) git.OpResult {
	return git.PushTag(a.getCtx(), repoPath, name, remote)
}

func (a *App) DeleteTag(repoPath, name string, deleteRemote bool, remote string) git.OpResult {
	return git.DeleteTag(a.getCtx(), repoPath, name, deleteRemote, remote)
}

func (a *App) MergeBranch(repoPath, sourceBranch string, noFF bool) git.OpResult {
	return git.MergeBranchWithMode(a.getCtx(), repoPath, sourceBranch, noFF)
}

func (a *App) ContinueOperation(repoPath, message string) git.OpResult {
	return git.ContinueOperation(a.getCtx(), repoPath, message)
}

func (a *App) AbortOperation(repoPath string) git.OpResult {
	return git.AbortOperation(a.getCtx(), repoPath)
}

func (a *App) Fetch(repoPath string) git.OpResult {
	return git.Fetch(a.getCtx(), repoPath)
}

func (a *App) Pull(repoPath, strategy string) git.OpResult {
	return git.Pull(a.getCtx(), repoPath, strategy)
}

func (a *App) Push(repoPath, remote string, forceWithLease bool) git.OpResult {
	return git.PushWithProgress(a.getCtx(), repoPath, remote, forceWithLease, func(ev git.PushProgressEvent) {
		a.emitEvent("git:push-progress", ev)
	})
}

func (a *App) StashPush(repoPath, message string) git.OpResult {
	return git.StashPush(a.getCtx(), repoPath, message)
}

func (a *App) StashPop(repoPath, stashRef string) git.OpResult {
	return git.StashPop(a.getCtx(), repoPath, stashRef)
}

func (a *App) StashApply(repoPath, stashRef string) git.OpResult {
	return git.StashApply(a.getCtx(), repoPath, stashRef)
}

func (a *App) StashDrop(repoPath, stashRef string) git.OpResult {
	return git.StashDrop(a.getCtx(), repoPath, stashRef)
}

func (a *App) GetStashFiles(repoPath, stashRef string) ([]git.ChangedFile, error) {
	return git.GetStashFiles(a.getCtx(), repoPath, stashRef)
}

func (a *App) CherryPick(repoPath, hash string) git.OpResult {
	return git.CherryPick(a.getCtx(), repoPath, hash)
}

func (a *App) ResetToCommit(repoPath, hash, mode string) git.OpResult {
	return git.ResetToCommit(a.getCtx(), repoPath, hash, mode)
}

func (a *App) RevertCommit(repoPath, hash string) git.OpResult {
	return git.RevertCommit(a.getCtx(), repoPath, hash)
}

func (a *App) GetGitCommandLogs(repoPath string) []git.CommandLogEntry {
	return git.GetCommandLogs(repoPath)
}

func (a *App) ClearGitCommandLogs(repoPath string) {
	git.ClearCommandLogs(repoPath)
}

// =========================================================================
// Git Worktree Operations
// =========================================================================

// ListWorktrees lists all worktrees belonging to the repository containing repoPath.
func (a *App) ListWorktrees(repoPath string) ([]git.WorktreeInfo, error) {
	list, _, err := git.ListWorktrees(a.contextOrBackground(), repoPath)
	return list, err
}

// CreateWorktree creates a new linked Git worktree and optionally copies root .env files.
func (a *App) CreateWorktree(req git.WorktreeCreateRequest) git.WorktreeCreateResult {
	return git.CreateWorktree(a.contextOrBackground(), req)
}

// InspectWorktreeRemoval inspects dirtiness, merge status, and branch protection before removing a worktree.
func (a *App) InspectWorktreeRemoval(mainRepoPath, targetPath string) (git.WorktreeStatusSummary, error) {
	return git.InspectWorktreeRemoval(a.contextOrBackground(), mainRepoPath, targetPath)
}

// RemoveWorktree removes a linked worktree and optionally deletes its local branch.
func (a *App) RemoveWorktree(req git.WorktreeRemoveRequest) git.OpResult {
	return git.RemoveWorktree(a.contextOrBackground(), req)
}

// LockWorktree locks a linked worktree with an optional reason.
func (a *App) LockWorktree(repoPath, targetPath, reason string) git.OpResult {
	return git.LockWorktree(a.contextOrBackground(), repoPath, targetPath, reason)
}

// UnlockWorktree unlocks a previously locked worktree.
func (a *App) UnlockWorktree(repoPath, targetPath string) git.OpResult {
	return git.UnlockWorktree(a.contextOrBackground(), repoPath, targetPath)
}

// PruneWorktrees prunes stale worktree administrative records.
func (a *App) PruneWorktrees(repoPath string) git.OpResult {
	return git.PruneWorktrees(a.contextOrBackground(), repoPath)
}

// PickWorktreeParentDirectory opens a native directory chooser for picking a worktree parent directory.
func (a *App) PickWorktreeParentDirectory(defaultDir string) (string, error) {
	ctx := a.getCtx()
	if ctx == nil {
		return "", errors.New("应用上下文尚未就绪")
	}
	return wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:            "选择 Worktree 存放父目录",
		DefaultDirectory: strings.TrimSpace(defaultDir),
	})
}

// =========================================================================
// Lightweight Safe Filesystem
// =========================================================================

func (a *App) ListDirectory(repoPath, relPath string, showHidden bool) ([]fs.FileEntry, error) {
	return fs.ListDirectory(repoPath, relPath, showHidden)
}

func (a *App) ReadTextFile(repoPath, relPath string) (fs.TextFileContent, error) {
	return fs.ReadTextFile(repoPath, relPath)
}

func (a *App) WriteTextFile(repoPath, relPath, content string) error {
	return fs.WriteTextFile(repoPath, relPath, content)
}

func (a *App) CreateFile(repoPath, parentRelDir, name string) (string, error) {
	return fs.CreateFile(repoPath, parentRelDir, name)
}

func (a *App) CreateDirectory(repoPath, parentRelDir, name string) (string, error) {
	return fs.CreateDirectory(repoPath, parentRelDir, name)
}

func (a *App) RenameEntry(repoPath, oldRelPath, newName string) (string, error) {
	return fs.RenameEntry(repoPath, oldRelPath, newName)
}

func (a *App) DeleteEntry(repoPath, relPath string) error {
	return fs.DeleteEntry(repoPath, relPath)
}

func (a *App) CopyEntry(repoPath, srcRelPath, destDirRelPath string) (string, error) {
	return fs.CopyEntry(repoPath, srcRelPath, destDirRelPath)
}

func (a *App) MoveEntry(repoPath, srcRelPath, destDirRelPath string) (string, error) {
	return fs.MoveEntry(repoPath, srcRelPath, destDirRelPath)
}

func (a *App) ResolveImportPath(repoPath, fromRelPath, specifier string) (string, error) {
	return fs.ResolveImportPath(repoPath, fromRelPath, specifier)
}

func (a *App) ListImportPathCandidates(repoPath, fromRelPath, prefix string) ([]fs.ImportPathCandidate, error) {
	return fs.ListImportPathCandidates(repoPath, fromRelPath, prefix)
}

func (a *App) ExtractFileExports(repoPath, relPath string) ([]fs.ExportedSymbol, error) {
	return fs.ExtractFileExports(repoPath, relPath)
}

func (a *App) SearchCodeSymbols(repoPath, symbol, currentRelPath string) (fs.SymbolSearchResult, error) {
	return fs.SearchCodeSymbols(repoPath, symbol, currentRelPath)
}

func (a *App) SearchProjectText(repoPath, query string, caseSensitive, useRegex bool, fileGlob string, maxResults int) (fs.ProjectSearchResult, error) {
	return fs.SearchProjectText(repoPath, query, caseSensitive, useRegex, fileGlob, maxResults)
}

func (a *App) ImportExternalPaths(repoPath, destDirRelPath string, absPaths []string) ([]string, error) {
	return fs.ImportExternalPaths(repoPath, destDirRelPath, absPaths)
}

func (a *App) PasteSystemFilesToDir(repoPath, destDirRelPath string) ([]string, error) {
	return fs.PasteSystemFilesToDir(repoPath, destDirRelPath)
}

func (a *App) GetSystemClipboardChangeCount() string {
	return fs.GetSystemClipboardChangeCount()
}

func (a *App) PickFilesToImport(repoPath, destDirRelPath string) ([]string, error) {
	paths, err := wailsruntime.OpenMultipleFilesDialog(a.getCtx(), wailsruntime.OpenDialogOptions{
		Title: "选择要复制到当前目录的文件",
	})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return []string{}, nil
	}
	return fs.ImportExternalPaths(repoPath, destDirRelPath, paths)
}

func (a *App) RevealInFileManager(repoPath, relPath string) error {
	return fs.RevealInFileManager(repoPath, relPath)
}

func (a *App) ReadExternalFile(absPath string) (fs.TextFileContent, error) {
	return fs.ReadExternalFile(absPath)
}

func (a *App) DetectInkscape() fs.InkscapeInfo {
	return fs.DetectInkscape()
}

func (a *App) ConvertSvgWithInkscape(rawSvg string) (string, error) {
	return fs.ConvertSvgWithInkscape(rawSvg)
}

func (a *App) ProbeNetworkTarget(rawTarget string, timeoutMs int) netprobe.ProbeResult {
	return netprobe.ProbeTarget(a.getCtx(), rawTarget, timeoutMs)
}

func (a *App) ProbeNetworkBatch(targets []string, timeoutMs int) []netprobe.ProbeResult {
	return netprobe.ProbeBatch(a.getCtx(), targets, timeoutMs)
}

// SaveTextFileDialog opens a native OS Save dialog and writes UTF-8 text content to the chosen path.
func (a *App) SaveTextFileDialog(defaultFilename, content string) (string, error) {
	target, err := wailsruntime.SaveFileDialog(a.getCtx(), wailsruntime.SaveDialogOptions{
		Title:           "保存文件",
		DefaultFilename: defaultFilename,
	})
	if err != nil || target == "" {
		return "", err
	}
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// SaveBase64FileDialog opens a native OS Save dialog and writes decoded binary bytes (ZIP / PNG / WebP) to disk.
func (a *App) SaveBase64FileDialog(defaultFilename, base64Data string) (string, error) {
	target, err := wailsruntime.SaveFileDialog(a.getCtx(), wailsruntime.SaveDialogOptions{
		Title:           "保存文件",
		DefaultFilename: defaultFilename,
	})
	if err != nil || target == "" {
		return "", err
	}
	payload := strings.TrimSpace(base64Data)
	if idx := strings.Index(payload, "base64,"); idx >= 0 {
		payload = payload[idx+len("base64,"):]
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, raw, 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// =========================================================================
// Project-Scoped Real PTY Terminal
// =========================================================================

func (a *App) CreateTerminal(repoPath, shellID string, cols, rows int) (terminal.SessionInfo, error) {
	return a.termMgr.Create(repoPath, shellID, cols, rows)
}

func (a *App) CreateTerminalInDir(repoPath, workDir, title, shellID string, cols, rows int) (terminal.SessionInfo, error) {
	return a.termMgr.CreateInDir(repoPath, workDir, title, shellID, cols, rows)
}

func (a *App) WriteTerminal(sessionID, data string) error {
	return a.termMgr.Write(sessionID, data)
}

func (a *App) ResizeTerminal(sessionID string, cols, rows int) error {
	return a.termMgr.Resize(sessionID, cols, rows)
}

func (a *App) CloseTerminal(sessionID string) error {
	return a.termMgr.Close(sessionID)
}

func (a *App) CloseRepoTerminals(repoPath string) error {
	return a.termMgr.CloseRepo(repoPath)
}

func (a *App) ListRunningRepos() []string {
	return a.termMgr.RunningRepos()
}

func (a *App) OpenExternalTerminal(repoPath string) error {
	return terminal.OpenExternal(repoPath)
}

// =========================================================================
// AI Assistant & Multi-Protocol LLM Operations
// =========================================================================

func (a *App) TestAIConnection(cfg state.AIConfig) (ai.TestResult, error) {
	return ai.TestConnection(a.getCtx(), cfg)
}

func (a *App) AIGenerateCommitMessage(cfg state.AIConfig, repoPath string, excludePaths []string) (ai.CommitSuggestion, error) {
	return ai.GenerateCommitMessage(a.getCtx(), cfg, repoPath, excludePaths)
}

func (a *App) AIReviewChanges(cfg state.AIConfig, repoPath string, excludePaths []string) (ai.ReviewReport, error) {
	return ai.ReviewChanges(a.getCtx(), cfg, repoPath, excludePaths)
}

func (a *App) AIExplainCommit(cfg state.AIConfig, repoPath, hash string) (ai.CommitExplanation, error) {
	return ai.ExplainCommit(a.getCtx(), cfg, repoPath, hash)
}

func (a *App) AISuggestConflictResolution(cfg state.AIConfig, req ai.ConflictResolveRequest) (ai.ConflictSuggestion, error) {
	return ai.SuggestConflictResolution(a.getCtx(), cfg, req)
}

func (a *App) AIPlanGitAction(cfg state.AIConfig, repoPath, userPrompt string) (ai.ActionPlan, error) {
	return ai.PlanGitAction(a.getCtx(), cfg, repoPath, userPrompt)
}

func (a *App) AIExecutePlannedCommand(repoPath string, args []string) git.OpResult {
	return ai.ExecutePlannedGitCommand(a.getCtx(), repoPath, args)
}

// =========================================================================
// HTTP / HTTPS Packet Capture & Debugging Proxy
// =========================================================================

func (a *App) ensureProxyMgr() (*proxy.Manager, error) {
	if a.proxyMgr == nil {
		if a.proxyInitErr != "" {
			return nil, errors.New("抓包代理模块初始化失败: " + a.proxyInitErr)
		}
		return nil, errors.New("抓包代理模块初始化失败")
	}
	return a.proxyMgr, nil
}

// ProxyConsumeRecoveredNotice returns and clears any startup system-proxy recovery message.
func (a *App) ProxyConsumeRecoveredNotice() string {
	a.proxyRecoveredMu.Lock()
	defer a.proxyRecoveredMu.Unlock()
	msg := a.proxyRecoveredNote
	a.proxyRecoveredNote = ""
	return msg
}

func (a *App) ProxyGetStatus() proxy.ProxyStatus {
	if a.proxyMgr == nil {
		msg := "抓包代理模块初始化失败"
		if a.proxyInitErr != "" {
			msg += ": " + a.proxyInitErr
		}
		return proxy.ProxyStatus{LastError: msg}
	}
	return a.proxyMgr.GetStatus()
}

func (a *App) ProxyStart() (proxy.ProxyStatus, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.ProxyStatus{}, err
	}
	return mgr.Start()
}

func (a *App) ProxyStop() (proxy.ProxyStatus, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.ProxyStatus{}, err
	}
	return mgr.Stop()
}

func (a *App) ProxyGetConfig() proxy.ProxyConfig {
	if a.proxyMgr == nil {
		return proxy.DefaultConfig()
	}
	return a.proxyMgr.GetConfig()
}

func (a *App) ProxySaveConfig(cfg proxy.ProxyConfig) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.SaveConfig(cfg)
}

func (a *App) ProxyToggleSystemProxy(enable bool) (proxy.ProxyStatus, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.ProxyStatus{}, err
	}
	return mgr.ToggleSystemProxy(enable)
}

func (a *App) ProxyGetCertStatus() proxy.CertStatus {
	if a.proxyMgr == nil {
		msg := "抓包代理模块初始化失败"
		if a.proxyInitErr != "" {
			msg += ": " + a.proxyInitErr
		}
		return proxy.CertStatus{StatusMessage: msg}
	}
	return a.proxyMgr.GetCertStatus()
}

func (a *App) ProxyInstallCert() error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.InstallCert()
}

func (a *App) ProxyExportCert() (string, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return "", err
	}
	ctx := a.getCtx()
	if ctx == nil {
		return "", errors.New("应用上下文尚未就绪")
	}
	target, err := wailsruntime.SaveFileDialog(ctx, wailsruntime.SaveDialogOptions{
		Title:           "导出根证书",
		DefaultFilename: "GitDock-Proxy-Root-CA.crt",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "证书文件 (*.crt, *.pem)", Pattern: "*.crt;*.pem"},
		},
	})
	if err != nil || target == "" {
		return "", err
	}
	if err := mgr.ExportCert(target); err != nil {
		return "", err
	}
	return target, nil
}

func (a *App) ProxyRegenerateCert() (proxy.CertStatus, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.CertStatus{}, err
	}
	return mgr.RegenerateCert()
}

func (a *App) ProxyGetLanAddresses() []string {
	if a.proxyMgr == nil {
		return []string{}
	}
	return a.proxyMgr.GetLanAddresses()
}

func (a *App) ProxyListEntries() []proxy.EntrySummary {
	if a.proxyMgr == nil {
		return []proxy.EntrySummary{}
	}
	return a.proxyMgr.ListEntries()
}

func (a *App) ProxyGetEntryDetail(id string) (proxy.EntryDetail, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.EntryDetail{}, err
	}
	return mgr.GetEntryDetail(id)
}

func (a *App) ProxyClearEntries() {
	if a.proxyMgr != nil {
		a.proxyMgr.ClearEntries()
	}
}

func (a *App) ProxyExportHAR(ids []string) (string, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return "", err
	}
	ctx := a.getCtx()
	if ctx == nil {
		return "", errors.New("应用上下文尚未就绪")
	}
	target, err := wailsruntime.SaveFileDialog(ctx, wailsruntime.SaveDialogOptions{
		Title:           "导出 HAR 记录",
		DefaultFilename: "gitdock-capture.har",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "HAR 文件 (*.har)", Pattern: "*.har"},
		},
	})
	if err != nil || target == "" {
		return "", err
	}
	data, err := mgr.ExportHAR(ids)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return "", err
	}
	return target, nil
}

func (a *App) ProxyImportHAR() ([]proxy.EntrySummary, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return nil, err
	}
	ctx := a.getCtx()
	if ctx == nil {
		return nil, errors.New("应用上下文尚未就绪")
	}
	target, err := wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "导入 HAR 文件",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "HAR 文件 (*.har)", Pattern: "*.har"},
		},
	})
	if err != nil {
		return nil, err
	}
	if target == "" {
		return []proxy.EntrySummary{}, nil
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, err
	}
	return mgr.ImportHAR(data)
}

func (a *App) ProxyReplay(id string) (proxy.EntryDetail, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.EntryDetail{}, err
	}
	return mgr.Replay(a.getCtx(), id)
}

func (a *App) ProxySendRequest(req proxy.ComposeRequest) (proxy.EntryDetail, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return proxy.EntryDetail{}, err
	}
	return mgr.SendCustomRequest(a.getCtx(), req)
}

func (a *App) ProxyCopyCurl(id string) (string, error) {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return "", err
	}
	return mgr.CopyCurl(id)
}

func (a *App) ProxyGetPendingBreakpoints() []proxy.BreakpointItem {
	if a.proxyMgr == nil {
		return []proxy.BreakpointItem{}
	}
	return a.proxyMgr.GetPendingBreakpoints()
}

func (a *App) ProxyResolveBreakpoint(dec proxy.BreakpointDecision) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.ResolveBreakpoint(dec)
}

func (a *App) ProxySaveRuleGroups(groups []proxy.RuleGroup) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.SaveRuleGroups(groups)
}

func (a *App) ProxyUpdateThrottle(cfg proxy.ThrottleConfig) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.UpdateThrottle(cfg)
}

func (a *App) ProxyAddHttpsRule(host, listType string) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.AddHttpsRule(host, listType)
}

func (a *App) ProxyAddIgnoreTLSHost(host string) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.AddIgnoreTLSHost(host)
}

func (a *App) ProxyPickLocalFile() (string, error) {
	ctx := a.getCtx()
	if ctx == nil {
		return "", errors.New("应用上下文尚未就绪")
	}
	return wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "选择本地映射文件",
	})
}

func (a *App) ProxyPickLocalDir() (string, error) {
	ctx := a.getCtx()
	if ctx == nil {
		return "", errors.New("应用上下文尚未就绪")
	}
	return wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "选择本地映射目录",
	})
}

func (a *App) ProxyListRunningApps() []string {
	if a.proxyMgr == nil {
		return proxy.ListRunningApps()
	}
	return a.proxyMgr.ListRunningApps()
}

func (a *App) ProxyUpdateAppFilter(mode string, apps []string) error {
	mgr, err := a.ensureProxyMgr()
	if err != nil {
		return err
	}
	return mgr.UpdateAppFilter(mode, apps)
}
