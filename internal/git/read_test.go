package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Tester", "-c", "user.email=tester@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed in %s: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "init", "-b", "main")
	runTestGit(t, dir, "config", "user.name", "Tester")
	runTestGit(t, dir, "config", "user.email", "tester@example.com")
}

func TestGetRepoSnapshot_EmptyRepo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "empty repo")
	initTestRepo(t, dir)

	snap, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 150})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !snap.IsEmpty {
		t.Fatalf("expected IsEmpty=true")
	}
	if snap.NotGitRepo {
		t.Fatalf("expected NotGitRepo=false for initialized repo")
	}
	if len(snap.Graph.Commits) != 0 {
		t.Fatalf("expected 0 commits, got %d", len(snap.Graph.Commits))
	}
	if snap.State.Mode != "normal" {
		t.Fatalf("expected normal mode, got %q", snap.State.Mode)
	}
}

func TestNonGitFolderSnapshotAndInitRepo(t *testing.T) {
	// Keep parent inside temp dir with no .git ancestor
	dir := filepath.Join(t.TempDir(), "plain notes folder")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	resolved, isGit, err := ResolveWorkspaceDir(dir)
	if err != nil {
		t.Fatalf("ResolveWorkspaceDir failed: %v", err)
	}
	if isGit {
		t.Fatalf("expected isGit=false for plain folder")
	}
	if filepath.Clean(resolved) != filepath.Clean(dir) {
		t.Fatalf("expected resolved=%q, got %q", dir, resolved)
	}

	snap, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 50})
	if err != nil {
		t.Fatalf("expected non-git snapshot without error, got: %v", err)
	}
	if !snap.NotGitRepo {
		t.Fatalf("expected NotGitRepo=true")
	}
	if snap.State.Mode != "normal" || len(snap.Graph.Commits) != 0 || len(snap.LocalBranches) != 0 {
		t.Fatalf("unexpected non-git snapshot state: %+v", snap)
	}

	// Non-existent path must fail ResolveWorkspaceDir
	if _, _, err := ResolveWorkspaceDir(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatalf("expected error for missing directory")
	}

	// InitRepo turns plain folder into a real Git repo
	initRes, err := InitRepo(context.Background(), dir)
	if err != nil || !initRes.Success {
		t.Fatalf("InitRepo failed: res=%+v err=%v", initRes, err)
	}
	resolvedAfter, isGitAfter, err := ResolveWorkspaceDir(dir)
	if err != nil || !isGitAfter {
		t.Fatalf("expected isGit=true after InitRepo, got %q %v %v", resolvedAfter, isGitAfter, err)
	}
	snapAfter, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 50})
	if err != nil || snapAfter.NotGitRepo || !snapAfter.IsEmpty {
		t.Fatalf("expected empty initialized git repo snapshot after InitRepo, got %+v err=%v", snapAfter, err)
	}
}

