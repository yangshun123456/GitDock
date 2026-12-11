package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupRemotePair(t *testing.T) (bareDir, workDir string) {
	t.Helper()
	root := t.TempDir()
	bareDir = filepath.Join(root, "remote.git")
	workDir = filepath.Join(root, "work repo")

	cmd := exec.Command("git", "init", "--bare", "-b", "main", bareDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bare init failed: %v %s", err, string(out))
	}

	initTestRepo(t, workDir)
	_ = os.WriteFile(filepath.Join(workDir, "README.md"), []byte("hello\n"), 0o644)
	runTestGit(t, workDir, "add", "README.md")
	runTestGit(t, workDir, "commit", "-m", "initial")
	runTestGit(t, workDir, "remote", "add", "origin", bareDir)
	runTestGit(t, workDir, "push", "-u", "origin", "main")
	return bareDir, workDir
}

func TestOps_StageCommitAmendSoftUndoAndDiscard(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ops-repo")
	initTestRepo(t, dir)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644)
	runTestGit(t, dir, "add", "a.txt")
	runTestGit(t, dir, "commit", "-m", "init")

	ctx := context.Background()
	zhFile := "新增 模块.txt"
	_ = os.WriteFile(filepath.Join(dir, zhFile), []byte("第一版\n"), 0o644)

	res := StageFiles(ctx, dir, []string{zhFile})
	if !res.Success {
		t.Fatalf("StageFiles failed: %+v", res)
	}

	res = Commit(ctx, dir, "feat: 添加中文模块", "详细描述", false)
	if !res.Success {
		t.Fatalf("Commit failed: %+v", res)
	}

	// Amend commit
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0o644)
	_ = StageFiles(ctx, dir, []string{"a.txt"})
	res = Commit(ctx, dir, "feat: 修补提交", "", true)
	if !res.Success {
		t.Fatalf("Amend failed: %+v", res)
	}

	snap, err := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Graph.Commits) != 2 || snap.Graph.Commits[0].Subject != "feat: 修补提交" {
		t.Fatalf("expected 2 commits with amended subject, got %+v", snap.Graph.Commits)
	}

	// Soft undo back to staged
	res = UndoLastCommitSoft(ctx, dir)
	if !res.Success {
		t.Fatalf("UndoLastCommitSoft failed: %+v", res)
	}
	snap2, _ := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
	if len(snap2.Graph.Commits) != 1 || len(snap2.Changes) != 2 {
		t.Fatalf("expected 1 commit and 2 staged changes after soft undo, got commits=%d changes=%+v", len(snap2.Graph.Commits), snap2.Changes)
	}

	// Unstage & Discard untracked
	res = UnstageFiles(ctx, dir, []string{zhFile})
	if !res.Success {
		t.Fatalf("UnstageFiles failed: %+v", res)
	}
	res = DiscardFiles(ctx, dir, []string{zhFile})
	if !res.Success {
		t.Fatalf("DiscardFiles failed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, zhFile)); !os.IsNotExist(err) {
		t.Fatalf("expected discarded untracked file to be removed")
	}
}

