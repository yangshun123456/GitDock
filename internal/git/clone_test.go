package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuggestRepoDirNameAndParseCloneProgress(t *testing.T) {
	cases := map[string]string{
		"https://github.com/org/gitdock.git":          "gitdock",
		"https://github.com/org/gitdock/":             "gitdock",
		"git@github.com:org/my-project.git":           "my-project",
		"ssh://git@gitlab.example.com:2222/a/b/c.git": "c",
	}
	for url, want := range cases {
		if got := SuggestRepoDirName(url); got != want {
			t.Fatalf("SuggestRepoDirName(%q) = %q, want %q", url, got, want)
		}
	}

	ev, ok := ParseCloneProgressLine("https://example.com/a.git", "Receiving objects:  64% (128/200), 8.50 MiB | 4.20 MiB/s")
	if !ok || ev.Stage != "正在下载仓库数据" || ev.Percent != 64 || !strings.Contains(ev.Detail, "8.50 MiB") {
		t.Fatalf("unexpected parsed clone progress: ok=%v ev=%+v", ok, ev)
	}
}

func TestCloneRepositoryWithProgress(t *testing.T) {
	bareDir, _ := setupRemotePair(t)
	parentDir := t.TempDir()

	// Reject flag injection in URL
	bad := CloneRepositoryWithProgress(context.Background(), "--upload-pack=evil", parentDir, "x", "", nil)
	if bad.Success {
		t.Fatalf("expected flag-like URL to be rejected")
	}

	var events []CloneProgressEvent
	res := CloneRepositoryWithProgress(context.Background(), bareDir, parentDir, "cloned-app", "", func(ev CloneProgressEvent) {
		events = append(events, ev)
	})
	if !res.Success {
		t.Fatalf("CloneRepositoryWithProgress failed: %+v", res)
	}
	if filepath.Base(res.RepoPath) != "cloned-app" {
		t.Fatalf("unexpected cloned RepoPath: %q", res.RepoPath)
	}
	if _, err := os.Stat(filepath.Join(res.RepoPath, ".git")); err != nil {
		t.Fatalf("expected .git directory in cloned repo: %v", err)
	}
	if len(events) < 2 || events[len(events)-1].Percent != 100 {
		t.Fatalf("expected progress events ending at 100%%, got %+v", events)
	}

	// Second clone into same non-empty folder must be blocked cleanly
	dup := CloneRepositoryWithProgress(context.Background(), bareDir, parentDir, "cloned-app", "", nil)
	if dup.Success || !strings.Contains(dup.Message, "已存在") {
		t.Fatalf("expected non-empty target directory error, got %+v", dup)
	}
}
