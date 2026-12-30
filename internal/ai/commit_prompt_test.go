package ai

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"gitdock/internal/state"
)

func TestTruncateUTF8(t *testing.T) {
	s := "你好世界abc"
	got := truncateUTF8(s, 5)
	if !utf8.ValidString(got) {
		t.Fatalf("expected valid UTF-8, got %q", got)
	}
	if got != "你" {
		t.Fatalf("expected %q, got %q", "你", got)
	}
	if truncateUTF8(s, 100) != s {
		t.Fatalf("expected unchanged string when within budget")
	}
}

func TestBuildCommitMessagePrompts_DetailedFlag(t *testing.T) {
	// Detailed Chinese overrides concise-zh and expands guidelines
	zhSys, _ := buildCommitMessagePrompts(state.AIConfig{CommitStyle: "concise-zh", DetailedCommit: true}, "diff")
	if !strings.Contains(zhSys, "详细展开") || !strings.Contains(zhSys, "不要强行压缩成 3 条") {
		t.Fatalf("expected detailed Chinese prompt, got: %s", zhSys)
	}

	// Detailed English
	enSys, _ := buildCommitMessagePrompts(state.AIConfig{CommitStyle: "conventional-en", DetailedCommit: true}, "diff")
	if !strings.Contains(enSys, "artificially cap at 3 bullets") {
		t.Fatalf("expected detailed English prompt, got: %s", enSys)
	}

	// Non-detailed keeps concise-zh behavior
	conciseSys, _ := buildCommitMessagePrompts(state.AIConfig{CommitStyle: "concise-zh", DetailedCommit: false}, "diff")
	if !strings.Contains(conciseSys, "极简提交信息") {
		t.Fatalf("expected concise-zh prompt when DetailedCommit=false, got: %s", conciseSys)
	}
}

func TestCollectRepoDiffWithBudget_BalancesManyFiles(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t.com"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	big := strings.Repeat("alpha-line-content-0123456789\n", 400) // ~12KB each
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("module_%d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(big+fmt.Sprintf("tail-marker-%d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")

	// Detailed mode caps each file so later files still appear in the diff section
	detailedDiff, _, err := collectRepoDiffWithBudget(context.Background(), dir, nil, maxDetailedDiffBudgetChars, true)
	if err != nil {
		t.Fatalf("collectRepoDiffWithBudget detailed failed: %v", err)
	}
	for i := 1; i <= 6; i++ {
		marker := fmt.Sprintf("diff --git a/module_%d.txt b/module_%d.txt", i, i)
		if !strings.Contains(detailedDiff, marker) {
			t.Fatalf("expected detailed diff to include %q so late files are not starved", marker)
		}
		if !strings.Contains(detailedDiff, "... [file diff truncated]") {
			t.Fatalf("expected oversized files to be truncated individually in detailed mode")
		}
	}
}
