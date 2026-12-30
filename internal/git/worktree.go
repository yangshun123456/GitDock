package git

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	errBareRepoUnsupported = "暂不支持 bare 裸仓库 Worktree 布局"
	maxEnvFileSize         = 1 << 20 // 1 MiB
)

// NormalizePath returns a cleaned absolute path, resolving symlinks when available for reliable comparison.
func NormalizePath(p string) string {
	cleaned := strings.TrimSpace(p)
	if cleaned == "" {
		return ""
	}
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		abs = filepath.Clean(cleaned)
	} else {
		abs = filepath.Clean(abs)
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(realPath)
	}
	return abs
}

// SanitizeWorktreeDirName converts a valid branch name into a flat sibling directory name (replacing "/" with "-").
// It rejects empty strings, leading dashes, absolute paths, backslashes, traversal segments, and illegal filename chars.
func SanitizeWorktreeDirName(branch string) (string, error) {
	b := strings.TrimSpace(branch)
	if b == "" {
		return "", errors.New("分支名称不能为空")
	}
	if strings.HasPrefix(b, "-") {
		return "", errors.New("分支名称不能以 - 开头")
	}
	if strings.HasPrefix(b, "/") || strings.HasPrefix(b, `\`) || filepath.IsAbs(b) {
		return "", errors.New("分支名称不能为绝对路径")
	}
	if strings.Contains(b, `\`) {
		return "", errors.New("分支名称不能包含反斜杠")
	}
	segments := strings.Split(b, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("分支名称包含非法路径片段")
		}
	}
	name := strings.ReplaceAll(b, "/", "-")
	if name == "" || name == "." || name == ".." {
		return "", errors.New("分支名称无法映射为有效目录名")
	}
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`:*?"<>|`, r) {
			return "", errors.New("分支名称包含非法目录字符")
		}
	}
	return name, nil
}

// DefaultWorktreeTargetPath computes the default target path for a branch worktree:
// <mainParent>/<mainName>.worktrees/<sanitizedBranch>.
func DefaultWorktreeTargetPath(mainRepoPath, branch string) (string, error) {
	rawMain := strings.TrimSpace(mainRepoPath)
	if rawMain == "" {
		return "", errors.New("主仓库路径不能为空")
	}
	dirName, err := SanitizeWorktreeDirName(branch)
	if err != nil {
		return "", err
	}
	cleanMain := filepath.Clean(rawMain)
	if !filepath.IsAbs(cleanMain) {
		if abs, absErr := filepath.Abs(cleanMain); absErr == nil {
			cleanMain = filepath.Clean(abs)
		}
	}
	mainName := filepath.Base(cleanMain)
	if mainName == "" || mainName == "." || mainName == string(filepath.Separator) {
		return "", errors.New("无法解析主仓库目录名")
	}
	mainParent := filepath.Dir(cleanMain)
	return filepath.Join(mainParent, mainName+".worktrees", dirName), nil
}

