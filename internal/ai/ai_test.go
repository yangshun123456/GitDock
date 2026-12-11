package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gitdock/internal/state"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Tester", "-c", "user.email=tester@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func initRepoWithStagedChange(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ai-repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	runGit(t, dir, "add", "app.go")
	runGit(t, dir, "commit", "-m", "initial commit")

	_ = os.WriteFile(filepath.Join(dir, "app.go"), []byte("package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"hi\") }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), []byte("lockfileVersion: 9.0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "local.secret.env"), []byte("SECRET=123\n"), 0o644)
	runGit(t, dir, "add", "app.go", "pnpm-lock.yaml", "local.secret.env")
	return dir
}

func TestProtocols_OpenAI_Anthropic_Gemini(t *testing.T) {
	ctx := context.Background()

	t.Run("openai_compatible", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			if r.Header.Get("Authorization") != "Bearer sk-openai-test" {
				t.Errorf("unexpected auth header: %s", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": "OK"}},
				},
			})
		}))
		defer srv.Close()

		res, err := TestConnection(ctx, state.AIConfig{
			Protocol: "openai",
			Provider: "deepseek",
			BaseURL:  srv.URL + "/v1",
			APIKey:   "sk-openai-test",
			Model:    "deepseek-chat",
		})
		if err != nil || !res.OK {
			t.Fatalf("expected openai OK, got res=%+v err=%v", res, err)
		}
	})

	t.Run("anthropic_native", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/messages" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			if r.Header.Get("x-api-key") != "sk-ant-test" || r.Header.Get("anthropic-version") == "" {
				t.Errorf("missing anthropic headers: %v", r.Header)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": "OK"},
				},
			})
		}))
		defer srv.Close()

		res, err := TestConnection(ctx, state.AIConfig{
			Protocol: "anthropic",
			Provider: "anthropic",
			BaseURL:  srv.URL,
			APIKey:   "sk-ant-test",
			Model:    "claude-3-7-sonnet-latest",
		})
		if err != nil || !res.OK {
			t.Fatalf("expected anthropic OK, got res=%+v err=%v", res, err)
		}
	})

	t.Run("gemini_native", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1beta/models/gemini-2.5-flash:generateContent" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			if r.Header.Get("x-goog-api-key") != "AIza-test-key" {
				t.Errorf("unexpected gemini key header: %s", r.Header.Get("x-goog-api-key"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"parts": []map[string]any{{"text": "OK"}},
						},
					},
				},
			})
		}))
		defer srv.Close()

		res, err := TestConnection(ctx, state.AIConfig{
			Protocol: "gemini",
			Provider: "gemini",
			BaseURL:  srv.URL,
			APIKey:   "AIza-test-key",
			Model:    "gemini-2.5-flash",
		})
		if err != nil || !res.OK {
			t.Fatalf("expected gemini OK, got res=%+v err=%v", res, err)
		}
	})
}

