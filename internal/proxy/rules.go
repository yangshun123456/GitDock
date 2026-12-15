package proxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
)

type compiledRule struct {
	rule       Rule
	groupName  string
	methods    map[string]struct{}
	re         *regexp.Regexp
	prefixPath string // for wildcard directory MapLocal extraction
}

// RuleEngine evaluates interception, mapping, mock, rewrite, and breakpoint rules across the 6-stage pipeline.
type RuleEngine struct {
	mu    sync.RWMutex
	rules []compiledRule
}

// NewRuleEngine builds a RuleEngine from initial rule groups.
func NewRuleEngine(groups []RuleGroup) *RuleEngine {
	e := &RuleEngine{}
	e.Update(groups)
	return e
}

// Update atomically recompiles all active rules from groups in declaration order.
func (e *RuleEngine) Update(groups []RuleGroup) {
	compiled := make([]compiledRule, 0)
	for _, g := range groups {
		if !g.Enabled {
			continue
		}
		for _, r := range g.Rules {
			if !r.Enabled || strings.TrimSpace(r.Pattern) == "" {
				continue
			}
			cr := compiledRule{
				rule:      r,
				groupName: g.Name,
				methods:   normalizeRuleMethods(r.Methods),
			}
			switch r.MatchType {
			case MatchTypeRegex:
				re, err := regexp.Compile(r.Pattern)
				if err != nil {
					continue
				}
				cr.re = re
			case MatchTypeContains:
				// substring match handled directly
			default: // wildcard
				re, err := regexp.Compile(wildcardToRegex(r.Pattern))
				if err != nil {
					continue
				}
				cr.re = re
				cr.prefixPath = extractWildcardURLPrefix(r.Pattern)
			}
			compiled = append(compiled, cr)
		}
	}
	e.mu.Lock()
	e.rules = compiled
	e.mu.Unlock()
}

func normalizeRuleMethods(methods []string) map[string]struct{} {
	if len(methods) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(methods))
	for _, m := range methods {
		up := strings.ToUpper(strings.TrimSpace(m))
		if up == "" || up == "ALL" || up == "*" {
			return nil
		}
		set[up] = struct{}{}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// WildcardMatch checks whether text matches a glob pattern supporting '*' and '?'.
func WildcardMatch(pattern, text string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return false
	}
	re, err := regexp.Compile(wildcardToRegex(pattern))
	if err != nil {
		return false
	}
	return re.MatchString(text)
}

func wildcardToRegex(pattern string) string {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	b.WriteString("$")
	return b.String()
}

func extractWildcardURLPrefix(pattern string) string {
	idx := strings.IndexAny(pattern, "*?")
	prefix := pattern
	if idx >= 0 {
		prefix = pattern[:idx]
	}
	u, err := url.Parse(prefix)
	if err != nil {
		return ""
	}
	return u.Path
}

func (cr compiledRule) matches(method, rawURL string) bool {
	if len(cr.methods) > 0 {
		if _, ok := cr.methods[strings.ToUpper(method)]; !ok {
			return false
		}
	}
	switch cr.rule.MatchType {
	case MatchTypeContains:
		return strings.Contains(rawURL, cr.rule.Pattern)
	default:
		return cr.re != nil && cr.re.MatchString(rawURL)
	}
}

func (cr compiledRule) displayName() string {
	name := strings.TrimSpace(cr.rule.Name)
	if name == "" {
		name = cr.rule.Type + ":" + cr.rule.Pattern
	}
	if strings.TrimSpace(cr.groupName) != "" {
		return cr.groupName + "/" + name
	}
	return name
}

// MatchMapRemote evaluates Stage 1 Map Remote rules (first-match-wins).
func (e *RuleEngine) MatchMapRemote(method, origURL string) (targetURL string, ruleName string, ok bool) {
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	for _, cr := range rules {
		if cr.rule.Type != RuleTypeMapRemote {
			continue
		}
		if !cr.matches(method, origURL) {
			continue
		}
		dst := strings.TrimSpace(cr.rule.TargetURL)
		if dst == "" {
			continue
		}
		resolved, err := resolveMapRemoteURL(origURL, dst, cr.rule.PreservePath, cr.prefixPath)
		if err != nil {
			continue
		}
		return resolved, cr.displayName(), true
	}
	return "", "", false
}

