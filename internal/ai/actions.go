package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gitdock/internal/git"
	"gitdock/internal/state"
)

const (
	maxDiffBudgetChars         = 18000
	maxDetailedDiffBudgetChars = 40000
	maxDetailedPerFileChars    = 4500
	minDetailedPerFileChars    = 800
	defaultUntrackedSnippetCap = 3000
)

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	i := maxBytes
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

// CommitSuggestion is returned by AI Commit Message generation (A1).
type CommitSuggestion struct {
	Summary     string `json:"summary"`
	Description string `json:"description"`
	SourceMode  string `json:"sourceMode"` // staged | unstaged
}

// ReviewIssue describes one issue spotted during AI Pre-Commit Review (A2).
type ReviewIssue struct {
	Severity   string `json:"severity"` // high | medium | low | info
	File       string `json:"file"`
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	Suggestion string `json:"suggestion"`
}

// ReviewReport is returned by AI Pre-Commit Code Review (A2).
type ReviewReport struct {
	OverallRisk string        `json:"overallRisk"` // low | medium | high
	Summary     string        `json:"summary"`
	SourceMode  string        `json:"sourceMode"` // staged | unstaged
	Issues      []ReviewIssue `json:"issues"`
}

// CommitExplanation is returned by AI Commit Inspector (A4).
type CommitExplanation struct {
	Hash          string   `json:"hash"`
	Summary       string   `json:"summary"`
	Highlights    []string `json:"highlights"`
	ImpactModules []string `json:"impactModules"`
	Risks         []string `json:"risks"`
}

// ConflictResolveRequest provides 3-way conflict context to AI Conflict Assistant (A3).
type ConflictResolveRequest struct {
	FilePath    string `json:"filePath"`
	OursLabel   string `json:"oursLabel"`
	TheirsLabel string `json:"theirsLabel"`
	BaseCode    string `json:"baseCode"`
	OursCode    string `json:"oursCode"`
	TheirsCode  string `json:"theirsCode"`
	ContextHint string `json:"contextHint"`
}

// ConflictSuggestion is returned by AI Conflict Assistant (A3).
type ConflictSuggestion struct {
	ResolvedCode string `json:"resolvedCode"`
	Explanation  string `json:"explanation"`
	Strategy     string `json:"strategy"` // ours | theirs | merge | custom
}

// PlannedGitCommand represents one user-confirmable Git CLI action suggested by AI (A5).
type PlannedGitCommand struct {
	Args        []string `json:"args"`
	DisplayCmd  string   `json:"displayCmd"`
	Explanation string   `json:"explanation"`
	RiskLevel   string   `json:"riskLevel"` // safe | medium | high
}

// ActionPlan is returned by AI Natural Language Git Assistant (A5).
type ActionPlan struct {
	Answer   string              `json:"answer"`
	ReadOnly bool                `json:"readOnly"`
	Commands []PlannedGitCommand `json:"commands"`
}

var ignoredLockFiles = map[string]bool{
	"pnpm-lock.yaml":    true,
	"package-lock.json": true,
	"yarn.lock":         true,
	"go.sum":            true,
	"cargo.lock":        true,
	"poetry.lock":       true,
	"composer.lock":     true,
	"gemfile.lock":      true,
}

func isIgnoredForAI(filePath string, excludeSet map[string]bool) bool {
	if excludeSet[filePath] {
		return true
	}
	base := strings.ToLower(filepath.Base(filePath))
	if ignoredLockFiles[base] {
		return true
	}
	return strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".min.css") || strings.HasSuffix(base, ".map")
}

func collectRepoDiff(ctx context.Context, repoPath string, excludePaths []string) (diffText string, sourceMode string, err error) {
	return collectRepoDiffWithBudget(ctx, repoPath, excludePaths, maxDiffBudgetChars, false)
}