func TestOps_MergeConflictContinueAndAbort(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "merge-ops")
	initTestRepo(t, dir)
	ctx := context.Background()

	f := filepath.Join(dir, "cfg.txt")
	_ = os.WriteFile(f, []byte("line=base\n"), 0o644)
	runTestGit(t, dir, "add", "cfg.txt")
	runTestGit(t, dir, "commit", "-m", "base")

	if res := CreateBranch(ctx, dir, "feat/b", ""); !res.Success {
		t.Fatalf("CreateBranch failed: %+v", res)
	}
	_ = os.WriteFile(f, []byte("line=feat\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "feat edit")

	if res := CheckoutBranch(ctx, dir, "main"); !res.Success {
		t.Fatalf("CheckoutBranch failed: %+v", res)
	}
	_ = os.WriteFile(f, []byte("line=main\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "main edit")

	// Merge conflict -> Abort
	res := MergeBranch(ctx, dir, "feat/b")
	if res.Success || res.Code != "conflict" {
		t.Fatalf("expected conflict result, got %+v", res)
	}
	if res := AbortOperation(ctx, dir); !res.Success {
		t.Fatalf("AbortOperation failed: %+v", res)
	}
	snap, _ := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
	if snap.State.Mode != "normal" {
		t.Fatalf("expected normal mode after abort, got %s", snap.State.Mode)
	}

	// Merge conflict -> Resolve -> Stage -> Continue
	res = MergeBranch(ctx, dir, "feat/b")
	if res.Code != "conflict" {
		t.Fatalf("expected conflict on second merge, got %+v", res)
	}
	_ = os.WriteFile(f, []byte("line=resolved\n"), 0o644)
	if r := StageFiles(ctx, dir, []string{"cfg.txt"}); !r.Success {
		t.Fatalf("stage resolved failed: %+v", r)
	}
	if r := ContinueOperation(ctx, dir, "merge feat/b resolved"); !r.Success {
		t.Fatalf("ContinueOperation failed: %+v", r)
	}
	snapAfter, _ := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
	if snapAfter.State.Mode != "normal" || snapAfter.Graph.Commits[0].Subject != "merge feat/b resolved" {
		t.Fatalf("expected completed merge commit, got state=%+v top=%+v", snapAfter.State, snapAfter.Graph.Commits[0])
	}

	// DeleteBranch
	if r := DeleteBranch(ctx, dir, "feat/b", true); !r.Success {
		t.Fatalf("DeleteBranch failed: %+v", r)
	}
}

func TestOps_NewBranchAutoPushUpstreamAndForceWithLease(t *testing.T) {
	_, workDir := setupRemotePair(t)
	ctx := context.Background()

	if r := CreateBranch(ctx, workDir, "feat/push-test", ""); !r.Success {
		t.Fatalf("CreateBranch failed: %+v", r)
	}
	_ = os.WriteFile(filepath.Join(workDir, "p.txt"), []byte("1\n"), 0o644)
	_ = StageFiles(ctx, workDir, []string{"p.txt"})
	if r := Commit(ctx, workDir, "first feature commit", "", false); !r.Success {
		t.Fatalf("Commit failed: %+v", r)
	}

	// First push without upstream should auto-set upstream via -u
	if r := Push(ctx, workDir, "", false); !r.Success {
		t.Fatalf("initial Push failed: %+v", r)
	}
	snap, _ := GetRepoSnapshot(ctx, workDir, GraphFilter{Limit: 10})
	if snap.Upstream != "origin/feat/push-test" {
		t.Fatalf("expected upstream origin/feat/push-test, got %q", snap.Upstream)
	}

	// Amend pushed commit -> normal push must fail with non_fast_forward
	_ = os.WriteFile(filepath.Join(workDir, "p.txt"), []byte("2\n"), 0o644)
	_ = StageFiles(ctx, workDir, []string{"p.txt"})
	_ = Commit(ctx, workDir, "amended commit", "", true)

	rReject := Push(ctx, workDir, "", false)
	if rReject.Success || rReject.Code != "non_fast_forward" {
		t.Fatalf("expected non_fast_forward rejection, got %+v", rReject)
	}

	// Force with lease succeeds
	rForce := Push(ctx, workDir, "", true)
	if !rForce.Success {
		t.Fatalf("Push --force-with-lease failed: %+v", rForce)
	}
}

func TestOps_PullStrategiesStashCherryPickAndErrorClassify(t *testing.T) {
	bareDir, work1 := setupRemotePair(t)
	work2 := filepath.Join(t.TempDir(), "work2")
	cmd := exec.Command("git", "clone", bareDir, work2)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone failed: %v %s", err, string(out))
	}
	runTestGit(t, work2, "config", "user.name", "Bob")
	runTestGit(t, work2, "config", "user.email", "bob@example.com")

	_ = os.WriteFile(filepath.Join(work2, "other.txt"), []byte("bob\n"), 0o644)
	runTestGit(t, work2, "add", "other.txt")
	runTestGit(t, work2, "commit", "-m", "bob commit")
	runTestGit(t, work2, "push", "origin", "main")
	bobHash := runTestGit(t, work2, "rev-parse", "HEAD")

	ctx := context.Background()
	if r := Fetch(ctx, work1); !r.Success {
		t.Fatalf("Fetch failed: %+v", r)
	}
	if r := Pull(ctx, work1, "ff-only"); !r.Success {
		t.Fatalf("Pull ff-only failed: %+v", r)
	}

	// Stash & Pop
	_ = os.WriteFile(filepath.Join(work1, "README.md"), []byte("stashed work\n"), 0o644)
	if r := StashPush(ctx, work1, "wip stash"); !r.Success {
		t.Fatalf("StashPush failed: %+v", r)
	}
	if r := StashPop(ctx, work1, "stash@{0}"); !r.Success {
		t.Fatalf("StashPop failed: %+v", r)
	}

	// CherryPick on a feature branch
	_ = CreateBranch(ctx, work1, "feat/cp", "")
	_ = os.WriteFile(filepath.Join(work1, "cp.txt"), []byte("cp\n"), 0o644)
	_ = StageFiles(ctx, work1, []string{"cp.txt"})
	_ = Commit(ctx, work1, "cp source", "", false)
	cpHash := runTestGit(t, work1, "rev-parse", "HEAD")
	_ = CheckoutBranch(ctx, work1, "main")
	if r := CherryPick(ctx, work1, cpHash); !r.Success {
		t.Fatalf("CherryPick failed: %+v", r)
	}
	_ = bobHash

	code, msg := classifyGitError("fatal: Authentication failed for 'https://github.com/a/b.git'", "")
	if code != "auth_required" || !strings.Contains(msg, "鉴权") {
		t.Fatalf("expected auth_required classification, got code=%q msg=%q", code, msg)
	}
}

func TestOps_StashInspectDateApplyAndDrop(t *testing.T) {
	repo := t.TempDir()
	initTestRepo(t, repo)
	ctx := context.Background()

	// Create initial commit
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# initial\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "README.md")
	runTestGit(t, repo, "commit", "-m", "initial commit")

	// Modify a tracked file and add a new untracked file
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# updated in stash\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("untracked stash line\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if r := StashPush(ctx, repo, "自定义储藏名称"); !r.Success {
		t.Fatalf("StashPush failed: %+v", r)
	}

	stashes := listStashes(ctx, repo)
	if len(stashes) != 1 {
		t.Fatalf("expected 1 stash, got %d", len(stashes))
	}
	s := stashes[0]
	if s.Ref != "stash@{0}" || !strings.Contains(s.Message, "自定义储藏名称") {
		t.Fatalf("unexpected stash entry: %+v", s)
	}
	if len(s.Date) != 19 || !strings.Contains(s.Date, "-") || !strings.Contains(s.Date, ":") {
		t.Fatalf("expected YYYY-MM-DD HH:MM:SS stash date, got %q", s.Date)
	}
	if s.Hash == "" {
		t.Fatalf("expected non-empty stash hash")
	}

	files, err := GetStashFiles(ctx, repo, s.Ref)
	if err != nil {
		t.Fatalf("GetStashFiles failed: %v", err)
	}
	byPath := map[string]string{}
	for _, f := range files {
		byPath[f.Path] = f.Status
	}
	if byPath["README.md"] != "M" || byPath["notes.txt"] != "??" {
		t.Fatalf("expected README.md(M) and notes.txt(??), got %+v", files)
	}

	trackedDiff, err := GetDiff(ctx, repo, "README.md", "stash", s.Ref)
	if err != nil || len(trackedDiff.Hunks) == 0 {
		t.Fatalf("expected tracked stash diff hunks, err=%v diff=%+v", err, trackedDiff)
	}
	untrackedDiff, err := GetDiff(ctx, repo, "notes.txt", "stash", s.Ref)
	if err != nil || len(untrackedDiff.Hunks) == 0 || untrackedDiff.Status != "??" {
		t.Fatalf("expected untracked stash diff hunks, err=%v diff=%+v", err, untrackedDiff)
	}

	if r := StashApply(ctx, repo, s.Ref); !r.Success {
		t.Fatalf("StashApply failed: %+v", r)
	}
	if len(listStashes(ctx, repo)) != 1 {
		t.Fatalf("expected stash to remain after StashApply")
	}

	if r := StashDrop(ctx, repo, s.Ref); !r.Success {
		t.Fatalf("StashDrop failed: %+v", r)
	}
	if len(listStashes(ctx, repo)) != 0 {
		t.Fatalf("expected 0 stashes after StashDrop")
	}
}

func TestOps_ResetToCommitAndRevert(t *testing.T) {
	repo := t.TempDir()
	initTestRepo(t, repo)
	ctx := context.Background()

	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1\n"), 0o644)
	runTestGit(t, repo, "add", "a.txt")
	runTestGit(t, repo, "commit", "-m", "c1")
	c1 := strings.TrimSpace(runTestGit(t, repo, "rev-parse", "HEAD"))

	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v2\n"), 0o644)
	runTestGit(t, repo, "add", "a.txt")
	runTestGit(t, repo, "commit", "-m", "c2")
	c2 := strings.TrimSpace(runTestGit(t, repo, "rev-parse", "HEAD"))

	// Soft reset to c1 keeps changes staged
	if r := ResetToCommit(ctx, repo, c1, "soft"); !r.Success {
		t.Fatalf("ResetToCommit soft failed: %+v", r)
	}
	if head := strings.TrimSpace(runTestGit(t, repo, "rev-parse", "HEAD")); head != c1 {
		t.Fatalf("expected HEAD=%s after soft reset, got %s", c1, head)
	}
	staged := strings.TrimSpace(runTestGit(t, repo, "diff", "--cached", "--name-only"))
	if staged != "a.txt" {
		t.Fatalf("expected a.txt staged after soft reset, got %q", staged)
	}

	// Re-commit c2b and test mixed reset
	runTestGit(t, repo, "commit", "-m", "c2b")
	if r := ResetToCommit(ctx, repo, c1, "mixed"); !r.Success {
		t.Fatalf("ResetToCommit mixed failed: %+v", r)
	}
	if stagedAfterMixed := strings.TrimSpace(runTestGit(t, repo, "diff", "--cached", "--name-only")); stagedAfterMixed != "" {
		t.Fatalf("expected empty index after mixed reset, got %q", stagedAfterMixed)
	}
	unstaged := strings.TrimSpace(runTestGit(t, repo, "diff", "--name-only"))
	if unstaged != "a.txt" {
		t.Fatalf("expected a.txt unstaged after mixed reset, got %q", unstaged)
	}

	// Hard reset to c1 discards working tree changes
	if r := ResetToCommit(ctx, repo, c1, "hard"); !r.Success {
		t.Fatalf("ResetToCommit hard failed: %+v", r)
	}
	data, _ := os.ReadFile(filepath.Join(repo, "a.txt"))
	if string(data) != "v1\n" {
		t.Fatalf("expected a.txt=v1 after hard reset, got %q", string(data))
	}

	// Revert c2
	_ = os.WriteFile(filepath.Join(repo, "b.txt"), []byte("hello\n"), 0o644)
	runTestGit(t, repo, "add", "b.txt")
	runTestGit(t, repo, "commit", "-m", "add b")
	c3 := strings.TrimSpace(runTestGit(t, repo, "rev-parse", "HEAD"))
	_ = c2
	if r := RevertCommit(ctx, repo, c3); !r.Success {
		t.Fatalf("RevertCommit failed: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected b.txt removed after revert")
	}
}

func TestParsePushProgressLineAndStream(t *testing.T) {
	ev, ok := ParsePushProgressLine("/repo", "Writing objects:  42% (58/138), 12.40 MiB | 3.10 MiB/s")
	if !ok || ev.Stage != "正在上传数据" || ev.Percent != 42 || !strings.Contains(ev.Detail, "12.40 MiB") {
		t.Fatalf("unexpected parsed Writing objects event: ok=%v ev=%+v", ok, ev)
	}
	ev2, ok2 := ParsePushProgressLine("/repo", "Compressing objects: 100% (24/24), done.")
	if !ok2 || ev2.Stage != "压缩代码对象" || ev2.Percent != 100 {
		t.Fatalf("unexpected parsed Compressing objects event: ok=%v ev=%+v", ok2, ev2)
	}
	ev3, ok3 := ParsePushProgressLine("/repo", "remote: Resolving deltas:  75% (18/24)")
	if !ok3 || ev3.Stage != "远端合并增量" || ev3.Percent != 75 {
		t.Fatalf("unexpected parsed remote Resolving deltas event: ok=%v ev=%+v", ok3, ev3)
	}

	_, workDir := setupRemotePair(t)
	_ = os.WriteFile(filepath.Join(workDir, "prog.txt"), []byte("push progress payload\n"), 0o644)
	runTestGit(t, workDir, "add", "prog.txt")
	runTestGit(t, workDir, "commit", "-m", "feat: push progress test")

	var events []PushProgressEvent
	res := PushWithProgress(context.Background(), workDir, "", false, func(e PushProgressEvent) {
		events = append(events, e)
	})
	if !res.Success {
		t.Fatalf("PushWithProgress failed: %+v", res)
	}
	if len(events) < 2 {
		t.Fatalf("expected at least 2 progress events (connecting + complete), got %+v", events)
	}
	if events[len(events)-1].Percent != 100 {
		t.Fatalf("expected final progress 100%%, got %+v", events[len(events)-1])
	}
}

func TestMergeBranchNoFF(t *testing.T) {
	repo := t.TempDir()
	initTestRepo(t, repo)
	ctx := context.Background()

	_ = os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644)
	runTestGit(t, repo, "add", "base.txt")
	runTestGit(t, repo, "commit", "-m", "base")

	runTestGit(t, repo, "checkout", "-b", "feat/curve")
	_ = os.WriteFile(filepath.Join(repo, "feat.txt"), []byte("feat\n"), 0o644)
	runTestGit(t, repo, "add", "feat.txt")
	runTestGit(t, repo, "commit", "-m", "feat commit")

	runTestGit(t, repo, "checkout", "main")
	res := MergeBranchWithMode(ctx, repo, "feat/curve", true)
	if !res.Success {
		t.Fatalf("MergeBranchWithMode(--no-ff) failed: %+v", res)
	}
	parents := strings.Fields(strings.TrimSpace(runTestGit(t, repo, "rev-list", "--parents", "-n", "1", "HEAD")))
	// rev-list --parents outputs: <commit> <parent1> <parent2>
	if len(parents) != 3 {
		t.Fatalf("expected 2-parent merge commit with --no-ff, got %v", parents)
	}
}

