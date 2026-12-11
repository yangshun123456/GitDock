package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

const maxPreviewCommits = 50

// PreviewCommit summarizes a single commit displayed inside a push or merge confirmation dialog.
type PreviewCommit struct {
	Hash         string `json:"hash"`
	ShortHash    string `json:"shortHash"`
	Subject      string `json:"subject"`
	Author       string `json:"author"`
	RelativeTime string `json:"relativeTime"`
}

// PushPreview describes the exact target, command, pending commits, affected files, and risks before executing git push.
type PushPreview struct {
	CurrentBranch string          `json:"currentBranch"`
	TargetRemote  string          `json:"targetRemote"`
	TargetRef     string          `json:"targetRef"`
	Command       string          `json:"command"`
	IsNewUpstream bool            `json:"isNewUpstream"`
	BehindCount   int             `json:"behindCount"`
	TotalCommits  int             `json:"totalCommits"`
	Commits       []PreviewCommit `json:"commits"`
	Files         []ChangedFile   `json:"files"`
	Remotes       []string        `json:"remotes"`
	Warning       string          `json:"warning"`
	BlockedReason string          `json:"blockedReason"`
}

// MergePreview describes the source/target direction, merge strategy, incoming commits, and affected files before merging.
type MergePreview struct {
	SourceBranch  string          `json:"sourceBranch"`
	TargetBranch  string          `json:"targetBranch"`
	Command       string          `json:"command"`
	IsFastForward bool            `json:"isFastForward"`
	AlreadyMerged bool            `json:"alreadyMerged"`
	TotalCommits  int             `json:"totalCommits"`
	Commits       []PreviewCommit `json:"commits"`
	Files         []ChangedFile   `json:"files"`
	Warning       string          `json:"warning"`
	BlockedReason string          `json:"blockedReason"`
}

// PreviewPush inspects local commits, remote tracking state, and push command before running Push.
func PreviewPush(ctx context.Context, repoPath, remote string) (PushPreview, error) {
	st, err := parseStatus(ctx, repoPath)
	if err != nil {
		return PushPreview{}, err
	}

	remotes := listRemotes(ctx, repoPath)
	if remotes == nil {
		remotes = []string{}
	}

	prev := PushPreview{
		CurrentBranch: st.CurrentBranch,
		Commits:       []PreviewCommit{},
		Files:         []ChangedFile{},
		Remotes:       remotes,
	}

	if st.IsEmpty || st.IsDetached || st.CurrentBranch == "" {
		prev.BlockedReason = "当前处于游离 HEAD 或空仓库状态，无法推送分支"
		return prev, nil
	}

	if st.Upstream != "" {
		prev.IsNewUpstream = false
		prev.TargetRef = st.Upstream
		prev.TargetRemote = resolveBranchRemote(ctx, repoPath, st.CurrentBranch, st.Upstream)
		prev.Command = "git push"
		prev.BehindCount = st.Behind
		prev.TotalCommits, prev.Commits = listPreviewCommits(ctx, repoPath, maxPreviewCommits, st.Upstream+"..HEAD")
		if prev.TotalCommits > 0 {
			prev.Files = listPushPreviewFiles(ctx, repoPath, st.Upstream, prev.Commits, false)
		}

		if st.Behind > 0 {
			prev.Warning = fmt.Sprintf("本地分支落后远端 %d 个提交，直接推送可能被拒绝（建议先拉取或合并）", st.Behind)
		} else if prev.TotalCommits == 0 {
			prev.Warning = "当前本地分支与远端已同步，暂无新的本地提交需要推送"
		}
		return prev, nil
	}

	prev.IsNewUpstream = true
	if len(remotes) == 0 {
		prev.BlockedReason = "当前仓库尚未配置任何远端地址 (remote)，请先配置远端后再推送"
		return prev, nil
	}

	targetRemote := strings.TrimSpace(remote)
	if targetRemote == "" {
		targetRemote = pickDefaultRemote(remotes)
	} else if !containsString(remotes, targetRemote) {
		prev.BlockedReason = "找不到指定的远端仓库: " + targetRemote
		return prev, nil
	}

	prev.TargetRemote = targetRemote
	prev.TargetRef = targetRemote + "/" + st.CurrentBranch
	prev.Command = fmt.Sprintf("git push -u %s %s", quoteCmdArg(targetRemote), quoteCmdArg(st.CurrentBranch))

	remoteTrackingRef := "refs/remotes/" + targetRemote + "/" + st.CurrentBranch
	if _, _, _, verifyErr := RunGit(ctx, repoPath, "rev-parse", "--verify", remoteTrackingRef); verifyErr == nil {
		prev.TotalCommits, prev.Commits = listPreviewCommits(ctx, repoPath, maxPreviewCommits, prev.TargetRef+"..HEAD")
		prev.BehindCount = countLeftOnlyCommits(ctx, repoPath, prev.TargetRef, "HEAD")
		if prev.TotalCommits > 0 {
			prev.Files = listPushPreviewFiles(ctx, repoPath, prev.TargetRef, prev.Commits, false)
		}
	} else if hasRemoteRefs(ctx, repoPath, targetRemote) {
		prev.TotalCommits, prev.Commits = listPreviewCommits(ctx, repoPath, maxPreviewCommits, "HEAD", "--not", "--remotes="+targetRemote)
		if prev.TotalCommits > 0 {
			prev.Files = listPushPreviewFiles(ctx, repoPath, "", prev.Commits, false)
		}
	} else {
		prev.TotalCommits, prev.Commits = listPreviewCommits(ctx, repoPath, maxPreviewCommits, "HEAD")
		if prev.TotalCommits > 0 {
			prev.Files = listPushPreviewFiles(ctx, repoPath, "", prev.Commits, true)
		}
	}

	if prev.BehindCount > 0 {
		prev.Warning = fmt.Sprintf("远端同分支已有 %d 个未合入提交，推送前建议先拉取更新", prev.BehindCount)
	} else if prev.TotalCommits == 0 {
		prev.Warning = "当前暂无新增提交，将直接推送并关联该远端分支"
	}
	return prev, nil
}