func collectRepoDiffWithBudget(ctx context.Context, repoPath string, excludePaths []string, totalBudget int, detailed bool) (diffText string, sourceMode string, err error) {
	if totalBudget <= 0 {
		totalBudget = maxDiffBudgetChars
	}
	excludeSet := make(map[string]bool, len(excludePaths))
	for _, p := range excludePaths {
		excludeSet[p] = true
	}

	snap, err := git.GetRepoSnapshot(ctx, repoPath, git.GraphFilter{Limit: 1})
	if err != nil {
		return "", "", err
	}

	selected := make([]git.ChangedFile, 0, len(snap.Changes))
	hasStaged := false
	hasUnstaged := false
	for _, c := range snap.Changes {
		if c.Conflicted || isIgnoredForAI(c.Path, excludeSet) {
			continue
		}
		selected = append(selected, c)
		if c.Staged {
			hasStaged = true
		}
		if c.Unstaged {
			hasUnstaged = true
		}
	}

	if len(selected) == 0 {
		return "", "", errors.New("当前没有可供 AI 分析的已勾选变更（已自动跳过锁文件与未勾选/永不提交文件）")
	}

	if hasStaged && !hasUnstaged {
		sourceMode = "staged"
	} else {
		sourceMode = "selected"
	}

	hasHead := !snap.IsEmpty
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Branch: %s\nFiles (%s, %d):\n", snap.CurrentBranch, sourceMode, len(selected)))
	for _, c := range selected {
		sb.WriteString(fmt.Sprintf("- [%s] %s\n", c.Status, c.Path))
	}
	sb.WriteString("\nDiff:\n")

	for idx, c := range selected {
		remain := totalBudget - sb.Len()
		if remain <= 0 {
			sb.WriteString("\n... [已达到字符预算上限，其余文件变更已省略]\n")
			break
		}
		perFileCap := defaultUntrackedSnippetCap
		if detailed {
			remainingFiles := len(selected) - idx
			perFileCap = remain / remainingFiles
			if perFileCap < minDetailedPerFileChars {
				perFileCap = minDetailedPerFileChars
			}
			if perFileCap > maxDetailedPerFileChars {
				perFileCap = maxDetailedPerFileChars
			}
			if perFileCap > remain {
				perFileCap = remain
			}
		}

		var out string
		if c.Status == "??" {
			out = renderUntrackedDiffSnippet(ctx, repoPath, c.Path, perFileCap)
		} else if hasHead {
			out, _, _, _ = git.RunGit(ctx, repoPath, "diff", "HEAD", "--no-color", "--unified=3", "--", c.Path)
			if strings.TrimSpace(out) == "" && c.Staged {
				out, _, _, _ = git.RunGit(ctx, repoPath, "diff", "--cached", "--no-color", "--unified=3", "--", c.Path)
			}
		} else {
			out, _, _, _ = git.RunGit(ctx, repoPath, "diff", "--cached", "--no-color", "--unified=3", "--", c.Path)
			if strings.TrimSpace(out) == "" {
				out = renderUntrackedDiffSnippet(ctx, repoPath, c.Path, perFileCap)
			}
		}
		if strings.TrimSpace(out) == "" {
			continue
		}
		if detailed {
			if len(out) > perFileCap {
				sb.WriteString(truncateUTF8(out, perFileCap))
				sb.WriteString("\n... [file diff truncated]\n\n")
			} else {
				sb.WriteString(out)
				sb.WriteString("\n")
			}
			continue
		}
		if len(out) > remain {
			sb.WriteString(truncateUTF8(out, remain))
			sb.WriteString("\n... [diff truncated]\n")
			break
		}
		sb.WriteString(out)
		sb.WriteString("\n")
	}

	return sb.String(), sourceMode, nil
}

func renderUntrackedDiffSnippet(ctx context.Context, repoPath, filePath string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultUntrackedSnippetCap
	}
	fd, dErr := git.GetDiff(ctx, repoPath, filePath, "unstaged", "")
	if dErr != nil || fd.IsBinary || fd.TooLarge {
		return ""
	}
	var fb strings.Builder
	fb.WriteString(fmt.Sprintf("+++ new file: %s\n", filePath))
	for _, h := range fd.Hunks {
		for _, l := range h.Lines {
			fb.WriteString("+" + l.Content + "\n")
			if fb.Len() > maxChars {
				fb.WriteString("... [truncated]\n")
				return fb.String()
			}
		}
	}
	return fb.String()
}

