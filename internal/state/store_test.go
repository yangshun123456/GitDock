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
		AI: AIConfig{
			Protocol:    "anthropic",
			Provider:    "anthropic",
			BaseURL:     "https://api.anthropic.com",
			APIKey:      "sk-ant-test-123",
			Model:       "claude-3-7-sonnet-latest",
			CommitStyle: "conventional-zh",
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
