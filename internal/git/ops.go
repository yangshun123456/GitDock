package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// PushProgressEvent describes real-time push progress parsed from `git push --progress`.
type PushProgressEvent struct {
	RepoPath string `json:"repoPath"`
	Stage    string `json:"stage"`
	Percent  int    `json:"percent"` // 0..100, or -1 for indeterminate
	Detail   string `json:"detail"`
	RawLine  string `json:"rawLine"`
}

var progressPercentRe = regexp.MustCompile(`(\d{1,3})%\s*(.*)`)

// ParsePushProgressLine converts a raw stderr line from `git push --progress` into a structured event.
func ParsePushProgressLine(repoPath, line string) (PushProgressEvent, bool) {
	clean := strings.TrimSpace(line)
	if clean == "" {
		return PushProgressEvent{}, false
	}

	ev := PushProgressEvent{
		RepoPath: repoPath,
		Percent:  -1,
		RawLine:  clean,
	}

	extractPct := func(rest string) (int, string) {
		m := progressPercentRe.FindStringSubmatch(rest)
		if len(m) >= 3 {
			pct, _ := strconv.Atoi(m[1])
			if pct > 100 {
				pct = 100
			}
			return pct, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), ", done."))
		}
		return -1, strings.TrimSpace(rest)
	}

	switch {
	case strings.HasPrefix(clean, "Enumerating objects:"):
		ev.Stage = "枚举待推送对象"
		rest := strings.TrimSpace(strings.TrimPrefix(clean, "Enumerating objects:"))
		if strings.Contains(rest, "done") {
			ev.Percent = 100
		}
		ev.Detail = rest
		return ev, true
	case strings.HasPrefix(clean, "Counting objects:"):
		ev.Stage = "计算对象数量"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Counting objects:"))
		return ev, true
	case strings.HasPrefix(clean, "Delta compression using"):
		ev.Stage = "准备增量压缩"
		ev.Detail = clean
		return ev, true
	case strings.HasPrefix(clean, "Compressing objects:"):
		ev.Stage = "压缩代码对象"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Compressing objects:"))
		return ev, true
	case strings.HasPrefix(clean, "Writing objects:"):
		ev.Stage = "正在上传数据"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "Writing objects:"))
		return ev, true
	case strings.HasPrefix(clean, "remote: Counting objects:"):
		ev.Stage = "远端计算对象"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Counting objects:"))
		return ev, true
	case strings.HasPrefix(clean, "remote: Compressing objects:"):
		ev.Stage = "远端压缩对象"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Compressing objects:"))
		return ev, true
	case strings.HasPrefix(clean, "remote: Resolving deltas:"):
		ev.Stage = "远端合并增量"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Resolving deltas:"))
		return ev, true
	case strings.HasPrefix(clean, "remote: Unpacking objects:"):
		ev.Stage = "远端解包对象"
		ev.Percent, ev.Detail = extractPct(strings.TrimPrefix(clean, "remote: Unpacking objects:"))
		return ev, true
	case strings.HasPrefix(clean, "To "):
		ev.Stage = "更新远端分支引用"
		ev.Percent = 100
		ev.Detail = strings.TrimSpace(strings.TrimPrefix(clean, "To "))
		return ev, true
	case strings.Contains(clean, "Everything up-to-date"):
		ev.Stage = "远端已是最新"
		ev.Percent = 100
		ev.Detail = "无需上传新对象"
		return ev, true
	default:
		return PushProgressEvent{}, false
	}
}

func opOK(msg, stdout, stderr string) OpResult {
	return OpResult{Success: true, Message: msg, Stdout: strings.TrimSpace(stdout), Stderr: strings.TrimSpace(stderr)}
}

func opErr(code, msg, stdout, stderr string) OpResult {
	return OpResult{Success: false, Code: code, Message: msg, Stdout: strings.TrimSpace(stdout), Stderr: strings.TrimSpace(stderr)}
}

