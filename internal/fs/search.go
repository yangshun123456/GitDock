package fs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxSearchFiles       = 8000
	maxSearchFileBytes   = 1024 * 1024
	defaultMaxSearchHits = 300
	maxSearchPreviewLen  = 240
)

var binarySearchExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".bmp": true, ".ico": true, ".avif": true, ".mp4": true, ".mp3": true,
	".wav": true, ".mov": true, ".pdf": true, ".zip": true, ".gz": true,
	".tar": true, ".7z": true, ".rar": true, ".woff": true, ".woff2": true,
	".ttf": true, ".otf": true, ".eot": true, ".exe": true, ".dll": true,
	".so": true, ".dylib": true, ".dmg": true, ".class": true, ".jar": true,
	".pyc": true, ".wasm": true, ".lockb": true,
}

// ProjectSearchMatch represents a single text match inside a repository file.
type ProjectSearchMatch struct {
	RelPath string `json:"relPath"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	EndCol  int    `json:"endCol"`
	Preview string `json:"preview"`
}

// ProjectSearchResult carries matched lines and summary metadata for project-wide search.
type ProjectSearchResult struct {
	Matches      []ProjectSearchMatch `json:"matches"`
	FileCount    int                  `json:"fileCount"`
	ScannedFiles int                  `json:"scannedFiles"`
	Truncated    bool                 `json:"truncated"`
}

func matchesFileFilter(relPath, filterRaw string) bool {
	trimmed := strings.TrimSpace(filterRaw)
	if trimmed == "" {
		return true
	}
	lowerRel := strings.ToLower(relPath)
	base := path.Base(lowerRel)
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ',' || r == ';' || r == ' '
	})
	for _, rawPat := range parts {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" {
			continue
		}
		if strings.ContainsAny(pat, "*?[") {
			if ok, _ := path.Match(pat, base); ok {
				return true
			}
			if ok, _ := path.Match(pat, lowerRel); ok {
				return true
			}
		} else if strings.Contains(lowerRel, pat) {
			return true
		}
	}
	return false
}

func buildPreviewSnippet(line string, byteStart, byteEnd int) string {
	clean := strings.TrimRight(line, "\r")
	if len(clean) <= maxSearchPreviewLen {
		return clean
	}
	start := byteStart - 60
	if start < 0 {
		start = 0
	}
	for start > 0 && !utf8.RuneStart(clean[start]) {
		start--
	}
	end := byteEnd + 120
	if end > len(clean) {
		end = len(clean)
	}
	for end < len(clean) && !utf8.RuneStart(clean[end]) {
		end++
	}
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(clean) {
		suffix = "…"
	}
	return prefix + clean[start:end] + suffix
}

// SearchProjectText performs full-text or regex search across text files inside repoPath.
func SearchProjectText(repoPath, query string, caseSensitive, useRegex bool, fileGlob string, maxResults int) (ProjectSearchResult, error) {
	res := ProjectSearchResult{Matches: []ProjectSearchMatch{}}
	if strings.TrimSpace(repoPath) == "" {
		return res, errors.New("仓库路径不能为空")
	}
	if query == "" {
		return res, nil
	}
	if maxResults <= 0 {
		maxResults = defaultMaxSearchHits
	}

	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return res, err
	}

	var re *regexp.Regexp
	if useRegex {
		pat := query
		if !caseSensitive {
			pat = "(?i)" + pat
		}
		compiled, err := regexp.Compile(pat)
		if err != nil {
			return res, fmt.Errorf("正则表达式无效：%v", err)
		}
		re = compiled
	} else if !caseSensitive {
		// Use case-insensitive literal regex so UTF-8 byte offsets stay exact on original lines
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
	}

	var files []string
	_ = filepath.WalkDir(rootReal, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != rootReal && ignoredDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(files) >= maxSearchFiles {
			return fs.SkipAll
		}
		if binarySearchExts[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		rel, err := filepath.Rel(rootReal, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !matchesFileFilter(relSlash, fileGlob) {
			return nil
		}
		files = append(files, relSlash)
		return nil
	})
	sort.Strings(files)

	matchedFiles := make(map[string]bool)
	for _, relSlash := range files {
		full := filepath.Join(rootReal, filepath.FromSlash(relSlash))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxSearchFileBytes {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		probeLen := len(data)
		if probeLen > 1024 {
			probeLen = 1024
		}
		if bytes.IndexByte(data[:probeLen], 0) >= 0 {
			continue
		}
		res.ScannedFiles++

		content := string(data)
		lines := strings.Split(content, "\n")
		for idx, rawLine := range lines {
			line := strings.TrimRight(rawLine, "\r")
			if line == "" {
				continue
			}
			if re != nil {
				locs := re.FindAllStringIndex(line, -1)
				for _, loc := range locs {
					if loc[0] == loc[1] {
						continue
					}
					if len(res.Matches) >= maxResults {
						res.Truncated = true
						res.FileCount = len(matchedFiles)
						return res, nil
					}
					col := utf8.RuneCountInString(line[:loc[0]]) + 1
					endCol := utf8.RuneCountInString(line[:loc[1]]) + 1
					res.Matches = append(res.Matches, ProjectSearchMatch{
						RelPath: relSlash,
						Line:    idx + 1,
						Col:     col,
						EndCol:  endCol,
						Preview: buildPreviewSnippet(line, loc[0], loc[1]),
					})
					matchedFiles[relSlash] = true
				}
			} else {
				offset := 0
				for {
					pos := strings.Index(line[offset:], query)
					if pos < 0 {
						break
					}
					start := offset + pos
					end := start + len(query)
					if len(res.Matches) >= maxResults {
						res.Truncated = true
						res.FileCount = len(matchedFiles)
						return res, nil
					}
					col := utf8.RuneCountInString(line[:start]) + 1
					endCol := utf8.RuneCountInString(line[:end]) + 1
					res.Matches = append(res.Matches, ProjectSearchMatch{
						RelPath: relSlash,
						Line:    idx + 1,
						Col:     col,
						EndCol:  endCol,
						Preview: buildPreviewSnippet(line, start, end),
					})
					matchedFiles[relSlash] = true
					offset = end
				}
			}
		}
	}

	res.FileCount = len(matchedFiles)
	return res, nil
}
