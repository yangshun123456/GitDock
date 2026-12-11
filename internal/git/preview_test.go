package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewPush_ExistingUpstreamAndNewBranch(t *testing.T) {
	ctx := context.Background()

	t.Run("empty_repo_is_blocked", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "empty")
		initTestRepo(t, dir)

		prev, err := PreviewPush(ctx, dir, "")
		if err != nil {
			t.Fatalf("PreviewPush error: %v", err)
		}
		if prev.BlockedReason == "" {
			t.Fatalf("expected BlockedReason for empty repo, got %+v", prev)
		}
	})

	t.Run("no_remote_is_blocked", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "local-only")
		initTestRepo(t, dir)
		_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("1\n"), 0o644)
		runTestGit(t, dir, "add", "a.txt")
		runTestGit(t, dir, "commit", "-m", "init")

		prev, err := PreviewPush(ctx, dir, "")
		if err != nil {
			t.Fatalf("PreviewPush error: %v", err)
		}
		if prev.BlockedReason == "" {
			t.Fatalf("expected BlockedReason when no remote exists, got %+v", prev)
		}
	})

	t.Run("detached_head_is_blocked", func(t *testing.T) {
		_, workDir := setupRemotePair(t)
		runTestGit(t, workDir, "checkout", "--detach", "HEAD")

		prev, err := PreviewPush(ctx, workDir, "")
		if err != nil {
			t.Fatalf("PreviewPush error: %v", err)
		}
		if prev.BlockedReason == "" {
			t.Fatalf("expected BlockedReason for detached HEAD, got %+v", prev)
		}
	})

	t.Run("existing_upstream_pending_and_behind_warning", func(t *testing.T) {
		bareDir, workDir := setupRemotePair(t)

		// Another clone pushes ahead to remote so workDir falls behind
		peerDir := filepath.Join(t.TempDir(), "peer")
		runTestGit(t, filepath.Dir(peerDir), "clone", bareDir, peerDir)
		runTestGit(t, peerDir, "config", "user.name", "Peer")
		runTestGit(t, peerDir, "config", "user.email", "peer@example.com")
		_ = os.WriteFile(filepath.Join(peerDir, "peer.txt"), []byte("remote update\n"), 0o644)
		runTestGit(t, peerDir, "add", "peer.txt")
		runTestGit(t, peerDir, "commit", "-m", "remote commit")
		runTestGit(t, peerDir, "push", "origin", "main")

		// Fetch in workDir and add local commit
		runTestGit(t, workDir, "fetch", "origin")
		_ = os.WriteFile(filepath.Join(workDir, "local.txt"), []byte("local update\n"), 0o644)
		runTestGit(t, workDir, "add", "local.txt")
		runTestGit(t, workDir, "commit", "-m", "feat: 本地待推送提交")

		prev, err := PreviewPush(ctx, workDir, "")
		if err != nil {
			t.Fatalf("PreviewPush error: %v", err)
		}
		if prev.BlockedReason != "" {
			t.Fatalf("unexpected BlockedReason: %s", prev.BlockedReason)
		}
		if prev.IsNewUpstream {
			t.Fatalf("expected IsNewUpstream=false, got true")
		}
		if prev.Command != "git push" {
			t.Fatalf("expected Command='git push', got %q", prev.Command)
		}
		if prev.TargetRemote != "origin" || prev.TargetRef != "origin/main" {
			t.Fatalf("unexpected target: remote=%q ref=%q", prev.TargetRemote, prev.TargetRef)
		}
		if prev.BehindCount != 1 {
			t.Fatalf("expected BehindCount=1, got %d", prev.BehindCount)
		}
		if !strings.Contains(prev.Warning, "落后") {
			t.Fatalf("expected behind warning, got %q", prev.Warning)
		}
		if prev.TotalCommits != 1 || len(prev.Commits) != 1 || prev.Commits[0].Subject != "feat: 本地待推送提交" {
			t.Fatalf("expected 1 pending commit, got total=%d commits=%+v", prev.TotalCommits, prev.Commits)
		}
		if len(prev.Files) != 1 || prev.Files[0].Path != "local.txt" || prev.Files[0].Status != "A" {
			t.Fatalf("expected only local.txt(A) in push preview files, got %+v", prev.Files)
		}
	})

	t.Run("new_local_branch_without_upstream_and_remote_switch", func(t *testing.T) {
		bareDir, workDir := setupRemotePair(t)
		backupBare := filepath.Join(t.TempDir(), "backup.git")
		runTestGit(t, workDir, "init", "--bare", backupBare)
		_ = bareDir
		runTestGit(t, workDir, "remote", "add", "backup", backupBare)

		runTestGit(t, workDir, "checkout", "-b", "feat/preview-push")
		_ = os.WriteFile(filepath.Join(workDir, "new.go"), []byte("package main\n"), 0o644)
		runTestGit(t, workDir, "add", "new.go")
		runTestGit(t, workDir, "commit", "-m", "feat: 新分支首次提交")

		prev, err := PreviewPush(ctx, workDir, "")
		if err != nil {
			t.Fatalf("PreviewPush error: %v", err)
		}
		if prev.BlockedReason != "" {
			t.Fatalf("unexpected BlockedReason: %s", prev.BlockedReason)
		}
		if len(prev.Files) != 1 || prev.Files[0].Path != "new.go" || prev.Files[0].Status != "A" {
			t.Fatalf("expected new.go(A) in new-branch push preview files, got %+v", prev.Files)
		}
		if !prev.IsNewUpstream {
			t.Fatalf("expected IsNewUpstream=true")
		}
		if prev.TargetRemote != "origin" || prev.TargetRef != "origin/feat/preview-push" {
			t.Fatalf("unexpected default target: %+v", prev)
		}
		if prev.Command != "git push -u origin feat/preview-push" {
			t.Fatalf("unexpected command: %q", prev.Command)
		}
		if len(prev.Remotes) != 2 {
			t.Fatalf("expected 2 remotes, got %v", prev.Remotes)
		}
		if prev.TotalCommits != 1 || len(prev.Commits) != 1 || prev.Commits[0].Subject != "feat: 新分支首次提交" {
			t.Fatalf("expected 1 new branch commit relative to origin/main, got %+v", prev.Commits)
		}

		// Explicitly selecting backup remote updates command and targetRef
		prevBackup, err := PreviewPush(ctx, workDir, "backup")
		if err != nil {
			t.Fatalf("PreviewPush backup error: %v", err)
		}
		if prevBackup.TargetRemote != "backup" || prevBackup.TargetRef != "backup/feat/preview-push" {
			t.Fatalf("unexpected backup target: %+v", prevBackup)
		}
		if prevBackup.Command != "git push -u backup feat/preview-push" {
			t.Fatalf("unexpected backup command: %q", prevBackup.Command)
		}
	})
}