func classifyGitError(stderr, stdout string) (string, string) {
	combined := strings.ToLower(stderr + "\n" + stdout)
	switch {
	case strings.Contains(combined, "authentication failed") ||
		strings.Contains(combined, "permission denied (publickey)") ||
		strings.Contains(combined, "host key verification failed") ||
		strings.Contains(combined, "could not read username") ||
		strings.Contains(combined, "could not read password") ||
		strings.Contains(combined, "terminal prompts disabled"):
		return "auth_required", "远端鉴权失败（可能需要输入密码/私钥口令或确认 SSH 主机指纹）"
	case strings.Contains(combined, "already checked out at") ||
		strings.Contains(combined, "already used by worktree at"):
		return "worktree_branch_in_use", "该分支已被其他 Worktree 检出，请直接切换到对应 Worktree"
	case strings.Contains(combined, "conflict") ||
		strings.Contains(combined, "merge conflict") ||
		strings.Contains(combined, "could not apply") && strings.Contains(combined, "after resolving"):
		return "conflict", "操作触发文件冲突，请在右侧冲突面板中解决后继续完成"
	case strings.Contains(combined, "non-fast-forward") ||
		strings.Contains(combined, "fetch first") ||
		strings.Contains(combined, "failed to push some refs") && strings.Contains(combined, "rejected"):
		return "non_fast_forward", "远端存在更新提交或本地已改写历史，普通推送被拒绝"
	case strings.Contains(combined, "no upstream branch") ||
		strings.Contains(combined, "has no upstream"):
		return "no_upstream", "当前分支尚未关联远端上游分支"
	case strings.Contains(combined, "your local changes") ||
		strings.Contains(combined, "would be overwritten"):
		return "dirty_worktree", "工作区存在未提交改动，可能会被覆盖，请先暂存、提交或储藏"
	default:
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		if msg == "" {
			msg = "Git 命令执行失败"
		}
		return "error", msg
	}
}

// StageFiles adds specified paths to the staging index.
func StageFiles(ctx context.Context, repoPath string, paths []string) OpResult {
	if len(paths) == 0 {
		return opOK("没有需要暂存的文件", "", "")
	}
	args := append([]string{"add", "--"}, paths...)
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已暂存所选文件", out, errOut)
}

// UnstageFiles removes specified paths from the staging index.
func UnstageFiles(ctx context.Context, repoPath string, paths []string) OpResult {
	if len(paths) == 0 {
		return opOK("没有需要取消暂存的文件", "", "")
	}
	// If HEAD doesn't exist yet (unborn repo), git reset HEAD fails; use git rm --cached -r
	_, _, _, headErr := RunGit(ctx, repoPath, "rev-parse", "--verify", "HEAD")
	var args []string
	if headErr != nil {
		args = append([]string{"rm", "--cached", "-r", "--"}, paths...)
	} else {
		args = append([]string{"reset", "-q", "HEAD", "--"}, paths...)
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已取消暂存", out, errOut)
}

// DiscardFiles discards working tree modifications for tracked files and deletes untracked files safely.
func DiscardFiles(ctx context.Context, repoPath string, paths []string) OpResult {
	if len(paths) == 0 {
		return opOK("没有需要丢弃的改动", "", "")
	}
	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		rootReal = filepath.Clean(repoPath)
	}

	var tracked []string
	for _, p := range paths {
		out, _, _, uErr := RunGit(ctx, repoPath, "ls-files", "--others", "--exclude-standard", "--", p)
		if uErr == nil && strings.TrimSpace(out) != "" {
			cleanRel := filepath.Clean(filepath.FromSlash(p))
			if cleanRel == "." || cleanRel == ".git" || strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
				return opErr("error", "拒绝越界删除路径: "+p, "", "")
			}
			target := filepath.Join(rootReal, cleanRel)
			rel, relErr := filepath.Rel(rootReal, target)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				return opErr("error", "拒绝越界删除路径: "+p, "", "")
			}
			if rmErr := os.RemoveAll(target); rmErr != nil {
				return opErr("error", "删除未跟踪文件失败: "+rmErr.Error(), "", "")
			}
		} else {
			tracked = append(tracked, p)
		}
	}

	if len(tracked) > 0 {
		args := append([]string{"checkout", "--"}, tracked...)
		out, errOut, _, err := RunGit(ctx, repoPath, args...)
		if err != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
	}
	return opOK("已丢弃所选改动", "", "")
}

