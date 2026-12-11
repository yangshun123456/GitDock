package git

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	recSep  = "\x1e"
	unitSep = "\x1f"
	logFmt  = "%H" + unitSep + "%h" + unitSep + "%P" + unitSep + "%an" + unitSep + "%ae" + unitSep + "%at" + unitSep + "%ar" + unitSep + "%s" + unitSep + "%b" + unitSep + "%D" + recSep
)

// GetCommitGraphPage returns paginated commit nodes supporting ref filtering and full-history search.
func GetCommitGraphPage(ctx context.Context, repoPath string, filter GraphFilter) (GraphPageResult, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 150
	}
	skip := filter.Skip
	if skip < 0 {
		skip = 0
	}

	// Check if repository has any refs; empty unborn repo has zero commits.
	refsOut, _, _, err := RunGit(ctx, repoPath, "for-each-ref", "--count=1", "--format=%(refname)")
	if err != nil {
		return GraphPageResult{Commits: []CommitNode{}}, err
	}
	if strings.TrimSpace(refsOut) == "" {
		return GraphPageResult{Commits: []CommitNode{}, HasMore: false}, nil
	}

	scopeArgs := make([]string, 0, len(filter.Refs)+2)
	if len(filter.Refs) > 0 {
		scopeArgs = append(scopeArgs, filter.Refs...)
	} else {
		scopeArgs = append(scopeArgs, "--exclude=refs/stash", "--all")
	}

	cleanAuthors := make([]string, 0, len(filter.Authors))
	for _, a := range filter.Authors {
		if t := strings.TrimSpace(a); t != "" {
			cleanAuthors = append(cleanAuthors, t)
		}
	}
	authorFilterArgs := make([]string, 0, len(cleanAuthors))
	for _, a := range cleanAuthors {
		authorFilterArgs = append(authorFilterArgs, "--author=^"+regexp.QuoteMeta(a)+" <")
	}

	query := strings.TrimSpace(filter.Query)
	if query != "" {
		return searchCommitGraph(ctx, repoPath, scopeArgs, cleanAuthors, authorFilterArgs, query, limit, skip)
	}

	args := []string{
		"log",
		"--topo-order",
		"--decorate=full",
		"--format=" + logFmt,
		"--skip=" + strconv.Itoa(skip),
		"-n", strconv.Itoa(limit + 1),
	}
	args = append(args, authorFilterArgs...)
	args = append(args, scopeArgs...)

	out, _, _, err := RunGit(ctx, repoPath, args...)
	if err != nil {
		return GraphPageResult{Commits: []CommitNode{}}, err
	}

	nodes := parseLogRecords(out)
	hasMore := false
	if len(nodes) > limit {
		hasMore = true
		nodes = nodes[:limit]
	}
	return GraphPageResult{Commits: nodes, HasMore: hasMore}, nil
}

func searchCommitGraph(ctx context.Context, repoPath string, scopeArgs, authors, authorFilterArgs []string, query string, limit, skip int) (GraphPageResult, error) {
	fetchCap := skip + limit + 50
	seen := make(map[string]CommitNode)
	orderedHashes := make([]string, 0, fetchCap)

	authorSet := make(map[string]struct{}, len(authors))
	for _, a := range authors {
		authorSet[a] = struct{}{}
	}
	matchesAuthorFilter := func(author string) bool {
		if len(authorSet) == 0 {
			return true
		}
		_, ok := authorSet[author]
		return ok
	}

	addFromOutput := func(out string) {
		for _, c := range parseLogRecords(out) {
			if !matchesAuthorFilter(c.Author) {
				continue
			}
			if _, ok := seen[c.Hash]; !ok {
				seen[c.Hash] = c
				orderedHashes = append(orderedHashes, c.Hash)
			}
		}
	}

	// 1. Exact SHA / prefix lookup when query looks hexadecimal
	if isHexPrefix(query) {
		shaOut, _, _, err := RunGit(ctx, repoPath, "rev-parse", "--verify", query+"^{commit}")
		if err == nil {
			fullHash := strings.TrimSpace(shaOut)
			if fullHash != "" {
				singleOut, _, _, sErr := RunGit(ctx, repoPath, "log", "-n", "1", "--decorate=full", "--format="+logFmt, fullHash)
				if sErr == nil {
					addFromOutput(singleOut)
				}
			}
		}
	}

	// 2. Search commit message (--grep), intersected with authorFilterArgs when present
	grepArgs := []string{
		"log", "--topo-order", "--decorate=full", "--regexp-ignore-case",
		"--grep=" + query,
		"--format=" + logFmt,
		"-n", strconv.Itoa(fetchCap),
	}
	if len(authorFilterArgs) > 0 {
		grepArgs = append(grepArgs, authorFilterArgs...)
		grepArgs = append(grepArgs, "--all-match")
	}
	grepArgs = append(grepArgs, scopeArgs...)
	if out, _, _, err := RunGit(ctx, repoPath, grepArgs...); err == nil {
		addFromOutput(out)
	}

	// 3. Search author (--author) only when no explicit author filter is active (otherwise filter already constrains authors)
	if len(authorFilterArgs) == 0 {
		authorArgs := append([]string{
			"log", "--topo-order", "--decorate=full", "--regexp-ignore-case",
			"--author=" + query,
			"--format=" + logFmt,
			"-n", strconv.Itoa(fetchCap),
		}, scopeArgs...)
		if out, _, _, err := RunGit(ctx, repoPath, authorArgs...); err == nil {
			addFromOutput(out)
		}
	} else {
		// Also allow query matching author name within the selected author filter
		qLower := strings.ToLower(query)
		matchingSelected := make([]string, 0)
		for _, a := range authors {
			if strings.Contains(strings.ToLower(a), qLower) {
				matchingSelected = append(matchingSelected, "--author=^"+regexp.QuoteMeta(a)+" <")
			}
		}
		if len(matchingSelected) > 0 {
			aArgs := []string{
				"log", "--topo-order", "--decorate=full",
				"--format=" + logFmt,
				"-n", strconv.Itoa(fetchCap),
			}
			aArgs = append(aArgs, matchingSelected...)
			aArgs = append(aArgs, scopeArgs...)
			if out, _, _, err := RunGit(ctx, repoPath, aArgs...); err == nil {
				addFromOutput(out)
			}
		}
	}

	all := make([]CommitNode, 0, len(orderedHashes))
	for _, h := range orderedHashes {
		all = append(all, seen[h])
	}
	sort.SliceStable(all, func(i, j int) bool {
		return all[i].Timestamp > all[j].Timestamp
	})

	if skip >= len(all) {
		return GraphPageResult{Commits: []CommitNode{}, HasMore: false}, nil
	}
	end := skip + limit
	hasMore := false
	if end < len(all) {
		hasMore = true
	} else {
		end = len(all)
	}
	return GraphPageResult{Commits: all[skip:end], HasMore: hasMore}, nil
}

