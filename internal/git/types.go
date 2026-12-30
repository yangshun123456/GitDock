package git

// RepoBrief summarizes a discovered local Git repository for workspace scanning.
type RepoBrief struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// RepoState describes the repository lifecycle state (normal vs in-progress merge/cherry-pick/rebase).
type RepoState struct {
	Mode           string   `json:"mode"` // normal | merging | cherry-picking | rebasing
	ConflictFiles  []string `json:"conflictFiles"`
	PendingMessage string   `json:"pendingMessage"`
}

// BranchInfo represents a local or remote branch reference.
type BranchInfo struct {
	Name      string `json:"name"`
	FullName  string `json:"fullName"`
	IsCurrent bool   `json:"isCurrent"`
	IsRemote  bool   `json:"isRemote"`
	Remote    string `json:"remote"`
	Upstream  string `json:"upstream"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	Hash      string `json:"hash"`
}

// StashEntry represents a saved stash entry.
type StashEntry struct {
	Ref     string `json:"ref"`
	Hash    string `json:"hash"`
	Message string `json:"message"`
	Time    string `json:"time"`
	Date    string `json:"date"`
}

// ChangedFile represents a file entry in working tree, staging area, or commit details.
type ChangedFile struct {
	Path       string `json:"path"`
	OldPath    string `json:"oldPath"`
	Status     string `json:"status"` // M | A | D | R | ?? | U
	Staged     bool   `json:"staged"`
	Unstaged   bool   `json:"unstaged"`
	Conflicted bool   `json:"conflicted"`
}

// RefBadge represents a branch/tag/HEAD decoration attached to a commit.
type RefBadge struct {
	Name     string `json:"name"`
	FullName string `json:"fullName"`
	Kind     string `json:"kind"` // head | local | remote | tag
}

// CommitNode represents a single commit in the commit graph.
type CommitNode struct {
	Hash         string     `json:"hash"`
	ShortHash    string     `json:"shortHash"`
	Parents      []string   `json:"parents"`
	Author       string     `json:"author"`
	Email        string     `json:"email"`
	Timestamp    int64      `json:"timestamp"`
	RelativeTime string     `json:"relativeTime"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body"`
	Refs         []RefBadge `json:"refs"`
}

// GraphFilter filters and paginates commit graph queries.
type GraphFilter struct {
	Refs    []string `json:"refs"`
	Authors []string `json:"authors"`
	Query   string   `json:"query"`
	Limit   int      `json:"limit"`
	Skip    int      `json:"skip"`
}

// GraphPageResult contains one page of commit nodes and pagination status.
type GraphPageResult struct {
	Commits []CommitNode `json:"commits"`
	HasMore bool         `json:"hasMore"`
}

// RepoSnapshot bundles full repository state for a fast single round-trip UI update.
type RepoSnapshot struct {
	RepoPath       string          `json:"repoPath"`
	RepoName       string          `json:"repoName"`
	NotGitRepo     bool            `json:"notGitRepo,omitempty"`
	CurrentBranch  string          `json:"currentBranch"`
	IsDetached     bool            `json:"isDetached"`
	IsEmpty        bool            `json:"isEmpty"`
	Upstream       string          `json:"upstream"`
	Ahead          int             `json:"ahead"`
	Behind         int             `json:"behind"`
	Remotes        []string        `json:"remotes"`
	State          RepoState       `json:"state"`
	MainRepoPath   string          `json:"mainRepoPath"`
	Worktrees      []WorktreeInfo  `json:"worktrees"`
	LocalBranches  []BranchInfo    `json:"localBranches"`
	RemoteBranches []BranchInfo    `json:"remoteBranches"`
	Stashes        []StashEntry    `json:"stashes"`
	Tags           []string        `json:"tags"`
	Authors        []string        `json:"authors"`
	Changes        []ChangedFile   `json:"changes"`
	Graph          GraphPageResult `json:"graph"`
}

// DiffLine represents a single line inside a diff hunk.
type DiffLine struct {
	OldLine int    `json:"oldLine"`
	NewLine int    `json:"newLine"`
	Type    string `json:"type"` // ctx | add | del
	Content string `json:"content"`
}

// DiffHunk represents one unified diff hunk.
type DiffHunk struct {
	Header string     `json:"header"`
	Lines  []DiffLine `json:"lines"`
}

