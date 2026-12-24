package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGitAsAuthor(t *testing.T, dir, name, email string, args ...string) {
	t.Helper()
	full := append([]string{"-c", "user.name=" + name, "-c", "user.email=" + email}, args...)
	runTestGit(t, dir, full...)
}

func TestGetFileBlame_MultiCommitsAndUnsavedBuffer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blame repo")
	initTestRepo(t, dir)

	target := filepath.Join(dir, "app.txt")
	if err := os.WriteFile(target, []byte("line 1\nline 2\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitAsAuthor(t, dir, "Alice", "alice@example.com", "add", "app.txt")
	runTestGitAsAuthor(t, dir, "Alice", "alice@example.com", "commit", "-m", "feat: initial lines")

	if err := os.WriteFile(target, []byte("line 1\nline 2 edited\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGitAsAuthor(t, dir, "Bob", "bob@example.com", "add", "app.txt")
	runTestGitAsAuthor(t, dir, "Bob", "bob@example.com", "commit", "-m", "fix: update line 2")

	// 1. Committed file blame (line 1 and line 3 share Alice's commit — porcelain omits repeated metadata!)
	lines, err := GetFileBlame(context.Background(), dir, "app.txt", "", false)
	if err != nil {
		t.Fatalf("GetFileBlame failed: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("expected 3 blame lines, got %d", len(lines))
	}
	if lines[0].Author != "Alice" || lines[0].Summary != "feat: initial lines" || lines[0].IsUncommitted {
		t.Fatalf("unexpected line 1 blame: %+v", lines[0])
	}
	if lines[1].Author != "Bob" || lines[1].Summary != "fix: update line 2" || lines[1].IsUncommitted {
		t.Fatalf("unexpected line 2 blame: %+v", lines[1])
	}
	if lines[2].Author != "Alice" || lines[2].Summary != "feat: initial lines" || lines[2].Timestamp == 0 {
		t.Fatalf("expected repeated commit metadata on line 3, got %+v", lines[2])
	}

	// 2. Unsaved buffer via --contents - marks newly edited line as uncommitted
	unsaved := "line 1\nline 2 edited\nline 3\nunsaved new line\n"
	dirtyLines, err := GetFileBlame(context.Background(), dir, "app.txt", unsaved, true)
	if err != nil {
		t.Fatalf("GetFileBlame with unsaved buffer failed: %v", err)
	}
	if len(dirtyLines) != 4 {
		t.Fatalf("expected 4 blame lines for unsaved buffer, got %d", len(dirtyLines))
	}
	if !dirtyLines[3].IsUncommitted {
		t.Fatalf("expected line 4 to be uncommitted, got %+v", dirtyLines[3])
	}
	if dirtyLines[0].Author != "Alice" || dirtyLines[1].Author != "Bob" {
		t.Fatalf("expected existing lines to preserve commit authors, got %+v %+v", dirtyLines[0], dirtyLines[1])
	}

	// 3. Untracked file returns friendly Chinese error
	if err := os.WriteFile(filepath.Join(dir, "brand-new.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GetFileBlame(context.Background(), dir, "brand-new.txt", "", false); err == nil {
		t.Fatalf("expected error for untracked file")
	} else if !strings.Contains(err.Error(), "尚未纳入 Git") {
		t.Fatalf("expected friendly Chinese error, got: %v", err)
	}
}

func TestGetFileHistory_RenameFollowAndPagination(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history repo")
	initTestRepo(t, dir)

	oldFile := filepath.Join(dir, "old-name.txt")
	if err := os.WriteFile(oldFile, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "old-name.txt")
	runTestGit(t, dir, "commit", "-m", "commit 1: add old-name")

	if err := os.WriteFile(oldFile, []byte("v1\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "old-name.txt")
	runTestGit(t, dir, "commit", "-m", "commit 2: edit old-name")

	runTestGit(t, dir, "mv", "old-name.txt", "new-name.txt")
	runTestGit(t, dir, "commit", "-m", "commit 3: rename to new-name")

	newFile := filepath.Join(dir, "new-name.txt")
	if err := os.WriteFile(newFile, []byte("v1\nv2\nv3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "new-name.txt")
	runTestGit(t, dir, "commit", "-m", "commit 4: edit new-name")

	// Page 1: limit 2, skip 0
	page1, err := GetFileHistory(context.Background(), dir, "new-name.txt", 2, 0)
	if err != nil {
		t.Fatalf("GetFileHistory page 1 failed: %v", err)
	}
	if page1.Mode != "file" || !page1.HasMore || len(page1.Entries) != 2 {
		t.Fatalf("unexpected page1 result: mode=%s hasMore=%v len=%d", page1.Mode, page1.HasMore, len(page1.Entries))
	}
	if page1.Entries[0].Subject != "commit 4: edit new-name" || page1.Entries[0].FilePath != "new-name.txt" {
		t.Fatalf("unexpected entry 0: %+v", page1.Entries[0])
	}
	if page1.Entries[1].Subject != "commit 3: rename to new-name" || page1.Entries[1].Status != "R" || page1.Entries[1].OldPath != "old-name.txt" {
		t.Fatalf("expected rename metadata on entry 1, got %+v", page1.Entries[1])
	}

	// Page 2: limit 2, skip 2 -> follows through rename to old-name.txt
	page2, err := GetFileHistory(context.Background(), dir, "new-name.txt", 2, 2)
	if err != nil {
		t.Fatalf("GetFileHistory page 2 failed: %v", err)
	}
	if page2.HasMore || len(page2.Entries) != 2 {
		t.Fatalf("unexpected page2 result: hasMore=%v len=%d", page2.HasMore, len(page2.Entries))
	}
	if page2.Entries[0].FilePath != "old-name.txt" || page2.Entries[1].FilePath != "old-name.txt" {
		t.Fatalf("expected historical paths to track old-name.txt, got %+v %+v", page2.Entries[0], page2.Entries[1])
	}
}

func TestGetLineRangeHistory_SelectionEvolutionAndOutOfBounds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "range repo")
	initTestRepo(t, dir)

	f := filepath.Join(dir, "code.ts")
	if err := os.WriteFile(f, []byte("const a = 1\nconst b = 2\nconst c = 3\nconst d = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "code.ts")
	runTestGit(t, dir, "commit", "-m", "c1: init")

	// Commit 2 touches only line 1 (outside lines 3..4)
	if err := os.WriteFile(f, []byte("const a = 10\nconst b = 2\nconst c = 3\nconst d = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "code.ts")
	runTestGit(t, dir, "commit", "-m", "c2: touch line 1 only")

	// Commit 3 touches line 3 (inside lines 3..4)
	if err := os.WriteFile(f, []byte("const a = 10\nconst b = 2\nconst c = 30\nconst d = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "code.ts")
	runTestGit(t, dir, "commit", "-m", "c3: touch line 3")

	res, err := GetLineRangeHistory(context.Background(), dir, "code.ts", 3, 4, 20, 0)
	if err != nil {
		t.Fatalf("GetLineRangeHistory failed: %v", err)
	}
	if res.Mode != "range" || res.StartLine != 3 || res.EndLine != 4 {
		t.Fatalf("unexpected header: %+v", res)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("expected 2 commits touching lines 3..4 (c3 and c1, skipping c2), got %d: %+v", len(res.Entries), res.Entries)
	}
	if res.Entries[0].Subject != "c3: touch line 3" || res.Entries[1].Subject != "c1: init" {
		t.Fatalf("unexpected commit subjects: %q, %q", res.Entries[0].Subject, res.Entries[1].Subject)
	}
	if len(res.Entries[0].Diff.Hunks) == 0 {
		t.Fatalf("expected parsed diff hunks for selection history entry 0")
	}

	// Out-of-bounds selection returns friendly Chinese error
	if _, err := GetLineRangeHistory(context.Background(), dir, "code.ts", 10, 15, 20, 0); err == nil {
		t.Fatalf("expected error for out-of-bounds line range")
	} else if !strings.Contains(err.Error(), "超出已提交版本") {
		t.Fatalf("expected friendly Chinese out-of-bounds error, got: %v", err)
	}
}