func isHexPrefix(s string) bool {
	if len(s) < 4 || len(s) > 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func parseLogRecords(raw string) []CommitNode {
	records := strings.Split(raw, recSep)
	nodes := make([]CommitNode, 0, len(records))
	for _, rec := range records {
		rec = strings.TrimLeft(rec, "\r\n")
		if rec == "" {
			continue
		}
		parts := strings.Split(rec, unitSep)
		if len(parts) < 10 {
			continue
		}
		ts, _ := strconv.ParseInt(parts[5], 10, 64)
		var parents []string
		if strings.TrimSpace(parts[2]) != "" {
			parents = strings.Fields(parts[2])
		} else {
			parents = []string{}
		}
		nodes = append(nodes, CommitNode{
			Hash:         parts[0],
			ShortHash:    parts[1],
			Parents:      parents,
			Author:       parts[3],
			Email:        parts[4],
			Timestamp:    ts,
			RelativeTime: parts[6],
			Subject:      parts[7],
			Body:         strings.TrimSpace(parts[8]),
			Refs:         parseDecorations(parts[9]),
		})
	}
	return nodes
}

func parseDecorations(raw string) []RefBadge {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []RefBadge{}
	}
	items := strings.Split(raw, ",")
	badges := make([]RefBadge, 0, len(items))
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		if it == "refs/stash" || strings.HasPrefix(it, "refs/stash") {
			continue
		}
		if strings.HasPrefix(it, "HEAD -> ") {
			target := strings.TrimPrefix(it, "HEAD -> ")
			short := strings.TrimPrefix(target, "refs/heads/")
			badges = append(badges, RefBadge{Name: short, FullName: target, Kind: "head"})
			continue
		}
		if it == "HEAD" {
			badges = append(badges, RefBadge{Name: "HEAD", FullName: "HEAD", Kind: "head"})
			continue
		}
		if strings.HasPrefix(it, "tag: ") {
			full := strings.TrimPrefix(it, "tag: ")
			short := strings.TrimPrefix(full, "refs/tags/")
			badges = append(badges, RefBadge{Name: short, FullName: full, Kind: "tag"})
			continue
		}
		if strings.HasPrefix(it, "refs/heads/") {
			short := strings.TrimPrefix(it, "refs/heads/")
			badges = append(badges, RefBadge{Name: short, FullName: it, Kind: "local"})
			continue
		}
		if strings.HasPrefix(it, "refs/remotes/") {
			short := strings.TrimPrefix(it, "refs/remotes/")
			if strings.HasSuffix(short, "/HEAD") {
				continue
			}
			badges = append(badges, RefBadge{Name: short, FullName: it, Kind: "remote"})
			continue
		}
		badges = append(badges, RefBadge{Name: it, FullName: it, Kind: "local"})
	}
	return badges
}

// GetCommitFiles returns all files modified in a given commit hash (including merge commits via -m --first-parent).
func GetCommitFiles(ctx context.Context, repoPath, hash string) ([]ChangedFile, error) {
	out, _, _, err := RunGit(ctx, repoPath, "diff-tree", "-m", "--first-parent", "--no-commit-id", "--name-status", "-r", "--root", "-z", hash)
	if err != nil {
		return nil, err
	}
	return parseNameStatusZ(out), nil
}

// parseNameStatusZ parses NUL-delimited `git diff --name-status -z` / `diff-tree -z` output.
func parseNameStatusZ(out string) []ChangedFile {
	tokens := strings.Split(out, "\x00")
	files := make([]ChangedFile, 0)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			continue
		}
		status := tok
		if len(status) > 1 && (status[0] == 'R' || status[0] == 'C') {
			if i+2 < len(tokens) {
				oldP := tokens[i+1]
				newP := tokens[i+2]
				i += 2
				files = append(files, ChangedFile{
					Path:    newP,
					OldPath: oldP,
					Status:  string(status[0]),
				})
			}
			continue
		}
		if i+1 < len(tokens) {
			p := tokens[i+1]
			i++
			files = append(files, ChangedFile{
				Path:   p,
				Status: string(status[0]),
			})
		}
	}
	return files
}
