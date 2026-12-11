package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

// CloneProgressEvent reports real-time `git clone --progress` stages, percent, and transfer speed.
type CloneProgressEvent struct {
	RepoURL        string `json:"repoUrl"`
	Stage          string `json:"stage"`
	Step           int    `json:"step"`           // 1=连接远端, 2=下载数据, 3=解压检出, 4=完成/打开
	Percent        int    `json:"percent"`        // stage percent 0..100, or -1 for indeterminate
	OverallPercent int    `json:"overallPercent"` // monotonic overall percent 0..100
	Detail         string `json:"detail"`
	RawLine        string `json:"rawLine"`
}

// CloneResult summarizes the outcome of CloneRepositoryWithProgress.
type CloneResult struct {
	Success  bool   `json:"success"`
	Code     string `json:"code"` // "" | auth_required | network | error
	Message  string `json:"message"`
	RepoPath string `json:"repoPath"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

// SuggestRepoDirName derives a clean folder name from HTTPS, SSH, or SCP-style Git URLs.
func SuggestRepoDirName(repoURL string) string {
	s := strings.TrimSpace(repoURL)
	if s == "" {
		return ""
	}
	// Strip query/fragment if pasted from browser
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimRight(s, "/\\")
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimRight(s, "/\\")

	lastSep := strings.LastIndexAny(s, "/:\\")
	if lastSep >= 0 && lastSep+1 < len(s) {
		s = s[lastSep+1:]
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return ""
	}
	return s
}

func validateCloneURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("Git 仓库链接不能为空")
	}
	if strings.HasPrefix(u, "-") {
		return "", errors.New("无效的 Git 仓库链接")
	}
	if strings.ContainsAny(u, "\x00\r\n") {
		return "", errors.New("仓库链接包含非法字符")
	}
	lower := strings.ToLower(u)
	isKnownScheme := strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "git://") ||
		strings.HasPrefix(lower, "file://")
	isScpStyle := strings.Contains(u, ":") && strings.Contains(u, "@") && !strings.Contains(u, " ")
	isLocalPath := filepath.IsAbs(u)
	if !isKnownScheme && !isScpStyle && !isLocalPath {
		return "", errors.New("请输入有效的 HTTPS 或 SSH Git 仓库链接（如 https://... 或 git@host:org/repo.git）")
	}
	return u, nil
}

// ParseCloneProgressLine parses a single stderr progress line emitted by `git clone --progress`.
func ParseCloneProgressLine(repoURL, line string) (CloneProgressEvent, bool) {
	clean := strings.TrimSpace(ansiEscapeRe.ReplaceAllString(line, ""))
	if clean == "" {
		return CloneProgressEvent{}, false
	}
	ev := CloneProgressEvent{
		RepoURL:        repoURL,
		Step:           1,
		Percent:        -1,
		OverallPercent: -1,
		RawLine:        clean,
	}

	extractPct := func(rest string) (int, string) {
		m := progressPercentRe.FindStringSubmatch(rest)
		if len(m) >= 3 {
			pct := 0
			for _, ch := range m[1] {
				pct = pct*10 + int(ch-'0')
			}
			if pct > 100 {
				pct = 100
			}
			return pct, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), ", done."))
		}
		return -1, strings.TrimSpace(rest)
	}

	scalePct := func(base, span, pct int) int {
		if pct < 0 {
			return base
		}
		return base + (span*pct)/100
	}

	switch {
	case strings.HasPrefix(clean, "Cloning into "):
		ev.Stage = "正在初始化本地仓库目录..."
		ev.Step = 1
		ev.OverallPercent = 5
		ev.Detail = clean
		return ev, true
	case strings.HasPrefix(clean, "remote: Enumerating objects:"):
		ev.Stage = "远端枚举对象"
		ev.Step = 1
		ev.Detail = strings.TrimSpace(strings.TrimPrefix(clean, "remote: Enumerating objects:"))
		if strings.Contains(ev.Detail, "done") {
			ev.Percent = 100
			ev.OverallPercent = 12
		} else {
			ev.OverallPercent = 8
		}
		return ev, true
	case strings.HasPrefix(clean, "remote: Counting objects:"):
		ev.Stage = "远端计算对象"
		ev.Step = 1
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Counting objects:"))
		ev.OverallPercent = scalePct(12, 8, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "remote: Compressing objects:"):
		ev.Stage = "远端压缩对象"
		ev.Step = 1
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Compressing objects:"))
		ev.OverallPercent = scalePct(20, 10, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "remote: Total"):
		ev.Stage = "远端打包完成"
		ev.Step = 2
		ev.Percent = 100
		ev.OverallPercent = 30
		ev.Detail = strings.TrimSpace(strings.TrimPrefix(clean, "remote:"))
		return ev, true
	case strings.HasPrefix(clean, "Receiving objects:"):
		ev.Stage = "正在下载仓库数据"
		ev.Step = 2
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Receiving objects:"))
		ev.OverallPercent = scalePct(30, 45, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "Unpacking objects:"):
		ev.Stage = "正在解包仓库对象"
		ev.Step = 3
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Unpacking objects:"))
		ev.OverallPercent = scalePct(75, 10, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "Resolving deltas:"):
		ev.Stage = "正在解压合并增量"
		ev.Step = 3
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Resolving deltas:"))
		ev.OverallPercent = scalePct(75, 15, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "Updating files:"), strings.HasPrefix(clean, "Checking out files:"):
		ev.Stage = "正在检出工作区文件"
		ev.Step = 3
		rest := strings.TrimPrefix(clean, "Updating files:")
		rest = strings.TrimPrefix(rest, "Checking out files:")
		ev.Percent, ev.Detail = extractPct(rest)
		ev.OverallPercent = scalePct(90, 8, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "Filtering content:"):
		ev.Stage = "正在拉取大文件 (LFS)"
		ev.Step = 3
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Filtering content:"))
		ev.OverallPercent = scalePct(92, 6, ev.Percent)
		return ev, true
	case strings.HasPrefix(clean, "remote:"):
		ev.Stage = "远端服务响应"
		ev.Step = 1
		ev.OverallPercent = 10
		ev.Detail = strings.TrimSpace(strings.TrimPrefix(clean, "remote:"))
		return ev, true
	default:
		return CloneProgressEvent{}, false
	}
}

// CloneRepositoryWithProgress clones repoURL into filepath.Join(parentDir, folderName) while streaming progress.
func CloneRepositoryWithProgress(ctx context.Context, repoURL, parentDir, folderName, branch string, onProgress func(CloneProgressEvent)) CloneResult {
	safeURL, err := validateCloneURL(repoURL)
	if err != nil {
		return CloneResult{Success: false, Code: "error", Message: err.Error()}
	}

	parent := strings.TrimSpace(parentDir)
	if parent == "" {
		return CloneResult{Success: false, Code: "error", Message: "请选择存放仓库的本地父目录"}
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return CloneResult{Success: false, Code: "error", Message: "无法创建目标父目录：" + err.Error()}
	}

	dirName := strings.TrimSpace(folderName)
	if dirName == "" {
		dirName = SuggestRepoDirName(safeURL)
	}
	if dirName == "" || dirName == "." || dirName == ".." || strings.ContainsAny(dirName, `/\`) {
		return CloneResult{Success: false, Code: "error", Message: "无效的仓库文件夹名称：" + dirName}
	}

	targetPath := filepath.Join(parent, dirName)
	if info, statErr := os.Stat(targetPath); statErr == nil {
		if !info.IsDir() {
			return CloneResult{Success: false, Code: "error", Message: "目标路径已存在同名文件：" + targetPath}
		}
		entries, _ := os.ReadDir(targetPath)
		if len(entries) > 0 {
			return CloneResult{Success: false, Code: "error", Message: "目标目录已存在且非空，请修改文件夹名称或直接打开已有仓库"}
		}
	}

	args := []string{"clone", "--progress"}
	if br := strings.TrimSpace(branch); br != "" {
		if strings.HasPrefix(br, "-") {
			return CloneResult{Success: false, Code: "error", Message: "无效的分支名称：" + br}
		}
		args = append(args, "--branch", br)
	}
	args = append(args, "--", safeURL, targetPath)

	if onProgress != nil {
		onProgress(CloneProgressEvent{
			RepoURL:        safeURL,
			Stage:          "正在连接远端仓库...",
			Step:           1,
			Percent:        -1,
			OverallPercent: 3,
			Detail:         safeURL,
		})
	}

	var lastStage string
	var lastDetail string
	lastPercent := -2
	maxOverall := 3
	var stderrHandler func(string)
	if onProgress != nil {
		stderrHandler = func(line string) {
			ev, ok := ParseCloneProgressLine(safeURL, line)
			if !ok {
				return
			}
			if ev.OverallPercent < maxOverall {
				ev.OverallPercent = maxOverall
			} else {
				maxOverall = ev.OverallPercent
			}
			if ev.Stage == lastStage && ev.Percent == lastPercent && ev.Detail == lastDetail {
				return
			}
			lastStage = ev.Stage
			lastPercent = ev.Percent
			lastDetail = ev.Detail
			onProgress(ev)
		}
	}

	out, errOut, _, runErr := runGitWithTimeout(ctx, parent, CloneTimeout, nil, stderrHandler, args...)
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		return CloneResult{
			Success: false,
			Code:    code,
			Message: msg,
			Stdout:  strings.TrimSpace(out),
			Stderr:  strings.TrimSpace(errOut),
		}
	}

	root, valErr := ValidateRepoRoot(targetPath)
	if valErr == nil && root != "" {
		targetPath = root
	}
	if onProgress != nil {
		onProgress(CloneProgressEvent{
			RepoURL:        safeURL,
			Stage:          "克隆完成，正在打开仓库...",
			Step:           4,
			Percent:        100,
			OverallPercent: 100,
			Detail:         targetPath,
		})
	}
	return CloneResult{
		Success:  true,
		Message:  "克隆仓库成功",
		RepoPath: targetPath,
		Stdout:   strings.TrimSpace(out),
		Stderr:   strings.TrimSpace(errOut),
	}
}
