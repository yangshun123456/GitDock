package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const maxDiffTextBytes = 2 * 1024 * 1024

func validateRelDiffPath(filePath string) (string, error) {
	trimmed := strings.TrimSpace(filePath)
	if trimmed == "" {
		return "", errors.New("文件路径不能为空")
	}
	cleaned := filepath.Clean(filepath.FromSlash(trimmed))
	if filepath.IsAbs(cleaned) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", errors.New("禁止访问仓库根目录以外的路径")
	}
	return filepath.ToSlash(cleaned), nil
}

// GetDiff parses unified diff for unstaged working tree, staged index, or historical commit files using 3 context lines.
func GetDiff(ctx context.Context, repoPath, filePath, mode, commitHash string) (FileDiffResult, error) {
	return GetDiffWithContext(ctx, repoPath, filePath, mode, commitHash, 3)
}

// GetDiffWithContext parses unified diff with a configurable number of context lines.
// Pass a large value (e.g. 999999) to include full file context around all changes.
func GetDiffWithContext(ctx context.Context, repoPath, filePath, mode, commitHash string, contextLines int) (FileDiffResult, error) {
	res := FileDiffResult{
		Path:  filePath,
		Hunks: []DiffHunk{},
	}

	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return res, err
	}
	if contextLines < 0 {
		contextLines = 3
	}
	unifiedArg := fmt.Sprintf("--unified=%d", contextLines)

	var args []string
	switch mode {
	case "staged":
		res.Status = "M"
		args = []string{"diff", "--cached", "--no-color", unifiedArg, "--", safeRel}
	case "commit":
		res.Status = "M"
		args = []string{"show", "-M", "--first-parent", "--no-color", "--format=", unifiedArg, commitHash, "--", safeRel}
	case "stash":
		return getStashFileDiff(ctx, repoPath, safeRel, commitHash, contextLines)
	default: // "unstaged"
		res.Status = "M"
		// Check if file is untracked
		untrackedOut, _, _, uErr := RunGit(ctx, repoPath, "ls-files", "--others", "--exclude-standard", "--", safeRel)
		if uErr == nil && strings.TrimSpace(untrackedOut) != "" {
			return synthesizeUntrackedDiff(repoPath, safeRel)
		}
		// Check if file is in unmerged conflict state -> diff against HEAD so standard @@ hunks show conflict markers
		unmergedOut, _, _, mErr := RunGit(ctx, repoPath, "ls-files", "-u", "--", safeRel)
		if mErr == nil && strings.TrimSpace(unmergedOut) != "" {
			res.Status = "U"
			if _, _, _, hErr := RunGit(ctx, repoPath, "rev-parse", "--verify", "HEAD"); hErr == nil {
				args = []string{"diff", "HEAD", "--no-color", unifiedArg, "--", safeRel}
			} else {
				return synthesizeUntrackedDiff(repoPath, safeRel)
			}
		} else {
			args = []string{"diff", "--no-color", unifiedArg, "--", safeRel}
		}
	}

	out, _, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		return res, err
	}
	if len(out) > maxDiffTextBytes {
		res.TooLarge = true
		return res, nil
	}

	parseUnifiedDiff(out, &res)
	return res, nil
}

func getStashFileDiff(ctx context.Context, repoPath, safeRel, stashRef string, contextLines int) (FileDiffResult, error) {
	res := FileDiffResult{
		Path:   safeRel,
		Status: "M",
		Hunks:  []DiffHunk{},
	}
	ref := strings.TrimSpace(stashRef)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return res, errors.New("无效的储藏引用")
	}
	if contextLines < 0 {
		contextLines = 3
	}
	unifiedArg := fmt.Sprintf("--unified=%d", contextLines)

	out, _, _, err := RunGit(ctx, repoPath, "diff", "--no-color", unifiedArg, ref+"^1", ref, "--", safeRel)
	if err == nil && out != "" {
		if len(out) > maxDiffTextBytes {
			res.TooLarge = true
			return res, nil
		}
		parseUnifiedDiff(out, &res)
		return res, nil
	}

	// Fallback to untracked files tree stored in 3rd parent (ref^3) when created with `git stash push -u`.
	objSpec := ref + "^3:" + safeRel
	sizeOut, _, _, sErr := RunGit(ctx, repoPath, "cat-file", "-s", objSpec)
	if sErr != nil {
		if err != nil {
			return res, err
		}
		return res, nil
	}
	res.Status = "??"
	if sz, pErr := strconv.ParseInt(strings.TrimSpace(sizeOut), 10, 64); pErr == nil && sz > maxDiffTextBytes {
		res.TooLarge = true
		return res, nil
	}

	contentOut, _, _, cErr := RunGit(ctx, repoPath, "cat-file", "-p", objSpec)
	if cErr != nil {
		return res, cErr
	}
	rawBytes := []byte(contentOut)
	sample := rawBytes
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		res.IsBinary = true
		return res, nil
	}

	text := strings.ReplaceAll(contentOut, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}
	lines := make([]DiffLine, 0, len(rawLines))
	for i, line := range rawLines {
		lines = append(lines, DiffLine{
			OldLine: 0,
			NewLine: i + 1,
			Type:    "add",
			Content: line,
		})
	}
	res.Hunks = []DiffHunk{
		{
			Header: fmt.Sprintf("@@ -0,0 +1,%d @@ 储藏中的未跟踪文件", len(lines)),
			Lines:  lines,
		},
	}
	return res, nil
}

