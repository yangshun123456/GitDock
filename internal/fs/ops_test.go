package fs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileTreeCrudAndImportOps(t *testing.T) {
	repo := t.TempDir()

	// 1. CreateDirectory & CreateFile
	dirRel, err := CreateDirectory(repo, "", "docs")
	if err != nil || dirRel != "docs" {
		t.Fatalf("CreateDirectory failed: %q %v", dirRel, err)
	}
	fileRel, err := CreateFile(repo, "docs", "guide.md")
	if err != nil || fileRel != "docs/guide.md" {
		t.Fatalf("CreateFile failed: %q %v", fileRel, err)
	}
	if err := WriteTextFile(repo, fileRel, "# Hello"); err != nil {
		t.Fatalf("WriteTextFile failed: %v", err)
	}

	// Duplicate CreateFile should fail
	if _, err := CreateFile(repo, "docs", "guide.md"); err == nil {
		t.Fatalf("expected duplicate CreateFile error")
	}

	// 2. CopyEntry into same dir auto-deduplicates name
	copiedRel, err := CopyEntry(repo, "docs/guide.md", "docs")
	if err != nil || copiedRel != "docs/guide-copy.md" {
		t.Fatalf("CopyEntry failed: %q %v", copiedRel, err)
	}

	// 3. RenameEntry
	renamedRel, err := RenameEntry(repo, copiedRel, "manual.md")
	if err != nil || renamedRel != "docs/manual.md" {
		t.Fatalf("RenameEntry failed: %q %v", renamedRel, err)
	}

	// 4. MoveEntry into new subdir
	subRel, err := CreateDirectory(repo, "", "archive")
	if err != nil || subRel != "archive" {
		t.Fatalf("CreateDirectory archive failed: %v", err)
	}
	movedRel, err := MoveEntry(repo, "docs/manual.md", "archive")
	if err != nil || movedRel != "archive/manual.md" {
		t.Fatalf("MoveEntry failed: %q %v", movedRel, err)
	}

	// 5. ImportExternalPaths & ReadExternalFile
	extDir := t.TempDir()
	extFile := filepath.Join(extDir, "external.txt")
	if err := os.WriteFile(extFile, []byte("outside content"), 0o644); err != nil {
		t.Fatalf("write external file: %v", err)
	}
	extRead, err := ReadExternalFile(extFile)
	if err != nil || extRead.Content != "outside content" {
		t.Fatalf("ReadExternalFile failed: %+v %v", extRead, err)
	}
	imported, err := ImportExternalPaths(repo, "docs", []string{extFile})
	if err != nil || len(imported) != 1 || imported[0] != "docs/external.txt" {
		t.Fatalf("ImportExternalPaths failed: %v %v", imported, err)
	}

	// 6. DeleteEntry & root/.git protection
	if err := DeleteEntry(repo, "docs/external.txt"); err != nil {
		t.Fatalf("DeleteEntry failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "docs", "external.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("expected docs/external.txt to be removed")
	}
	if err := DeleteEntry(repo, ""); err == nil {
		t.Fatalf("expected root deletion to be blocked")
	}
	if err := DeleteEntry(repo, ".git"); err == nil {
		t.Fatalf("expected .git deletion to be blocked")
	}
}

func TestParseClipboardPathLines(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "doc spec.md")
	fileB := filepath.Join(dir, "说明.txt")
	if err := os.WriteFile(fileA, []byte("a"), 0o644); err != nil {
		t.Fatalf("write fileA: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("b"), 0o644); err != nil {
		t.Fatalf("write fileB: %v", err)
	}

	// Single existing absolute path (with quotes)
	got := parseClipboardPathLines(`"` + fileA + `"`)
	if len(got) != 1 || got[0] != fileA {
		t.Fatalf("quoted path parse failed: got %v, want [%s]", got, fileA)
	}

	// Multiple lines including file:// URI with percent encoding & duplicate
	rawMulti := "file://" + filepath.ToSlash(dir) + "/doc%20spec.md\n" + fileB + "\n" + fileA + "\n"
	gotMulti := parseClipboardPathLines(rawMulti)
	if len(gotMulti) != 2 || gotMulti[0] != fileA || gotMulti[1] != fileB {
		t.Fatalf("multi-line parse failed: got %v, want [%s %s]", gotMulti, fileA, fileB)
	}

	// Normal prose or code text must NOT match
	if res := parseClipboardPathLines("hello world\nconst x = 1"); len(res) != 0 {
		t.Fatalf("expected normal text to yield empty slice, got %v", res)
	}

	// Non-existent absolute path must NOT match
	if res := parseClipboardPathLines(filepath.Join(dir, "missing.md")); len(res) != 0 {
		t.Fatalf("expected missing path to yield empty slice, got %v", res)
	}

	// Mixed valid path + invalid line must NOT match
	if res := parseClipboardPathLines(fileA + "\nnot a path"); len(res) != 0 {
		t.Fatalf("expected mixed lines to yield empty slice, got %v", res)
	}
}
