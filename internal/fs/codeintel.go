package fs

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxCodeIntelFiles     = 2000
	maxCodeIntelFileBytes = 512 * 1024
	maxCodeIntelMatches   = 200
)

// ImportPathCandidate describes a relative file or directory completion item for import statements.
type ImportPathCandidate struct {
	Label      string `json:"label"`
	InsertText string `json:"insertText"`
	RelPath    string `json:"relPath"`
	IsDir      bool   `json:"isDir"`
}

// ExportedSymbol describes an exported function, constant, class, type, or value in a source file.
type ExportedSymbol struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
}

// SymbolLocation points to a 1-based line and column match inside a repository file.
type SymbolLocation struct {
	RelPath string `json:"relPath"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	EndCol  int    `json:"endCol"`
	Preview string `json:"preview"`
	Kind    string `json:"kind"`
}

// SymbolSearchResult separates symbol definitions and usage/call references across the repository.
type SymbolSearchResult struct {
	Definitions []SymbolLocation `json:"definitions"`
	References  []SymbolLocation `json:"references"`
	Truncated   bool             `json:"truncated"`
}

var resolveExtensions = []string{
	".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue",
	".css", ".scss", ".less", ".json", ".html", ".htm",
	".go", ".svg", ".md", ".yaml", ".yml",
}

var resolveIndexFiles = []string{
	"index.ts", "index.tsx", "index.js", "index.jsx", "index.mjs", "index.vue", "index.css",
}

var searchableSourceExts = map[string]bool{
	".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".ts": true, ".tsx": true, ".mts": true, ".cts": true,
	".vue": true, ".go": true,
	".html": true, ".htm": true, ".css": true, ".scss": true, ".less": true,
	".py": true, ".java": true, ".rs": true, ".c": true, ".h": true, ".cpp": true, ".hpp": true,
}

type pathAliasRule struct {
	prefix  string
	targets []string // repo-relative target prefixes
}

var (
	reLineCommentStrip = regexp.MustCompile(`(?m)//.*$`)
	reBlockComment     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reTrailingComma    = regexp.MustCompile(`,\s*([}\]])`)
	reValidIdent       = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
)

func stripJSONC(raw []byte) []byte {
	s := reBlockComment.ReplaceAll(raw, nil)
	// Strip // comments only outside double-quoted strings line by line
	lines := bytes.Split(s, []byte("\n"))
	for i, line := range lines {
		inStr := false
		escaped := false
		for j := 0; j < len(line); j++ {
			b := line[j]
			if inStr {
				if escaped {
					escaped = false
				} else if b == '\\' {
					escaped = true
				} else if b == '"' {
					inStr = false
				}
				continue
			}
			if b == '"' {
				inStr = true
			} else if b == '/' && j+1 < len(line) && line[j+1] == '/' {
				lines[i] = line[:j]
				break
			}
		}
	}
	s = bytes.Join(lines, []byte("\n"))
	s = reTrailingComma.ReplaceAll(s, []byte("$1"))
	return s
}

func loadPathAliases(repoPath, fromRelPath string) []pathAliasRule {
	var rules []pathAliasRule
	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return defaultAliasRules()
	}

	dir := path.Dir(filepath.ToSlash(strings.TrimSpace(fromRelPath)))
	if dir == "." || dir == "/" {
		dir = ""
	}

	visited := map[string]bool{}
	for {
		if !visited[dir] {
			visited[dir] = true
			for _, cfgName := range []string{"tsconfig.json", "jsconfig.json"} {
				relCfg := cfgName
				if dir != "" {
					relCfg = dir + "/" + cfgName
				}
				_, absCfg, err := resolveSafePath(repoPath, relCfg, true)
				if err != nil {
					continue
				}
				data, err := os.ReadFile(absCfg)
				if err != nil || len(data) > maxCodeIntelFileBytes {
					continue
				}
				var parsed struct {
					CompilerOptions struct {
						BaseURL string              `json:"baseUrl"`
						Paths   map[string][]string `json:"paths"`
					} `json:"compilerOptions"`
				}
				if err := json.Unmarshal(stripJSONC(data), &parsed); err != nil {
					continue
				}
				baseRel := dir
				if parsed.CompilerOptions.BaseURL != "" {
					baseRel = path.Clean(path.Join(dir, filepath.ToSlash(parsed.CompilerOptions.BaseURL)))
					if baseRel == "." {
						baseRel = ""
					}
				}
				for pattern, targets := range parsed.CompilerOptions.Paths {
					if !strings.HasSuffix(pattern, "*") {
						continue
					}
					prefix := strings.TrimSuffix(pattern, "*")
					var resolvedTargets []string
					for _, t := range targets {
						trimmed := strings.TrimSuffix(filepath.ToSlash(t), "*")
						joined := path.Clean(path.Join(baseRel, trimmed))
						if joined == "." {
							joined = ""
						} else if !strings.HasSuffix(joined, "/") && strings.HasSuffix(trimmed, "/") {
							joined += "/"
						}
						if joined != "" && !strings.HasSuffix(joined, "/") {
							joined += "/"
						}
						// Ensure candidate target stays inside repo
						if absCheck := filepath.Join(rootReal, filepath.FromSlash(joined)); isWithinRoot(rootReal, absCheck) {
							resolvedTargets = append(resolvedTargets, joined)
						}
					}
					if len(resolvedTargets) > 0 {
						rules = append(rules, pathAliasRule{prefix: prefix, targets: resolvedTargets})
					}
				}
			}
		}
		if dir == "" {
			break
		}
		next := path.Dir(dir)
		if next == "." || next == dir {
			dir = ""
		} else {
			dir = next
		}
	}

	rules = append(rules, defaultAliasRules()...)
	return rules
}