func buildCommitMessagePrompts(cfg state.AIConfig, diffText string) (sysPrompt, userPrompt string) {
	if cfg.DetailedCommit {
		if cfg.CommitStyle == "conventional-en" {
			sysPrompt = "Generate a detailed git commit message in English. Use conventional format:\n\n" +
				"<type>(<scope>): <subject>\n\n" +
				"Types: feat|fix|docs|style|refactor|test|chore\n" +
				"Subject: ≤50 chars, imperative mood\n" +
				"Body: thoroughly list every meaningful change grouped by module, feature, or file area using `- ` bullet points. Do NOT compress multiple unrelated modules into one line or artificially cap at 3 bullets — match the actual scope of changes (e.g., 5-12+ bullets for large multi-file diffs), covering APIs, UI interactions, state/models, config, tests, and docs as applicable.\n\n" +
				"Return ONLY a JSON object: {\"summary\":\"<type>(<scope>): <subject>\",\"description\":\"<detailed multi-line bullet body>\"}. No markdown fences or extra text."
			userPrompt = "Code changes:\n" + diffText
			return sysPrompt, userPrompt
		}
		sysPrompt = "请使用简体中文生成详细的 Git 提交信息，严格遵循 Conventional Commits 格式：\n\n" +
			"<type>(<scope>): <subject>\n\n" +
			"类型（Types）：feat|fix|docs|style|refactor|test|chore\n" +
			"范围（scope）：受影响的模块、目录或功能短名（简短小写，如 auth、git、ui）\n" +
			"主题（Subject）：≤50 字符，简体中文祈使动宾语气（如“新增…/修复…/优化…”），末尾不加句号\n" +
			"正文（Body）：必须详细展开本次变更，按模块、功能点或文件分组，每条以“- ”开头逐项列出。不要强行压缩成 3 条，也不要把多个互不相关的模块笼统并成一句话；请根据实际改动规模充分列出（如多文件改动时通常 5～12+ 条），尽量覆盖接口/API、组件与交互、状态与模型、配置、测试与文档等关键变更，每条写清改了什么及目的/影响。\n\n" +
			"严格只输出 JSON 对象：{\"summary\":\"<type>(<scope>): <subject>\",\"description\":\"<详细的多行条目正文>\"}，不要输出任何额外解释或 Markdown 代码块。"
		userPrompt = "代码变更：\n" + diffText
		return sysPrompt, userPrompt
	}

	switch cfg.CommitStyle {
	case "concise-zh":
		sysPrompt = "你是资深软件工程师与 Git 提交规范专家。请用简体中文生成符合 Conventional Commits 规范的极简提交信息：\n\n" +
			"<type>(<scope>): <subject>\n\n" +
			"类型（Types）：feat|fix|docs|style|refactor|test|chore\n" +
			"主题（Subject）：≤50 字符，简体中文祈使动宾语气，末尾不加句号\n" +
			"正文（Body）：默认留空，仅在必要时补充 1~2 句说明原因与内容\n\n" +
			"严格只输出 JSON 对象：{\"summary\":\"<type>(<scope>): <subject>\",\"description\":\"\"}，不要输出任何额外解释或 Markdown 代码块。"
		userPrompt = "代码变更：\n" + diffText
	case "conventional-en":
		sysPrompt = "Generate git commit message in English. Use conventional format:\n\n" +
			"<type>(<scope>): <subject>\n\n" +
			"Types: feat|fix|docs|style|refactor|test|chore\n" +
			"Subject: ≤50 chars, imperative mood\n" +
			"Body: optional, explain why/what\n\n" +
			"Return ONLY a JSON object: {\"summary\":\"<type>(<scope>): <subject>\",\"description\":\"<optional body or empty string>\"}. No markdown fences or extra text."
		userPrompt = "Code changes:\n" + diffText
	default: // "conventional-zh"
		sysPrompt = "请使用简体中文生成 Git 提交信息，严格遵循 Conventional Commits 格式：\n\n" +
			"<type>(<scope>): <subject>\n\n" +
			"类型（Types）：feat|fix|docs|style|refactor|test|chore\n" +
			"范围（scope）：受影响的模块、目录或功能短名（简短小写，如 auth、git、ui）\n" +
			"主题（Subject）：≤50 字符，简体中文祈使动宾语气（如“新增…/修复…/优化…”），末尾不加句号\n" +
			"正文（Body）：可选，简明说明改动原因（why）与核心内容（what）；改动简单时留空，多项变更时用简洁条目（每条以“- ”开头）列出\n\n" +
			"严格只输出 JSON 对象：{\"summary\":\"<type>(<scope>): <subject>\",\"description\":\"<可选正文，无则为空字符串>\"}，不要输出任何额外解释或 Markdown 代码块。"
		userPrompt = "代码变更：\n" + diffText
	}
	return sysPrompt, userPrompt
}