func resolveMapRemoteURL(origURL, targetBase string, preservePath bool, prefixPath string) (string, error) {
	src, err := url.Parse(origURL)
	if err != nil {
		return "", err
	}
	dst, err := url.Parse(targetBase)
	if err != nil {
		return "", err
	}
	if dst.Scheme == "" {
		dst.Scheme = src.Scheme
	}
	if dst.Host == "" {
		dst.Host = src.Host
	}
	if preservePath {
		relPath := src.Path
		if prefixPath != "" && strings.HasPrefix(relPath, prefixPath) {
			relPath = strings.TrimPrefix(relPath, prefixPath)
		}
		basePath := strings.TrimRight(dst.Path, "/")
		if relPath == "" {
			if basePath == "" {
				dst.Path = "/"
			}
		} else {
			if !strings.HasPrefix(relPath, "/") {
				relPath = "/" + relPath
			}
			dst.Path = basePath + relPath
		}
		if dst.RawQuery == "" {
			dst.RawQuery = src.RawQuery
		} else if src.RawQuery != "" {
			dst.RawQuery = dst.RawQuery + "&" + src.RawQuery
		}
	}
	return dst.String(), nil
}

// MatchBreakpoint checks if any active breakpoint rule matches the given stage ("request" or "response").
func (e *RuleEngine) MatchBreakpoint(stage, method, origURL string) (ruleName string, ok bool) {
	wantType := RuleTypeBreakpointRequest
	if stage == BreakpointStageResponse {
		wantType = RuleTypeBreakpointResponse
	}
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	for _, cr := range rules {
		if cr.rule.Type != wantType {
			continue
		}
		if cr.matches(method, origURL) {
			return cr.displayName(), true
		}
	}
	return "", false
}

// MatchLocalOrMock evaluates Stage 3 Map Local & Mock rules in unified priority order (first-match-wins).
func (e *RuleEngine) MatchLocalOrMock(method, origURL string) (*LocalOrMockResult, string, bool) {
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	for _, cr := range rules {
		switch cr.rule.Type {
		case RuleTypeMapLocal:
			if !cr.matches(method, origURL) {
				continue
			}
			return buildMapLocalResult(cr, origURL), cr.displayName(), true
		case RuleTypeMock:
			if !cr.matches(method, origURL) {
				continue
			}
			return buildMockResult(cr.rule), cr.displayName(), true
		}
	}
	return nil, "", false
}

func buildMockResult(r Rule) *LocalOrMockResult {
	status := r.MockStatus
	if status < 100 || status > 599 {
		status = http.StatusOK
	}
	headers := make([]KeyValue, 0, len(r.MockHeaders)+1)
	ct := ""
	for _, kv := range r.MockHeaders {
		if strings.TrimSpace(kv.Key) == "" {
			continue
		}
		headers = append(headers, kv)
		if strings.EqualFold(kv.Key, "Content-Type") {
			ct = kv.Value
		}
	}
	body := []byte(r.MockBody)
	if ct == "" {
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
			ct = "application/json; charset=utf-8"
		} else {
			ct = "text/plain; charset=utf-8"
		}
		headers = append(headers, KeyValue{Key: "Content-Type", Value: ct})
	}
	return &LocalOrMockResult{
		Status:      status,
		Headers:     headers,
		Body:        body,
		ContentType: ct,
		Source:      RuleTypeMock,
	}
}

