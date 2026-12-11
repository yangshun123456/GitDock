package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const maxConflictTextBytes = 2 * 1024 * 1024

// ConflictFileDetail describes the 3 Git index stages (base/ours/theirs) and working tree content for a conflicted file.
type ConflictFileDetail struct {
	Path          string `json:"path"`
	Kind          string `json:"kind"` // content | delete_modify | binary
	BaseContent   string `json:"baseContent"`
	OursContent   string `json:"oursContent"`
	TheirsContent string `json:"theirsContent"`
	WorkContent   string `json:"workContent"`
	OursExists    bool   `json:"oursExists"`
	TheirsExists  bool   `json:"theirsExists"`
	OursLabel     string `json:"oursLabel"`
	TheirsLabel   string `json:"theirsLabel"`
	IsBinary      bool   `json:"isBinary"`
	TooLarge      bool   `json:"tooLarge"`
}

// GetConflictDetail inspects a conflicted file's base/ours/theirs index stages and current working tree text.
func GetConflictDetail(ctx context.Context, repoPath, filePath string) (ConflictFileDetail, error) {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return ConflictFileDetail{}, err
	}

	absPath, err := resolveSafeRepoFile(repoPath, safeRel)
	if err != nil {
		return ConflictFileDetail{}, err
	}

	detail := ConflictFileDetail{
		Path: safeRel,
		Kind: "content",
	}

	// Read stage blobs (:1: base, :2: ours, :3: theirs)
	baseText, _ := readGitIndexStage(ctx, repoPath, 1, safeRel)
	oursText, oursOK := readGitIndexStage(ctx, repoPath, 2, safeRel)
	theirsText, theirsOK := readGitIndexStage(ctx, repoPath, 3, safeRel)
	detail.OursExists = oursOK
	detail.TheirsExists = theirsOK

	var workBytes []byte
	if stat, statErr := os.Lstat(absPath); statErr == nil {
		if stat.Mode()&os.ModeSymlink != 0 {
			if realTarget, rErr := filepath.EvalSymlinks(absPath); rErr != nil || !isSubPath(repoPath, realTarget) {
				return ConflictFileDetail{}, errors.New("禁止读取指向仓库外部的符号链接")
			}
		}
		if stat.Size() > maxConflictTextBytes {
			detail.TooLarge = true
		} else if data, readErr := os.ReadFile(absPath); readErr == nil {
			workBytes = data
		}
	}

	if len(baseText) > maxConflictTextBytes || len(oursText) > maxConflictTextBytes || len(theirsText) > maxConflictTextBytes {
		detail.TooLarge = true
	}

	if isBinarySample([]byte(oursText)) || isBinarySample([]byte(theirsText)) || isBinarySample(workBytes) {
		detail.IsBinary = true
	}

	if !detail.IsBinary && !detail.TooLarge {
		detail.BaseContent = baseText
		detail.OursContent = oursText
		detail.TheirsContent = theirsText
		detail.WorkContent = string(workBytes)
	}

	if detail.IsBinary {
		detail.Kind = "binary"
	} else if !detail.OursExists || !detail.TheirsExists {
		detail.Kind = "delete_modify"
	} else {
		detail.Kind = "content"
	}

	// Determine readable side labels based on repository mode and conflict markers
	st, _ := parseStatus(ctx, repoPath)
	repoState := detectRepoState(ctx, repoPath, st.ConflictFiles)
	curBranch := st.CurrentBranch
	if curBranch == "" || st.IsDetached {
		curBranch = "HEAD"
	}

	switch repoState.Mode {
	case "rebasing":
		oursBranch, theirsBranch := resolveRebaseSideLabels(ctx, repoPath, detail.WorkContent)
		detail.OursLabel = "来自 " + oursBranch + " 的更改"
		detail.TheirsLabel = "来自 " + theirsBranch + " 的更改"
	case "cherry-picking":
		detail.OursLabel = "来自 " + curBranch + " 的更改"
		if markerTheirs := extractTheirsMarkerLabel(detail.WorkContent); markerTheirs != "" {
			detail.TheirsLabel = "来自 " + markerTheirs + " 的更改"
		} else {
			detail.TheirsLabel = "来自拣选提交的更改"
		}
	default:
		detail.OursLabel = "来自 " + curBranch + " 的更改"
		if markerTheirs := extractTheirsMarkerLabel(detail.WorkContent); markerTheirs != "" {
			detail.TheirsLabel = "来自 " + markerTheirs + " 的更改"
		} else {
			detail.TheirsLabel = "来自传入分支的更改"
		}
	}

	return detail, nil
}

// SaveResolvedConflict writes resolved text content to disk and stages the file to mark the conflict resolved.
func SaveResolvedConflict(ctx context.Context, repoPath, filePath, content string) OpResult {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	absPath, err := resolveSafeRepoFile(repoPath, safeRel)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}

	perm := os.FileMode(0o644)
	if info, statErr := os.Lstat(absPath); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return opErr("error", "不支持直接覆写符号链接冲突文件", "", "")
		}
		perm = info.Mode().Perm()
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return opErr("error", "创建文件目录失败: "+err.Error(), "", "")
	}
	if err := os.WriteFile(absPath, []byte(content), perm); err != nil {
		return opErr("error", "写入已解决内容失败: "+err.Error(), "", "")
	}

	out, errOut, _, addErr := RunGit(ctx, repoPath, "add", "--", safeRel)
	if addErr != nil {
		code, msg := classifyGitError(errOut, out)
		return opErr(code, msg, out, errOut)
	}
	return opOK("已保存并标记冲突已解决: "+safeRel, out, errOut)
}