func TestGetRepoSnapshot_SpacesAndChineseFileAndUntrackedDiff(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "repo with space")
	initTestRepo(t, dir)

	baseFile := filepath.Join(dir, "base.txt")
	if err := os.WriteFile(baseFile, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "base.txt")
	runTestGit(t, dir, "commit", "-m", "init commit")

	// Modify tracked file & add untracked Chinese filename with space
	if err := os.WriteFile(baseFile, []byte("line1\nline2 modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	zhName := "测试 文件.txt"
	if err := os.WriteFile(filepath.Join(dir, zhName), []byte("你好 GitDock\n第二行\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 50})
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}
	if snap.IsEmpty {
		t.Fatalf("expected non-empty repo")
	}
	if snap.CurrentBranch != "main" {
		t.Fatalf("expected branch main, got %q", snap.CurrentBranch)
	}

	var foundZh, foundBase bool
	for _, ch := range snap.Changes {
		if ch.Path == zhName && ch.Status == "??" && ch.Unstaged {
			foundZh = true
		}
		if ch.Path == "base.txt" && ch.Unstaged {
			foundBase = true
		}
	}
	if !foundZh || !foundBase {
		t.Fatalf("expected unescaped Chinese file and base.txt in changes, got %+v", snap.Changes)
	}

	diffRes, err := GetDiff(context.Background(), dir, zhName, "unstaged", "")
	if err != nil {
		t.Fatalf("untracked diff failed: %v", err)
	}
	if len(diffRes.Hunks) == 0 || len(diffRes.Hunks[0].Lines) < 2 {
		t.Fatalf("expected synthesized additions for untracked file, got %+v", diffRes)
	}
	if diffRes.Hunks[0].Lines[0].Type != "add" || diffRes.Hunks[0].Lines[0].Content != "你好 GitDock" {
		t.Fatalf("unexpected first untracked line: %+v", diffRes.Hunks[0].Lines[0])
	}
}

func TestGetCommitGraphPage_FilterRefsSearchAndPagination(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "graph-repo")
	initTestRepo(t, dir)

	writeAndCommit := func(msg, author string) string {
		f := filepath.Join(dir, "log.txt")
		prev, _ := os.ReadFile(f)
		if err := os.WriteFile(f, append(prev, []byte(msg+"\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "log.txt")
		cmd := exec.Command("git", "commit", "-m", msg, "--author", author+" <a@example.com>")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("commit failed: %v %s", err, string(out))
		}
		return runTestGit(t, dir, "rev-parse", "--short=7", "HEAD")
	}

	writeAndCommit("main base", "Alice")
	runTestGit(t, dir, "checkout", "-b", "feat/a")
	featHash := writeAndCommit("feat: 特殊关键字优化", "Bob")
	runTestGit(t, dir, "checkout", "main")
	writeAndCommit("main second", "Alice")

	// Filter only main
	onlyMain, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{
		Refs:  []string{"refs/heads/main"},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("filter refs failed: %v", err)
	}
	for _, c := range onlyMain.Commits {
		if strings.Contains(c.Subject, "特殊关键字") {
			t.Fatalf("feat/a commit leaked into main-only filter: %+v", c)
		}
	}

	// Search by message keyword across --all
	byMsg, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{
		Query: "特殊关键字",
		Limit: 10,
	})
	if err != nil || len(byMsg.Commits) != 1 || byMsg.Commits[0].ShortHash != featHash {
		t.Fatalf("expected search by keyword to hit %s, got %+v (err=%v)", featHash, byMsg, err)
	}

	// Search by short SHA
	bySha, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{
		Query: featHash,
		Limit: 10,
	})
	if err != nil || len(bySha.Commits) != 1 || bySha.Commits[0].ShortHash != featHash {
		t.Fatalf("expected search by sha to hit %s, got %+v (err=%v)", featHash, bySha, err)
	}

	// Pagination check
	page1, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{Limit: 2, Skip: 0})
	if err != nil || len(page1.Commits) != 2 || !page1.HasMore {
		t.Fatalf("expected 2 commits with HasMore=true, got %+v (err=%v)", page1, err)
	}
	page2, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{Limit: 2, Skip: 2})
	if err != nil || len(page2.Commits) != 1 || page2.HasMore {
		t.Fatalf("expected 1 commit with HasMore=false, got %+v (err=%v)", page2, err)
	}

	// Commit files check
	files, err := GetCommitFiles(context.Background(), dir, featHash)
	if err != nil || len(files) != 1 || files[0].Path != "log.txt" {
		t.Fatalf("expected log.txt in commit files, got %+v (err=%v)", files, err)
	}

	// Filter by author
	byBob, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{
		Authors: []string{"Bob"},
		Limit:   10,
	})
	if err != nil || len(byBob.Commits) != 1 || byBob.Commits[0].Author != "Bob" {
		t.Fatalf("expected 1 commit by Bob, got %+v (err=%v)", byBob, err)
	}

	// Combined branch + author filter (Bob is only on feat/a, not main)
	bobOnMain, err := GetCommitGraphPage(context.Background(), dir, GraphFilter{
		Refs:    []string{"refs/heads/main"},
		Authors: []string{"Bob"},
		Limit:   10,
	})
	if err != nil || len(bobOnMain.Commits) != 0 {
		t.Fatalf("expected 0 Bob commits on main, got %+v (err=%v)", bobOnMain, err)
	}

	// Snapshot lists authors
	snap, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 10})
	if err != nil || len(snap.Authors) < 2 {
		t.Fatalf("expected snapshot authors >= 2, got %+v (err=%v)", snap.Authors, err)
	}
}