func buildMapLocalResult(cr compiledRule, origURL string) *LocalOrMockResult {
	localRoot := strings.TrimSpace(cr.rule.LocalPath)
	if localRoot == "" {
		return &LocalOrMockResult{
			Status:      http.StatusNotFound,
			ContentType: "text/plain; charset=utf-8",
			Body:        []byte("Map Local path is empty"),
			Source:      RuleTypeMapLocal,
			Error:       "map local path is empty",
		}
	}

	targetPath := localRoot
	if cr.rule.IsDir {
		resolved, err := safeResolveDirTarget(localRoot, origURL, cr.prefixPath)
		if err != nil {
			status := http.StatusForbidden
			if os.IsNotExist(err) {
				status = http.StatusNotFound
			}
			return &LocalOrMockResult{
				Status:      status,
				Headers:     []KeyValue{{Key: "Content-Type", Value: "text/plain; charset=utf-8"}},
				ContentType: "text/plain; charset=utf-8",
				Body:        []byte(err.Error()),
				Source:      RuleTypeMapLocal,
				LocalPath:   localRoot,
				Error:       err.Error(),
			}
		}
		targetPath = resolved
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		status := http.StatusNotFound
		if os.IsPermission(err) {
			status = http.StatusForbidden
		}
		return &LocalOrMockResult{
			Status:      status,
			Headers:     []KeyValue{{Key: "Content-Type", Value: "text/plain; charset=utf-8"}},
			ContentType: "text/plain; charset=utf-8",
			Body:        []byte("Map Local read error: " + err.Error()),
			Source:      RuleTypeMapLocal,
			LocalPath:   targetPath,
			Error:       err.Error(),
		}
	}
	if info.IsDir() {
		indexPath := filepath.Join(targetPath, "index.html")
		if idxInfo, iErr := os.Stat(indexPath); iErr == nil && !idxInfo.IsDir() {
			targetPath = indexPath
		} else {
			return &LocalOrMockResult{
				Status:      http.StatusForbidden,
				Headers:     []KeyValue{{Key: "Content-Type", Value: "text/plain; charset=utf-8"}},
				ContentType: "text/plain; charset=utf-8",
				Body:        []byte("Map Local target is a directory"),
				Source:      RuleTypeMapLocal,
				LocalPath:   targetPath,
				Error:       "map local target is a directory",
			}
		}
	}

	data, err := os.ReadFile(targetPath)
	if err != nil {
		return &LocalOrMockResult{
			Status:      http.StatusInternalServerError,
			Headers:     []KeyValue{{Key: "Content-Type", Value: "text/plain; charset=utf-8"}},
			ContentType: "text/plain; charset=utf-8",
			Body:        []byte("Map Local read error: " + err.Error()),
			Source:      RuleTypeMapLocal,
			LocalPath:   targetPath,
			Error:       err.Error(),
		}
	}

	ct := mime.TypeByExtension(filepath.Ext(targetPath))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	return &LocalOrMockResult{
		Status:      http.StatusOK,
		Headers:     []KeyValue{{Key: "Content-Type", Value: ct}},
		Body:        data,
		ContentType: ct,
		Source:      RuleTypeMapLocal,
		LocalPath:   targetPath,
	}
}

// safeResolveDirTarget resolves a URL path against a local directory while blocking path traversal.
func safeResolveDirTarget(rootDir, rawURL, prefixPath string) (string, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("invalid local root directory: %w", err)
	}
	absRoot = filepath.Clean(absRoot)

	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("invalid request url: %w", err)
	}

	// Check raw escaped path too so encoded "../" (%2e%2e%2f) is caught before joining.
	rawPath := u.EscapedPath()
	unescaped, err := url.PathUnescape(rawPath)
	if err != nil {
		return "", fmt.Errorf("forbidden path encoding")
	}
	// Reject NUL bytes or backslashes attempting Windows-style traversal.
	if strings.ContainsRune(unescaped, '\x00') || strings.Contains(unescaped, "\\") {
		return "", fmt.Errorf("forbidden path traversal")
	}

	relURLPath := unescaped
	if prefixPath != "" && strings.HasPrefix(relURLPath, prefixPath) {
		relURLPath = strings.TrimPrefix(relURLPath, prefixPath)
	}

	// Explicitly detect any ".." path segment in the unescaped relative path.
	for _, seg := range strings.Split(relURLPath, "/") {
		if seg == ".." {
			return "", fmt.Errorf("forbidden path traversal")
		}
	}

	cleanedRel := filepath.Clean(filepath.FromSlash(strings.TrimLeft(relURLPath, "/")))
	if cleanedRel == "." {
		cleanedRel = ""
	}
	joined := filepath.Clean(filepath.Join(absRoot, cleanedRel))
	rel, err := filepath.Rel(absRoot, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("forbidden path traversal")
	}

	// If symlink exists inside root, ensure resolved target remains under resolved root.
	if evalRoot, rErr := filepath.EvalSymlinks(absRoot); rErr == nil {
		if evalTarget, tErr := filepath.EvalSymlinks(joined); tErr == nil {
			sRel, sErr := filepath.Rel(evalRoot, evalTarget)
			if sErr != nil || sRel == ".." || strings.HasPrefix(sRel, ".."+string(os.PathSeparator)) {
				return "", fmt.Errorf("forbidden symlink escape")
			}
		}
	}

	return joined, nil
}