// PreviewMerge inspects incoming commits, fast-forward possibility, and three-dot changed files before merging sourceBranch into HEAD.
func PreviewMerge(ctx context.Context, repoPath, sourceBranch string) (MergePreview, error) {
	sourceBranch = strings.TrimSpace(sourceBranch)
	st, err := parseStatus(ctx, repoPath)
	if err != nil {
		return MergePreview{}, err
	}

	targetBranch := st.CurrentBranch
	if st.IsDetached || targetBranch == "" {
		targetBranch = "HEAD (游离)"
	}

	prev := MergePreview{
		SourceBranch: sourceBranch,
		TargetBranch: targetBranch,
		Commits:      []PreviewCommit{},
		Files:        []ChangedFile{},
	}

	repoState := detectRepoState(ctx, repoPath, st.ConflictFiles)
	if repoState.Mode != "normal" {
		prev.BlockedReason = "当前存在未完成或冲突中的 Git 操作，请先解决冲突或中止后再合并"
		return prev, nil
	}
	if st.IsEmpty {
		prev.BlockedReason = "当前为空仓库，尚无基础提交可执行合并"
		return prev, nil
	}
	if sourceBranch == "" {
		prev.BlockedReason = "未指定要合并的源分支"
		return prev, nil
	}
	if !st.IsDetached && sourceBranch == st.CurrentBranch {
		prev.BlockedReason = "当前已在分支 " + sourceBranch + " 上，无法合并自身"
		return prev, nil
	}
	if _, _, _, verifyErr := RunGit(ctx, repoPath, "rev-parse", "--verify", sourceBranch+"^{commit}"); verifyErr != nil {
		prev.BlockedReason = "找不到源分支或提交引用: " + sourceBranch
		return prev, nil
	}

	prev.Command = "git merge " + quoteCmdArg(sourceBranch)

	if _, _, ancExit, ancErr := RunGit(ctx, repoPath, "merge-base", "--is-ancestor", sourceBranch, "HEAD"); ancErr == nil && ancExit == 0 {
		prev.AlreadyMerged = true
		prev.Warning = "源分支的提交已全部包含在当前分支中，无需重复合并"
		return prev, nil
	}

	if _, _, ffExit, ffErr := RunGit(ctx, repoPath, "merge-base", "--is-ancestor", "HEAD", sourceBranch); ffErr == nil && ffExit == 0 {
		prev.IsFastForward = true
	}

	prev.TotalCommits, prev.Commits = listPreviewCommits(ctx, repoPath, maxPreviewCommits, "HEAD.."+sourceBranch)

	// Three-dot diff (`HEAD...sourceBranch`) mirrors merge-base..sourceBranch so target-only edits are not misattributed.
	diffOut, _, _, diffErr := RunGit(ctx, repoPath, "diff", "--name-status", "-z", "HEAD..."+sourceBranch)
	if diffErr != nil {
		diffOut, _, _, diffErr = RunGit(ctx, repoPath, "diff", "--name-status", "-z", "HEAD", sourceBranch)
	}
	if diffErr == nil {
		prev.Files = parseNameStatusZ(diffOut)
	}

	if len(st.Changes) > 0 {
		prev.Warning = fmt.Sprintf("当前工作区有 %d 项未提交修改，若与合入文件重叠可能导致合并中断，建议先暂存或储藏", len(st.Changes))
	}
	return prev, nil
}