func defaultAliasRules() []pathAliasRule {
	return []pathAliasRule{
		{prefix: "@/", targets: []string{"src/", "frontend/src/"}},
		{prefix: "~/", targets: []string{"src/", "frontend/src/"}},
	}
}

func probeFileRelPath(repoPath, relCandidate string) (string, bool) {
	cleaned := path.Clean(filepath.ToSlash(strings.TrimSpace(relCandidate)))
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return "", false
	}

	checkOne := func(p string) (string, bool) {
		rootReal, absTarget, err := resolveSafePath(repoPath, p, true)
		if err != nil {
			return "", false
		}
		info, err := os.Stat(absTarget)
		if err != nil || info.IsDir() {
			return "", false
		}
		rel, err := filepath.Rel(rootReal, absTarget)
		if err != nil {
			return "", false
		}
		return filepath.ToSlash(rel), true
	}

	if found, ok := checkOne(cleaned); ok {
		return found, true
	}

	if path.Ext(cleaned) == "" {
		for _, ext := range resolveExtensions {
			if found, ok := checkOne(cleaned + ext); ok {
				return found, true
			}
		}
	} else {
		// Handle TypeScript ESM convention importing `.js` when source file is `.ts`/`.tsx`
		ext := strings.ToLower(path.Ext(cleaned))
		if ext == ".js" || ext == ".jsx" || ext == ".mjs" {
			stem := strings.TrimSuffix(cleaned, path.Ext(cleaned))
			for _, altExt := range []string{".ts", ".tsx", ".mts", ".vue"} {
				if found, ok := checkOne(stem + altExt); ok {
					return found, true
				}
			}
		}
	}

	// Check directory index files
	for _, idx := range resolveIndexFiles {
		if found, ok := checkOne(path.Join(cleaned, idx)); ok {
			return found, true
		}
	}
	return "", false
}

// ResolveImportPath resolves an import/require/src specifier from fromRelPath to a repo-relative file path.
func ResolveImportPath(repoPath, fromRelPath, specifier string) (string, error) {
	spec := strings.TrimSpace(specifier)
	if spec == "" {
		return "", nil
	}
	if i := strings.IndexAny(spec, "?#"); i >= 0 {
		spec = spec[:i]
	}
	if spec == "" {
		return "", nil
	}
	lower := strings.ToLower(spec)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "mailto:") {
		return "", nil
	}

	fromDir := path.Dir(filepath.ToSlash(strings.TrimSpace(fromRelPath)))
	if fromDir == "." || fromDir == "/" {
		fromDir = ""
	}

	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		joined := path.Clean(path.Join(fromDir, spec))
		if strings.HasPrefix(joined, "..") {
			return "", nil
		}
		if found, ok := probeFileRelPath(repoPath, joined); ok {
			return found, nil
		}
		return "", nil
	}

	if strings.HasPrefix(spec, "/") {
		trimmed := strings.TrimPrefix(spec, "/")
		if found, ok := probeFileRelPath(repoPath, trimmed); ok {
			return found, nil
		}
		return "", nil
	}

	// Try alias rules (tsconfig/jsconfig + defaults)
	for _, rule := range loadPathAliases(repoPath, fromRelPath) {
		if strings.HasPrefix(spec, rule.prefix) {
			rest := strings.TrimPrefix(spec, rule.prefix)
			for _, targetPrefix := range rule.targets {
				if found, ok := probeFileRelPath(repoPath, path.Join(targetPrefix, rest)); ok {
					return found, nil
				}
			}
		}
	}

	// Fallback: try sibling relative path (e.g. HTML href="style.css" or src="holdem.js")
	if fromDir != "" {
		if found, ok := probeFileRelPath(repoPath, path.Join(fromDir, spec)); ok {
			return found, nil
		}
	}
	if found, ok := probeFileRelPath(repoPath, spec); ok {
		return found, nil
	}

	return "", nil
}

