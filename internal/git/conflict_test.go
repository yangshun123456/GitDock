package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupTextConflictRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "conflict-detail")
	initTestRepo(t, dir)

	docPath := filepath.Join(dir, "doc.txt")
	_ = os.WriteFile(docPath, []byte("line1\nshared\nline3\n"), 0o644)
	runTestGit(t, dir, "add", "doc.txt")
	runTestGit(t, dir, "commit", "-m", "base")

	runTestGit(t, dir, "checkout", "-b", "feat/incoming")
	_ = os.WriteFile(docPath, []byte("line1\nfrom-theirs\nline3\n"), 0o644)
	runTestGit(t, dir, "add", "doc.txt")
	runTestGit(t, dir, "commit", "-m", "theirs change")

	runTestGit(t, dir, "checkout", "main")
	_ = os.WriteFile(docPath, []byte("line1\nfrom-ours\nline3\n"), 0o644)
	runTestGit(t, dir, "add", "doc.txt")
	runTestGit(t, dir, "commit", "-m", "ours change")

	res := MergeBranch(context.Background(), dir, "feat/incoming")
	if res.Success || res.Code != "conflict" {
		t.Fatalf("expected merge conflict, got %+v", res)
	}
	return dir
}

func TestGetConflictDetail_AndSaveResolvedConflict(t *testing.T) {
	ctx := context.Background()
	dir := setupTextConflictRepo(t)

	detail, err := GetConflictDetail(ctx, dir, "doc.txt")
	if err != nil {
		t.Fatalf("GetConflictDetail error: %v", err)
	}
	if detail.Kind != "content" {
		t.Fatalf("expected kind=content, got %q", detail.Kind)
	}
	if !detail.OursExists || !detail.TheirsExists {
		t.Fatalf("expected both ours and theirs to exist, got %+v", detail)
	}
	if !strings.Contains(detail.BaseContent, "shared") {
		t.Fatalf("expected base content to contain shared, got %q", detail.BaseContent)
	}
	if !strings.Contains(detail.OursContent, "from-ours") {
		t.Fatalf("expected ours content to contain from-ours, got %q", detail.OursContent)
	}
	if !strings.Contains(detail.TheirsContent, "from-theirs") {
		t.Fatalf("expected theirs content to contain from-theirs, got %q", detail.TheirsContent)
	}
	if !strings.Contains(detail.WorkContent, "<<<<<<<") || !strings.Contains(detail.WorkContent, ">>>>>>>") {
		t.Fatalf("expected conflict markers in work content, got %q", detail.WorkContent)
	}

	resolvedText := "line1\nfrom-ours\nfrom-theirs\nline3\n"
	saveRes := SaveResolvedConflict(ctx, dir, "doc.txt", resolvedText)
	if !saveRes.Success {
		t.Fatalf("SaveResolvedConflict failed: %+v", saveRes)
	}

	diskBytes, err := os.ReadFile(filepath.Join(dir, "doc.txt"))
	if err != nil {
		t.Fatalf("read disk file failed: %v", err)
	}
	if string(diskBytes) != resolvedText {
		t.Fatalf("unexpected disk content: %q", string(diskBytes))
	}

	snap, err := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRepoSnapshot error: %v", err)
	}
	if len(snap.State.ConflictFiles) != 0 {
		t.Fatalf("expected 0 remaining conflicts, got %+v", snap.State.ConflictFiles)
	}

	contRes := ContinueOperation(ctx, dir, "merge resolved")
	if !contRes.Success {
		t.Fatalf("ContinueOperation failed: %+v", contRes)
	}
}

func TestResolveConflictWithSide_OursTheirsAndDeleteModify(t *testing.T) {
	ctx := context.Background()

	t.Run("choose_theirs_on_content_conflict", func(t *testing.T) {
		dir := setupTextConflictRepo(t)
		res := ResolveConflictWithSide(ctx, dir, "doc.txt", "theirs")
		if !res.Success {
			t.Fatalf("ResolveConflictWithSide theirs failed: %+v", res)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "doc.txt"))
		if !strings.Contains(string(got), "from-theirs") || strings.Contains(string(got), "<<<<<<<") {
			t.Fatalf("expected clean theirs content, got %q", string(got))
		}
		snap, err := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
		if err != nil {
			t.Fatalf("snapshot err: %v", err)
		}
		if len(snap.State.ConflictFiles) != 0 {
			t.Fatalf("expected 0 remaining conflicts, got %v", snap.State.ConflictFiles)
		}
	})

	t.Run("delete_modify_conflict_choose_deleted_side", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "del-mod")
		initTestRepo(t, dir)
		p := filepath.Join(dir, "gone.txt")
		_ = os.WriteFile(p, []byte("v1\n"), 0o644)
		runTestGit(t, dir, "add", "gone.txt")
		runTestGit(t, dir, "commit", "-m", "base")

		runTestGit(t, dir, "checkout", "-b", "feat/delete-file")
		runTestGit(t, dir, "rm", "gone.txt")
		runTestGit(t, dir, "commit", "-m", "delete gone.txt")

		runTestGit(t, dir, "checkout", "main")
		_ = os.WriteFile(p, []byte("v2 modified on main\n"), 0o644)
		runTestGit(t, dir, "add", "gone.txt")
		runTestGit(t, dir, "commit", "-m", "modify gone.txt")

		mRes := MergeBranch(ctx, dir, "feat/delete-file")
		if mRes.Success || mRes.Code != "conflict" {
			t.Fatalf("expected delete/modify conflict, got %+v", mRes)
		}

		detail, err := GetConflictDetail(ctx, dir, "gone.txt")
		if err != nil {
			t.Fatalf("GetConflictDetail err: %v", err)
		}
		if detail.Kind != "delete_modify" || !detail.OursExists || detail.TheirsExists {
			t.Fatalf("expected delete_modify (ours=true, theirs=false), got %+v", detail)
		}

		// Choosing theirs (which deleted the file) should remove file and mark conflict resolved
		res := ResolveConflictWithSide(ctx, dir, "gone.txt", "theirs")
		if !res.Success {
			t.Fatalf("ResolveConflictWithSide theirs(delete) failed: %+v", res)
		}
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("expected gone.txt to be removed, statErr=%v", statErr)
		}
		snap, err := GetRepoSnapshot(ctx, dir, GraphFilter{Limit: 10})
		if err != nil {
			t.Fatalf("snapshot err: %v", err)
		}
		if len(snap.State.ConflictFiles) != 0 {
			t.Fatalf("expected 0 remaining conflicts, got %v", snap.State.ConflictFiles)
		}
	})
}

func TestConflictPathTraversalGuard(t *testing.T) {
	ctx := context.Background()
	dir := setupTextConflictRepo(t)

	if _, err := GetConflictDetail(ctx, dir, "../outside.txt"); err == nil {
		t.Fatalf("expected traversal error from GetConflictDetail")
	}
	if res := SaveResolvedConflict(ctx, dir, "../outside.txt", "bad"); res.Success {
		t.Fatalf("expected traversal failure from SaveResolvedConflict")
	}
	if res := ResolveConflictWithSide(ctx, dir, "../outside.txt", "ours"); res.Success {
		t.Fatalf("expected traversal failure from ResolveConflictWithSide")
	}
}