func synthesizeUntrackedDiff(repoPath, safeRel string) (FileDiffResult, error) {
	res := FileDiffResult{
		Path:   safeRel,
		Status: "??",
		Hunks:  []DiffHunk{},
	}

	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return res, err
	}
	abs := filepath.Join(rootReal, filepath.FromSlash(safeRel))
	if realParent, pErr := filepath.EvalSymlinks(filepath.Dir(abs)); pErr == nil {
		rel, rErr := filepath.Rel(rootReal, realParent)
		if rErr != nil || strings.HasPrefix(rel, "..") {
			return res, errors.New("禁止通过符号链接访问仓库外路径")
		}
	}

	// Use Lstat so symlinks are never dereferenced outside the repository.
	info, err := os.Lstat(abs)
	if err != nil {
		return res, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, lErr := os.Readlink(abs)
		if lErr != nil {
			return res, lErr
		}
		res.Hunks = []DiffHunk{
			{
				Header: "@@ -0,0 +1,1 @@ 未跟踪符号链接",
				Lines: []DiffLine{
					{OldLine: 0, NewLine: 1, Type: "add", Content: "[符号链接指向] -> " + target},
				},
			},
		}
		return res, nil
	}
	if info.IsDir() {
		return res, nil
	}
	if info.Size() > maxDiffTextBytes {
		res.TooLarge = true
		return res, nil
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return res, err
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		res.IsBinary = true
		return res, nil
	}

	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	lines := make([]DiffLine, 0, len(rawLines))
	for i, line := range rawLines {
		lines = append(lines, DiffLine{
			OldLine: 0,
			NewLine: i + 1,
			Type:    "add",
			Content: line,
		})
	}
	res.Hunks = []DiffHunk{
		{
			Header: fmt.Sprintf("@@ -0,0 +1,%d @@ 未跟踪新文件", len(lines)),
			Lines:  lines,
		},
	}
	return res, nil
}

func parseUnifiedDiff(raw string, res *FileDiffResult) {
	if raw == "" {
		return
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var currentHunk *DiffHunk
	oldLine := 0
	newLine := 0

	flushHunk := func() {
		if currentHunk != nil {
			res.Hunks = append(res.Hunks, *currentHunk)
			currentHunk = nil
		}
	}

	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ"):
			res.IsBinary = true
			return
		case strings.HasPrefix(line, "GIT binary patch"):
			res.IsBinary = true
			return
		case strings.HasPrefix(line, "new file mode "):
			res.Status = "A"
		case strings.HasPrefix(line, "deleted file mode "):
			res.Status = "D"
		case strings.HasPrefix(line, "rename from "):
			res.Status = "R"
			res.OldPath = strings.TrimPrefix(line, "rename from ")
		case strings.HasPrefix(line, "@@ "):
			flushHunk()
			oStart, nStart := parseHunkHeader(line)
			oldLine = oStart
			newLine = nStart
			currentHunk = &DiffHunk{
				Header: line,
				Lines:  []DiffLine{},
			}
		default:
			if currentHunk == nil {
				continue
			}
			if strings.HasPrefix(line, "+") {
				currentHunk.Lines = append(currentHunk.Lines, DiffLine{
					OldLine: 0,
					NewLine: newLine,
					Type:    "add",
					Content: line[1:],
				})
				newLine++
			} else if strings.HasPrefix(line, "-") {
				currentHunk.Lines = append(currentHunk.Lines, DiffLine{
					OldLine: oldLine,
					NewLine: 0,
					Type:    "del",
					Content: line[1:],
				})
				oldLine++
			} else if strings.HasPrefix(line, " ") {
				currentHunk.Lines = append(currentHunk.Lines, DiffLine{
					OldLine: oldLine,
					NewLine: newLine,
					Type:    "ctx",
					Content: line[1:],
				})
				oldLine++
				newLine++
			} else if line == `\ No newline at end of file` {
				continue
			}
		}
	}
	flushHunk()
}

func parseHunkHeader(header string) (int, int) {
	end := strings.Index(header[3:], " @@")
	if end < 0 {
		return 1, 1
	}
	rangePart := header[3 : 3+end]
	parts := strings.Fields(rangePart)
	oldStart, newStart := 1, 1
	for _, p := range parts {
		if strings.HasPrefix(p, "-") {
			num := strings.SplitN(strings.TrimPrefix(p, "-"), ",", 2)[0]
			if v, err := strconv.Atoi(num); err == nil {
				oldStart = v
			}
		} else if strings.HasPrefix(p, "+") {
			num := strings.SplitN(strings.TrimPrefix(p, "+"), ",", 2)[0]
			if v, err := strconv.Atoi(num); err == nil {
				newStart = v
			}
		}
	}
	return oldStart, newStart
}