// ListImportPathCandidates lists safe file/directory completions for an import path prefix.
func ListImportPathCandidates(repoPath, fromRelPath, prefix string) ([]ImportPathCandidate, error) {
	raw := strings.TrimSpace(prefix)
	if raw == "" {
		return []ImportPathCandidate{}, nil
	}

	fromDir := path.Dir(filepath.ToSlash(strings.TrimSpace(fromRelPath)))
	if fromDir == "." || fromDir == "/" {
		fromDir = ""
	}
	fromCleaned := path.Clean(filepath.ToSlash(strings.TrimSpace(fromRelPath)))

	type dirQuery struct {
		repoDir      string
		insertPrefix string
		filter       string
	}
	var queries []dirQuery

	splitPrefix := func(s string) (dirPart, namePart string) {
		if idx := strings.LastIndex(s, "/"); idx >= 0 {
			return s[:idx+1], s[idx+1:]
		}
		return "", s
	}

	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../") {
		dirPart, namePart := splitPrefix(raw)
		repoDir := path.Clean(path.Join(fromDir, dirPart))
		if repoDir == "." {
			repoDir = ""
		}
		if !strings.HasPrefix(repoDir, "..") {
			queries = append(queries, dirQuery{repoDir: repoDir, insertPrefix: dirPart, filter: namePart})
		}
	} else if strings.HasPrefix(raw, "/") {
		dirPart, namePart := splitPrefix(raw)
		repoDir := strings.Trim(path.Clean(dirPart), "/")
		if repoDir == "." {
			repoDir = ""
		}
		queries = append(queries, dirQuery{repoDir: repoDir, insertPrefix: dirPart, filter: namePart})
	} else {
		for _, rule := range loadPathAliases(repoPath, fromRelPath) {
			if strings.HasPrefix(raw, rule.prefix) {
				dirPart, namePart := splitPrefix(raw)
				restDir := strings.TrimPrefix(dirPart, rule.prefix)
				for _, targetPrefix := range rule.targets {
					repoDir := path.Clean(path.Join(targetPrefix, restDir))
					if repoDir == "." {
						repoDir = ""
					}
					queries = append(queries, dirQuery{repoDir: repoDir, insertPrefix: dirPart, filter: namePart})
				}
				break
			}
		}
	}

	seen := map[string]bool{}
	res := make([]ImportPathCandidate, 0, 32)
	for _, q := range queries {
		rootReal, targetAbs, err := resolveSafePath(repoPath, q.repoDir, true)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(targetAbs)
		if err != nil {
			continue
		}
		filterLower := strings.ToLower(q.filter)
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && ignoredDirs[name] {
				continue
			}
			if strings.HasPrefix(name, ".") && !strings.HasPrefix(q.filter, ".") {
				continue
			}
			if filterLower != "" && !strings.HasPrefix(strings.ToLower(name), filterLower) {
				continue
			}
			absChild := filepath.Join(targetAbs, name)
			rel, err := filepath.Rel(rootReal, absChild)
			if err != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if !entry.IsDir() && relSlash == fromCleaned {
				continue
			}
			if seen[relSlash] {
				continue
			}
			seen[relSlash] = true

			insertText := q.insertPrefix + name
			if entry.IsDir() {
				insertText += "/"
			}
			res = append(res, ImportPathCandidate{
				Label:      name,
				InsertText: insertText,
				RelPath:    relSlash,
				IsDir:      entry.IsDir(),
			})
		}
	}

	sort.Slice(res, func(i, j int) bool {
		if res[i].IsDir != res[j].IsDir {
			return res[i].IsDir
		}
		return strings.ToLower(res[i].Label) < strings.ToLower(res[j].Label)
	})
	if len(res) > 80 {
		res = res[:80]
	}
	return res, nil
}

