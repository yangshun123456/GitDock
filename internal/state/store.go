package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const (
	DefaultUIFontSize       = 14
	MinUIFontSize           = 12
	MaxUIFontSize           = 18
	DefaultCodeFontSize     = 12
	MinCodeFontSize         = 10
	MaxCodeFontSize         = 18
	DefaultLeftSidebarWidth = 256
	MinLeftSidebarWidth     = 180
	MaxLeftSidebarWidth     = 480
	DefaultRightPanelWidth  = 352
	MinRightPanelWidth      = 260
	MaxRightPanelWidth      = 620
	DefaultPullStrategy     = "default"
)

// AIConfig persists model provider, API protocol, endpoint, credentials, and commit message style.
type AIConfig struct {
	Protocol       string `json:"protocol"`       // openai | anthropic | gemini
	Provider       string `json:"provider"`       // deepseek | openai | anthropic | gemini | qwen | siliconflow | zhipu | ollama | custom
	BaseURL        string `json:"baseUrl"`
	APIKey         string `json:"apiKey"`
	Model          string `json:"model"`
	CommitStyle    string `json:"commitStyle"`    // conventional-zh | concise-zh | conventional-en
	DetailedCommit bool   `json:"detailedCommit"` // persist "详细" checkbox state for AI commit message generation
}

// WorktreePrefs persists user preferences for Git worktree creation workflows.
type WorktreePrefs struct {
	CopyEnvFiles       bool `json:"copyEnvFiles"`
	InheritNeverCommit bool `json:"inheritNeverCommit"`
}

// AppState persists open repository tabs, active tab, UI theme, font preferences, panel widths, never-commit lists, active worktree mapping, worktree preferences, AI config, and workspace scan root.
type AppState struct {
	OpenRepos                []string            `json:"openRepos"`
	ActiveRepo               string              `json:"activeRepo"`
	Theme                    string              `json:"theme"`
	DefaultScanDir           string              `json:"defaultScanDir"`
	UIFontSize               int                 `json:"uiFontSize"`
	CodeFontSize             int                 `json:"codeFontSize"`
	LeftSidebarWidth         int                 `json:"leftSidebarWidth"`
	RightPanelWidth          int                 `json:"rightPanelWidth"`
	DefaultPullStrategy      string              `json:"defaultPullStrategy"`
	NeverCommitFiles         map[string][]string `json:"neverCommitFiles"`
	ActiveWorktreeByMainRepo map[string]string   `json:"activeWorktreeByMainRepo"`
	WorktreePrefs            WorktreePrefs       `json:"worktreePrefs"`
	AI                       AIConfig            `json:"ai"`
}

// Store reads and atomically writes AppState to a JSON config file.
type Store struct {
	path string
}

// DefaultConfigPath returns <UserConfigDir>/GitDock/state.json.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "GitDock", "state.json"), nil
}

// NewStore creates a state Store backed by configPath.
func NewStore(configPath string) *Store {
	return &Store{path: configPath}
}

func defaultAIConfig() AIConfig {
	return AIConfig{
		Protocol:    "openai",
		Provider:    "deepseek",
		BaseURL:     "https://api.deepseek.com/v1",
		APIKey:      "",
		Model:       "deepseek-chat",
		CommitStyle: "conventional-zh",
	}
}

func defaultState() AppState {
	return AppState{
		OpenRepos:                []string{},
		Theme:                    "dark",
		UIFontSize:               DefaultUIFontSize,
		CodeFontSize:             DefaultCodeFontSize,
		LeftSidebarWidth:         DefaultLeftSidebarWidth,
		RightPanelWidth:          DefaultRightPanelWidth,
		DefaultPullStrategy:      DefaultPullStrategy,
		NeverCommitFiles:         map[string][]string{},
		ActiveWorktreeByMainRepo: map[string]string{},
		WorktreePrefs:            WorktreePrefs{},
		AI:                       defaultAIConfig(),
	}
}

func normalizeState(st *AppState) {
	if st.OpenRepos == nil {
		st.OpenRepos = []string{}
	}
	if st.NeverCommitFiles == nil {
		st.NeverCommitFiles = map[string][]string{}
	}
	if st.ActiveWorktreeByMainRepo == nil {
		st.ActiveWorktreeByMainRepo = map[string]string{}
	}
	if st.Theme != "light" && st.Theme != "dark" {
		st.Theme = "dark"
	}
	if st.UIFontSize == 0 {
		st.UIFontSize = DefaultUIFontSize
	} else if st.UIFontSize < MinUIFontSize {
		st.UIFontSize = MinUIFontSize
	} else if st.UIFontSize > MaxUIFontSize {
		st.UIFontSize = MaxUIFontSize
	}
	if st.CodeFontSize == 0 {
		st.CodeFontSize = DefaultCodeFontSize
	} else if st.CodeFontSize < MinCodeFontSize {
		st.CodeFontSize = MinCodeFontSize
	} else if st.CodeFontSize > MaxCodeFontSize {
		st.CodeFontSize = MaxCodeFontSize
	}
	if st.LeftSidebarWidth == 0 {
		st.LeftSidebarWidth = DefaultLeftSidebarWidth
	} else if st.LeftSidebarWidth < MinLeftSidebarWidth {
		st.LeftSidebarWidth = MinLeftSidebarWidth
	} else if st.LeftSidebarWidth > MaxLeftSidebarWidth {
		st.LeftSidebarWidth = MaxLeftSidebarWidth
	}
	if st.RightPanelWidth == 0 {
		st.RightPanelWidth = DefaultRightPanelWidth
	} else if st.RightPanelWidth < MinRightPanelWidth {
		st.RightPanelWidth = MinRightPanelWidth
	} else if st.RightPanelWidth > MaxRightPanelWidth {
		st.RightPanelWidth = MaxRightPanelWidth
	}
	switch st.DefaultPullStrategy {
	case "default", "ff-only", "rebase", "merge", "fetch":
	default:
		st.DefaultPullStrategy = DefaultPullStrategy
	}
	defAI := defaultAIConfig()
	if st.AI.Protocol != "openai" && st.AI.Protocol != "anthropic" && st.AI.Protocol != "gemini" {
		st.AI.Protocol = defAI.Protocol
	}
	if st.AI.Provider == "" {
		st.AI.Provider = defAI.Provider
	}
	if st.AI.BaseURL == "" {
		st.AI.BaseURL = defAI.BaseURL
	}
	if st.AI.Model == "" {
		st.AI.Model = defAI.Model
	}
	if st.AI.CommitStyle != "conventional-zh" && st.AI.CommitStyle != "concise-zh" && st.AI.CommitStyle != "conventional-en" {
		st.AI.CommitStyle = defAI.CommitStyle
	}
}

// Load reads AppState from disk, returning defaults when the file is missing or malformed.
func (s *Store) Load() (AppState, error) {
	def := defaultState()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return def, err
	}

	var st AppState
	if err := json.Unmarshal(data, &st); err != nil {
		return def, err
	}
	normalizeState(&st)
	return st, nil
}

// Save atomically persists AppState to disk via a temporary file in the target directory.
func (s *Store) Save(st AppState) error {
	normalizeState(&st)

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "state-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_ = tmp.Chmod(0o600)
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
