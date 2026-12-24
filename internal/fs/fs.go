package fs

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	MaxEditableBytes     = 2 * 1024 * 1024
	MaxImagePreviewBytes = 10 * 1024 * 1024
)

var imageExtMime = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
	".avif": "image/avif",
	".svg":  "image/svg+xml",
}

func detectImageMime(relPath string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(relPath))
	mime, ok := imageExtMime[ext]
	return mime, ok
}

var ignoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	".nuxt":        true,
	".next":        true,
	"vendor":       true,
	"target":       true,
}

// FileEntry represents a directory or file item in the lazy file tree.
type FileEntry struct {
	Name      string `json:"name"`
	RelPath   string `json:"relPath"`
	IsDir     bool   `json:"isDir"`
	Size      int64  `json:"size"`
	IsIgnored bool   `json:"isIgnored"`
}

// TextFileContent carries file contents, image preview payload, or large/binary safety flags.
type TextFileContent struct {
	RelPath  string `json:"relPath"`
	Content  string `json:"content"`
	Size     int64  `json:"size"`
	TooLarge bool   `json:"tooLarge"`
	IsBinary bool   `json:"isBinary"`
	IsImage  bool   `json:"isImage"`
	MimeType string `json:"mimeType"`
	DataURL  string `json:"dataUrl"`
}

func isWithinRoot(rootReal, targetReal string) bool {
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

func hasDotGitSegment(cleanedRel string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(cleanedRel), "/") {
		if strings.EqualFold(seg, ".git") {
			return true
		}
	}
	return false
}

func resolveSafePath(repoPath, relPath string, mustExist bool) (string, string, error) {
	if strings.TrimSpace(repoPath) == "" {
		return "", "", errors.New("仓库路径不能为空")
	}
	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return "", "", err
	}

	cleaned := filepath.Clean(filepath.FromSlash(strings.TrimSpace(relPath)))
	if cleaned == "" {
		cleaned = "."
	}
	if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", errors.New("禁止访问仓库根目录以外的路径")
	}
	if hasDotGitSegment(cleaned) {
		return "", "", errors.New("禁止直接访问 .git 内部目录")
	}

	candidate := filepath.Join(rootReal, cleaned)
	if !isWithinRoot(rootReal, candidate) {
		return "", "", errors.New("禁止访问仓库根目录以外的路径")
	}

	if realTarget, err := filepath.EvalSymlinks(candidate); err == nil {
		if !isWithinRoot(rootReal, realTarget) {
			return "", "", errors.New("禁止通过符号链接访问仓库外路径")
		}
		return rootReal, realTarget, nil
	} else if mustExist {
		return "", "", err
	}

	// Walk up to the nearest existing ancestor directory and verify EvalSymlinks stays within rootReal.
	cur := filepath.Dir(candidate)
	for {
		if realAncestor, err := filepath.EvalSymlinks(cur); err == nil {
			if !isWithinRoot(rootReal, realAncestor) {
				return "", "", errors.New("禁止通过符号链接目录写入仓库外路径")
			}
			break
		}
		if cur == rootReal || !isWithinRoot(rootReal, cur) {
			return "", "", errors.New("禁止写入无效或越界路径")
		}
		next := filepath.Dir(cur)
		if next == cur {
			return "", "", errors.New("禁止写入无效或越界路径")
		}
		cur = next
	}
	return rootReal, candidate, nil
}

// ListDirectory lists a single directory level inside repoPath with heavy-folder and hidden filtering.
func ListDirectory(repoPath, relPath string, showHidden bool) ([]FileEntry, error) {
	rootReal, targetDir, err := resolveSafePath(repoPath, relPath, true)
	if err != nil {
		return nil, err
	}

	dirEntries, err := os.ReadDir(targetDir)
	if err != nil {
		return nil, err
	}

	res := make([]FileEntry, 0, len(dirEntries))
	for _, entry := range dirEntries {
		name := entry.Name()
		if entry.IsDir() && ignoredDirs[name] {
			continue
		}
		if name == ".DS_Store" {
			continue
		}
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		absChild := filepath.Join(targetDir, name)
		rel, relErr := filepath.Rel(rootReal, absChild)
		if relErr != nil {
			continue
		}
		res = append(res, FileEntry{
			Name:    name,
			RelPath: filepath.ToSlash(rel),
			IsDir:   entry.IsDir(),
			Size:    info.Size(),
		})
	}

	markGitIgnoredEntries(targetDir, res)

	sort.Slice(res, func(i, j int) bool {
		if res[i].IsDir != res[j].IsDir {
			return res[i].IsDir
		}
		return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name)
	})
	return res, nil
}

