package git

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxCommandLogEntries = 500
	maxCommandLogOutput  = 12 * 1024
)

// CommandLogEntry records a single git CLI invocation executed by GitDock.
type CommandLogEntry struct {
	ID         string `json:"id"`
	Timestamp  int64  `json:"timestamp"`
	RepoPath   string `json:"repoPath"`
	Command    string `json:"command"`
	Subcommand string `json:"subcommand"`
	Category   string `json:"category"` // "action" | "query"
	ExitCode   int    `json:"exitCode"`
	Success    bool   `json:"success"`
	DurationMs int64  `json:"durationMs"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

var (
	cmdLogMu       sync.RWMutex
	cmdLogEntries  []CommandLogEntry
	cmdLogListener func(CommandLogEntry)
	cmdLogSeq      atomic.Uint64

	reEmbeddedURLCreds = regexp.MustCompile(`(https?://)([^/\s@]+)@`)
)

// SetCommandLogListener registers a callback invoked whenever any git command finishes.
func SetCommandLogListener(fn func(CommandLogEntry)) {
	cmdLogMu.Lock()
	cmdLogListener = fn
	cmdLogMu.Unlock()
}

// GetCommandLogs returns recorded git commands (newest last), optionally filtered by repoPath.
func GetCommandLogs(repoPath string) []CommandLogEntry {
	cmdLogMu.RLock()
	defer cmdLogMu.RUnlock()
	out := make([]CommandLogEntry, 0, len(cmdLogEntries))
	for _, e := range cmdLogEntries {
		if repoPath != "" && e.RepoPath != repoPath {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ClearCommandLogs clears recorded git commands for repoPath (or all repos if repoPath == "").
func ClearCommandLogs(repoPath string) {
	cmdLogMu.Lock()
	defer cmdLogMu.Unlock()
	if repoPath == "" {
		cmdLogEntries = nil
		return
	}
	kept := make([]CommandLogEntry, 0, len(cmdLogEntries))
	for _, e := range cmdLogEntries {
		if e.RepoPath != repoPath {
			kept = append(kept, e)
		}
	}
	cmdLogEntries = kept
}

func maskCredentials(s string) string {
	return reEmbeddedURLCreds.ReplaceAllString(s, "${1}***@")
}

func capLogOutput(s string) string {
	s = maskCredentials(strings.TrimRight(s, "\r\n"))
	if len(s) <= maxCommandLogOutput {
		return s
	}
	return s[:maxCommandLogOutput] + "\n... (输出已截断)"
}

func extractSubcommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-c" || a == "-C" || a == "--git-dir" || a == "--work-tree" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		return strings.ToLower(a), args[i+1:]
	}
	if len(args) > 0 {
		return strings.ToLower(args[0]), args[1:]
	}
	return "", nil
}

// ClassifyGitCommand separates user-initiated/mutating git commands ("action")
// from background read/polling queries ("query").
func ClassifyGitCommand(args []string) string {
	sub, rest := extractSubcommand(args)
	switch sub {
	case "pull", "push", "fetch", "commit", "add", "reset", "restore", "rm",
		"checkout", "switch", "merge", "rebase", "cherry-pick", "revert",
		"clone", "clean", "init", "am", "apply", "mv", "submodule":
		return "action"
	case "stash":
		if len(rest) == 0 {
			return "action"
		}
		switch strings.ToLower(rest[0]) {
		case "list", "show":
			return "query"
		default:
			return "action"
		}
	case "branch":
		for _, a := range rest {
			if a == "-a" || a == "--all" || a == "-r" || a == "--remotes" || a == "--list" || a == "--show-current" {
				return "query"
			}
		}
		if len(rest) == 0 {
			return "query"
		}
		return "action"
	case "tag":
		for _, a := range rest {
			if strings.HasPrefix(a, "--sort") || a == "-l" || a == "--list" {
				return "query"
			}
		}
		if len(rest) == 0 {
			return "query"
		}
		return "action"
	case "remote":
		if len(rest) > 0 {
			switch strings.ToLower(rest[0]) {
			case "add", "remove", "rm", "rename", "set-url", "prune":
				return "action"
			}
		}
		return "query"
	default:
		return "query"
	}
}

// FormatGitCommand produces a readable, credential-masked shell-like git command string.
func FormatGitCommand(args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, "git")
	for _, raw := range args {
		masked := maskCredentials(raw)
		if masked == "" || strings.ContainsAny(masked, " \t\n\"'") {
			parts = append(parts, strconv.Quote(masked))
		} else {
			parts = append(parts, masked)
		}
	}
	return strings.Join(parts, " ")
}

func recordCommandLog(repoPath string, args []string, stdout, stderr string, exitCode int, err error, duration time.Duration) {
	sub, _ := extractSubcommand(args)
	entry := CommandLogEntry{
		ID:         fmt.Sprintf("git-%d", cmdLogSeq.Add(1)),
		Timestamp:  time.Now().UnixMilli(),
		RepoPath:   repoPath,
		Command:    FormatGitCommand(args),
		Subcommand: sub,
		Category:   ClassifyGitCommand(args),
		ExitCode:   exitCode,
		Success:    err == nil && exitCode == 0,
		DurationMs: duration.Milliseconds(),
		Stdout:     capLogOutput(stdout),
		Stderr:     capLogOutput(stderr),
	}

	cmdLogMu.Lock()
	cmdLogEntries = append(cmdLogEntries, entry)
	if len(cmdLogEntries) > maxCommandLogEntries {
		cmdLogEntries = cmdLogEntries[len(cmdLogEntries)-maxCommandLogEntries:]
	}
	listener := cmdLogListener
	cmdLogMu.Unlock()

	if listener != nil {
		listener(entry)
	}
}