func TestPreviewMerge_FastForwardThreeWayAndFiles(t *testing.T) {
	ctx := context.Background()

	t.Run("fast_forward_with_modified_and_added_files", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "ff-repo")
		initTestRepo(t, dir)
		_ = os.WriteFile(filepath.Join(dir, "base.txt"), []byte("v1\n"), 0o644)
		runTestGit(t, dir, "add", "base.txt")
		runTestGit(t, dir, "commit", "-m", "initial commit")

		runTestGit(t, dir, "checkout", "-b", "feat/ff")
		_ = os.WriteFile(filepath.Join(dir, "base.txt"), []byte("v2\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("new file\n"), 0o644)
		runTestGit(t, dir, "add", ".")
		runTestGit(t, dir, "commit", "-m", "feat: 快进修改与新增文件")

		runTestGit(t, dir, "checkout", "main")

		prev, err := PreviewMerge(ctx, dir, "feat/ff")
		if err != nil {
			t.Fatalf("PreviewMerge error: %v", err)
		}
		if prev.BlockedReason != "" {
			t.Fatalf("unexpected BlockedReason: %s", prev.BlockedReason)
		}
		if !prev.IsFastForward || prev.AlreadyMerged {
			t.Fatalf("expected IsFastForward=true AlreadyMerged=false, got %+v", prev)
		}
		if prev.SourceBranch != "feat/ff" || prev.TargetBranch != "main" {
			t.Fatalf("unexpected branches: %+v", prev)
		}
		if prev.Command != "git merge feat/ff" {
			t.Fatalf("unexpected command: %q", prev.Command)
		}
		if prev.TotalCommits != 1 || len(prev.Commits) != 1 || prev.Commits[0].Subject != "feat: 快进修改与新增文件" {
			t.Fatalf("expected 1 incoming commit, got %+v", prev.Commits)
		}
		if len(prev.Files) != 2 {
			t.Fatalf("expected 2 affected files, got %+v", prev.Files)
		}
		statusByPath := map[string]string{}
		for _, f := range prev.Files {
			statusByPath[f.Path] = f.Status
		}
		if statusByPath["base.txt"] != "M" || statusByPath["extra.txt"] != "A" {
			t.Fatalf("expected M on base.txt and A on extra.txt, got %+v", statusByPath)
		}
	})

	t.Run("three_way_merge_and_dirty_worktree_warning", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "3way-repo")
		initTestRepo(t, dir)
		_ = os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("base\n"), 0o644)
		runTestGit(t, dir, "add", "shared.txt")
		runTestGit(t, dir, "commit", "-m", "base")

		runTestGit(t, dir, "checkout", "-b", "feat/diverge")
		_ = os.WriteFile(filepath.Join(dir, "feat.txt"), []byte("feat\n"), 0o644)
		runTestGit(t, dir, "add", "feat.txt")
		runTestGit(t, dir, "commit", "-m", "feat: 分支提交")

		runTestGit(t, dir, "checkout", "main")
		_ = os.WriteFile(filepath.Join(dir, "main.txt"), []byte("main\n"), 0o644)
		runTestGit(t, dir, "add", "main.txt")
		runTestGit(t, dir, "commit", "-m", "main: 主干分叉提交")

		// Dirty uncommitted change in working tree
		_ = os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("dirty local\n"), 0o644)

		prev, err := PreviewMerge(ctx, dir, "feat/diverge")
		if err != nil {
			t.Fatalf("PreviewMerge error: %v", err)
		}
		if prev.IsFastForward || prev.AlreadyMerged {
			t.Fatalf("expected three-way merge (IsFastForward=false, AlreadyMerged=false), got %+v", prev)
		}
		if !strings.Contains(prev.Warning, "未提交") {
			t.Fatalf("expected dirty worktree warning, got %q", prev.Warning)
		}
		if prev.TotalCommits != 1 || len(prev.Commits) != 1 || prev.Commits[0].Subject != "feat: 分支提交" {
			t.Fatalf("expected only incoming branch commit, got %+v", prev.Commits)
		}
		// Three-dot diff should include feat.txt (from feat/diverge) and NOT main.txt (only on main)
		if len(prev.Files) != 1 || prev.Files[0].Path != "feat.txt" {
			t.Fatalf("expected only feat.txt from three-dot merge preview, got %+v", prev.Files)
		}
	})

	t.Run("already_merged_branch", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "merged-repo")
		initTestRepo(t, dir)
		_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("1\n"), 0o644)
		runTestGit(t, dir, "add", "a.txt")
		runTestGit(t, dir, "commit", "-m", "c1")
		runTestGit(t, dir, "branch", "old-branch")

		_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("2\n"), 0o644)
		runTestGit(t, dir, "add", "b.txt")
		runTestGit(t, dir, "commit", "-m", "c2")

		prev, err := PreviewMerge(ctx, dir, "old-branch")
		if err != nil {
			t.Fatalf("PreviewMerge error: %v", err)
		}
		if !prev.AlreadyMerged || prev.TotalCommits != 0 {
			t.Fatalf("expected AlreadyMerged=true and TotalCommits=0, got %+v", prev)
		}
	})
}