// =========================================================================
// Export Extraction
// =========================================================================

var (
	reVueScriptTag      = regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`)
	reJSExportDecl      = regexp.MustCompile(`^\s*export\s+(?:default\s+)?(?:declare\s+)?(?:async\s+)?(function\*?|class|abstract\s+class|const|let|var|interface|type|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	reJSExportDefaultId = regexp.MustCompile(`^\s*export\s+default\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*;?\s*$`)
	reJSExportList      = regexp.MustCompile(`(?s)\bexport\s*\{([^}]+)\}`)
	reJSExportItem      = regexp.MustCompile(`([A-Za-z_$][A-Za-z0-9_$]*)(?:\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*))?`)
	reCJSExportsProp    = regexp.MustCompile(`^\s*(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=`)
	reGoFuncExport      = regexp.MustCompile(`^\s*func\s+(?:\([^)]*\)\s*)?([A-Z][A-Za-z0-9_]*)\s*(\([^)]*\).*)?`)
	reGoTypeExport      = regexp.MustCompile(`^\s*type\s+([A-Z][A-Za-z0-9_]*)\b`)
	reGoVarConstExport  = regexp.MustCompile(`^\s*(?:const|var)\s+([A-Z][A-Za-z0-9_]*)\b`)
)

func lineColAtOffset(text string, offset int) (int, int) {
	if offset < 0 {
		return 1, 1
	}
	if offset > len(text) {
		offset = len(text)
	}
	line := 1 + strings.Count(text[:offset], "\n")
	lastNL := strings.LastIndex(text[:offset], "\n")
	col := offset - lastNL
	return line, col
}

// ExtractFileExports extracts exported symbols and their 1-based locations from a repo file.
func ExtractFileExports(repoPath, relPath string) ([]ExportedSymbol, error) {
	_, absTarget, err := resolveSafePath(repoPath, relPath, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absTarget)
	if err != nil || info.IsDir() || info.Size() > maxCodeIntelFileBytes {
		return []ExportedSymbol{}, nil
	}
	data, err := os.ReadFile(absTarget)
	if err != nil {
		return nil, err
	}
	if isBinarySample(data) {
		return []ExportedSymbol{}, nil
	}
	return extractExportsFromContent(relPath, string(data)), nil
}

func extractExportsFromContent(relPath, content string) []ExportedSymbol {
	ext := strings.ToLower(filepath.Ext(relPath))
	if ext == ".go" {
		return extractGoExports(content)
	}
	if ext == ".vue" {
		var out []ExportedSymbol
		seen := map[string]bool{}
		for _, sub := range reVueScriptTag.FindAllStringSubmatchIndex(content, -1) {
			if len(sub) < 4 {
				continue
			}
			innerStart, innerEnd := sub[2], sub[3]
			baseLine, _ := lineColAtOffset(content, innerStart)
			scriptText := content[innerStart:innerEnd]
			for _, sym := range extractJSExports(scriptText, baseLine-1) {
				if !seen[sym.Name] {
					seen[sym.Name] = true
					out = append(out, sym)
				}
			}
		}
		return out
	}
	return extractJSExports(content, 0)
}

func extractJSExports(content string, lineOffset int) []ExportedSymbol {
	var out []ExportedSymbol
	seen := map[string]bool{}
	add := func(sym ExportedSymbol) {
		if sym.Name == "" || sym.Name == "default" && seen["default"] {
			return
		}
		if seen[sym.Name] {
			return
		}
		seen[sym.Name] = true
		out = append(out, sym)
	}

	lines := strings.Split(content, "\n")
	for idx, rawLine := range lines {
		lineNo := idx + 1 + lineOffset
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
			continue
		}
		if m := reJSExportDecl.FindStringSubmatchIndex(rawLine); len(m) >= 6 {
			kw := strings.TrimSpace(rawLine[m[2]:m[3]])
			name := rawLine[m[4]:m[5]]
			kind := normalizeExportKind(kw)
			add(ExportedSymbol{
				Name:   name,
				Kind:   kind,
				Detail: truncatePreview(trimmed, 90),
				Line:   lineNo,
				Col:    m[4] + 1,
			})
			continue
		}
		if m := reJSExportDefaultId.FindStringSubmatchIndex(rawLine); len(m) >= 4 {
			name := rawLine[m[2]:m[3]]
			if name != "function" && name != "class" && name != "async" {
				add(ExportedSymbol{
					Name:   name,
					Kind:   "export",
					Detail: truncatePreview(trimmed, 90),
					Line:   lineNo,
					Col:    m[2] + 1,
				})
			}
			continue
		}
		if m := reCJSExportsProp.FindStringSubmatchIndex(rawLine); len(m) >= 4 {
			name := rawLine[m[2]:m[3]]
			add(ExportedSymbol{
				Name:   name,
				Kind:   "export",
				Detail: truncatePreview(trimmed, 90),
				Line:   lineNo,
				Col:    m[2] + 1,
			})
		}
	}

	// Handle `export { a, b as c }` (single-line or multi-line)
	for _, block := range reJSExportList.FindAllStringSubmatchIndex(content, -1) {
		if len(block) < 4 {
			continue
		}
		innerStart, innerEnd := block[2], block[3]
		inner := content[innerStart:innerEnd]
		for _, item := range reJSExportItem.FindAllStringSubmatchIndex(inner, -1) {
			if len(item) < 4 {
				continue
			}
			orig := inner[item[2]:item[3]]
			exported := orig
			colOffset := innerStart + item[2]
			if len(item) >= 6 && item[4] >= 0 && item[5] >= 0 {
				exported = inner[item[4]:item[5]]
				colOffset = innerStart + item[4]
			}
			if exported == "type" || exported == "from" {
				continue
			}
			ln, col := lineColAtOffset(content, colOffset)
			add(ExportedSymbol{
				Name:   exported,
				Kind:   "export",
				Detail: "export { " + orig + " }",
				Line:   ln + lineOffset,
				Col:    col,
			})
		}
	}

	return out
}