// markGitIgnoredEntries runs `git check-ignore --stdin -z` inside targetDir to accurately mark
// files and directories ignored by root, nested, or global .gitignore rules while skipping tracked files.
func markGitIgnoredEntries(targetDir string, entries []FileEntry) {
	if len(entries) == 0 {
		return
	}
	var stdinBuf bytes.Buffer
	for _, entry := range entries {
		stdinBuf.WriteString(entry.Name)
		if entry.IsDir {
			stdinBuf.WriteByte('/')
		}
		stdinBuf.WriteByte(0)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "-c", "core.quotepath=false", "check-ignore", "--stdin", "-z")
	cmd.Dir = targetDir
	cmd.Stdin = &stdinBuf
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	_ = cmd.Run()

	outBytes := stdout.Bytes()
	if len(outBytes) == 0 {
		return
	}
	ignoredNames := make(map[string]struct{})
	for _, token := range bytes.Split(outBytes, []byte{0}) {
		if len(token) == 0 {
			continue
		}
		name := strings.TrimSuffix(string(token), "/")
		if name != "" {
			ignoredNames[name] = struct{}{}
		}
	}
	for i := range entries {
		if _, ok := ignoredNames[entries[i].Name]; ok {
			entries[i].IsIgnored = true
		}
	}
}

// ReadTextFile reads a text file (or image/SVG preview data URL) within safety boundaries.
func ReadTextFile(repoPath, relPath string) (TextFileContent, error) {
	res := TextFileContent{RelPath: relPath}
	_, target, err := resolveSafePath(repoPath, relPath, true)
	if err != nil {
		return res, err
	}
	return readFileContentAt(target, relPath)
}

func readFileContentAt(target, displayPath string) (TextFileContent, error) {
	res := TextFileContent{RelPath: displayPath}
	info, err := os.Stat(target)
	if err != nil {
		return res, err
	}
	if info.IsDir() {
		return res, errors.New("目标为目录，无法作为文件打开")
	}
	res.Size = info.Size()

	mime, isImg := detectImageMime(target)
	if isImg {
		res.IsImage = true
		res.MimeType = mime
		if mime == "image/svg+xml" {
			if info.Size() > MaxImagePreviewBytes {
				res.TooLarge = true
				return res, nil
			}
			data, err := os.ReadFile(target)
			if err != nil {
				return res, err
			}
			res.DataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
			if info.Size() <= MaxEditableBytes {
				sample := data
				if len(sample) > 8192 {
					sample = sample[:8192]
				}
				if bytes.IndexByte(sample, 0) < 0 {
					res.Content = string(data)
				} else {
					res.IsBinary = true
				}
			} else {
				res.IsBinary = true
			}
			return res, nil
		}

		res.IsBinary = true
		if info.Size() > MaxImagePreviewBytes {
			res.TooLarge = true
			return res, nil
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return res, err
		}
		res.DataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
		return res, nil
	}

	if info.Size() > MaxEditableBytes {
		res.TooLarge = true
		return res, nil
	}

	data, err := os.ReadFile(target)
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
	res.Content = string(data)
	return res, nil
}

// WriteTextFile atomically writes updated text content back into a safe repository path.
func WriteTextFile(repoPath, relPath, content string) error {
	if len(content) > MaxEditableBytes {
		return errors.New("文件内容超过 2MB 轻量编辑上限")
	}
	_, target, err := resolveSafePath(repoPath, relPath, false)
	if err != nil {
		return err
	}
	if hasDotGitSegment(relPath) {
		return errors.New("禁止直接修改 .git 内部文件")
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	perm := os.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		perm = info.Mode()
	}

	tmp, err := os.CreateTemp(dir, ".gitdock-edit-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