// HasResponseBodyRewrite returns true if any enabled response rewrite rule with a body mutation matches.
func (e *RuleEngine) HasResponseBodyRewrite(method, origURL string) (string, bool) {
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	for _, cr := range rules {
		if cr.rule.Type != RuleTypeRewriteResponse {
			continue
		}
		if !cr.matches(method, origURL) {
			continue
		}
		if hasBodyMod(cr.rule.BodyMod) {
			return cr.displayName(), true
		}
	}
	return "", false
}

func hasBodyMod(bm BodyMod) bool {
	switch bm.Mode {
	case "replace_all", "regex_replace", "string_replace":
		return true
	default:
		return false
	}
}

// ApplyRequestRewrite sequentially composes all matching Request Rewrite rules.
// When skipBodyMod is true (e.g., request body exceeded 2MB cap), BodyMod mutations are skipped
// and returned in skippedBodyRules without altering Content-Length or Content-Encoding.
func (e *RuleEngine) ApplyRequestRewrite(origURL string, req *http.Request, body []byte, skipBodyMod ...bool) ([]byte, []string) {
	skipBody := len(skipBodyMod) > 0 && skipBodyMod[0]
	out, matched, _ := e.ApplyRequestRewriteWithSkipped(origURL, req, body, skipBody)
	return out, matched
}

// ApplyRequestRewriteWithSkipped applies matching request rewrite rules and reports any body rewrites skipped due to size limits.
func (e *RuleEngine) ApplyRequestRewriteWithSkipped(origURL string, req *http.Request, body []byte, skipBodyMod bool) ([]byte, []string, []SkippedRuleInfo) {
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	curBody := body
	var matched []string
	var skipped []SkippedRuleInfo
	for _, cr := range rules {
		if cr.rule.Type != RuleTypeRewriteRequest {
			continue
		}
		if !cr.matches(req.Method, origURL) {
			continue
		}
		matched = append(matched, cr.displayName())
		applyHeaderMods(req.Header, cr.rule.HeaderMods)
		if len(cr.rule.QueryMods) > 0 && req.URL != nil {
			q := req.URL.Query()
			applyQueryMods(q, cr.rule.QueryMods)
			req.URL.RawQuery = q.Encode()
		}
		if hasBodyMod(cr.rule.BodyMod) {
			if skipBodyMod {
				skipped = append(skipped, SkippedRuleInfo{
					RuleName: cr.displayName(),
					Stage:    "rewrite_request",
					Reason:   "请求体超出 2MB 上限，已自动跳过请求体改包",
				})
				continue
			}
			next, changed := applyBodyMod(curBody, cr.rule.BodyMod)
			if changed {
				curBody = next
				req.Header.Del("Content-Encoding")
				req.Header.Set("Content-Length", strconv.Itoa(len(curBody)))
				req.ContentLength = int64(len(curBody))
			}
		}
	}
	return curBody, matched, skipped
}