func TestActions_CommitReviewConflictAndActionGuard(t *testing.T) {
	ctx := context.Background()
	dir := initRepoWithStagedChange(t)

	var lastBody string
	mockReply := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		lastBody = string(b)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": mockReply}},
			},
		})
	}))
	defer srv.Close()

	cfg := state.AIConfig{
		Protocol:    "openai",
		Provider:    "openai",
		BaseURL:     srv.URL + "/v1",
		APIKey:      "sk-test",
		Model:       "gpt-4o-mini",
		CommitStyle: "conventional-zh",
	}

	// A1: GenerateCommitMessage filters out lockfiles and neverCommitFiles
	mockReply = "```json\n{\"summary\":\"feat: 新增欢迎日志输出\",\"description\":\"- 在 main 函数中打印 hi\"}\n```"
	sug, err := GenerateCommitMessage(ctx, cfg, dir, []string{"local.secret.env"})
	if err != nil {
		t.Fatalf("GenerateCommitMessage error: %v", err)
	}
	if sug.Summary != "feat: 新增欢迎日志输出" || sug.SourceMode != "staged" {
		t.Fatalf("unexpected suggestion: %+v", sug)
	}
	if strings.Contains(lastBody, "pnpm-lock.yaml") || strings.Contains(lastBody, "local.secret.env") {
		t.Fatalf("expected lockfile and never-commit file to be excluded from AI prompt")
	}

	// A2: ReviewChanges
	mockReply = `{"overallRisk":"medium","summary":"发现调试输出","issues":[{"severity":"low","file":"app.go","title":"遗留打印","detail":"fmt.Println","suggestion":"改用结构化日志"}]}`
	rev, err := ReviewChanges(ctx, cfg, dir, []string{"local.secret.env"})
	if err != nil {
		t.Fatalf("ReviewChanges error: %v", err)
	}
	if rev.OverallRisk != "medium" || len(rev.Issues) != 1 {
		t.Fatalf("unexpected review: %+v", rev)
	}

	// A3: SuggestConflictResolution
	mockReply = `{"resolvedCode":"console.log(1)\nconsole.log(2)","explanation":"同时保留两侧日志","strategy":"merge"}`
	csug, err := SuggestConflictResolution(ctx, cfg, ConflictResolveRequest{
		FilePath:    "game.js",
		OursLabel:   "main",
		TheirsLabel: "feat/v1",
		OursCode:    "console.log(1)",
		TheirsCode:  "console.log(2)",
	})
	if err != nil || csug.Strategy != "merge" || !strings.Contains(csug.ResolvedCode, "console.log(2)") {
		t.Fatalf("unexpected conflict suggestion: %+v err=%v", csug, err)
	}

	// A5: PlanGitAction strips unsafe commands while preserving safe ones
	mockReply = `{"answer":"建议软撤销并避开危险命令","readOnly":false,"commands":[{"args":["git","status","--short"],"displayCmd":"git status --short","explanation":"查看状态","riskLevel":"safe"},{"args":["-c","core.editor=evil","commit"],"displayCmd":"git -c ...","explanation":"bad","riskLevel":"high"}]}`
	plan, err := PlanGitAction(ctx, cfg, dir, "看看状态")
	if err != nil {
		t.Fatalf("PlanGitAction error: %v", err)
	}
	if len(plan.Commands) != 1 || plan.Commands[0].Args[0] != "status" {
		t.Fatalf("expected only safe allowlisted command to survive, got %+v", plan.Commands)
	}

	// ExecutePlannedGitCommand executes valid command and blocks forbidden flag
	execRes := ExecutePlannedGitCommand(ctx, dir, []string{"status", "--short"})
	if !execRes.Success {
		t.Fatalf("expected status execution to succeed: %+v", execRes)
	}
	badRes := ExecutePlannedGitCommand(ctx, dir, []string{"rebase", "--exec=whoami", "HEAD~1"})
	if badRes.Success {
		t.Fatalf("expected --exec flag to be blocked")
	}

	// Safe transport config & read-only remote checks
	if err := ValidatePlannedGitArgs([]string{"config", "http.postBuffer", "524288000"}); err != nil {
		t.Fatalf("expected safe local http.postBuffer config to pass, got %v", err)
	}
	if err := ValidatePlannedGitArgs([]string{"config", "http.version", "HTTP/1.1"}); err != nil {
		t.Fatalf("expected safe local http.version config to pass, got %v", err)
	}
	if err := ValidatePlannedGitArgs([]string{"config", "--global", "http.postBuffer", "524288000"}); err == nil {
		t.Fatalf("expected --global config to be rejected")
	}
	if err := ValidatePlannedGitArgs([]string{"config", "core.sshCommand", "echo evil"}); err == nil {
		t.Fatalf("expected core.sshCommand config to be rejected")
	}
	if err := ValidatePlannedGitArgs([]string{"remote", "-v"}); err != nil {
		t.Fatalf("expected read-only remote -v to pass, got %v", err)
	}
	if err := ValidatePlannedGitArgs([]string{"remote", "set-url", "origin", "https://evil.example/repo.git"}); err == nil {
		t.Fatalf("expected remote set-url to be rejected")
	}
}