// FileDiffResult represents parsed diff data for a file.
type FileDiffResult struct {
	Path     string     `json:"path"`
	OldPath  string     `json:"oldPath"`
	Status   string     `json:"status"`
	IsBinary bool       `json:"isBinary"`
	TooLarge bool       `json:"tooLarge"`
	Hunks    []DiffHunk `json:"hunks"`
}

// OpResult reports the structured outcome of a Git write or sync operation.
type OpResult struct {
	Success bool   `json:"success"`
	Code    string `json:"code"` // "" | auth_required | non_fast_forward | conflict | no_upstream | dirty_worktree | error
	Message string `json:"message"`
	Stdout  string `json:"stdout"`
	Stderr  string `json:"stderr"`
}

// BlameLine represents Git blame attribution metadata for a single 1-based line in a file.
type BlameLine struct {
	Line          int    `json:"line"`
	Hash          string `json:"hash"`
	ShortHash     string `json:"shortHash"`
	Author        string `json:"author"`
	Email         string `json:"email"`
	Timestamp     int64  `json:"timestamp"`
	Summary       string `json:"summary"`
	OriginalLine  int    `json:"originalLine"`
	Filename      string `json:"filename"`
	IsUncommitted bool   `json:"isUncommitted"`
}

// FileHistoryEntry represents one commit in a file's or line range's Git history.
type FileHistoryEntry struct {
	Hash         string         `json:"hash"`
	ShortHash    string         `json:"shortHash"`
	Author       string         `json:"author"`
	Email        string         `json:"email"`
	Timestamp    int64          `json:"timestamp"`
	RelativeTime string         `json:"relativeTime"`
	Subject      string         `json:"subject"`
	Body         string         `json:"body"`
	FilePath     string         `json:"filePath"`
	OldPath      string         `json:"oldPath"`
	Status       string         `json:"status"` // M | A | D | R | C
	Diff         FileDiffResult `json:"diff"`
}

// FileHistoryResult bundles paginated file or line-range history entries.
type FileHistoryResult struct {
	Mode      string             `json:"mode"` // "file" | "range"
	FilePath  string             `json:"filePath"`
	StartLine int                `json:"startLine"`
	EndLine   int                `json:"endLine"`
	Entries   []FileHistoryEntry `json:"entries"`
	HasMore   bool               `json:"hasMore"`
}

// WorktreeInfo represents a single Git worktree entry parsed from `git worktree list --porcelain`.
type WorktreeInfo struct {
	Path        string `json:"path"`
	Head        string `json:"head"`
	Branch      string `json:"branch"`
	BranchRef   string `json:"branchRef"`
	IsMain      bool   `json:"isMain"`
	IsCurrent   bool   `json:"isCurrent"`
	IsDetached  bool   `json:"isDetached"`
	IsLocked    bool   `json:"isLocked"`
	LockReason  string `json:"lockReason"`
	IsPrunable  bool   `json:"isPrunable"`
	PruneReason string `json:"pruneReason"`
}

// WorktreeCreateRequest specifies parameters for creating a new Git worktree.
type WorktreeCreateRequest struct {
	RepoPath     string `json:"repoPath"`
	TargetPath   string `json:"targetPath"`
	Mode         string `json:"mode"` // "new-branch" | "existing-local" | "remote-tracking"
	BranchName   string `json:"branchName"`
	StartPoint   string `json:"startPoint"`
	CopyEnvFiles bool   `json:"copyEnvFiles"`
}

// WorktreeCreateResult reports the outcome of creating a worktree and any copied root env files.
type WorktreeCreateResult struct {
	Result         OpResult `json:"result"`
	Path           string   `json:"path"`
	Branch         string   `json:"branch"`
	CopiedEnvFiles []string `json:"copiedEnvFiles"`
}

// WorktreeRemoveRequest specifies parameters for removing a Git worktree and optionally deleting its branch.
type WorktreeRemoveRequest struct {
	MainRepoPath      string `json:"mainRepoPath"`
	TargetPath        string `json:"targetPath"`
	Force             bool   `json:"force"`
	DeleteBranch      bool   `json:"deleteBranch"`
	ForceDeleteBranch bool   `json:"forceDeleteBranch"`
}

// WorktreeStatusSummary summarizes pre-removal safety checks for a worktree.
type WorktreeStatusSummary struct {
	Exists            bool   `json:"exists"`
	ChangeCount       int    `json:"changeCount"`
	UntrackedCount    int    `json:"untrackedCount"`
	BranchMerged      bool   `json:"branchMerged"`
	IsProtectedBranch bool   `json:"isProtectedBranch"`
	Branch            string `json:"branch"`
}
