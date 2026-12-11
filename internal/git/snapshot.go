package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// ValidateRepoRoot resolves the top-level Git repository root for any path inside a repo.
func ValidateRepoRoot(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("仓库路径不能为空")
	}
	out, stderr, _, err := RunGit(context.Background(), dir, "rev-parse", "--show-toplevel")
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = "所选目录不是有效的 Git 仓库"
		}
		return "", errors.New(msg)
	}
	root := strings.TrimSpace(out)
	return filepath.FromSlash(root), nil
}

// ScanWorkspaceRepos lists immediate subdirectories under baseDir that contain a .git entry.
func ScanWorkspaceRepos(baseDir string) ([]RepoBrief, error) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return nil, err
	}
	repos := make([]RepoBrief, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		full := filepath.Join(baseDir, entry.Name())
		if _, err := os.Stat(filepath.Join(full, ".git")); err == nil {
			repos = append(repos, RepoBrief{
				Name: entry.Name(),
				Path: full,
			})
		}
	}
	return repos, nil
}

// GetRepoSnapshot concurrently loads full repository metadata and initial graph page.
func GetRepoSnapshot(ctx context.Context, repoPath string, filter GraphFilter) (RepoSnapshot, error) {
	snap := RepoSnapshot{
		RepoPath:       repoPath,
		RepoName:       filepath.Base(repoPath),
		Remotes:        []string{},
		LocalBranches:  []BranchInfo{},
		RemoteBranches: []BranchInfo{},
		Stashes:        []StashEntry{},
		Tags:           []string{},
		Authors:        []string{},
		Changes:        []ChangedFile{},
		Graph:          GraphPageResult{Commits: []CommitNode{}},
	}

	var (
		wg        sync.WaitGroup
		statusRes parsedStatus
		statusErr error
		branches  struct {
			local  []BranchInfo
			remote []BranchInfo
		}
		stashes []StashEntry
		tags    []string
		authors []string
		remotes []string
		graph   GraphPageResult
	)

	wg.Add(7)

	go func() {
		defer wg.Done()
		statusRes, statusErr = parseStatus(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		branches.local, branches.remote = listBranches(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		stashes = listStashes(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		tags = listTags(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		authors = listAuthors(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		remotes = listRemotes(ctx, repoPath)
	}()

	go func() {
		defer wg.Done()
		g, err := GetCommitGraphPage(ctx, repoPath, filter)
		if err == nil {
			graph = g
		}
	}()

	wg.Wait()

	if statusErr != nil {
		return snap, statusErr
	}

	snap.CurrentBranch = statusRes.CurrentBranch
	snap.IsDetached = statusRes.IsDetached
	snap.IsEmpty = statusRes.IsEmpty
	snap.Upstream = statusRes.Upstream
	snap.Ahead = statusRes.Ahead
	snap.Behind = statusRes.Behind
	snap.Changes = statusRes.Changes
	snap.State = detectRepoState(ctx, repoPath, statusRes.ConflictFiles)
	snap.LocalBranches = branches.local
	snap.RemoteBranches = branches.remote
	snap.Stashes = stashes
	snap.Tags = tags
	snap.Authors = authors
	snap.Remotes = remotes
	snap.Graph = graph
	return snap, nil
}

func listBranches(ctx context.Context, repoPath string) ([]BranchInfo, []BranchInfo) {
	const sep = "\x1f"
	fmtStr := "%(refname)" + sep + "%(refname:short)" + sep + "%(HEAD)" + sep + "%(upstream:short)" + sep + "%(upstream:track)" + sep + "%(objectname:short)"
	out, _, _, err := RunGit(ctx, repoPath, "for-each-ref", "--sort=-committerdate", "--format="+fmtStr, "refs/heads", "refs/remotes")
	if err != nil {
		return []BranchInfo{}, []BranchInfo{}
	}

	local := make([]BranchInfo, 0)
	remote := make([]BranchInfo, 0)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, sep)
		if len(parts) < 6 {
			continue
		}
		fullName, shortName, headMark, upstream, track, hash := parts[0], parts[1], parts[2], parts[3], parts[4], parts[5]
		if strings.HasPrefix(fullName, "refs/remotes/") && strings.HasSuffix(shortName, "/HEAD") {
			continue
		}
		ahead, behind := parseTrack(track)
		isRemote := strings.HasPrefix(fullName, "refs/remotes/")
		remoteName := ""
		if isRemote {
			if idx := strings.Index(shortName, "/"); idx > 0 {
				remoteName = shortName[:idx]
			}
		}
		b := BranchInfo{
			Name:      shortName,
			FullName:  fullName,
			IsCurrent: headMark == "*",
			IsRemote:  isRemote,
			Remote:    remoteName,
			Upstream:  upstream,
			Ahead:     ahead,
			Behind:    behind,
			Hash:      hash,
		}
		if isRemote {
			remote = append(remote, b)
		} else {
			local = append(local, b)
		}
	}
	return local, remote
}

func parseTrack(track string) (int, int) {
	if track == "" {
		return 0, 0
	}
	track = strings.Trim(track, "[]")
	var ahead, behind int
	for _, seg := range strings.Split(track, ",") {
		seg = strings.TrimSpace(seg)
		if strings.HasPrefix(seg, "ahead ") {
			ahead, _ = strconv.Atoi(strings.TrimPrefix(seg, "ahead "))
		} else if strings.HasPrefix(seg, "behind ") {
			behind, _ = strconv.Atoi(strings.TrimPrefix(seg, "behind "))
		}
	}
	return ahead, behind
}

func listStashes(ctx context.Context, repoPath string) []StashEntry {
	out, _, _, err := RunGit(ctx, repoPath, "stash", "list", "--format=%gd\x1f%H\x1f%gs\x1f%ar\x1f%ci")
	if err != nil || strings.TrimSpace(out) == "" {
		return []StashEntry{}
	}
	res := make([]StashEntry, 0)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\x1f")
		if len(parts) < 5 {
			continue
		}
		dateStr := strings.TrimSpace(parts[4])
		if len(dateStr) >= 19 {
			dateStr = dateStr[:19]
		}
		res = append(res, StashEntry{
			Ref:     parts[0],
			Hash:    parts[1],
			Message: parts[2],
			Time:    parts[3],
			Date:    dateStr,
		})
	}
	return res
}

func listTags(ctx context.Context, repoPath string) []string {
	out, _, _, err := RunGit(ctx, repoPath, "tag", "--sort=-creatordate")
	if err != nil || strings.TrimSpace(out) == "" {
		return []string{}
	}
	tags := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

func listAuthors(ctx context.Context, repoPath string) []string {
	out, _, _, err := RunGit(ctx, repoPath, "log", "--exclude=refs/stash", "--all", "-n", "1000", "--format=%an")
	if err != nil || strings.TrimSpace(out) == "" {
		return []string{}
	}
	seen := make(map[string]struct{})
	authors := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		a := strings.TrimSpace(line)
		if a == "" {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		authors = append(authors, a)
	}
	return authors
}

func listRemotes(ctx context.Context, repoPath string) []string {
	out, _, _, err := RunGit(ctx, repoPath, "remote")
	if err != nil || strings.TrimSpace(out) == "" {
		return []string{}
	}
	res := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		r := strings.TrimSpace(line)
		if r != "" {
			res = append(res, r)
		}
	}
	return res
}
