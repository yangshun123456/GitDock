package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gitdock/internal/git"
)

func runGitForAppTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
}

func TestApp_ResolveWorkspaceDirAndListWorktrees(t *testing.T) {
	app := &App{}
	root := t.TempDir()

	// 1. Plain non-Git folder
	plainDir := filepath.Join(root, "plain-folder")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plainInfo, err := app.ResolveWorkspaceDir(plainDir)
	if err != nil {
		t.Fatalf("ResolveWorkspaceDir(plainDir) failed: %v", err)
	}
	if plainInfo.IsGitRepo {
		t.Fatalf("expected IsGitRepo=false for plain folder, got true")
	}
	if git.NormalizePath(plainInfo.MainRepoPath) != git.NormalizePath(plainInfo.Path) {
		t.Fatalf("expected plain MainRepoPath=%q to equal Path=%q", plainInfo.MainRepoPath, plainInfo.Path)
	}

	// 2. Main Git repository and linked worktree
	mainDir := filepath.Join(root, "main-repo")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitForAppTest(t, mainDir, "init")
	if err := os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForAppTest(t, mainDir, "add", "README.md")
	runGitForAppTest(t, mainDir, "commit", "-m", "init")

	wtDir := filepath.Join(root, "main-repo.worktrees", "feat-a")
	runGitForAppTest(t, mainDir, "worktree", "add", "-b", "feat/a", wtDir)

	mainInfo, err := app.ResolveWorkspaceDir(mainDir)
	if err != nil {
		t.Fatalf("ResolveWorkspaceDir(mainDir) failed: %v", err)
	}
	if !mainInfo.IsGitRepo || git.NormalizePath(mainInfo.MainRepoPath) != git.NormalizePath(mainDir) {
		t.Fatalf("unexpected mainInfo: %+v", mainInfo)
	}

	wtInfo, err := app.ResolveWorkspaceDir(wtDir)
	if err != nil {
		t.Fatalf("ResolveWorkspaceDir(wtDir) failed: %v", err)
	}
	if !wtInfo.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true for linked worktree")
	}
	if git.NormalizePath(wtInfo.Path) != git.NormalizePath(wtDir) {
		t.Fatalf("expected wtInfo.Path=%q to match wtDir=%q", wtInfo.Path, wtDir)
	}
	if git.NormalizePath(wtInfo.MainRepoPath) != git.NormalizePath(mainDir) {
		t.Fatalf("expected wtInfo.MainRepoPath=%q to match mainDir=%q", wtInfo.MainRepoPath, mainDir)
	}

	list, err := app.ListWorktrees(wtDir)
	if err != nil {
		t.Fatalf("app.ListWorktrees failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 worktrees, got %d", len(list))
	}

	// 3. Bare repository layout error propagation (linked worktree from bare repo & ListWorktrees on bare repo)
	bareDir := filepath.Join(root, "bare.git")
	runGitForAppTest(t, root, "clone", "--bare", mainDir, bareDir)
	bareWTDir := filepath.Join(root, "wt-from-bare")
	runGitForAppTest(t, bareDir, "worktree", "add", "-b", "bare-feat", bareWTDir)

	if _, err := app.ResolveWorkspaceDir(bareWTDir); err == nil || !strings.Contains(err.Error(), "暂不支持 bare 裸仓库 Worktree 布局") {
		t.Fatalf("expected bare repository error for bare worktree, got %v", err)
	}
	if _, err := app.ListWorktrees(bareDir); err == nil || !strings.Contains(err.Error(), "暂不支持 bare 裸仓库 Worktree 布局") {
		t.Fatalf("expected bare repository error for ListWorktrees(bareDir), got %v", err)
	}

	// 4. PickWorktreeParentDirectory returns safe error when ctx is nil
	if _, err := app.PickWorktreeParentDirectory(root); err == nil {
		t.Fatalf("expected error when Wails context is nil")
	}
}
