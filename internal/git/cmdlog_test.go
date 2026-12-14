package git

import (
	"context"
	"strings"
	"testing"
)

func TestClassifyAndFormatGitCommand(t *testing.T) {
	actionCases := [][]string{
		{"pull", "--rebase"},
		{"push", "-u", "origin", "main"},
		{"fetch", "--all", "--prune"},
		{"commit", "-m", "feat: add log"},
		{"add", "--", "a.ts"},
		{"checkout", "dev"},
		{"merge", "--no-ff", "feat/x"},
		{"rebase", "main"},
		{"reset", "--soft", "HEAD~1"},
		{"stash", "push", "-m", "wip"},
		{"stash", "pop", "stash@{0}"},
		{"tag", "-d", "v1.0"},
		{"branch", "-D", "old"},
		{"clone", "https://github.com/a/b.git", "/tmp/b"},
	}
	for _, args := range actionCases {
		if got := ClassifyGitCommand(args); got != "action" {
			t.Fatalf("expected action for %v, got %q", args, got)
		}
	}

	queryCases := [][]string{
		{"status", "--porcelain=v2"},
		{"log", "-n", "10"},
		{"rev-parse", "--show-toplevel"},
		{"for-each-ref", "refs/heads"},
		{"diff", "--cached"},
		{"stash", "list"},
		{"tag", "--sort=-creatordate"},
		{"remote"},
		{"--version"},
	}
	for _, args := range queryCases {
		if got := ClassifyGitCommand(args); got != "query" {
			t.Fatalf("expected query for %v, got %q", args, got)
		}
	}

	formatted := FormatGitCommand([]string{"clone", "https://alice:ghp_secret123@github.com/org/repo.git", "/tmp/my repo"})
	if strings.Contains(formatted, "ghp_secret123") {
		t.Fatalf("expected credentials to be masked, got %q", formatted)
	}
	if !strings.Contains(formatted, "https://***@github.com/org/repo.git") {
		t.Fatalf("expected masked URL in %q", formatted)
	}
	if !strings.Contains(formatted, `"/tmp/my repo"`) {
		t.Fatalf("expected quoted path with spaces in %q", formatted)
	}
}

func TestRunGitRecordsCommandLogAndListener(t *testing.T) {
	ClearCommandLogs("")
	var captured []CommandLogEntry
	SetCommandLogListener(func(entry CommandLogEntry) {
		captured = append(captured, entry)
	})
	defer SetCommandLogListener(nil)

	_, _, exitCode, err := RunGit(context.Background(), "", "--version")
	if err != nil || exitCode != 0 {
		t.Fatalf("expected git --version to succeed, exit=%d err=%v", exitCode, err)
	}

	if len(captured) == 0 {
		t.Fatalf("expected listener to receive command log entry")
	}
	last := captured[len(captured)-1]
	if last.Command != "git --version" || !last.Success || last.Category != "query" {
		t.Fatalf("unexpected captured log entry: %+v", last)
	}
	if !strings.Contains(strings.ToLower(last.Stdout), "git version") {
		t.Fatalf("expected stdout to contain git version, got %q", last.Stdout)
	}

	allLogs := GetCommandLogs("")
	if len(allLogs) == 0 {
		t.Fatalf("expected GetCommandLogs to return recorded entries")
	}

	ClearCommandLogs("")
	if len(GetCommandLogs("")) != 0 {
		t.Fatalf("expected ClearCommandLogs to empty buffer")
	}
}
