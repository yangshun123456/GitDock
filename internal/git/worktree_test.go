package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func initWorktreeTestRepo(t *testing.T, dir string) {
	t.Helper()
	initTestRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "README.md")
	runTestGit(t, dir, "commit", "-m", "initial")
}

func TestWorktree_ListAndMainRepoResolution(t *testing.T) {
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	wtDir := filepath.Join(root, "wt-feat")
	initWorktreeTestRepo(t, mainDir)

	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/list", wtDir)

	ctx := context.Background()
	mainList, mainFromMain, err := ListWorktrees(ctx, mainDir+string(filepath.Separator))
	if err != nil {
		t.Fatalf("ListWorktrees(mainDir) failed: %v", err)
	}
	wtList, mainFromWT, err := ListWorktrees(ctx, wtDir+string(filepath.Separator))
	if err != nil {
		t.Fatalf("ListWorktrees(wtDir) failed: %v", err)
	}

	if len(mainList) != 2 || len(wtList) != 2 {
		t.Fatalf("expected 2 worktrees from both calls, got main=%d wt=%d", len(mainList), len(wtList))
	}
	if NormalizePath(mainFromMain) != NormalizePath(mainDir) {
		t.Fatalf("expected mainFromMain=%q to match mainDir=%q", mainFromMain, mainDir)
	}
	if NormalizePath(mainFromMain) != NormalizePath(mainFromWT) {
		t.Fatalf("expected normalized main paths to match: %q vs %q", mainFromMain, mainFromWT)
	}

	resolved, err := ResolveMainRepoPath(ctx, wtDir)
	if err != nil {
		t.Fatalf("ResolveMainRepoPath failed: %v", err)
	}
	if NormalizePath(resolved) != NormalizePath(mainDir) {
		t.Fatalf("expected resolved main=%q to match mainDir=%q", resolved, mainDir)
	}

	// Verify mainList flags
	if !mainList[0].IsMain || !mainList[0].IsCurrent || mainList[0].Branch != "main" || mainList[0].BranchRef != "refs/heads/main" {
		t.Fatalf("unexpected mainList[0]: %+v", mainList[0])
	}
	if mainList[1].IsMain || mainList[1].IsCurrent || mainList[1].Branch != "feat/list" || mainList[1].BranchRef != "refs/heads/feat/list" {
		t.Fatalf("unexpected mainList[1]: %+v", mainList[1])
	}

	// Verify wtList flags
	if !wtList[0].IsMain || wtList[0].IsCurrent {
		t.Fatalf("unexpected wtList[0]: %+v", wtList[0])
	}
	if wtList[1].IsMain || !wtList[1].IsCurrent || wtList[1].Branch != "feat/list" || wtList[1].BranchRef != "refs/heads/feat/list" {
		t.Fatalf("unexpected wtList[1]: %+v", wtList[1])
	}
}

func TestWorktree_RejectBareRepo(t *testing.T) {
	bareDir := filepath.Join(t.TempDir(), "repo.git")
	cmd := exec.Command("git", "init", "--bare", "-b", "main", bareDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare failed: %v %s", err, string(out))
	}

	ctx := context.Background()
	_, _, err := ListWorktrees(ctx, bareDir)
	if err == nil || !strings.Contains(err.Error(), "暂不支持 bare 裸仓库 Worktree 布局") {
		t.Fatalf("expected bare repo error from ListWorktrees, got %v", err)
	}

	_, err = ResolveMainRepoPath(ctx, bareDir)
	if err == nil || !strings.Contains(err.Error(), "暂不支持 bare 裸仓库 Worktree 布局") {
		t.Fatalf("expected bare repo error from ResolveMainRepoPath, got %v", err)
	}
}

