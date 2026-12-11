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
