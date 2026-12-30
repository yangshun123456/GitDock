package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStore_LoadDefaultAndRoundTrip(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "GitDock", "state.json")
	s := NewStore(tmp)

	got, err := s.Load()
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got.Theme != "dark" || len(got.OpenRepos) != 0 || got.UIFontSize != DefaultUIFontSize || got.CodeFontSize != DefaultCodeFontSize || got.LeftSidebarWidth != DefaultLeftSidebarWidth || got.RightPanelWidth != DefaultRightPanelWidth {
		t.Fatalf("expected default dark theme, empty repos, and default layout/font sizes, got %+v", got)
	}

	want := AppState{
		OpenRepos:        []string{"/tmp/repo a", "/tmp/中文仓库"},
		ActiveRepo:       "/tmp/repo a",
		Theme:            "light",
		DefaultScanDir:   "/tmp",
		UIFontSize:       16,
		CodeFontSize:     11,
		LeftSidebarWidth:    300,
		RightPanelWidth:     420,
		DefaultPullStrategy: "rebase",
		NeverCommitFiles: map[string][]string{
			"/tmp/repo a": {".idea/workspace.xml", "config.local.ts"},
		},
		ActiveWorktreeByMainRepo: map[string]string{},
		AI: AIConfig{
			Protocol:       "anthropic",
			Provider:       "anthropic",
			BaseURL:        "https://api.anthropic.com",
			APIKey:         "sk-ant-test-123",
			Model:          "claude-3-7-sonnet-latest",
			CommitStyle:    "conventional-zh",
			DetailedCommit: true,
		},
	}
	if err := s.Save(want); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	got2, err := s.Load()
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if !reflect.DeepEqual(got2, want) {
		t.Fatalf("mismatch: got %+v, want %+v", got2, want)
	}

	// Unchecking DetailedCommit persists as false
	want.AI.DetailedCommit = false
	if err := s.Save(want); err != nil {
		t.Fatalf("save unchecked failed: %v", err)
	}
	got3, err := s.Load()
	if err != nil {
		t.Fatalf("reload unchecked failed: %v", err)
	}
	if got3.AI.DetailedCommit {
		t.Fatalf("expected DetailedCommit=false after unchecking, got true")
	}
}

func TestStore_CorruptJSONFallsBackToDefaults(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "GitDock", "state.json")
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("{broken json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(tmp)
	got, err := s.Load()
	if err == nil {
		t.Fatalf("expected error on corrupt json")
	}
	if got.Theme != "dark" || len(got.OpenRepos) != 0 {
		t.Fatalf("expected fallback defaults, got %+v", got)
	}
}

func TestStore_WorktreeStateDefaultsAndRoundTrip(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "GitDock", "state.json")
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		t.Fatal(err)
	}
	// Legacy JSON without activeWorktreeByMainRepo and worktreePrefs
	legacyJSON := `{"openRepos":["/tmp/main"],"activeRepo":"/tmp/main","theme":"dark"}`
	if err := os.WriteFile(tmp, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	s := NewStore(tmp)
	gotLegacy, err := s.Load()
	if err != nil {
		t.Fatalf("load legacy json failed: %v", err)
	}
	if gotLegacy.ActiveWorktreeByMainRepo == nil || len(gotLegacy.ActiveWorktreeByMainRepo) != 0 {
		t.Fatalf("expected non-nil empty ActiveWorktreeByMainRepo, got %#v", gotLegacy.ActiveWorktreeByMainRepo)
	}
	if gotLegacy.WorktreePrefs != (WorktreePrefs{CopyEnvFiles: false, InheritNeverCommit: false}) {
		t.Fatalf("expected default WorktreePrefs{false, false}, got %+v", gotLegacy.WorktreePrefs)
	}

	wantMap := map[string]string{
		"/tmp/main": "/tmp/main.worktrees/feat-a",
	}
	wantPrefs := WorktreePrefs{
		CopyEnvFiles:       true,
		InheritNeverCommit: true,
	}
	gotLegacy.ActiveWorktreeByMainRepo = wantMap
	gotLegacy.WorktreePrefs = wantPrefs

	if err := s.Save(gotLegacy); err != nil {
		t.Fatalf("save worktree state failed: %v", err)
	}

	reloaded, err := s.Load()
	if err != nil {
		t.Fatalf("reload worktree state failed: %v", err)
	}
	if !reflect.DeepEqual(reloaded.ActiveWorktreeByMainRepo, wantMap) {
		t.Fatalf("ActiveWorktreeByMainRepo mismatch: got %#v, want %#v", reloaded.ActiveWorktreeByMainRepo, wantMap)
	}
	if reloaded.WorktreePrefs != wantPrefs {
		t.Fatalf("WorktreePrefs mismatch: got %+v, want %+v", reloaded.WorktreePrefs, wantPrefs)
	}
}