func TestWorktree_SanitizeAndDefaultPath(t *testing.T) {
	got, err := SanitizeWorktreeDirName("feature/login/v2")
	if err != nil {
		t.Fatalf("SanitizeWorktreeDirName unexpected error: %v", err)
	}
	if got != "feature-login-v2" {
		t.Fatalf("expected feature-login-v2, got %q", got)
	}

	invalid := []string{"../escape", "a/../b", "/abs/path", ""}
	for _, branch := range invalid {
		if _, err := SanitizeWorktreeDirName(branch); err == nil {
			t.Fatalf("expected error for invalid branch %q, got nil", branch)
		}
	}

	target, err := DefaultWorktreeTargetPath(filepath.FromSlash("/tmp/demo"), "feat/a")
	if err != nil {
		t.Fatalf("DefaultWorktreeTargetPath unexpected error: %v", err)
	}
	want := filepath.FromSlash("/tmp/demo.worktrees/feat-a")
	if target != want {
		t.Fatalf("expected default target %q, got %q", want, target)
	}
}

func TestWorktree_CreateModesAndEnvCopy(t *testing.T) {
	ctx := context.Background()

	t.Run("new-branch and existing-local and branch_in_use", func(t *testing.T) {
		root := t.TempDir()
		mainDir := filepath.Join(root, "main-repo")
		initWorktreeTestRepo(t, mainDir)
		runTestGit(t, mainDir, "branch", "existing-free")

		newTarget := filepath.Join(root, "wt-new")
		res := CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   mainDir,
			TargetPath: newTarget,
			Mode:       "new-branch",
			BranchName: "feat/new",
			StartPoint: "HEAD",
		})
		if !res.Result.Success {
			t.Fatalf("new-branch CreateWorktree failed: %+v", res.Result)
		}
		if NormalizePath(res.Path) != NormalizePath(newTarget) || res.Branch != "feat/new" {
			t.Fatalf("unexpected create result: %+v", res)
		}

		localTarget := filepath.Join(root, "wt-local")
		res = CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   mainDir,
			TargetPath: localTarget,
			Mode:       "existing-local",
			BranchName: "existing-free",
		})
		if !res.Result.Success || res.Branch != "existing-free" {
			t.Fatalf("existing-local CreateWorktree failed: %+v", res)
		}

		// Re-checking out an already occupied branch must report worktree_branch_in_use
		dupTarget := filepath.Join(root, "wt-dup")
		res = CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   mainDir,
			TargetPath: dupTarget,
			Mode:       "existing-local",
			BranchName: "existing-free",
		})
		if res.Result.Success || res.Result.Code != "worktree_branch_in_use" {
			t.Fatalf("expected worktree_branch_in_use, got %+v", res.Result)
		}
	})

	t.Run("remote-tracking and existing local branch guard", func(t *testing.T) {
		_, workDir := setupRemotePair(t)
		runTestGit(t, workDir, "checkout", "-b", "feat-x")
		if err := os.WriteFile(filepath.Join(workDir, "x.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, workDir, "add", "x.txt")
		runTestGit(t, workDir, "commit", "-m", "feat x")
		runTestGit(t, workDir, "push", "-u", "origin", "feat-x")
		runTestGit(t, workDir, "checkout", "main")
		runTestGit(t, workDir, "branch", "-D", "feat-x")

		remoteTarget := filepath.Join(filepath.Dir(workDir), "wt-remote")
		res := CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   workDir,
			TargetPath: remoteTarget,
			Mode:       "remote-tracking",
			BranchName: "feat-x",
			StartPoint: "origin/feat-x",
		})
		if !res.Result.Success || res.Branch != "feat-x" {
			t.Fatalf("remote-tracking CreateWorktree failed: %+v", res)
		}

		// Create another remote branch where local branch already exists and is not checked out
		runTestGit(t, workDir, "branch", "feat-exist")
		runTestGit(t, workDir, "push", "origin", "feat-exist:feat-exist")
		runTestGit(t, workDir, "fetch", "origin")

		existTarget := filepath.Join(filepath.Dir(workDir), "wt-remote-exist")
		res = CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   workDir,
			TargetPath: existTarget,
			Mode:       "remote-tracking",
			BranchName: "feat-exist",
			StartPoint: "origin/feat-exist",
		})
		if res.Result.Success || !strings.Contains(res.Result.Message, "检出已有分支") {
			t.Fatalf("expected existing local branch Chinese hint, got %+v", res.Result)
		}
	})

	t.Run("reject non-empty target directory", func(t *testing.T) {
		root := t.TempDir()
		mainDir := filepath.Join(root, "main-repo")
		initWorktreeTestRepo(t, mainDir)

		nonEmpty := filepath.Join(root, "occupied")
		if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:   mainDir,
			TargetPath: nonEmpty,
			Mode:       "new-branch",
			BranchName: "feat/nonempty",
		})
		if res.Result.Success {
			t.Fatalf("expected failure for non-empty target directory, got %+v", res)
		}
	})

	t.Run("copy root env files and skip existing destination", func(t *testing.T) {
		root := t.TempDir()
		mainDir := filepath.Join(root, "main-repo")
		initWorktreeTestRepo(t, mainDir)

		if err := os.WriteFile(filepath.Join(mainDir, ".env"), []byte("A=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mainDir, ".env.development"), []byte("DEV=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(mainDir, ".env.d"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(mainDir, ".env"), filepath.Join(mainDir, ".env.local")); err != nil {
			t.Fatal(err)
		}
		big := bytes.Repeat([]byte("x"), (1<<20)+1)
		if err := os.WriteFile(filepath.Join(mainDir, ".env.big"), big, 0o644); err != nil {
			t.Fatal(err)
		}

		target := filepath.Join(root, "wt-env")
		res := CreateWorktree(ctx, WorktreeCreateRequest{
			RepoPath:     mainDir,
			TargetPath:   target,
			Mode:         "new-branch",
			BranchName:   "feat/env",
			CopyEnvFiles: true,
		})
		if !res.Result.Success {
			t.Fatalf("CreateWorktree with CopyEnvFiles failed: %+v", res.Result)
		}
		wantCopied := []string{".env", ".env.development"}
		if !reflect.DeepEqual(res.CopiedEnvFiles, wantCopied) {
			t.Fatalf("expected CopiedEnvFiles=%v, got %v", wantCopied, res.CopiedEnvFiles)
		}
		for _, skipped := range []string{".env.d", ".env.local", ".env.big"} {
			if _, err := os.Lstat(filepath.Join(target, skipped)); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be skipped, got err=%v", skipped, err)
			}
		}

		// Per pre-flight ruling: test non-overwrite behavior directly via copyRootEnvFiles
		destDir := filepath.Join(root, "dest-existing-env")
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destDir, ".env"), []byte("KEEP=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		copied, err := copyRootEnvFiles(mainDir, destDir)
		if err != nil {
			t.Fatalf("copyRootEnvFiles failed: %v", err)
		}
		if !reflect.DeepEqual(copied, []string{".env.development"}) {
			t.Fatalf("expected only .env.development copied, got %v", copied)
		}
		data, err := os.ReadFile(filepath.Join(destDir, ".env"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "KEEP=1\n" {
			t.Fatalf("expected existing .env not to be overwritten, got %q", string(data))
		}
	})
}

func TestWorktree_InspectAndRemoveSafety(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	initWorktreeTestRepo(t, mainDir)

	// Protected branches: main and current branch of main worktree
	runTestGit(t, mainDir, "checkout", "-b", "release/cur")
	mainSummary, err := InspectWorktreeRemoval(ctx, mainDir, mainDir)
	if err != nil {
		t.Fatalf("InspectWorktreeRemoval(mainDir) failed: %v", err)
	}
	if !mainSummary.IsProtectedBranch {
		t.Fatalf("expected main worktree current branch to be protected: %+v", mainSummary)
	}

	// Linked worktree on protected branch "main"
	mainBranchWT := filepath.Join(root, "wt-main-branch")
	runTestGit(t, mainDir, "worktree", "add", mainBranchWT, "main")
	wtMainSummary, err := InspectWorktreeRemoval(ctx, mainDir, mainBranchWT)
	if err != nil {
		t.Fatalf("InspectWorktreeRemoval(mainBranchWT) failed: %v", err)
	}
	if !wtMainSummary.IsProtectedBranch {
		t.Fatalf("expected branch 'main' to be protected: %+v", wtMainSummary)
	}
	rmRes := RemoveWorktree(ctx, WorktreeRemoveRequest{
		MainRepoPath: mainDir,
		TargetPath:   mainBranchWT,
		DeleteBranch: true,
	})
	if rmRes.Success {
		t.Fatalf("expected refusing to delete protected branch 'main', got %+v", rmRes)
	}
	if _, _, _, checkErr := RunGit(ctx, mainDir, "show-ref", "--verify", "--quiet", "refs/heads/main"); checkErr != nil {
		t.Fatalf("protected branch 'main' must still exist")
	}

	// Dirty + untracked unmerged branch
	dirtyWT := filepath.Join(root, "wt-dirty")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/dirty", dirtyWT)
	if err := os.WriteFile(filepath.Join(dirtyWT, "README.md"), []byte("modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dirtyWT, "commit", "-am", "unmerged commit")
	if err := os.WriteFile(filepath.Join(dirtyWT, "README.md"), []byte("dirty again\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirtyWT, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dirtySummary, err := InspectWorktreeRemoval(ctx, mainDir, dirtyWT)
	if err != nil {
		t.Fatalf("InspectWorktreeRemoval(dirtyWT) failed: %v", err)
	}
	if !dirtySummary.Exists || dirtySummary.ChangeCount != 1 || dirtySummary.UntrackedCount != 1 || dirtySummary.BranchMerged || dirtySummary.IsProtectedBranch {
		t.Fatalf("unexpected dirtySummary: %+v", dirtySummary)
	}

	if res := RemoveWorktree(ctx, WorktreeRemoveRequest{MainRepoPath: mainDir, TargetPath: dirtyWT}); res.Success {
		t.Fatalf("expected non-force remove of dirty worktree to fail, got %+v", res)
	}
	// Force remove + safe delete (-d) must fail to delete unmerged branch and keep it
	res := RemoveWorktree(ctx, WorktreeRemoveRequest{
		MainRepoPath:      mainDir,
		TargetPath:        dirtyWT,
		Force:             true,
		DeleteBranch:      true,
		ForceDeleteBranch: false,
	})
	if res.Success {
		t.Fatalf("expected safe branch -d on unmerged branch to report failure, got %+v", res)
	}
	if _, _, _, checkErr := RunGit(ctx, mainDir, "show-ref", "--verify", "--quiet", "refs/heads/feat/dirty"); checkErr != nil {
		t.Fatalf("unmerged branch feat/dirty must still exist after failed -d")
	}

	// Re-add unmerged branch and force delete (-D)
	dirtyWT2 := filepath.Join(root, "wt-dirty-2")
	runTestGit(t, mainDir, "worktree", "add", dirtyWT2, "feat/dirty")
	res = RemoveWorktree(ctx, WorktreeRemoveRequest{
		MainRepoPath:      mainDir,
		TargetPath:        dirtyWT2,
		Force:             true,
		DeleteBranch:      true,
		ForceDeleteBranch: true,
	})
	if !res.Success {
		t.Fatalf("expected force remove + force delete branch to succeed, got %+v", res)
	}
	if _, _, _, checkErr := RunGit(ctx, mainDir, "show-ref", "--verify", "--quiet", "refs/heads/feat/dirty"); checkErr == nil {
		t.Fatalf("feat/dirty should be deleted after -D")
	}

	// Merged branch safe delete (-d)
	mergedWT := filepath.Join(root, "wt-merged")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/merged", mergedWT)
	mergedSummary, err := InspectWorktreeRemoval(ctx, mainDir, mergedWT)
	if err != nil {
		t.Fatalf("InspectWorktreeRemoval(mergedWT) failed: %v", err)
	}
	if !mergedSummary.BranchMerged || mergedSummary.IsProtectedBranch {
		t.Fatalf("expected merged branch summary, got %+v", mergedSummary)
	}
	res = RemoveWorktree(ctx, WorktreeRemoveRequest{
		MainRepoPath: mainDir,
		TargetPath:   mergedWT,
		DeleteBranch: true,
	})
	if !res.Success {
		t.Fatalf("expected safe remove + -d on merged branch to succeed, got %+v", res)
	}
	if _, _, _, checkErr := RunGit(ctx, mainDir, "show-ref", "--verify", "--quiet", "refs/heads/feat/merged"); checkErr == nil {
		t.Fatalf("feat/merged should be deleted after -d")
	}
}

func TestWorktree_LockUnlockAndPrune(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	initWorktreeTestRepo(t, mainDir)

	wtDir := filepath.Join(root, "wt-lock")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/lock", wtDir)

	if res := LockWorktree(ctx, mainDir, wtDir, "正在联调"); !res.Success {
		t.Fatalf("LockWorktree failed: %+v", res)
	}
	list, _, err := ListWorktrees(ctx, mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || !list[1].IsLocked || list[1].LockReason != "正在联调" {
		t.Fatalf("expected locked worktree with reason, got %+v", list)
	}

	rmRes := RemoveWorktree(ctx, WorktreeRemoveRequest{MainRepoPath: mainDir, TargetPath: wtDir, Force: true})
	if rmRes.Success || !strings.Contains(rmRes.Message, "锁定") {
		t.Fatalf("expected locked removal rejection with Chinese hint, got %+v", rmRes)
	}

	if res := UnlockWorktree(ctx, mainDir, wtDir); !res.Success {
		t.Fatalf("UnlockWorktree failed: %+v", res)
	}
	if res := RemoveWorktree(ctx, WorktreeRemoveRequest{MainRepoPath: mainDir, TargetPath: wtDir}); !res.Success {
		t.Fatalf("RemoveWorktree after unlock failed: %+v", res)
	}

	// Prune missing worktree directory
	missingWT := filepath.Join(root, "wt-missing")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/missing", missingWT)
	if err := os.RemoveAll(missingWT); err != nil {
		t.Fatal(err)
	}
	list, _, err = ListWorktrees(ctx, mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || !list[1].IsPrunable {
		t.Fatalf("expected prunable worktree entry, got %+v", list)
	}
	if res := PruneWorktrees(ctx, mainDir); !res.Success {
		t.Fatalf("PruneWorktrees failed: %+v", res)
	}
	list, _, err = ListWorktrees(ctx, mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 worktree after prune, got %+v", list)
	}
}

func TestWorktree_SnapshotIncludesWorktrees(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	wtDir := filepath.Join(root, "wt-snap")
	initWorktreeTestRepo(t, mainDir)
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/snap", wtDir)

	snap, err := GetRepoSnapshot(ctx, wtDir, GraphFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRepoSnapshot(wtDir) failed: %v", err)
	}
	if NormalizePath(snap.MainRepoPath) != NormalizePath(mainDir) {
		t.Fatalf("expected snap.MainRepoPath=%q to match mainDir=%q", snap.MainRepoPath, mainDir)
	}
	if len(snap.Worktrees) != 2 {
		t.Fatalf("expected 2 worktrees in snapshot, got %+v", snap.Worktrees)
	}

	plainDir := filepath.Join(t.TempDir(), "plain-folder")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plainSnap, err := GetRepoSnapshot(ctx, plainDir, GraphFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRepoSnapshot(plainDir) failed: %v", err)
	}
	if !plainSnap.NotGitRepo {
		t.Fatalf("expected NotGitRepo=true")
	}
	if plainSnap.Worktrees == nil || len(plainSnap.Worktrees) != 0 {
		t.Fatalf("expected non-nil empty Worktrees slice, got %#v", plainSnap.Worktrees)
	}
}

func TestWorktree_ClassifyErrorPriority(t *testing.T) {
	code, msg := classifyGitError("fatal: 'feat/a' is already used by worktree at '/tmp/conflict-fix'", "")
	if code != "worktree_branch_in_use" {
		t.Fatalf("expected code=worktree_branch_in_use, got %q (msg=%q)", code, msg)
	}
}

func TestWorktree_InspectRemovalRejectsUnregisteredAndCorrupted(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	initWorktreeTestRepo(t, mainDir)

	// Unregistered subdirectory inside main repo must be rejected instead of walking upward
	subDir := filepath.Join(mainDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if summary, err := InspectWorktreeRemoval(ctx, mainDir, subDir); err == nil {
		t.Fatalf("expected error for unregistered subdirectory, got summary=%+v", summary)
	}

	// Registered worktree with corrupted .git pointer file must return an error
	corruptWT := filepath.Join(root, "wt-corrupt")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/corrupt", corruptWT)
	gitFile := filepath.Join(corruptWT, ".git")
	if err := os.WriteFile(gitFile, []byte("gitdir: /nonexistent/broken-gitdir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if summary, err := InspectWorktreeRemoval(ctx, mainDir, corruptWT); err == nil {
		t.Fatalf("expected error for corrupted worktree .git pointer, got summary=%+v", summary)
	}
}

func TestWorktree_SameNameTagDoesNotShadowBranchMerged(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	initWorktreeTestRepo(t, mainDir)

	// Tag shares the branch name and points at the ancestor commit on main,
	// while the branch itself advances with an unmerged commit.
	runTestGit(t, mainDir, "tag", "feat/tag-shadow")
	wtDir := filepath.Join(root, "wt-tag-shadow")
	runTestGit(t, mainDir, "worktree", "add", "-b", "feat/tag-shadow", wtDir)
	if err := os.WriteFile(filepath.Join(wtDir, "unmerged.txt"), []byte("new commit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, wtDir, "add", "unmerged.txt")
	runTestGit(t, wtDir, "commit", "-m", "unmerged work")

	summary, err := InspectWorktreeRemoval(ctx, mainDir, wtDir)
	if err != nil {
		t.Fatalf("InspectWorktreeRemoval failed: %v", err)
	}
	if summary.BranchMerged {
		t.Fatalf("expected BranchMerged=false despite same-name ancestor tag, got %+v", summary)
	}
}

func TestWorktree_ValidateTargetRejectsBrokenSymlink(t *testing.T) {
	root := t.TempDir()
	brokenLink := filepath.Join(root, "broken-wt-link")
	if err := os.Symlink(filepath.Join(root, "nonexistent-target"), brokenLink); err != nil {
		t.Fatal(err)
	}

	if _, err := validateWorktreeTargetPath(brokenLink); err == nil || !strings.Contains(err.Error(), "不是文件夹") {
		t.Fatalf("expected broken symlink rejection error, got %v", err)
	}
}

func TestWorktree_LockUnlockRejectUnregisteredAndDashPrefixed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mainDir := filepath.Join(root, "main-repo")
	initWorktreeTestRepo(t, mainDir)

	unregistered := filepath.Join(root, "not-a-worktree")
	if err := os.MkdirAll(unregistered, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{unregistered, "--reason=injected", "-f"} {
		lockRes := LockWorktree(ctx, mainDir, target, "testing")
		if lockRes.Success || !strings.Contains(lockRes.Message, "未在当前仓库的 Worktree 列表中找到目标路径") {
			t.Fatalf("LockWorktree(%q) expected unregistered error, got %+v", target, lockRes)
		}
		unlockRes := UnlockWorktree(ctx, mainDir, target)
		if unlockRes.Success || !strings.Contains(unlockRes.Message, "未在当前仓库的 Worktree 列表中找到目标路径") {
			t.Fatalf("UnlockWorktree(%q) expected unregistered error, got %+v", target, unlockRes)
		}
	}
}