func listPushPreviewFiles(ctx context.Context, repoPath, baseRef string, commits []PreviewCommit, isFullBranch bool) []ChangedFile {
	if baseRef != "" {
		// Three-dot diff (`baseRef...HEAD`) shows exact net changes introduced on HEAD since merge-base with baseRef.
		if out, _, _, err := RunGit(ctx, repoPath, "diff", "--name-status", "-z", baseRef+"...HEAD"); err == nil {
			return parseNameStatusZ(out)
		}
		if out, _, _, err := RunGit(ctx, repoPath, "diff", "--name-status", "-z", baseRef, "HEAD"); err == nil {
			return parseNameStatusZ(out)
		}
	}

	if !isFullBranch && len(commits) > 0 {
		oldest := commits[len(commits)-1].Hash
		if _, _, _, err := RunGit(ctx, repoPath, "rev-parse", "--verify", "--quiet", oldest+"^"); err == nil {
			if out, _, _, dErr := RunGit(ctx, repoPath, "diff", "--name-status", "-z", oldest+"^", "HEAD"); dErr == nil {
				return parseNameStatusZ(out)
			}
		}
	}

	// Brand-new remote or root commit included: list all files in HEAD as added.
	out, _, _, err := RunGit(ctx, repoPath, "ls-tree", "-r", "--name-only", "-z", "HEAD")
	if err != nil || out == "" {
		return []ChangedFile{}
	}
	files := make([]ChangedFile, 0)
	for _, tok := range strings.Split(out, "\x00") {
		if tok == "" {
			continue
		}
		files = append(files, ChangedFile{
			Path:   tok,
			Status: "A",
		})
	}
	return files
}

func listPreviewCommits(ctx context.Context, repoPath string, limit int, revArgs ...string) (int, []PreviewCommit) {
	countArgs := append([]string{"rev-list", "--count"}, revArgs...)
	countOut, _, _, countErr := RunGit(ctx, repoPath, countArgs...)
	total := 0
	if countErr == nil {
		if n, parseErr := strconv.Atoi(strings.TrimSpace(countOut)); parseErr == nil {
			total = n
		}
	}

	logArgs := append([]string{"log", "--format=" + logFmt, fmt.Sprintf("-n%d", limit)}, revArgs...)
	logOut, _, _, logErr := RunGit(ctx, repoPath, logArgs...)
	if logErr != nil {
		return total, []PreviewCommit{}
	}
	nodes := parseLogRecords(logOut)
	commits := make([]PreviewCommit, 0, len(nodes))
	for _, n := range nodes {
		commits = append(commits, PreviewCommit{
			Hash:         n.Hash,
			ShortHash:    n.ShortHash,
			Subject:      n.Subject,
			Author:       n.Author,
			RelativeTime: n.RelativeTime,
		})
	}
	if total == 0 && len(commits) > 0 {
		total = len(commits)
	}
	return total, commits
}

func resolveBranchRemote(ctx context.Context, repoPath, branch, upstream string) string {
	if out, _, _, err := RunGit(ctx, repoPath, "config", "--get", "branch."+branch+".remote"); err == nil {
		if trimmed := strings.TrimSpace(out); trimmed != "" {
			return trimmed
		}
	}
	if idx := strings.IndexByte(upstream, '/'); idx > 0 {
		return upstream[:idx]
	}
	return ""
}

func pickDefaultRemote(remotes []string) string {
	for _, r := range remotes {
		if r == "origin" {
			return "origin"
		}
	}
	return remotes[0]
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func hasRemoteRefs(ctx context.Context, repoPath, remote string) bool {
	out, _, _, err := RunGit(ctx, repoPath, "for-each-ref", "--count=1", "refs/remotes/"+remote)
	return err == nil && strings.TrimSpace(out) != ""
}

func countLeftOnlyCommits(ctx context.Context, repoPath, leftRef, rightRef string) int {
	out, _, _, err := RunGit(ctx, repoPath, "rev-list", "--left-right", "--count", leftRef+"..."+rightRef)
	if err != nil {
		return 0
	}
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return 0
	}
	leftCount, _ := strconv.Atoi(fields[0])
	return leftCount
}

func quoteCmdArg(s string) string {
	if strings.ContainsAny(s, " \t\n\"'") {
		return fmt.Sprintf("%q", s)
	}
	return s
}