func extractGoExports(content string) []ExportedSymbol {
	var out []ExportedSymbol
	seen := map[string]bool{}
	lines := strings.Split(content, "\n")
	for idx, rawLine := range lines {
		lineNo := idx + 1
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := reGoFuncExport.FindStringSubmatchIndex(rawLine); len(m) >= 4 {
			name := rawLine[m[2]:m[3]]
			if !seen[name] {
				seen[name] = true
				out = append(out, ExportedSymbol{
					Name:   name,
					Kind:   "function",
					Detail: truncatePreview(trimmed, 90),
					Line:   lineNo,
					Col:    m[2] + 1,
				})
			}
			continue
		}
		if m := reGoTypeExport.FindStringSubmatchIndex(rawLine); len(m) >= 4 {
			name := rawLine[m[2]:m[3]]
			if !seen[name] {
				seen[name] = true
				out = append(out, ExportedSymbol{
					Name:   name,
					Kind:   "type",
					Detail: truncatePreview(trimmed, 90),
					Line:   lineNo,
					Col:    m[2] + 1,
				})
			}
			continue
		}
		if m := reGoVarConstExport.FindStringSubmatchIndex(rawLine); len(m) >= 4 {
			name := rawLine[m[2]:m[3]]
			if !seen[name] {
				seen[name] = true
				out = append(out, ExportedSymbol{
					Name:   name,
					Kind:   "const",
					Detail: truncatePreview(trimmed, 90),
					Line:   lineNo,
					Col:    m[2] + 1,
				})
			}
		}
	}
	return out
}

func normalizeExportKind(kw string) string {
	switch {
	case strings.HasPrefix(kw, "function"):
		return "function"
	case strings.Contains(kw, "class"):
		return "class"
	case kw == "interface" || kw == "type" || kw == "enum":
		return "type"
	default:
		return "const"
	}
}

func truncatePreview(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLen-1]) + "…"
}