// ResolveConflictWithSide resolves a conflicted file by adopting 'ours', 'theirs', or removing it ('delete').
func ResolveConflictWithSide(ctx context.Context, repoPath, filePath, side string) OpResult {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return opErr("error", err.Error(), "", "")
	}
	if _, err := resolveSafeRepoFile(repoPath, safeRel); err != nil {
		return opErr("error", err.Error(), "", "")
	}

	switch side {
	case "delete":
		out, errOut, _, rmErr := RunGit(ctx, repoPath, "rm", "-f", "--", safeRel)
		if rmErr != nil {
			code, msg := classifyGitError(errOut, out)
			return opErr(code, msg, out, errOut)
		}
		return opOK("已删除冲突文件并标记解决: "+safeRel, out, errOut)

	case "ours", "theirs":
		stageNum := "2"
		flag := "--ours"
		sideName := "当前分支 (Ours)"
		if side == "theirs" {
			stageNum = "3"
			flag = "--theirs"
			sideName = "传入分支 (Theirs)"
		}

		// If the chosen side deleted the file (missing index stage), resolve via git rm
		if _, _, _, existsErr := RunGit(ctx, repoPath, "cat-file", "-e", ":"+stageNum+":"+safeRel); existsErr != nil {
			out, errOut, _, rmErr := RunGit(ctx, repoPath, "rm", "-f", "--", safeRel)
			if rmErr != nil {
				code, msg := classifyGitError(errOut, out)
				return opErr(code, msg, out, errOut)
			}
			return opOK("已采用"+sideName+"（删除文件）并标记解决: "+safeRel, out, errOut)
		}

		coOut, coErrOut, _, coErr := RunGit(ctx, repoPath, "checkout", flag, "--", safeRel)
		if coErr != nil {
			code, msg := classifyGitError(coErrOut, coOut)
			return opErr(code, msg, coOut, coErrOut)
		}
		addOut, addErrOut, _, addErr := RunGit(ctx, repoPath, "add", "--", safeRel)
		if addErr != nil {
			code, msg := classifyGitError(addErrOut, addOut)
			return opErr(code, msg, addOut, addErrOut)
		}
		return opOK("已整文件采用"+sideName+"并标记解决: "+safeRel, addOut, addErrOut)

	default:
		return opErr("error", "不支持的冲突解决策略: "+side, "", "")
	}
}

func readGitIndexStage(ctx context.Context, repoPath string, stage int, safeRel string) (string, bool) {
	ref := ":" + string(rune('0'+stage)) + ":" + safeRel
	if _, _, _, existsErr := RunGit(ctx, repoPath, "cat-file", "-e", ref); existsErr != nil {
		return "", false
	}
	out, _, _, err := RunGit(ctx, repoPath, "show", ref)
	if err != nil {
		return "", false
	}
	return out, true
}

func isBinarySample(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	n := len(data)
	if n > 8192 {
		n = 8192
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func extractTheirsMarkerLabel(workContent string) string {
	for _, line := range strings.Split(workContent, "\n") {
		trimmed := strings.TrimRight(line, "\r")
		if strings.HasPrefix(trimmed, ">>>>>>> ") {
			label := strings.TrimSpace(strings.TrimPrefix(trimmed, ">>>>>>> "))
			if label != "" {
				return label
			}
		}
	}
	return ""
}

func resolveRebaseSideLabels(ctx context.Context, repoPath, workContent string) (oursLabel, theirsLabel string) {
	oursLabel = "目标基底"
	theirsLabel = "变基分支"

	gitDirOut, _, _, err := RunGit(ctx, repoPath, "rev-parse", "--git-dir")
	if err == nil {
		gitDir := strings.TrimSpace(gitDirOut)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(repoPath, gitDir)
		}
		for _, sub := range []string{"rebase-merge", "rebase-apply"} {
			if raw, rErr := os.ReadFile(filepath.Join(gitDir, sub, "head-name")); rErr == nil {
				name := strings.TrimSpace(string(raw))
				name = strings.TrimPrefix(name, "refs/heads/")
				if name != "" {
					theirsLabel = name
				}
			}
			if raw, rErr := os.ReadFile(filepath.Join(gitDir, sub, "onto")); rErr == nil {
				ontoHash := strings.TrimSpace(string(raw))
				if ontoHash != "" {
					if refOut, _, _, fErr := RunGit(ctx, repoPath, "for-each-ref", "--format=%(refname:short)", "--points-at", ontoHash, "refs/heads", "refs/remotes"); fErr == nil {
						lines := strings.Fields(strings.TrimSpace(refOut))
						if len(lines) > 0 {
							oursLabel = lines[0]
						} else if len(ontoHash) >= 7 {
							oursLabel = ontoHash[:7]
						}
					}
				}
			}
		}
	}

	if theirsLabel == "变基分支" {
		if m := extractTheirsMarkerLabel(workContent); m != "" {
			theirsLabel = m
		}
	}
	return oursLabel, theirsLabel
}

func resolveSafeRepoFile(repoPath, safeRel string) (string, error) {
	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		rootReal, err = filepath.Abs(repoPath)
		if err != nil {
			return "", err
		}
	}
	abs := filepath.Join(rootReal, filepath.FromSlash(safeRel))
	if !isSubPath(rootReal, abs) {
		return "", errors.New("禁止访问仓库根目录以外的路径")
	}
	if realParent, pErr := filepath.EvalSymlinks(filepath.Dir(abs)); pErr == nil {
		if !isSubPath(rootReal, realParent) {
			return "", errors.New("禁止通过符号链接访问仓库外部目录")
		}
	}
	return abs, nil
}

func isSubPath(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
