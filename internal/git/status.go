package git

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type parsedStatus struct {
	CurrentBranch string
	IsDetached    bool
	IsEmpty       bool
	Upstream      string
	Ahead         int
	Behind        int
	Changes       []ChangedFile
	ConflictFiles []string
}

func parseStatus(ctx context.Context, repoPath string) (parsedStatus, error) {
	out, _, _, err := RunGit(ctx, repoPath, "status", "--porcelain=v2", "-b", "-uall", "-z")
	if err != nil {
		return parsedStatus{}, err
	}

	res := parsedStatus{
		Changes:       []ChangedFile{},
		ConflictFiles: []string{},
	}

	tokens := strings.Split(out, "\x00")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			continue
		}

		switch {
		case strings.HasPrefix(tok, "# branch.oid "):
			oid := strings.TrimPrefix(tok, "# branch.oid ")
			if oid == "(initial)" {
				res.IsEmpty = true
			}
		case strings.HasPrefix(tok, "# branch.head "):
			head := strings.TrimPrefix(tok, "# branch.head ")
			if head == "(detached)" {
				res.IsDetached = true
				res.CurrentBranch = "HEAD (游离状态)"
			} else {
				res.CurrentBranch = head
			}
		case strings.HasPrefix(tok, "# branch.upstream "):
			res.Upstream = strings.TrimPrefix(tok, "# branch.upstream ")
		case strings.HasPrefix(tok, "# branch.ab "):
			ab := strings.TrimPrefix(tok, "# branch.ab ")
			parts := strings.Fields(ab)
			for _, p := range parts {
				if strings.HasPrefix(p, "+") {
					res.Ahead, _ = strconv.Atoi(strings.TrimPrefix(p, "+"))
				} else if strings.HasPrefix(p, "-") {
					res.Behind, _ = strconv.Atoi(strings.TrimPrefix(p, "-"))
				}
			}
		case strings.HasPrefix(tok, "1 "):
			fields := strings.SplitN(tok, " ", 9)
			if len(fields) == 9 {
				xy := fields[1]
				path := fields[8]
				res.Changes = append(res.Changes, buildChangedFile(xy, path, "", false))
			}
		case strings.HasPrefix(tok, "2 "):
			fields := strings.SplitN(tok, " ", 10)
			if len(fields) == 10 {
				xy := fields[1]
				path := fields[9]
				origPath := ""
				if i+1 < len(tokens) {
					i++
					origPath = tokens[i]
				}
				res.Changes = append(res.Changes, buildChangedFile(xy, path, origPath, false))
			}
		case strings.HasPrefix(tok, "u "):
			fields := strings.SplitN(tok, " ", 11)
			if len(fields) == 11 {
				xy := fields[1]
				path := fields[10]
				res.ConflictFiles = append(res.ConflictFiles, path)
				res.Changes = append(res.Changes, buildChangedFile(xy, path, "", true))
			}
		case strings.HasPrefix(tok, "? "):
			path := strings.TrimPrefix(tok, "? ")
			res.Changes = append(res.Changes, ChangedFile{
				Path:     path,
				Status:   "??",
				Unstaged: true,
			})
		}
	}

	return res, nil
}

func buildChangedFile(xy, path, oldPath string, conflicted bool) ChangedFile {
	var x, y byte = '.', '.'
	if len(xy) >= 2 {
		x, y = xy[0], xy[1]
	}
	staged := x != '.' && !conflicted
	unstaged := y != '.' && !conflicted

	status := "M"
	if conflicted {
		status = "U"
	} else if x != '.' {
		status = string(x)
	} else if y != '.' {
		status = string(y)
	}

	return ChangedFile{
		Path:       path,
		OldPath:    oldPath,
		Status:     status,
		Staged:     staged,
		Unstaged:   unstaged,
		Conflicted: conflicted,
	}
}

func detectRepoState(ctx context.Context, repoPath string, conflictFiles []string) RepoState {
	state := RepoState{
		Mode:          "normal",
		ConflictFiles: conflictFiles,
	}
	if state.ConflictFiles == nil {
		state.ConflictFiles = []string{}
	}

	gitDirOut, _, _, err := RunGit(ctx, repoPath, "rev-parse", "--git-dir")
	if err != nil {
		return state
	}
	gitDir := strings.TrimSpace(gitDirOut)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoPath, gitDir)
	}

	fileExists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(gitDir, rel))
		return err == nil
	}
	readTrim := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(gitDir, rel))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}

	switch {
	case fileExists("MERGE_HEAD"):
		state.Mode = "merging"
		state.PendingMessage = readTrim("MERGE_MSG")
	case fileExists("CHERRY_PICK_HEAD"):
		state.Mode = "cherry-picking"
		state.PendingMessage = readTrim("MERGE_MSG")
	case fileExists("rebase-merge") || fileExists("rebase-apply"):
		state.Mode = "rebasing"
		state.PendingMessage = readTrim(filepath.Join("rebase-merge", "message"))
	}

	return state
}