func TestGetRepoSnapshot_DetachedHeadAndMergeConflictState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conflict-repo")
	initTestRepo(t, dir)

	f := filepath.Join(dir, "shared.txt")
	_ = os.WriteFile(f, []byte("base\n"), 0o644)
	runTestGit(t, dir, "add", "shared.txt")
	runTestGit(t, dir, "commit", "-m", "base")
	baseHash := runTestGit(t, dir, "rev-parse", "HEAD")

	runTestGit(t, dir, "checkout", "-b", "branch-b")
	_ = os.WriteFile(f, []byte("from branch-b\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "b change")

	runTestGit(t, dir, "checkout", "main")
	_ = os.WriteFile(f, []byte("from main\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "main change")

	// Trigger real merge conflict
	cmd := exec.Command("git", "merge", "branch-b")
	cmd.Dir = dir
	_ = cmd.Run() // expected non-zero due to conflict

	snapConflict, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 20})
	if err != nil {
		t.Fatalf("conflict snapshot failed: %v", err)
	}
	if snapConflict.State.Mode != "merging" {
		t.Fatalf("expected merging mode, got %q", snapConflict.State.Mode)
	}
	if len(snapConflict.State.ConflictFiles) != 1 || snapConflict.State.ConflictFiles[0] != "shared.txt" {
		t.Fatalf("expected shared.txt conflict, got %+v", snapConflict.State.ConflictFiles)
	}
	if snapConflict.State.PendingMessage == "" {
		t.Fatalf("expected non-empty MERGE_MSG PendingMessage")
	}

	// Abort merge and test Detached HEAD + ValidateRepoRoot + ScanWorkspaceRepos
	runTestGit(t, dir, "merge", "--abort")
	runTestGit(t, dir, "checkout", baseHash)

	snapDetached, err := GetRepoSnapshot(context.Background(), dir, GraphFilter{Limit: 20})
	if err != nil {
		t.Fatalf("detached snapshot failed: %v", err)
	}
	if !snapDetached.IsDetached {
		t.Fatalf("expected IsDetached=true")
	}

	subDir := filepath.Join(dir, "nested")
	_ = os.MkdirAll(subDir, 0o755)
	root, err := ValidateRepoRoot(subDir)
	if err != nil {
		t.Fatalf("ValidateRepoRoot failed: %v", err)
	}
	realDir, _ := filepath.EvalSymlinks(dir)
	realRoot, _ := filepath.EvalSymlinks(root)
	if realRoot != realDir {
		t.Fatalf("expected root %q, got %q", realDir, realRoot)
	}

	parent := filepath.Dir(dir)
	scanned, err := ScanWorkspaceRepos(parent)
	if err != nil || len(scanned) == 0 {
		t.Fatalf("expected scanned repo, got %+v (err=%v)", scanned, err)
	}
}

func TestGetCommitFilesAndDiff_MergeCommitAndConflictFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "merge-diff-repo")
	initTestRepo(t, dir)

	f := filepath.Join(dir, "shared.txt")
	_ = os.WriteFile(f, []byte("line1\n"), 0o644)
	runTestGit(t, dir, "add", "shared.txt")
	runTestGit(t, dir, "commit", "-m", "base")

	runTestGit(t, dir, "checkout", "-b", "feat/m")
	_ = os.WriteFile(filepath.Join(dir, "feat.txt"), []byte("feat content\n"), 0o644)
	runTestGit(t, dir, "add", "feat.txt")
	runTestGit(t, dir, "commit", "-m", "add feat.txt")

	runTestGit(t, dir, "checkout", "main")
	_ = os.WriteFile(filepath.Join(dir, "main.txt"), []byte("main content\n"), 0o644)
	runTestGit(t, dir, "add", "main.txt")
	runTestGit(t, dir, "commit", "-m", "add main.txt")

	// True 2-parent merge commit (--no-ff)
	runTestGit(t, dir, "merge", "--no-ff", "feat/m", "-m", "merge feat/m")
	mergeHash := runTestGit(t, dir, "rev-parse", "HEAD")

	files, err := GetCommitFiles(context.Background(), dir, mergeHash)
	if err != nil {
		t.Fatalf("GetCommitFiles on merge failed: %v", err)
	}
	if len(files) == 0 || files[0].Path != "feat.txt" {
		t.Fatalf("expected feat.txt in merge commit files, got %+v", files)
	}
	diffRes, err := GetDiff(context.Background(), dir, "feat.txt", "commit", mergeHash)
	if err != nil || len(diffRes.Hunks) == 0 {
		t.Fatalf("expected non-empty diff on merge commit file, got %+v (err=%v)", diffRes, err)
	}

	// Conflict file unstaged diff should show conflict markers instead of empty hunks
	runTestGit(t, dir, "checkout", "-b", "conflict-src")
	_ = os.WriteFile(f, []byte("from conflict-src\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "src edit")

	runTestGit(t, dir, "checkout", "main")
	_ = os.WriteFile(f, []byte("from main\n"), 0o644)
	runTestGit(t, dir, "commit", "-am", "main edit")

	cmd := exec.Command("git", "merge", "conflict-src")
	cmd.Dir = dir
	_ = cmd.Run()

	cDiff, err := GetDiff(context.Background(), dir, "shared.txt", "unstaged", "")
	if err != nil || len(cDiff.Hunks) == 0 {
		t.Fatalf("expected non-empty diff for conflicted file, got %+v (err=%v)", cDiff, err)
	}
}

func TestGetDiff_UntrackedSymlinkAndTraversalGuard(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "sym-repo")
	initTestRepo(t, dir)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	runTestGit(t, dir, "add", "a.txt")
	runTestGit(t, dir, "commit", "-m", "init")

	outsideSecret := filepath.Join(parent, "secret.txt")
	_ = os.WriteFile(outsideSecret, []byte("TOP_SECRET_DATA\n"), 0o644)
	_ = os.Symlink(outsideSecret, filepath.Join(dir, "leak-link"))

	res, err := GetDiff(context.Background(), dir, "leak-link", "unstaged", "")
	if err != nil {
		t.Fatalf("unexpected err for untracked symlink diff: %v", err)
	}
	for _, h := range res.Hunks {
		for _, l := range h.Lines {
			if strings.Contains(l.Content, "TOP_SECRET_DATA") {
				t.Fatalf("untracked symlink diff leaked outside file content!")
			}
		}
	}

	if _, err := GetDiff(context.Background(), dir, "../secret.txt", "unstaged", ""); err == nil {
		t.Fatalf("expected traversal error for ../secret.txt")
	}
}