func TestBranchAndTagContextOps(t *testing.T) {
	ctx := context.Background()
	bare := t.TempDir()
	runTestGit(t, bare, "init", "--bare")

	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Tester")
	runTestGit(t, repo, "config", "user.email", "tester@example.com")
	runTestGit(t, repo, "remote", "add", "origin", bare)

	_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base\n"), 0o644)
	runTestGit(t, repo, "add", "a.txt")
	runTestGit(t, repo, "commit", "-m", "base")
	runTestGit(t, repo, "push", "-u", "origin", "main")

	// Create a remote-only branch via temporary clone/push then delete locally
	runTestGit(t, repo, "checkout", "-b", "feat/remote-only")
	_ = os.WriteFile(filepath.Join(repo, "r.txt"), []byte("remote\n"), 0o644)
	runTestGit(t, repo, "add", "r.txt")
	runTestGit(t, repo, "commit", "-m", "remote branch commit")
	runTestGit(t, repo, "push", "-u", "origin", "feat/remote-only")
	runTestGit(t, repo, "checkout", "main")
	runTestGit(t, repo, "branch", "-D", "feat/remote-only")

	// 1. CheckoutRemoteBranch creates tracking local branch
	if res := CheckoutRemoteBranch(ctx, repo, "origin/feat/remote-only"); !res.Success {
		t.Fatalf("CheckoutRemoteBranch failed: %+v", res)
	}
	if cur := strings.TrimSpace(runTestGit(t, repo, "branch", "--show-current")); cur != "feat/remote-only" {
		t.Fatalf("expected current branch feat/remote-only, got %q", cur)
	}

	// 2. RenameBranch
	if res := RenameBranch(ctx, repo, "feat/remote-only", "feat/renamed"); !res.Success {
		t.Fatalf("RenameBranch failed: %+v", res)
	}
	if cur := strings.TrimSpace(runTestGit(t, repo, "branch", "--show-current")); cur != "feat/renamed" {
		t.Fatalf("expected current branch feat/renamed, got %q", cur)
	}

	// 3. RebaseBranch onto main after advancing main
	runTestGit(t, repo, "checkout", "main")
	_ = os.WriteFile(filepath.Join(repo, "m.txt"), []byte("main2\n"), 0o644)
	runTestGit(t, repo, "add", "m.txt")
	runTestGit(t, repo, "commit", "-m", "main advance")
	runTestGit(t, repo, "checkout", "feat/renamed")
	if res := RebaseBranch(ctx, repo, "main"); !res.Success {
		t.Fatalf("RebaseBranch failed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(repo, "m.txt")); err != nil {
		t.Fatalf("expected m.txt after rebasing onto main: %v", err)
	}

	// 4. DeleteRemoteBranch
	if res := DeleteRemoteBranch(ctx, repo, "origin/feat/remote-only"); !res.Success {
		t.Fatalf("DeleteRemoteBranch failed: %+v", res)
	}
	lsOut := runTestGit(t, bare, "branch")
	if strings.Contains(lsOut, "feat/remote-only") {
		t.Fatalf("expected remote branch feat/remote-only to be deleted, bare branches: %s", lsOut)
	}

	// 5. CreateTag, PushTag, DeleteTag (local + remote)
	if res := CreateTag(ctx, repo, "v1.0.0", "", "First release"); !res.Success {
		t.Fatalf("CreateTag failed: %+v", res)
	}
	if res := PushTag(ctx, repo, "v1.0.0", ""); !res.Success {
		t.Fatalf("PushTag failed: %+v", res)
	}
	if !strings.Contains(runTestGit(t, bare, "tag"), "v1.0.0") {
		t.Fatalf("expected v1.0.0 on remote bare repo")
	}
	if res := DeleteTag(ctx, repo, "v1.0.0", true, ""); !res.Success {
		t.Fatalf("DeleteTag(local+remote) failed: %+v", res)
	}
	if strings.Contains(runTestGit(t, repo, "tag"), "v1.0.0") {
		t.Fatalf("expected local tag v1.0.0 to be deleted")
	}
	if strings.Contains(runTestGit(t, bare, "tag"), "v1.0.0") {
		t.Fatalf("expected remote tag v1.0.0 to be deleted")
	}
}