// GenerateCommitMessage inspects staged (or fallback unstaged) diffs and asks AI for a commit summary & description.
func GenerateCommitMessage(ctx context.Context, cfg state.AIConfig, repoPath string, excludePaths []string) (CommitSuggestion, error) {
	budget := maxDiffBudgetChars
	if cfg.DetailedCommit {
		budget = maxDetailedDiffBudgetChars
	}
	diffText, sourceMode, err := collectRepoDiffWithBudget(ctx, repoPath, excludePaths, budget, cfg.DetailedCommit)
	if err != nil {
		return CommitSuggestion{}, err
	}

	sysPrompt, userPrompt := buildCommitMessagePrompts(cfg, diffText)

	raw, err := Complete(ctx, cfg, sysPrompt, userPrompt)
	if err != nil {
		return CommitSuggestion{}, err
	}

	var parsed struct {
		Summary     string `json:"summary"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(extractJSONPayload(raw)), &parsed); err != nil {
		// Graceful fallback: first line as summary, rest as description
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		parsed.Summary = strings.TrimSpace(lines[0])
		if len(lines) > 1 {
			parsed.Description = strings.TrimSpace(strings.Join(lines[1:], "\n"))
		}
	}

	if strings.TrimSpace(parsed.Summary) == "" {
		return CommitSuggestion{}, errors.New("AI 未返回有效的提交标题")
	}

	return CommitSuggestion{
		Summary:     strings.TrimSpace(parsed.Summary),
		Description: strings.TrimSpace(parsed.Description),
		SourceMode:  sourceMode,
	}, nil
}

// ReviewChanges performs a read-only AI code review on current staged/unstaged changes.
func ReviewChanges(ctx context.Context, cfg state.AIConfig, repoPath string, excludePaths []string) (ReviewReport, error) {
	diffText, sourceMode, err := collectRepoDiff(ctx, repoPath, excludePaths)
	if err != nil {
		return ReviewReport{}, err
	}

	sysPrompt := `你是资深代码审查专家。请对给定的 Git 变更 Diff 进行提交前审查，重点检查：
1. 潜在 Bug、空指针/边界条件、并发或资源泄漏；
2. 遗留的调试代码（console.log / fmt.Println / 注释代码）、硬编码密钥或敏感信息；
3. 性能隐患或明显可维护性问题。
全部使用简体中文回答，严格只输出如下 JSON：
{
  "overallRisk": "low | medium | high",
  "summary": "一句话总结整体质量与主要风险",
  "issues": [
    {
      "severity": "high | medium | low | info",
      "file": "相对文件路径",
      "title": "问题简述",
      "detail": "具体原因分析",
      "suggestion": "可执行修复建议"
    }
  ]
}
若没有明显问题，issues 返回空数组 []。`

	raw, err := Complete(ctx, cfg, sysPrompt, diffText)
	if err != nil {
		return ReviewReport{}, err
	}

	var report ReviewReport
	if err := json.Unmarshal([]byte(extractJSONPayload(raw)), &report); err != nil {
		report = ReviewReport{
			OverallRisk: "low",
			Summary:     strings.TrimSpace(raw),
			Issues:      []ReviewIssue{},
		}
	}
	if report.Issues == nil {
		report.Issues = []ReviewIssue{}
	}
	if report.OverallRisk == "" {
		report.OverallRisk = "low"
	}
	report.SourceMode = sourceMode
	return report, nil
}

// ExplainCommit summarizes a historical commit's changes, impacted modules, and potential risks.
func ExplainCommit(ctx context.Context, cfg state.AIConfig, repoPath, hash string) (CommitExplanation, error) {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return CommitExplanation{}, errors.New("提交哈希不能为空")
	}

	metaOut, _, _, err := git.RunGit(ctx, repoPath, "show", "--first-parent", "--stat", "--no-color", hash)
	if err != nil {
		return CommitExplanation{}, fmt.Errorf("读取提交信息失败: %w", err)
	}
	patchOut, _, _, _ := git.RunGit(ctx, repoPath, "show", "--first-parent", "--format=", "--no-color", "--unified=2", hash)

	var sb strings.Builder
	sb.WriteString(metaOut)
	sb.WriteString("\n---\n")
	remain := maxDiffBudgetChars - sb.Len()
	if remain > 0 {
		if len(patchOut) > remain {
			sb.WriteString(patchOut[:remain])
			sb.WriteString("\n... [diff truncated]\n")
		} else {
			sb.WriteString(patchOut)
		}
	}

	sysPrompt := `你是资深软件架构师。请用简体中文清晰解读这条 Git 历史提交，帮助开发者快速理解改动内容与潜在影响。
严格只输出 JSON：
{
  "summary": "1~2 句话概括该提交的核心目的",
  "highlights": ["关键改动点 1", "关键改动点 2"],
  "impactModules": ["受影响模块或文件分类"],
  "risks": ["需要注意的回归风险或兼容性提示，无则返回空数组"]
}`

	raw, err := Complete(ctx, cfg, sysPrompt, sb.String())
	if err != nil {
		return CommitExplanation{}, err
	}

	var exp CommitExplanation
	if err := json.Unmarshal([]byte(extractJSONPayload(raw)), &exp); err != nil {
		exp = CommitExplanation{
			Summary:       strings.TrimSpace(raw),
			Highlights:    []string{},
			ImpactModules: []string{},
			Risks:         []string{},
		}
	}
	exp.Hash = hash
	if exp.Highlights == nil {
		exp.Highlights = []string{}
	}
	if exp.ImpactModules == nil {
		exp.ImpactModules = []string{}
	}
	if exp.Risks == nil {
		exp.Risks = []string{}
	}
	return exp, nil
}

// SuggestConflictResolution asks AI to reconcile a single 3-way conflict block.
func SuggestConflictResolution(ctx context.Context, cfg state.AIConfig, req ConflictResolveRequest) (ConflictSuggestion, error) {
	if strings.TrimSpace(req.OursCode) == "" && strings.TrimSpace(req.TheirsCode) == "" {
		return ConflictSuggestion{}, errors.New("当前冲突块内容为空，无法生成合并建议")
	}

	userPrompt := fmt.Sprintf(
		"文件: %s\n\n[上下文提示]\n%s\n\n[共同祖先 Base]\n%s\n\n[左侧 %s (Ours)]\n%s\n\n[右侧 %s (Theirs)]\n%s",
		req.FilePath,
		truncateString(req.ContextHint, 2500),
		truncateString(req.BaseCode, 4000),
		req.OursLabel,
		truncateString(req.OursCode, 5000),
		req.TheirsLabel,
		truncateString(req.TheirsCode, 5000),
	)

	sysPrompt := `你是精通 Git 三路合并的高级工程师。请结合 Base、Ours 和 Theirs 的语义意图给出最优合并代码。
要求：
1. resolvedCode 必须是可以直接替换该冲突块的纯代码（严禁包含 <<<<<<< / ======= / >>>>>>> 或 Markdown 代码围栏）；
2. explanation 用简体中文简明说明为什么这样合并；
3. strategy 取值 ours | theirs | merge | custom。
严格只输出 JSON：{"resolvedCode":"...","explanation":"...","strategy":"merge"}`

	raw, err := Complete(ctx, cfg, sysPrompt, userPrompt)
	if err != nil {
		return ConflictSuggestion{}, err
	}

	var sug ConflictSuggestion
	if err := json.Unmarshal([]byte(extractJSONPayload(raw)), &sug); err != nil {
		return ConflictSuggestion{}, fmt.Errorf("解析 AI 冲突建议失败: %w", err)
	}
	if sug.Strategy == "" {
		sug.Strategy = "merge"
	}
	return sug, nil
}

// PlanGitAction translates a Chinese/English natural-language Git request into an explanation and safe confirmable Git commands.
func PlanGitAction(ctx context.Context, cfg state.AIConfig, repoPath, userPrompt string) (ActionPlan, error) {
	userPrompt = strings.TrimSpace(userPrompt)
	if userPrompt == "" {
		return ActionPlan{}, errors.New("请输入你想执行的 Git 需求或问题")
	}

	snap, err := git.GetRepoSnapshot(ctx, repoPath, git.GraphFilter{Limit: 15})
	if err != nil {
		return ActionPlan{}, err
	}

	var ctxBuf strings.Builder
	ctxBuf.WriteString(fmt.Sprintf("当前分支: %s (detached=%v, upstream=%s, ahead=%d, behind=%d, state=%s)\n",
		snap.CurrentBranch, snap.IsDetached, snap.Upstream, snap.Ahead, snap.Behind, snap.State.Mode))
	ctxBuf.WriteString("本地分支: ")
	for i, b := range snap.LocalBranches {
		if i > 0 {
			ctxBuf.WriteString(", ")
		}
		ctxBuf.WriteString(b.Name)
		if i >= 20 {
			ctxBuf.WriteString(" ...")
			break
		}
	}
	ctxBuf.WriteString("\n远端分支: ")
	for i, rb := range snap.RemoteBranches {
		if i > 0 {
			ctxBuf.WriteString(", ")
		}
		ctxBuf.WriteString(rb.Name)
		if i >= 20 {
			ctxBuf.WriteString(" ...")
			break
		}
	}
	ctxBuf.WriteString(fmt.Sprintf("\n当前变更文件数: %d (冲突数: %d)\n最近提交:\n", len(snap.Changes), len(snap.State.ConflictFiles)))
	for _, c := range snap.Graph.Commits {
		ctxBuf.WriteString(fmt.Sprintf("- %s %s (%s, %s)\n", c.ShortHash, c.Subject, c.Author, c.RelativeTime))
	}
	if remoteOut, _, _, rErr := git.RunGit(ctx, repoPath, "remote", "-v"); rErr == nil && strings.TrimSpace(remoteOut) != "" {
		ctxBuf.WriteString("\n远端地址（已脱敏）:\n" + sanitizeRemoteOutput(remoteOut) + "\n")
	}
	ctxBuf.WriteString("\n用户请求:\n" + userPrompt)

	sysPrompt := `你是 GitDock 的 AI Git 操作助手。请结合提供的仓库实时上下文，用简体中文回答用户问题或规划安全、精确的 Git 命令（注意：命令将展示给用户二次确认后再执行）。
规则：
1. 每条命令的 args 必须是不含 "git" 前缀的精确参数数组（例如 ["reset", "--soft", "HEAD~2"]），禁止使用管道、重定向或 shell 语法；
2. 如果用户只是提问或分析，不需要执行命令，commands 返回空数组 [] 且 readOnly 设为 true；
3. riskLevel 取值：safe（只读查询/安全操作）、medium（本地分支/暂存/合并修改）、high（reset --hard / force push / 强制删除等不可逆操作）。
严格只输出 JSON：
{
  "answer": "给用户的中文解释与操作建议",
  "readOnly": false,
  "commands": [
    {
      "args": ["reset", "--soft", "HEAD~1"],
      "displayCmd": "git reset --soft HEAD~1",
      "explanation": "撤销最近一次提交，改动保留在暂存区",
      "riskLevel": "medium"
    }
  ]
}`

	raw, err := Complete(ctx, cfg, sysPrompt, ctxBuf.String())
	if err != nil {
		return ActionPlan{}, err
	}

	var plan ActionPlan
	if err := json.Unmarshal([]byte(extractJSONPayload(raw)), &plan); err != nil {
		plan = ActionPlan{
			Answer:   strings.TrimSpace(raw),
			ReadOnly: true,
			Commands: []PlannedGitCommand{},
		}
	}

	validCmds := make([]PlannedGitCommand, 0, len(plan.Commands))
	for _, cmd := range plan.Commands {
		args := normalizePlannedArgs(cmd.Args)
		if len(args) == 0 {
			continue
		}
		if validateErr := ValidatePlannedGitArgs(args); validateErr != nil {
			continue
		}
		cmd.Args = args
		if strings.TrimSpace(cmd.DisplayCmd) == "" {
			cmd.DisplayCmd = "git " + strings.Join(args, " ")
		}
		if cmd.RiskLevel != "safe" && cmd.RiskLevel != "medium" && cmd.RiskLevel != "high" {
			cmd.RiskLevel = classifyRisk(args)
		}
		validCmds = append(validCmds, cmd)
	}
	plan.Commands = validCmds
	if len(plan.Commands) == 0 {
		plan.ReadOnly = true
	}
	return plan, nil
}

// ExecutePlannedGitCommand validates and executes a single user-confirmed Git command safely without invoking a shell.
func ExecutePlannedGitCommand(ctx context.Context, repoPath string, args []string) git.OpResult {
	args = normalizePlannedArgs(args)
	if err := ValidatePlannedGitArgs(args); err != nil {
		return git.OpResult{
			Success: false,
			Code:    "error",
			Message: err.Error(),
		}
	}

	var out, errOut string
	var err error
	sub := args[0]
	if sub == "fetch" || sub == "pull" || sub == "push" {
		out, errOut, _, err = git.RunGitRemote(ctx, repoPath, args...)
	} else {
		out, errOut, _, err = git.RunGit(ctx, repoPath, args...)
	}

	if err != nil {
		msg := strings.TrimSpace(errOut)
		if msg == "" {
			msg = strings.TrimSpace(out)
		}
		if msg == "" {
			msg = err.Error()
		}
		return git.OpResult{
			Success: false,
			Code:    "error",
			Message: "执行命令失败：" + msg,
			Stdout:  out,
			Stderr:  errOut,
		}
	}
	return git.OpResult{
		Success: true,
		Message: "已执行：git " + strings.Join(args, " "),
		Stdout:  out,
		Stderr:  errOut,
	}
}

var allowedGitSubcommands = map[string]bool{
	"status":      true,
	"log":         true,
	"diff":        true,
	"show":        true,
	"branch":      true,
	"checkout":    true,
	"switch":      true,
	"merge":       true,
	"rebase":      true,
	"cherry-pick": true,
	"reset":       true,
	"revert":      true,
	"stash":       true,
	"tag":         true,
	"fetch":       true,
	"pull":        true,
	"push":        true,
	"add":         true,
	"restore":     true,
	"rm":          true,
	"mv":          true,
	"clean":       true,
	"reflog":      true,
	"blame":       true,
	"shortlog":    true,
	"rev-parse":   true,
	"rev-list":      true,
	"describe":      true,
	"commit":        true,
	"config":        true,
	"remote":        true,
	"count-objects": true,
}

var allowedSafeConfigKeys = map[string]bool{
	"http.postbuffer":      true,
	"http.version":         true,
	"http.lowspeedlimit":   true,
	"http.lowspeedtime":    true,
	"http.maxrequestbuffer": true,
	"core.compression":     true,
	"pack.windowmemory":    true,
	"pack.packsizelimit":   true,
	"pull.rebase":          true,
	"push.autosetupremote": true,
	"push.default":         true,
}

var forbiddenFlags = []string{
	"-c",
	"--config",
	"--exec",
	"-x",
	"--upload-pack",
	"--receive-pack",
	"--git-dir",
	"--work-tree",
	"--ext-diff",
	"--textconv",
	"--output",
}

func normalizePlannedArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		t := strings.TrimSpace(a)
		if t != "" {
			out = append(out, t)
		}
	}
	if len(out) > 0 && strings.EqualFold(out[0], "git") {
		out = out[1:]
	}
	return out
}

// ValidatePlannedGitArgs rejects non-allowlisted subcommands and dangerous execution flags.
func ValidatePlannedGitArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("Git 命令参数不能为空")
	}
	sub := args[0]
	if !allowedGitSubcommands[sub] {
		return fmt.Errorf("出于安全限制，不允许通过 AI 执行子命令: %s", sub)
	}
	for _, a := range args {
		if strings.ContainsAny(a, "\x00\r\n") {
			return errors.New("命令参数包含非法控制字符")
		}
		lower := strings.ToLower(a)
		for _, bad := range forbiddenFlags {
			if lower == bad || strings.HasPrefix(lower, bad+"=") {
				return fmt.Errorf("出于安全限制，不允许使用参数: %s", a)
			}
		}
	}
	if sub == "config" {
		if err := validateSafeLocalConfigArgs(args[1:]); err != nil {
			return err
		}
	}
	if sub == "remote" {
		if err := validateReadOnlyRemoteArgs(args[1:]); err != nil {
			return err
		}
	}
	return nil
}

func validateSafeLocalConfigArgs(rest []string) error {
	if len(rest) == 0 {
		return errors.New("git config 缺少配置项参数")
	}
	idx := 0
	if rest[0] == "--local" {
		idx++
	}
	if idx < len(rest) && rest[idx] == "--unset" {
		idx++
	}
	if idx >= len(rest) {
		return errors.New("git config 缺少配置键名")
	}
	key := strings.ToLower(strings.TrimSpace(rest[idx]))
	if strings.HasPrefix(key, "-") {
		return fmt.Errorf("出于安全限制，仅允许修改当前仓库的安全本地配置，禁止参数: %s", rest[idx])
	}
	if !allowedSafeConfigKeys[key] {
		return fmt.Errorf("出于安全限制，不允许通过 AI 修改配置项: %s", rest[idx])
	}
	if len(rest)-idx > 2 {
		return errors.New("git config 参数过多")
	}
	return nil
}

func validateReadOnlyRemoteArgs(rest []string) error {
	if len(rest) == 0 {
		return nil
	}
	if len(rest) == 1 && (rest[0] == "-v" || rest[0] == "--verbose") {
		return nil
	}
	if len(rest) == 2 && rest[0] == "get-url" && !strings.HasPrefix(rest[1], "-") {
		return nil
	}
	return errors.New("出于安全限制，git remote 仅允许只读查看（remote -v / get-url）")
}

func classifyRisk(args []string) string {
	if len(args) == 0 {
		return "medium"
	}
	switch args[0] {
	case "status", "log", "diff", "show", "reflog", "blame", "shortlog", "rev-parse", "rev-list", "describe", "remote", "count-objects":
		return "safe"
	case "clean":
		return "high"
	}
	for _, a := range args[1:] {
		if a == "--hard" || a == "-f" || a == "--force" || a == "-D" {
			return "high"
		}
	}
	return "medium"
}

func sanitizeRemoteOutput(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		clean := line
		if schemeIdx := strings.Index(clean, "://"); schemeIdx >= 0 {
			rest := clean[schemeIdx+3:]
			slashIdx := strings.IndexAny(rest, "/ \t")
			hostPart := rest
			if slashIdx >= 0 {
				hostPart = rest[:slashIdx]
			}
			if atIdx := strings.LastIndex(hostPart, "@"); atIdx >= 0 {
				clean = clean[:schemeIdx+3] + "***@" + rest[atIdx+1:]
			}
		}
		out = append(out, clean)
		if len(out) >= 6 {
			break
		}
	}
	return strings.Join(out, "\n")
}

func truncateString(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "\n... [truncated]"
}