// ApplyResponseRewrite sequentially composes all matching Response Rewrite rules.
// If any matching rule actually mutates the body of a compressed response (gzip/deflate/br),
// it decompresses using the original Content-Encoding, applies mutations in order, removes Content-Encoding, and updates Content-Length.
func (e *RuleEngine) ApplyResponseRewrite(
	origURL string,
	method string,
	status int,
	headers http.Header,
	rawBody []byte,
) (int, http.Header, []byte, []string, error) {
	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	outHeaders := headers.Clone()
	if outHeaders == nil {
		outHeaders = make(http.Header)
	}
	// Snapshot original Content-Encoding BEFORE header mods can delete it.
	origEncoding := outHeaders.Get("Content-Encoding")

	outStatus := status
	outBody := rawBody
	var workingBody []byte
	var matched []string
	bodyMutated := false
	decompressed := false

	for _, cr := range rules {
		if cr.rule.Type != RuleTypeRewriteResponse {
			continue
		}
		if !cr.matches(method, origURL) {
			continue
		}
		matched = append(matched, cr.displayName())
		if cr.rule.RewriteStatus >= 100 && cr.rule.RewriteStatus <= 599 {
			outStatus = cr.rule.RewriteStatus
		}
		applyHeaderMods(outHeaders, cr.rule.HeaderMods)

		if hasBodyMod(cr.rule.BodyMod) {
			if !decompressed {
				if origEncoding != "" {
					decoded, err := DecodeBody(origEncoding, rawBody)
					if err != nil {
						return outStatus, outHeaders, rawBody, matched, fmt.Errorf("decode %s body for rewrite: %w", origEncoding, err)
					}
					workingBody = decoded
				} else {
					workingBody = rawBody
				}
				decompressed = true
			}
			next, changed := applyBodyMod(workingBody, cr.rule.BodyMod)
			if changed {
				workingBody = next
				bodyMutated = true
			}
		}
	}

	if bodyMutated {
		outBody = workingBody
		outHeaders.Del("Content-Encoding")
		outHeaders.Del("Transfer-Encoding")
		outHeaders.Set("Content-Length", strconv.Itoa(len(outBody)))
	}

	return outStatus, outHeaders, outBody, matched, nil
}

func applyHeaderMods(h http.Header, mods []HeaderMod) {
	for _, m := range mods {
		k := strings.TrimSpace(m.Key)
		if k == "" {
			continue
		}
		switch strings.ToLower(m.Op) {
		case "set":
			h.Set(k, m.Value)
		case "add":
			h.Add(k, m.Value)
		case "remove", "delete":
			h.Del(k)
		}
	}
}

func applyQueryMods(q url.Values, mods []HeaderMod) {
	for _, m := range mods {
		k := strings.TrimSpace(m.Key)
		if k == "" {
			continue
		}
		switch strings.ToLower(m.Op) {
		case "set":
			q.Set(k, m.Value)
		case "add":
			q.Add(k, m.Value)
		case "remove", "delete":
			q.Del(k)
		}
	}
}

func applyBodyMod(body []byte, mod BodyMod) ([]byte, bool) {
	switch mod.Mode {
	case "replace_all":
		return []byte(mod.Content), true
	case "string_replace":
		if mod.Find == "" {
			return body, false
		}
		return bytes.ReplaceAll(body, []byte(mod.Find), []byte(mod.Replace)), true
	case "regex_replace":
		if mod.Find == "" {
			return body, false
		}
		re, err := regexp.Compile(mod.Find)
		if err != nil {
			return body, false
		}
		return re.ReplaceAll(body, []byte(mod.Replace)), true
	default:
		return body, false
	}
}

// DecodeBody decompresses gzip, deflate, or brotli payloads. Unsupported or empty encodings return raw unchanged.
func DecodeBody(contentEncoding string, raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	parts := strings.Split(contentEncoding, ",")
	cur := raw
	for i := len(parts) - 1; i >= 0; i-- {
		enc := strings.ToLower(strings.TrimSpace(parts[i]))
		switch enc {
		case "", "identity":
			continue
		case "gzip", "x-gzip":
			gr, err := gzip.NewReader(bytes.NewReader(cur))
			if err != nil {
				return nil, err
			}
			decoded, rErr := io.ReadAll(gr)
			_ = gr.Close()
			if rErr != nil {
				return nil, rErr
			}
			cur = decoded
		case "deflate":
			// Per RFC 9110, HTTP deflate is zlib-wrapped (RFC 1950); fall back to raw deflate (RFC 1951).
			if zr, err := zlib.NewReader(bytes.NewReader(cur)); err == nil {
				decoded, rErr := io.ReadAll(zr)
				_ = zr.Close()
				if rErr == nil {
					cur = decoded
					continue
				}
			}
			fr := flate.NewReader(bytes.NewReader(cur))
			decoded, rErr := io.ReadAll(fr)
			_ = fr.Close()
			if rErr != nil {
				return nil, rErr
			}
			cur = decoded
		case "br":
			br := brotli.NewReader(bytes.NewReader(cur))
			decoded, rErr := io.ReadAll(br)
			if rErr != nil {
				return nil, rErr
			}
			cur = decoded
		default:
			return cur, nil
		}
	}
	return cur, nil
}
