package git

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	historyGroupSep = "\x1d"
	historyLogFmt   = recSep + "%H" + unitSep + "%h" + unitSep + "%an" + unitSep + "%ae" + unitSep + "%at" + unitSep + "%ar" + unitSep + "%s" + unitSep + "%b" + historyGroupSep
	zeroCommitHash  = "0000000000000000000000000000000000000000"
)

var rangeOnlyLinesRe = regexp.MustCompile(`has only (\d+) lines?`)

type blameCommitMeta struct {
	author    string
	email     string
	timestamp int64
	summary   string
	filename  string
}

// GetFileBlame runs `git blame --porcelain` (using `--contents -` when hasUnsaved is true)
// and returns per-line commit attribution sorted by 1-based line number.
func GetFileBlame(ctx context.Context, repoPath, filePath, unsavedContent string, hasUnsaved bool) ([]BlameLine, error) {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return nil, err
	}

	var out, stderr string
	if hasUnsaved {
		out, stderr, _, err = RunGitWithStdin(ctx, repoPath, unsavedContent, "blame", "--porcelain", "--contents", "-", "--", safeRel)
	} else {
		out, stderr, _, err = RunGit(ctx, repoPath, "blame", "--porcelain", "--", safeRel)
	}
	if err != nil {
		return nil, friendlyGitHistoryError(stderr, err, safeRel)
	}

	return parseBlamePorcelain(out), nil
}

func parseBlamePorcelain(raw string) []BlameLine {
	if raw == "" {
		return []BlameLine{}
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	metaByHash := make(map[string]*blameCommitMeta)
	result := make([]BlameLine, 0, len(lines)/3+1)

	var (
		curHash     string
		curOrigLine int
		curLine     int
		curMeta     *blameCommitMeta
		inBlock     bool
	)

	for _, line := range lines {
		if !inBlock {
			if line == "" {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 3 || len(fields[0]) < 40 {
				continue
			}
			origNo, err1 := strconv.Atoi(fields[1])
			finalNo, err2 := strconv.Atoi(fields[2])
			if err1 != nil || err2 != nil {
				continue
			}
			curHash = fields[0]
			curOrigLine = origNo
			curLine = finalNo
			curMeta = metaByHash[curHash]
			if curMeta == nil {
				curMeta = &blameCommitMeta{}
				metaByHash[curHash] = curMeta
			}
			inBlock = true
			continue
		}

		// Tab-prefixed source content line closes the current porcelain block.
		if strings.HasPrefix(line, "\t") {
			isUncommitted := curHash == zeroCommitHash
			author := curMeta.author
			summary := curMeta.summary
			shortHash := curHash
			if len(shortHash) > 7 {
				shortHash = shortHash[:7]
			}
			if isUncommitted {
				shortHash = ""
				if author == "" || author == "Not Committed Yet" {
					author = "未提交"
				}
				if summary == "" || summary == "Version of "+curMeta.filename+" from "+curMeta.filename {
					summary = "本地尚未提交的修改"
				}
			}
			result = append(result, BlameLine{
				Line:          curLine,
				Hash:          curHash,
				ShortHash:     shortHash,
				Author:        author,
				Email:         curMeta.email,
				Timestamp:     curMeta.timestamp,
				Summary:       summary,
				OriginalLine:  curOrigLine,
				Filename:      curMeta.filename,
				IsUncommitted: isUncommitted,
			})
			inBlock = false
			continue
		}

		switch {
		case strings.HasPrefix(line, "author "):
			curMeta.author = strings.TrimPrefix(line, "author ")
		case strings.HasPrefix(line, "author-mail "):
			mail := strings.TrimSpace(strings.TrimPrefix(line, "author-mail "))
			mail = strings.TrimPrefix(mail, "<")
			mail = strings.TrimSuffix(mail, ">")
			curMeta.email = mail
		case strings.HasPrefix(line, "author-time "):
			if ts, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "author-time ")), 10, 64); err == nil {
				curMeta.timestamp = ts
			}
		case strings.HasPrefix(line, "summary "):
			curMeta.summary = strings.TrimPrefix(line, "summary ")
		case strings.HasPrefix(line, "filename "):
			curMeta.filename = strings.TrimPrefix(line, "filename ")
		}
	}

	sort.SliceStable(result, func(i, j int) bool {
		return result[i].Line < result[j].Line
	})
	return result
}

// GetFileHistory returns paginated commits touching filePath, following renames via `git log --follow`.
func GetFileHistory(ctx context.Context, repoPath, filePath string, limit, skip int) (FileHistoryResult, error) {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return FileHistoryResult{}, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if skip < 0 {
		skip = 0
	}

	fetchCount := skip + limit + 1
	args := []string{
		"log",
		"--follow",
		"--name-status",
		"--format=" + historyLogFmt,
		fmt.Sprintf("-n%d", fetchCount),
		"--", safeRel,
	}

	out, stderr, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		return FileHistoryResult{}, friendlyGitHistoryError(stderr, err, safeRel)
	}

	allEntries := parseFileHistoryOutput(out, safeRel)
	if skip >= len(allEntries) {
		return FileHistoryResult{
			Mode:     "file",
			FilePath: safeRel,
			Entries:  []FileHistoryEntry{},
			HasMore:  false,
		}, nil
	}
	entries := allEntries[skip:]
	hasMore := false
	if len(entries) > limit {
		hasMore = true
		entries = entries[:limit]
	}
	return FileHistoryResult{
		Mode:     "file",
		FilePath: safeRel,
		Entries:  entries,
		HasMore:  hasMore,
	}, nil
}