// Commit creates a new commit or amends the last commit with staged changes.
func Commit(ctx context.Context, repoPath, summary, description string, amend bool) OpResult {
	summary = strings.TrimSpace(summary)
	if summary == "" && !amend {
		return opErr("error", "请填写提交标题", "", "")
	}
	args := []string{"commit"}
	if amend {
		args = append(args, "--amend")
	}
	if summary != "" {
		args = append(args, "-m", summary)
		if desc := strings.TrimSpace(description); desc != "" {
			args = append(args, "-m", desc)
		}
	} else {
		args = append(args, "--no-edit")
	}

	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	if amend {
		return opOK("已修补上次提交", out, errOut)
	}
	return opOK("提交成功", out, errOut)
}

// UndoLastCommitSoft executes git reset --soft HEAD~1 when HEAD has a parent commit.
func UndoLastCommitSoft(ctx context.Context, repoPath string) OpResult {
	if _, _, _, err := RunGit(ctx, repoPath, "rev-parse", "--verify", "HEAD~1"); err != nil {
		return opErr("error", "当前为首个提交或仓库为空，无法软撤销上一次提交", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "reset", "--soft", "HEAD~1")
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已软撤销上次提交，改动保留在暂存区", out, errOut)
}

// CheckoutBranch switches HEAD to the target branch.
func CheckoutBranch(ctx context.Context, repoPath, branch string) OpResult {
	out, errOut, _, err := RunGit(ctx, repoPath, "checkout", branch)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已切换到分支 "+branch, out, errOut)
}

// CreateBranch creates and checks out a new local branch from startPoint (or HEAD when empty).
func CreateBranch(ctx context.Context, repoPath, name, startPoint string) OpResult {
	name = strings.TrimSpace(name)
	if name == "" {
		return opErr("error", "分支名称不能为空", "", "")
	}
	args := []string{"checkout", "-b", name}
	if strings.TrimSpace(startPoint) != "" {
		args = append(args, strings.TrimSpace(startPoint))
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已创建并切换到分支 "+name, out, errOut)
}

// DeleteBranch deletes a local branch.
func DeleteBranch(ctx context.Context, repoPath, name string, force bool) OpResult {
	flag := "-d"
	if force {
		flag = "-D"
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "branch", flag, name)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已删除本地分支 "+name, out, errOut)
}

// RenameBranch renames an existing local branch from oldName to newName.
func RenameBranch(ctx context.Context, repoPath, oldName, newName string) OpResult {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || strings.HasPrefix(oldName, "-") || strings.HasPrefix(newName, "-") {
		return opErr("error", "请输入有效的分支名称", "", "")
	}
	if oldName == newName {
		return opOK("分支名称未发生变化", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "branch", "-m", "--", oldName, newName)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已将分支 "+oldName+" 重命名为 "+newName, out, errOut)
}

// RebaseBranch rebases the current branch onto targetBranch, surfacing conflict state if rebase pauses.
func RebaseBranch(ctx context.Context, repoPath, targetBranch string) OpResult {
	target := strings.TrimSpace(targetBranch)
	if target == "" || strings.HasPrefix(target, "-") {
		return opErr("error", "无效的变基目标分支", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "rebase", target)
	if err != nil {
		st := detectRepoState(ctx, repoPath, nil)
		if st.Mode == "rebasing" {
			return opErr("conflict", "变基到 "+target+" 时出现冲突，请在冲突解决器中处理后继续", out, errOut)
		}
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已将当前分支变基到 "+target, out, errOut)
}

// CheckoutRemoteBranch checks out a remote-tracking branch (e.g. origin/develop) as a local branch.
// If the matching local branch already exists, it switches to it; otherwise it creates a tracking branch.
func CheckoutRemoteBranch(ctx context.Context, repoPath, remoteRef string) OpResult {
	ref := strings.TrimSpace(remoteRef)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return opErr("error", "无效的远端分支引用", "", "")
	}
	slashIdx := strings.Index(ref, "/")
	if slashIdx <= 0 || slashIdx >= len(ref)-1 {
		return opErr("error", "远端分支格式无效: "+ref, "", "")
	}
	localName := strings.TrimSpace(ref[slashIdx+1:])
	if localName == "" || strings.HasPrefix(localName, "-") {
		return opErr("error", "无法推导有效的本地分支名", "", "")
	}

	if _, _, _, existsErr := RunGit(ctx, repoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+localName); existsErr == nil {
		out, errOut, _, err := RunGit(ctx, repoPath, "checkout", localName)
		if err != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
		return opOK("本地分支 "+localName+" 已存在，已直接切换过去", out, errOut)
	}

	out, errOut, _, err := RunGit(ctx, repoPath, "checkout", "--track", "-b", localName, ref)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已基于 "+ref+" 检出本地追踪分支 "+localName, out, errOut)
}

// DeleteRemoteBranch deletes a branch on its remote (e.g. origin/feat/demo -> git push origin --delete feat/demo).
func DeleteRemoteBranch(ctx context.Context, repoPath, remoteRef string) OpResult {
	ref := strings.TrimSpace(remoteRef)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return opErr("error", "无效的远端分支引用", "", "")
	}
	slashIdx := strings.Index(ref, "/")
	if slashIdx <= 0 || slashIdx >= len(ref)-1 {
		return opErr("error", "远端分支格式无效: "+ref, "", "")
	}
	remoteName := strings.TrimSpace(ref[:slashIdx])
	branchName := strings.TrimSpace(ref[slashIdx+1:])
	if remoteName == "" || branchName == "" || strings.HasPrefix(remoteName, "-") || strings.HasPrefix(branchName, "-") {
		return opErr("error", "远端或分支名不合法", "", "")
	}
	out, errOut, _, err := RunGitRemote(ctx, repoPath, "push", remoteName, "--delete", branchName)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已删除远端分支 "+ref, out, errOut)
}

func resolveTargetRemote(ctx context.Context, repoPath, remote string) (string, bool) {
	if r := strings.TrimSpace(remote); r != "" && !strings.HasPrefix(r, "-") {
		return r, true
	}
	remotes := listRemotes(ctx, repoPath)
	if len(remotes) == 0 {
		return "", false
	}
	for _, r := range remotes {
		if r == "origin" {
			return "origin", true
		}
	}
	return remotes[0], true
}

// CreateTag creates a lightweight or annotated tag on target (or HEAD when empty).
func CreateTag(ctx context.Context, repoPath, name, target, message string) OpResult {
	name = strings.TrimSpace(name)
	target = strings.TrimSpace(target)
	message = strings.TrimSpace(message)
	if name == "" || strings.HasPrefix(name, "-") {
		return opErr("error", "请输入有效的标签名称", "", "")
	}
	if strings.HasPrefix(target, "-") {
		return opErr("error", "无效的标签目标引用", "", "")
	}
	args := []string{"tag"}
	if message != "" {
		args = append(args, "-a", name, "-m", message)
	} else {
		args = append(args, name)
	}
	if target != "" {
		args = append(args, target)
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已创建标签 "+name, out, errOut)
}

// PushTag pushes a single tag to the selected remote (defaults to origin or first configured remote).
func PushTag(ctx context.Context, repoPath, name, remote string) OpResult {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") {
		return opErr("error", "无效的标签名称", "", "")
	}
	targetRemote, ok := resolveTargetRemote(ctx, repoPath, remote)
	if !ok {
		return opErr("no_upstream", "当前仓库尚未配置任何远端地址 (remote)", "", "")
	}
	out, errOut, _, err := RunGitRemote(ctx, repoPath, "push", targetRemote, "refs/tags/"+name)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已推送标签 "+name+" 到 "+targetRemote, out, errOut)
}

// DeleteTag deletes a local tag and optionally removes it from the remote as well.
func DeleteTag(ctx context.Context, repoPath, name string, deleteRemote bool, remote string) OpResult {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") {
		return opErr("error", "无效的标签名称", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "tag", "-d", name)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	if !deleteRemote {
		return opOK("已删除本地标签 "+name, out, errOut)
	}
	targetRemote, ok := resolveTargetRemote(ctx, repoPath, remote)
	if !ok {
		return opOK("已删除本地标签 "+name+"（当前无远端仓库可同步删除）", out, errOut)
	}
	rOut, rErr, _, pushErr := RunGitRemote(ctx, repoPath, "push", targetRemote, ":refs/tags/"+name)
	if pushErr != nil {
		code, msg := classifyGitError(rErr, rOut)
		return opErr(code, "已删除本地标签，但删除远端标签失败："+msg, rOut, rErr)
	}
	return opOK("已删除本地及远端 ("+targetRemote+") 标签 "+name, rOut, rErr)
}

// MergeBranch merges sourceBranch into the current branch, surfacing conflict state on merge conflicts.
func MergeBranch(ctx context.Context, repoPath, sourceBranch string) OpResult {
	return MergeBranchWithMode(ctx, repoPath, sourceBranch, false)
}

// MergeBranchWithMode merges sourceBranch into the current branch, optionally passing --no-ff to always create a merge commit.
func MergeBranchWithMode(ctx context.Context, repoPath, sourceBranch string, noFF bool) OpResult {
	args := []string{"merge"}
	if noFF {
		args = append(args, "--no-ff", "--no-edit")
	}
	args = append(args, sourceBranch)
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		st := detectRepoState(ctx, repoPath, nil)
		if st.Mode == "merging" {
			return opErr("conflict", "合并 "+sourceBranch+" 时出现冲突，请解决冲突文件后继续", out, errOut)
		}
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	if noFF {
		return opOK("已合并分支 "+sourceBranch+"（已保留合并记录）", out, errOut)
	}
	return opOK("已合并分支 "+sourceBranch, out, errOut)
}

// ContinueOperation completes an in-progress merge, cherry-pick, or rebase.
func ContinueOperation(ctx context.Context, repoPath, message string) OpResult {
	st := detectRepoState(ctx, repoPath, nil)
	switch st.Mode {
	case "merging":
		args := []string{"commit"}
		if msg := strings.TrimSpace(message); msg != "" {
			args = append(args, "-m", msg)
		} else {
			args = append(args, "--no-edit")
		}
		out, errOut, _, err := RunGit(ctx, repoPath, args...)
		if err != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
		return opOK("已完成合并提交", out, errOut)
	case "cherry-picking":
		out, errOut, _, err := runGitWithTimeout(ctx, repoPath, LocalTimeout, []string{"GIT_EDITOR=true"}, nil, "cherry-pick", "--continue")
		if err != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
		return opOK("已完成拣选提交", out, errOut)
	case "rebasing":
		out, errOut, _, err := runGitWithTimeout(ctx, repoPath, LocalTimeout, []string{"GIT_EDITOR=true"}, nil, "rebase", "--continue")
		if err != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
		return opOK("已完成变基操作", out, errOut)
	default:
		return opErr("error", "当前没有进行中的合并、拣选或变基操作", "", "")
	}
}

// AbortOperation aborts an in-progress merge, cherry-pick, or rebase.
func AbortOperation(ctx context.Context, repoPath string) OpResult {
	st := detectRepoState(ctx, repoPath, nil)
	var args []string
	switch st.Mode {
	case "merging":
		args = []string{"merge", "--abort"}
	case "cherry-picking":
		args = []string{"cherry-pick", "--abort"}
	case "rebasing":
		args = []string{"rebase", "--abort"}
	default:
		return opErr("error", "当前没有可中止的操作", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已中止当前冲突操作并恢复原状", out, errOut)
}

// Fetch runs git fetch --all --prune.
func Fetch(ctx context.Context, repoPath string) OpResult {
	out, errOut, _, err := RunGitRemote(ctx, repoPath, "fetch", "--all", "--prune")
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已抓取最新远端状态", out, errOut)
}

// Pull runs git pull with the selected strategy: default | ff-only | rebase | merge.
func Pull(ctx context.Context, repoPath, strategy string) OpResult {
	args := []string{"pull"}
	switch strategy {
	case "ff-only":
		args = append(args, "--ff-only")
	case "rebase":
		args = append(args, "--rebase")
	case "merge":
		args = append(args, "--no-rebase")
	}
	out, errOut, _, err := RunGitRemote(ctx, repoPath, args...)
	if err != nil {
		st := detectRepoState(ctx, repoPath, nil)
		if st.Mode != "normal" {
			return opErr("conflict", "拉取合并时出现冲突，请在右侧冲突面板解决后继续", out, errOut)
		}
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("拉取更新完成", out, errOut)
}

// Push pushes current branch commits, auto-setting upstream when missing or using --force-with-lease when requested.
func Push(ctx context.Context, repoPath, remote string, forceWithLease bool) OpResult {
	return PushWithProgress(ctx, repoPath, remote, forceWithLease, nil)
}

// PushWithProgress runs `git push --progress` and emits structured progress updates via onProgress.
func PushWithProgress(ctx context.Context, repoPath, remote string, forceWithLease bool, onProgress func(PushProgressEvent)) OpResult {
	st, err := parseStatus(ctx, repoPath)
	if err != nil {
		return opErr("error", "读取仓库分支状态失败: "+err.Error(), "", "")
	}
	if st.IsDetached || st.IsEmpty || st.CurrentBranch == "" {
		return opErr("error", "当前处于游离 HEAD 或空仓库状态，无法推送分支", "", "")
	}

	args := []string{"push", "--progress"}
	if forceWithLease {
		args = append(args, "--force-with-lease")
	}

	if st.Upstream == "" {
		targetRemote := strings.TrimSpace(remote)
		if targetRemote == "" {
			remotes := listRemotes(ctx, repoPath)
			if len(remotes) == 0 {
				return opErr("no_upstream", "当前仓库尚未配置任何远端地址 (remote)", "", "")
			}
			targetRemote = remotes[0]
			for _, r := range remotes {
				if r == "origin" {
					targetRemote = "origin"
					break
				}
			}
		}
		args = append(args, "-u", targetRemote, st.CurrentBranch)
	}

	if onProgress != nil {
		onProgress(PushProgressEvent{
			RepoPath: repoPath,
			Stage:    "正在连接远端仓库...",
			Percent:  -1,
			Detail:   "准备推送对象与校验远端引用",
		})
	}

	var lastStage string
	lastPercent := -2
	var stderrHandler func(string)
	if onProgress != nil {
		stderrHandler = func(line string) {
			ev, ok := ParsePushProgressLine(repoPath, line)
			if !ok {
				return
			}
			if ev.Stage == lastStage && ev.Percent == lastPercent && ev.Detail == "" {
				return
			}
			lastStage = ev.Stage
			lastPercent = ev.Percent
			onProgress(ev)
		}
	}

	out, errOut, _, err := RunGitRemoteStream(ctx, repoPath, stderrHandler, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	if onProgress != nil {
		onProgress(PushProgressEvent{
			RepoPath: repoPath,
			Stage:    "推送完成",
			Percent:  100,
			Detail:   "远端分支已更新",
		})
	}
	return opOK("推送成功", out, errOut)
}

// StashPush saves working tree and staged changes into a new stash entry.
func StashPush(ctx context.Context, repoPath, message string) OpResult {
	args := []string{"stash", "push", "-u"}
	if msg := strings.TrimSpace(message); msg != "" {
		args = append(args, "-m", msg)
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	if strings.Contains(out, "No local changes to save") {
		return opErr("error", "当前工作区没有可储藏的本地改动", out, errOut)
	}
	return opOK("已储藏当前改动", out, errOut)
}

// StashPop applies and removes the specified stash (or latest when empty).
func StashPop(ctx context.Context, repoPath, stashRef string) OpResult {
	args := []string{"stash", "pop"}
	if strings.TrimSpace(stashRef) != "" {
		args = append(args, strings.TrimSpace(stashRef))
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已弹出储藏记录", out, errOut)
}

// StashApply applies the specified stash onto the working tree without dropping it.
func StashApply(ctx context.Context, repoPath, stashRef string) OpResult {
	args := []string{"stash", "apply"}
	if strings.TrimSpace(stashRef) != "" {
		args = append(args, strings.TrimSpace(stashRef))
	}
	out, errOut, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已应用储藏记录（储藏仍保留）", out, errOut)
}

// StashDrop removes the specified stash entry.
func StashDrop(ctx context.Context, repoPath, stashRef string) OpResult {
	ref := strings.TrimSpace(stashRef)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return opErr("error", "无效的储藏引用", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "stash", "drop", ref)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已删除储藏记录 "+ref, out, errOut)
}

// GetStashFiles returns tracked and untracked files saved in a given stash reference (e.g. stash@{0}).
func GetStashFiles(ctx context.Context, repoPath, stashRef string) ([]ChangedFile, error) {
	ref := strings.TrimSpace(stashRef)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return nil, errors.New("无效的储藏引用")
	}

	out, _, _, err := RunGit(ctx, repoPath, "diff", "--name-status", "-z", ref+"^1", ref)
	if err != nil {
		return nil, err
	}
	files := parseNameStatusZ(out)
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		seen[f.Path] = struct{}{}
	}

	// Include untracked files saved via `git stash push -u` (stored in the 3rd parent commit ref^3).
	if _, _, _, uErr := RunGit(ctx, repoPath, "rev-parse", "--verify", "--quiet", ref+"^3"); uErr == nil {
		uOut, _, _, lsErr := RunGit(ctx, repoPath, "ls-tree", "-r", "--name-only", "-z", ref+"^3")
		if lsErr == nil && uOut != "" {
			for _, tok := range strings.Split(uOut, "\x00") {
				if tok == "" {
					continue
				}
				if _, ok := seen[tok]; ok {
					continue
				}
				seen[tok] = struct{}{}
				files = append(files, ChangedFile{
					Path:   tok,
					Status: "??",
				})
			}
		}
	}

	return files, nil
}

// CherryPick applies a specific commit onto current HEAD.
func CherryPick(ctx context.Context, repoPath, hash string) OpResult {
	out, errOut, _, err := RunGit(ctx, repoPath, "cherry-pick", hash)
	if err != nil {
		st := detectRepoState(ctx, repoPath, nil)
		if st.Mode == "cherry-picking" {
			return opErr("conflict", "拣选提交 "+hash+" 时出现冲突，请解决冲突后继续", out, errOut)
		}
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已拣选提交 "+hash, out, errOut)
}

// ResetToCommit resets the current branch HEAD to a target commit with soft, mixed, or hard mode.
func ResetToCommit(ctx context.Context, repoPath, hash, mode string) OpResult {
	target := strings.TrimSpace(hash)
	if target == "" || strings.HasPrefix(target, "-") {
		return opErr("error", "无效的目标提交哈希", "", "")
	}
	var flag, label string
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "soft":
		flag = "--soft"
		label = "软回退（改动保留在暂存区）"
	case "mixed", "":
		flag = "--mixed"
		label = "混合回退（改动保留在工作区）"
	case "hard":
		flag = "--hard"
		label = "硬回退（工作区与暂存区已完全重置）"
	default:
		return opErr("error", "不支持的回退模式: "+mode, "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "reset", flag, target)
	if err != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	short := target
	if len(short) > 7 {
		short = short[:7]
	}
	return opOK("已将当前分支"+label+"到 "+short, out, errOut)
}

// RevertCommit creates a new commit that reverses the changes introduced by hash.
func RevertCommit(ctx context.Context, repoPath, hash string) OpResult {
	target := strings.TrimSpace(hash)
	if target == "" || strings.HasPrefix(target, "-") {
		return opErr("error", "无效的目标提交哈希", "", "")
	}
	out, errOut, _, err := RunGit(ctx, repoPath, "revert", "--no-edit", target)
	if err != nil {
		st := detectRepoState(ctx, repoPath, nil)
		if len(st.ConflictFiles) > 0 {
			return opErr("conflict", "撤销提交 "+target+" 时出现冲突，请解决冲突后继续", out, errOut)
		}
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	short := target
	if len(short) > 7 {
		short = short[:7]
	}
	return opOK("已生成反向提交以撤销 "+short, out, errOut)
}