func TestGetDiffWithContext_FullFile(t *testing.T) {
	dir := t.TempDir()
	initTestRepo(t, dir)

	var origLines []string
	for i := 1; i <= 30; i++ {
		origLines = append(origLines, fmt.Sprintf("line-%02d", i))
	}
	_ = os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(strings.Join(origLines, "\n")+"\n"), 0o644)
	runTestGit(t, dir, "add", "sample.txt")
	runTestGit(t, dir, "commit", "-m", "init")

	modLines := append([]string{}, origLines...)
	modLines[4] = "line-05-changed"
	_ = os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(strings.Join(modLines, "\n")+"\n"), 0o644)

	compact, err := GetDiffWithContext(context.Background(), dir, "sample.txt", "unstaged", "", 3)
	if err != nil {
		t.Fatalf("compact diff error: %v", err)
	}
	if len(compact.Hunks) != 1 || len(compact.Hunks[0].Lines) >= 20 {
		t.Fatalf("expected compact diff to omit distant lines, got %d hunks / %d lines", len(compact.Hunks), len(compact.Hunks[0].Lines))
	}

	full, err := GetDiffWithContext(context.Background(), dir, "sample.txt", "unstaged", "", 999999)
	if err != nil {
		t.Fatalf("full diff error: %v", err)
	}
	if len(full.Hunks) != 1 {
		t.Fatalf("expected 1 hunk for full diff, got %d", len(full.Hunks))
	}
	hasFirst, hasLast := false, false
	for _, l := range full.Hunks[0].Lines {
		if l.Content == "line-01" {
			hasFirst = true
		}
		if l.Content == "line-30" {
			hasLast = true
		}
	}
	if !hasFirst || !hasLast {
		t.Fatalf("expected full diff to include both line-01 and line-30, got first=%v last=%v", hasFirst, hasLast)
	}
}