func parseFileHistoryOutput(raw, fallbackPath string) []FileHistoryEntry {
	records := strings.Split(raw, recSep)
	entries := make([]FileHistoryEntry, 0, len(records))
	for _, rec := range records {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		headerPart, tailPart, ok := strings.Cut(rec, historyGroupSep)
		if !ok {
			continue
		}
		entry, valid := parseHistoryHeader(headerPart, fallbackPath)
		if !valid {
			continue
		}
		// Parse first non-empty --name-status line
		for _, line := range strings.Split(strings.ReplaceAll(tailPart, "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			cols := strings.Split(trimmed, "\t")
			if len(cols) >= 2 {
				rawStatus := strings.TrimSpace(cols[0])
				if len(rawStatus) > 0 {
					entry.Status = rawStatus[:1]
				}
				if (entry.Status == "R" || entry.Status == "C") && len(cols) >= 3 {
					entry.OldPath = cols[1]
					entry.FilePath = cols[2]
				} else {
					entry.FilePath = cols[1]
				}
				break
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

// GetLineRangeHistory traces commit history for lines [startLine, endLine] of filePath using `git log -L`.
func GetLineRangeHistory(ctx context.Context, repoPath, filePath string, startLine, endLine, limit, skip int) (FileHistoryResult, error) {
	safeRel, err := validateRelDiffPath(filePath)
	if err != nil {
		return FileHistoryResult{}, err
	}
	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 {
		endLine = startLine
	}
	if endLine < startLine {
		startLine, endLine = endLine, startLine
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	if skip < 0 {
		skip = 0
	}

	fetchCount := skip + limit + 1
	args := []string{
		"log",
		"-L", fmt.Sprintf("%d,%d:%s", startLine, endLine, safeRel),
		"--no-color",
		"--format=" + historyLogFmt,
		fmt.Sprintf("-n%d", fetchCount),
	}

	out, stderr, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		return FileHistoryResult{}, friendlyGitHistoryError(stderr, err, safeRel)
	}

	allEntries := parseRangeHistoryOutput(out, safeRel)
	if skip >= len(allEntries) {
		return FileHistoryResult{
			Mode:      "range",
			FilePath:  safeRel,
			StartLine: startLine,
			EndLine:   endLine,
			Entries:   []FileHistoryEntry{},
			HasMore:   false,
		}, nil
	}
	entries := allEntries[skip:]
	hasMore := false
	if len(entries) > limit {
		hasMore = true
		entries = entries[:limit]
	}
	return FileHistoryResult{
		Mode:      "range",
		FilePath:  safeRel,
		StartLine: startLine,
		EndLine:   endLine,
		Entries:   entries,
		HasMore:   hasMore,
	}, nil
}

func parseRangeHistoryOutput(raw, fallbackPath string) []FileHistoryEntry {
	records := strings.Split(raw, recSep)
	entries := make([]FileHistoryEntry, 0, len(records))
	for _, rec := range records {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		headerPart, patchPart, ok := strings.Cut(rec, historyGroupSep)
		if !ok {
			continue
		}
		entry, valid := parseHistoryHeader(headerPart, fallbackPath)
		if !valid {
			continue
		}
		diffRes := FileDiffResult{
			Path:   entry.FilePath,
			Status: "M",
			Hunks:  []DiffHunk{},
		}
		if p := extractDiffBPath(patchPart); p != "" {
			entry.FilePath = p
			diffRes.Path = p
		}
		parseUnifiedDiff(patchPart, &diffRes)
		if diffRes.Status != "" {
			entry.Status = diffRes.Status
		}
		if diffRes.OldPath != "" {
			entry.OldPath = diffRes.OldPath
		}
		entry.Diff = diffRes
		entries = append(entries, entry)
	}
	return entries
}

func parseHistoryHeader(headerPart, fallbackPath string) (FileHistoryEntry, bool) {
	parts := strings.Split(strings.TrimLeft(headerPart, "\r\n"), unitSep)
	if len(parts) < 8 {
		return FileHistoryEntry{}, false
	}
	ts, _ := strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
	return FileHistoryEntry{
		Hash:         strings.TrimSpace(parts[0]),
		ShortHash:    strings.TrimSpace(parts[1]),
		Author:       parts[2],
		Email:        parts[3],
		Timestamp:    ts,
		RelativeTime: parts[5],
		Subject:      parts[6],
		Body:         strings.TrimSpace(parts[7]),
		FilePath:     fallbackPath,
		Status:       "M",
		Diff:         FileDiffResult{Path: fallbackPath, Hunks: []DiffHunk{}},
	}, true
}

func extractDiffBPath(patch string) string {
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			return strings.TrimPrefix(line, "+++ b/")
		}
	}
	return ""
}

func friendlyGitHistoryError(stderr string, err error, relPath string) error {
	msg := strings.TrimSpace(stderr)
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "does not have any commits yet"),
		strings.Contains(lower, "bad revision 'head'"):
		return errors.New("当前仓库尚无提交记录")
	case strings.Contains(lower, "no such path"),
		strings.Contains(lower, "cannot stat path"):
		return fmt.Errorf("文件 %s 尚未纳入 Git 版本控制，暂无历史记录", relPath)
	case rangeOnlyLinesRe.MatchString(msg):
		m := rangeOnlyLinesRe.FindStringSubmatch(msg)
		return fmt.Errorf("所选行范围超出已提交版本（HEAD 仅 %s 行），请先提交或选择已提交范围内的代码行", m[1])
	case msg != "":
		return errors.New(msg)
	default:
		return err
	}
}