func isBinarySample(data []byte) bool {
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// =========================================================================
// Repo-Wide Symbol Search (Definitions & References)
// =========================================================================

// SearchCodeSymbols scans repository source files concurrently for definitions and call/usage references.
func SearchCodeSymbols(repoPath, symbol, currentRelPath string) (SymbolSearchResult, error) {
	res := SymbolSearchResult{
		Definitions: []SymbolLocation{},
		References:  []SymbolLocation{},
	}
	sym := strings.TrimSpace(symbol)
	if !reValidIdent.MatchString(sym) {
		return res, nil
	}
	rootReal, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return res, err
	}

	type fileTask struct {
		absPath string
		relPath string
	}
	tasks := make([]fileTask, 0, 256)
	truncatedFiles := false

	_ = filepath.WalkDir(rootReal, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p == rootReal {
				return nil
			}
			if ignoredDirs[name] || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if len(tasks) >= maxCodeIntelFiles {
			truncatedFiles = true
			return filepath.SkipAll
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !searchableSourceExts[ext] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > maxCodeIntelFileBytes {
			return nil
		}
		rel, err := filepath.Rel(rootReal, p)
		if err != nil {
			return nil
		}
		tasks = append(tasks, fileTask{absPath: p, relPath: filepath.ToSlash(rel)})
		return nil
	})

	symBytes := []byte(sym)
	workerCount := runtime.NumCPU()
	if workerCount > 8 {
		workerCount = 8
	}
	if workerCount < 2 {
		workerCount = 2
	}

	taskCh := make(chan fileTask, len(tasks))
	for _, t := range tasks {
		taskCh <- t
	}
	close(taskCh)

	var (
		mu   sync.Mutex
		defs []SymbolLocation
		refs []SymbolLocation
		wg   sync.WaitGroup
	)

	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range taskCh {
				data, err := os.ReadFile(t.absPath)
				if err != nil || len(data) == 0 || !bytes.Contains(data, symBytes) || isBinarySample(data) {
					continue
				}
				fDefs, fRefs := scanFileForSymbol(t.relPath, string(data), sym)
				if len(fDefs) == 0 && len(fRefs) == 0 {
					continue
				}
				mu.Lock()
				defs = append(defs, fDefs...)
				refs = append(refs, fRefs...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	curClean := path.Clean(filepath.ToSlash(strings.TrimSpace(currentRelPath)))
	curDir := path.Dir(curClean)
	sortLocs := func(locs []SymbolLocation) {
		sort.Slice(locs, func(i, j int) bool {
			a, b := locs[i], locs[j]
			aCur := a.RelPath == curClean
			bCur := b.RelPath == curClean
			if aCur != bCur {
				return aCur
			}
			aSameDir := path.Dir(a.RelPath) == curDir
			bSameDir := path.Dir(b.RelPath) == curDir
			if aSameDir != bSameDir {
				return aSameDir
			}
			if a.RelPath != b.RelPath {
				return a.RelPath < b.RelPath
			}
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			return a.Col < b.Col
		})
	}
	sortLocs(defs)
	sortLocs(refs)

	truncated := truncatedFiles
	if len(defs) > maxCodeIntelMatches {
		defs = defs[:maxCodeIntelMatches]
		truncated = true
	}
	if len(refs) > maxCodeIntelMatches {
		refs = refs[:maxCodeIntelMatches]
		truncated = true
	}

	res.Definitions = defs
	res.References = refs
	res.Truncated = truncated
	return res, nil
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func isIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

func scanFileForSymbol(relPath, content, sym string) (defs []SymbolLocation, refs []SymbolLocation) {
	ext := strings.ToLower(filepath.Ext(relPath))
	isGo := ext == ".go"
	lines := strings.Split(content, "\n")
	inBlockComment := false

	for idx, rawLine := range lines {
		lineNo := idx + 1
		if !strings.Contains(rawLine, sym) {
			inBlockComment = updateBlockCommentState(rawLine, inBlockComment)
			continue
		}

		// Strip comments & string contents into spaces while preserving byte indices
		masked, nextBlock := maskLineCommentsAndStrings(rawLine, inBlockComment)
		inBlockComment = nextBlock

		trimmed := strings.TrimSpace(masked)
		if trimmed == "" {
			continue
		}
		// Skip pure import lines from both definitions and call references
		if isImportLine(trimmed) {
			continue
		}

		// Find all whole-word matches in masked line
		searchFrom := 0
		for {
			pos := strings.Index(masked[searchFrom:], sym)
			if pos < 0 {
				break
			}
			col0 := searchFrom + pos
			end0 := col0 + len(sym)
			searchFrom = end0

			if col0 > 0 && isIdentByte(masked[col0-1]) {
				continue
			}
			if end0 < len(masked) && isIdentByte(masked[end0]) {
				continue
			}

			// Ignore property access on RHS? Keep `obj.sym` as reference (valid method call),
			// but never classify `obj.sym =` as a top-level definition unless `exports.sym =`.
			loc := SymbolLocation{
				RelPath: relPath,
				Line:    lineNo,
				Col:     col0 + 1,
				EndCol:  end0 + 1,
				Preview: truncatePreview(rawLine, 120),
			}

			if kind, isDef := classifyDefinitionMatch(masked, col0, end0, isGo); isDef {
				loc.Kind = kind
				defs = append(defs, loc)
			} else {
				after := strings.TrimSpace(masked[end0:])
				if strings.HasPrefix(after, "(") {
					loc.Kind = "call"
				} else {
					loc.Kind = "reference"
				}
				refs = append(refs, loc)
			}
		}
	}
	return defs, refs
}

func updateBlockCommentState(line string, inBlock bool) bool {
	i := 0
	for i < len(line) {
		if inBlock {
			if i+1 < len(line) && line[i] == '*' && line[i+1] == '/' {
				inBlock = false
				i += 2
				continue
			}
			i++
			continue
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
			break
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
			inBlock = true
			i += 2
			continue
		}
		i++
	}
	return inBlock
}

func maskLineCommentsAndStrings(line string, inBlock bool) (string, bool) {
	buf := []byte(line)
	var quote byte
	escaped := false
	for i := 0; i < len(buf); i++ {
		if inBlock {
			if i+1 < len(buf) && buf[i] == '*' && buf[i+1] == '/' {
				buf[i] = ' '
				buf[i+1] = ' '
				inBlock = false
				i++
				continue
			}
			buf[i] = ' '
			continue
		}
		if quote != 0 {
			ch := buf[i]
			buf[i] = ' '
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if i+1 < len(buf) && buf[i] == '/' && buf[i+1] == '/' {
			for j := i; j < len(buf); j++ {
				buf[j] = ' '
			}
			break
		}
		if i+1 < len(buf) && buf[i] == '/' && buf[i+1] == '*' {
			buf[i] = ' '
			buf[i+1] = ' '
			inBlock = true
			i++
			continue
		}
		if buf[i] == '\'' || buf[i] == '"' || buf[i] == '`' {
			quote = buf[i]
			buf[i] = ' '
			continue
		}
	}
	return string(buf), inBlock
}

func isImportLine(trimmed string) bool {
	if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "import{") || strings.HasPrefix(trimmed, "import(") {
		return true
	}
	return false
}

func classifyDefinitionMatch(masked string, col0, end0 int, isGo bool) (string, bool) {
	before := strings.TrimSpace(masked[:col0])
	after := strings.TrimSpace(masked[end0:])

	if isGo {
		if before == "func" || (strings.HasPrefix(before, "func ") && strings.HasSuffix(before, ")")) {
			return "function", true
		}
		if before == "type" {
			return "type", true
		}
		if before == "const" || before == "var" {
			return "const", true
		}
		if strings.HasPrefix(after, ":=") {
			return "const", true
		}
		return "", false
	}

	// JS / TS / Vue definitions
	if before == "function" || strings.HasSuffix(before, " function") || strings.HasSuffix(before, " function*") || before == "function*" {
		return "function", true
	}
	if before == "class" || strings.HasSuffix(before, " class") {
		return "class", true
	}
	if before == "interface" || strings.HasSuffix(before, " interface") ||
		before == "type" || strings.HasSuffix(before, " type") ||
		before == "enum" || strings.HasSuffix(before, " enum") {
		return "type", true
	}
	if before == "const" || before == "let" || before == "var" ||
		strings.HasSuffix(before, " const") || strings.HasSuffix(before, " let") || strings.HasSuffix(before, " var") {
		if strings.Contains(after, "=>") || strings.HasPrefix(after, "= function") || strings.HasPrefix(after, "= async") {
			return "function", true
		}
		return "const", true
	}
	// Class or object method: `foo(...) {` or `async foo(...) {`
	if (before == "" || before == "async" || before == "static" || before == "static async" ||
		before == "public" || before == "private" || before == "protected" || before == "get" || before == "set") &&
		strings.HasPrefix(after, "(") && strings.Contains(after, "{") {
		return "method", true
	}
	// Object property function: `foo: (...) =>` or `foo: function`
	if before == "" && strings.HasPrefix(after, ":") {
		rest := strings.TrimSpace(after[1:])
		if strings.Contains(rest, "=>") || strings.HasPrefix(rest, "function") || strings.HasPrefix(rest, "async ") {
			return "method", true
		}
	}
	return "", false
}
