package main

import (
	"os"
	"path/filepath"
	"testing"

	"gitdock/internal/ipc"
)

func TestPendingOpenFilesQueueAndDedup(t *testing.T) {
	app := &App{}
	req1 := ipc.OpenFileRequest{FilePath: "/tmp/a.md", Line: 1, Col: 1}
	req2 := ipc.OpenFileRequest{FilePath: "/tmp/b.md", Line: 3, Col: 2}

	app.handleExternalOpenFile(req1)
	app.handleExternalOpenFile(req1) // duplicate ignored
	app.handleExternalOpenFile(req2)

	got := app.ConsumePendingOpenFiles()
	if len(got) != 2 {
		t.Fatalf("expected 2 queued requests, got %d: %+v", len(got), got)
	}
	if got[0] != req1 || got[1] != req2 {
		t.Fatalf("unexpected queue order: %+v", got)
	}
	if next := app.ConsumePendingOpenFiles(); len(next) != 0 {
		t.Fatalf("expected empty queue after consume, got %+v", next)
	}
	if !app.frontendReady {
		t.Fatalf("expected frontendReady to be true after consume")
	}

	// Single-item ConsumePendingOpenFile compatibility check
	app.SetInitialOpenFile(req1)
	app.SetInitialOpenFile(req2)
	first := app.ConsumePendingOpenFile()
	second := app.ConsumePendingOpenFile()
	third := app.ConsumePendingOpenFile()
	if first == nil || *first != req1 || second == nil || *second != req2 || third != nil {
		t.Fatalf("unexpected sequential consume results: %+v %+v %+v", first, second, third)
	}
}

func TestIsDirectory(t *testing.T) {
	app := &App{}
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.md")
	if err := os.WriteFile(file, []byte("# hi\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if !app.IsDirectory(dir) {
		t.Fatalf("expected IsDirectory(%q) to be true", dir)
	}
	if app.IsDirectory(file) {
		t.Fatalf("expected IsDirectory(%q) to be false", file)
	}
	if app.IsDirectory(filepath.Join(dir, "missing")) {
		t.Fatalf("expected IsDirectory on missing path to be false")
	}
	if app.IsDirectory("   ") {
		t.Fatalf("expected IsDirectory on blank string to be false")
	}
}