func validateWorktreeTargetPath(targetPath string) (string, error) {
	raw := strings.TrimSpace(targetPath)
	if raw == "" {
		return "", errors.New("目标目录路径不能为空")
	}
	for _, seg := range strings.Split(strings.ReplaceAll(raw, `\`, "/"), "/") {
		if seg == ".." {
			return "", errors.New("目标目录路径不允许包含 .. 路径穿越")
		}
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", errors.New("无法解析目标目录路径: " + err.Error())
	}
	abs = filepath.Clean(abs)

	info, statErr := os.Lstat(abs)
	if statErr == nil {
		if !info.IsDir() {
			return "", errors.New("目标路径已存在且不是文件夹")
		}
		entries, readErr := os.ReadDir(abs)
		if readErr != nil {
			return "", errors.New("无法读取目标目录: " + readErr.Error())
		}
		if len(entries) > 0 {
			return "", errors.New("目标目录已存在且非空，请选择其他目录")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", errors.New("无法访问目标路径: " + statErr.Error())
	}
	return abs, nil
}

type parsedWorktreeBlock struct {
	info   WorktreeInfo
	isBare bool
}

func parseWorktreeListPorcelain(out string) []parsedWorktreeBlock {
	normalized := strings.ReplaceAll(out, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	blocks := make([]parsedWorktreeBlock, 0)
	var cur *parsedWorktreeBlock
	flush := func() {
		if cur != nil && cur.info.Path != "" {
			blocks = append(blocks, *cur)
		}
		cur = nil
	}

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if cur == nil {
			cur = &parsedWorktreeBlock{}
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur.info.Path = filepath.FromSlash(strings.TrimPrefix(line, "worktree "))
		case strings.HasPrefix(line, "HEAD "):
			cur.info.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.info.BranchRef = ref
			cur.info.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "detached":
			cur.info.IsDetached = true
		case line == "bare":
			cur.isBare = true
		case line == "locked":
			cur.info.IsLocked = true
		case strings.HasPrefix(line, "locked "):
			cur.info.IsLocked = true
			cur.info.LockReason = strings.TrimPrefix(line, "locked ")
		case line == "prunable":
			cur.info.IsPrunable = true
		case strings.HasPrefix(line, "prunable "):
			cur.info.IsPrunable = true
			cur.info.PruneReason = strings.TrimPrefix(line, "prunable ")
		}
	}
	flush()
	return blocks
}

// ListWorktrees parses `git worktree list --porcelain` and returns all worktrees plus the main repo path.
// Bare repository layouts are explicitly rejected.
func ListWorktrees(ctx context.Context, repoPath string) ([]WorktreeInfo, string, error) {
	cleaned := strings.TrimSpace(repoPath)
	if cleaned == "" {
		return nil, "", errors.New("仓库路径不能为空")
	}
	out, stderr, _, err := RunGit(ctx, cleaned, "worktree", "list", "--porcelain")
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return nil, "", errors.New(msg)
	}

	blocks := parseWorktreeListPorcelain(out)
	if len(blocks) == 0 {
		return []WorktreeInfo{}, "", nil
	}
	if blocks[0].isBare {
		return nil, "", errors.New(errBareRepoUnsupported)
	}

	currentNorm := NormalizePath(cleaned)
	if topOut, _, _, topErr := RunGit(ctx, cleaned, "rev-parse", "--show-toplevel"); topErr == nil {
		if top := strings.TrimSpace(topOut); top != "" {
			currentNorm = NormalizePath(top)
		}
	}

	list := make([]WorktreeInfo, len(blocks))
	for i, blk := range blocks {
		info := blk.info
		info.IsMain = i == 0
		info.IsCurrent = NormalizePath(info.Path) == currentNorm
		list[i] = info
	}
	return list, list[0].Path, nil
}

// ResolveMainRepoPath resolves the main worktree path for any worktree belonging to a normal repository.
func ResolveMainRepoPath(ctx context.Context, repoPath string) (string, error) {
	_, mainRepoPath, err := ListWorktrees(ctx, repoPath)
	if err != nil {
		return "", err
	}
	return mainRepoPath, nil
}

func findWorktreeByPath(list []WorktreeInfo, targetPath string) (WorktreeInfo, bool) {
	targetNorm := NormalizePath(targetPath)
	for _, wt := range list {
		if NormalizePath(wt.Path) == targetNorm {
			return wt, true
		}
	}
	return WorktreeInfo{}, false
}

// CreateWorktree creates a linked worktree in one of three modes:
// "new-branch", "existing-local", or "remote-tracking".
func CreateWorktree(ctx context.Context, req WorktreeCreateRequest) WorktreeCreateResult {
	res := WorktreeCreateResult{
		CopiedEnvFiles: []string{},
	}

	_, mainRepoPath, err := ListWorktrees(ctx, req.RepoPath)
	if err != nil {
		res.Result = opErr("error", err.Error(), "", "")
		return res
	}

	mode := strings.TrimSpace(req.Mode)
	branchName := strings.TrimSpace(req.BranchName)
	startPoint := strings.TrimSpace(req.StartPoint)
	if strings.HasPrefix(branchName, "-") {
		res.Result = opErr("error", "分支名称不能以 - 开头", "", "")
		return res
	}
	if strings.HasPrefix(startPoint, "-") {
		res.Result = opErr("error", "起点引用不能以 - 开头", "", "")
		return res
	}

	var args []string
	finalBranch := branchName
	switch mode {
	case "new-branch":
		if branchName == "" {
			res.Result = opErr("error", "请输入新分支名称", "", "")
			return res
		}
	case "existing-local":
		if branchName == "" {
			res.Result = opErr("error", "请选择要检出的本地分支", "", "")
			return res
		}
	case "remote-tracking":
		remoteRef := startPoint
		if remoteRef == "" && strings.Contains(branchName, "/") {
			remoteRef = branchName
			branchName = ""
		}
		if remoteRef == "" {
			res.Result = opErr("error", "请选择远端追踪分支引用", "", "")
			return res
		}
		if branchName == "" {
			slashIdx := strings.Index(remoteRef, "/")
			if slashIdx <= 0 || slashIdx >= len(remoteRef)-1 {
				res.Result = opErr("error", "远端分支引用格式无效: "+remoteRef, "", "")
				return res
			}
			branchName = strings.TrimSpace(remoteRef[slashIdx+1:])
		}
		if branchName == "" || strings.HasPrefix(branchName, "-") {
			res.Result = opErr("error", "无法推导有效的本地分支名", "", "")
			return res
		}
		finalBranch = branchName
		if _, _, _, existsErr := RunGit(ctx, mainRepoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+finalBranch); existsErr == nil {
			res.Result = opErr("error", "本地同名分支 "+finalBranch+" 已存在，请改用「检出已有分支」", "", "")
			return res
		}
		startPoint = remoteRef
	default:
		res.Result = opErr("error", "不支持的 Worktree 创建模式: "+mode, "", "")
		return res
	}

	rawTarget := strings.TrimSpace(req.TargetPath)
	if rawTarget == "" {
		rawTarget, err = DefaultWorktreeTargetPath(mainRepoPath, finalBranch)
		if err != nil {
			res.Result = opErr("error", err.Error(), "", "")
			return res
		}
	}
	targetAbs, err := validateWorktreeTargetPath(rawTarget)
	if err != nil {
		res.Result = opErr("error", err.Error(), "", "")
		return res
	}

	switch mode {
	case "new-branch":
		args = []string{"worktree", "add", "-b", finalBranch, targetAbs}
		if startPoint != "" {
			args = append(args, startPoint)
		}
	case "existing-local":
		args = []string{"worktree", "add", targetAbs, finalBranch}
	case "remote-tracking":
		args = []string{"worktree", "add", "--track", "-b", finalBranch, targetAbs, startPoint}
	}

	out, errOut, _, runErr := RunGit(ctx, mainRepoPath, args...)
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		res.Result = opErr(code, msg, out, errOut)
		return res
	}

	res.Path = targetAbs
	res.Branch = finalBranch
	msg := "已创建 Worktree：" + finalBranch
	if req.CopyEnvFiles {
		copied, copyErr := copyRootEnvFiles(mainRepoPath, targetAbs)
		res.CopiedEnvFiles = copied
		if copyErr != nil {
			msg += "（部分 .env 文件复制失败：" + copyErr.Error() + "）"
		}
	}
	res.Result = opOK(msg, out, errOut)
	return res
}

func copyRootEnvFiles(mainRepoPath, targetPath string) ([]string, error) {
	entries, err := os.ReadDir(mainRepoPath)
	if err != nil {
		return []string{}, err
	}
	copied := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if name != ".env" && !strings.HasPrefix(name, ".env.") {
			continue
		}
		srcPath := filepath.Join(mainRepoPath, name)
		info, lstatErr := os.Lstat(srcPath)
		if lstatErr != nil {
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > maxEnvFileSize {
			continue
		}
		dstPath := filepath.Join(targetPath, name)
		if _, dstErr := os.Lstat(dstPath); dstErr == nil {
			continue
		}
		if copyErr := copyRegularFileNoOverwrite(srcPath, dstPath, info.Mode().Perm()); copyErr != nil {
			if errors.Is(copyErr, os.ErrExist) {
				continue
			}
			return copied, copyErr
		}
		copied = append(copied, name)
	}
	return copied, nil
}

func copyRegularFileNoOverwrite(srcPath, dstPath string, perm os.FileMode) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	return nil
}

func detectProtectedBranches(ctx context.Context, mainRepoPath string, worktrees []WorktreeInfo) map[string]struct{} {
	protected := map[string]struct{}{
		"main":   {},
		"master": {},
	}
	if out, _, _, err := RunGit(ctx, mainRepoPath, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		sym := strings.TrimSpace(out)
		if strings.HasPrefix(sym, "origin/") {
			short := strings.TrimSpace(strings.TrimPrefix(sym, "origin/"))
			if short != "" && short != "HEAD" {
				protected[short] = struct{}{}
			}
		}
	}
	if len(worktrees) > 0 && !worktrees[0].IsDetached && worktrees[0].Branch != "" {
		protected[worktrees[0].Branch] = struct{}{}
	}
	return protected
}

// InspectWorktreeRemoval gathers working tree dirtiness, merge status, and branch protection info before removing a worktree.
func InspectWorktreeRemoval(ctx context.Context, mainRepoPath, targetPath string) (WorktreeStatusSummary, error) {
	summary := WorktreeStatusSummary{}
	wts, resolvedMain, err := ListWorktrees(ctx, mainRepoPath)
	if err != nil {
		return summary, err
	}
	if strings.TrimSpace(targetPath) == "" {
		return summary, errors.New("目标 Worktree 路径不能为空")
	}

	wt, ok := findWorktreeByPath(wts, targetPath)
	if !ok {
		return summary, errors.New("未在当前仓库的 Worktree 列表中找到目标路径")
	}

	if info, statErr := os.Stat(wt.Path); statErr == nil && info.IsDir() {
		summary.Exists = true
		out, errOut, _, stErr := RunGit(ctx, wt.Path, "status", "--porcelain=v1", "-uall")
		if stErr != nil {
			msg := strings.TrimSpace(errOut)
			if msg == "" {
				msg = stErr.Error()
			}
			return summary, errors.New("检查 Worktree 状态失败: " + msg)
		}
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "?? ") {
				summary.UntrackedCount++
			} else {
				summary.ChangeCount++
			}
		}
	}

	if !wt.IsDetached && wt.Branch != "" {
		summary.Branch = wt.Branch
		protected := detectProtectedBranches(ctx, resolvedMain, wts)
		_, summary.IsProtectedBranch = protected[wt.Branch]
		ref := wt.BranchRef
		if ref == "" {
			ref = "refs/heads/" + wt.Branch
		}
		if _, _, _, mbErr := RunGit(ctx, resolvedMain, "merge-base", "--is-ancestor", ref, "HEAD"); mbErr == nil {
			summary.BranchMerged = true
		}
	}

	return summary, nil
}

// RemoveWorktree removes a linked (non-main, unlocked) worktree and optionally deletes its local branch when unprotected.
func RemoveWorktree(ctx context.Context, req WorktreeRemoveRequest) OpResult {
	wts, resolvedMain, err := ListWorktrees(ctx, req.MainRepoPath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	if strings.TrimSpace(req.TargetPath) == "" {
		return opErr("error", "目标 Worktree 路径不能为空", "", "")
	}

	target, found := findWorktreeByPath(wts, req.TargetPath)
	if !found {
		return opErr("error", "未在当前仓库的 Worktree 列表中找到目标路径", "", "")
	}
	if target.IsMain {
		return opErr("error", "不能移除主仓库 Worktree", "", "")
	}
	if target.IsLocked {
		msg := "该 Worktree 已被锁定，请先解锁后再移除"
		if target.LockReason != "" {
			msg += "（原因：" + target.LockReason + "）"
		}
		return opErr("error", msg, "", "")
	}

	args := []string{"worktree", "remove"}
	if req.Force {
		args = append(args, "--force")
	}
	args = append(args, target.Path)
	out, errOut, _, runErr := RunGit(ctx, resolvedMain, args...)
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}

	if req.DeleteBranch && !target.IsDetached && target.Branch != "" {
		protected := detectProtectedBranches(ctx, resolvedMain, wts)
		if _, isProtected := protected[target.Branch]; isProtected {
			return opErr("error", "已移除 Worktree，但拒绝删除受保护分支 "+target.Branch, out, errOut)
		}
		flag := "-d"
		if req.ForceDeleteBranch {
			flag = "-D"
		}
		bOut, bErr, _, bRunErr := RunGit(ctx, resolvedMain, "branch", flag, target.Branch)
		if bRunErr != nil {
			code, msg := classifyGitError(bErr, bOut)
			return opErr(code, "已移除 Worktree，但删除分支 "+target.Branch+" 失败："+msg, bOut, bErr)
		}
		return opOK("已移除 Worktree 并删除本地分支 "+target.Branch, bOut, bErr)
	}

	return opOK("已移除 Worktree", out, errOut)
}

// LockWorktree locks a linked worktree with an optional reason to prevent accidental removal or pruning.
func LockWorktree(ctx context.Context, repoPath, targetPath, reason string) OpResult {
	wts, mainRepoPath, err := ListWorktrees(ctx, repoPath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	if strings.TrimSpace(targetPath) == "" {
		return opErr("error", "目标 Worktree 路径不能为空", "", "")
	}
	wt, found := findWorktreeByPath(wts, targetPath)
	if !found {
		return opErr("error", "未在当前仓库的 Worktree 列表中找到目标路径", "", "")
	}
	args := []string{"worktree", "lock"}
	if r := strings.TrimSpace(reason); r != "" {
		args = append(args, "--reason", r)
	}
	args = append(args, "--", wt.Path)
	out, errOut, _, runErr := RunGit(ctx, mainRepoPath, args...)
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已锁定 Worktree", out, errOut)
}

// UnlockWorktree removes the lock on a previously locked worktree.
func UnlockWorktree(ctx context.Context, repoPath, targetPath string) OpResult {
	wts, mainRepoPath, err := ListWorktrees(ctx, repoPath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	if strings.TrimSpace(targetPath) == "" {
		return opErr("error", "目标 Worktree 路径不能为空", "", "")
	}
	wt, found := findWorktreeByPath(wts, targetPath)
	if !found {
		return opErr("error", "未在当前仓库的 Worktree 列表中找到目标路径", "", "")
	}
	out, errOut, _, runErr := RunGit(ctx, mainRepoPath, "worktree", "unlock", "--", wt.Path)
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已解锁 Worktree", out, errOut)
}

// PruneWorktrees prunes stale worktree administrative files whose directories no longer exist.
func PruneWorktrees(ctx context.Context, repoPath string) OpResult {
	_, mainRepoPath, err := ListWorktrees(ctx, repoPath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	out, errOut, _, runErr := RunGit(ctx, mainRepoPath, "worktree", "prune", "-v")
	if runErr != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已清理失效的 Worktree 记录", out, errOut)
}
