package proxy

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/andybalholm/brotli"
)

func compressZlibDeflate(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func compressGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func compressBrotli(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	bw := brotli.NewWriter(&buf)
	if _, err := bw.Write(data); err != nil {
		t.Fatalf("brotli write: %v", err)
	}
	if err := bw.Close(); err != nil {
		t.Fatalf("brotli close: %v", err)
	}
	return buf.Bytes()
}

func TestRuleEnginePipelineAndSecurity(t *testing.T) {
	tmpDir := t.TempDir()
	assetsDir := filepath.Join(tmpDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.js"), []byte("console.log('local');"), 0o644); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	secretFile := filepath.Join(tmpDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatalf("write secret.txt: %v", err)
	}
	singleFile := filepath.Join(tmpDir, "user.json")
	if err := os.WriteFile(singleFile, []byte(`{"user":"local"}`), 0o644); err != nil {
		t.Fatalf("write user.json: %v", err)
	}

	groups := []RuleGroup{
		{
			ID:      "g-disabled",
			Name:    "Disabled Group",
			Enabled: false,
			Rules: []Rule{
				{
					ID:        "r-ignored",
					Name:      "Should Not Fire",
					Enabled:   true,
					Type:      RuleTypeMapRemote,
					MatchType: MatchTypeWildcard,
					Pattern:   "https://api.example.com/*",
					TargetURL: "http://127.0.0.1:9999",
				},
			},
		},
		{
			ID:      "g-active",
			Name:    "Dev",
			Enabled: true,
			Rules: []Rule{
				{
					ID:           "r-remote-1",
					Name:         "API To Localhost",
					Enabled:      true,
					Type:         RuleTypeMapRemote,
					MatchType:    MatchTypeWildcard,
					Pattern:      "https://api.example.com/v1/*",
					TargetURL:    "http://127.0.0.1:3000/v1",
					PreservePath: true,
				},
				{
					ID:           "r-remote-2",
					Name:         "Second Remote",
					Enabled:      true,
					Type:         RuleTypeMapRemote,
					MatchType:    MatchTypeWildcard,
					Pattern:      "https://api.example.com/*",
					TargetURL:    "http://127.0.0.1:4000",
					PreservePath: true,
				},
				{
					ID:        "r-local-file",
					Name:      "User File",
					Enabled:   true,
					Type:      RuleTypeMapLocal,
					MatchType: MatchTypeWildcard,
					Pattern:   "https://api.example.com/v1/user",
					LocalPath: singleFile,
					IsDir:     false,
				},
				{
					ID:        "r-local-dir",
					Name:      "Assets Dir",
					Enabled:   true,
					Type:      RuleTypeMapLocal,
					MatchType: MatchTypeWildcard,
					Pattern:   "https://cdn.example.com/assets/*",
					LocalPath: assetsDir,
					IsDir:     true,
				},
				{
					ID:         "r-mock",
					Name:       "Mock Error",
					Enabled:    true,
					Type:       RuleTypeMock,
					Methods:    []string{"POST"},
					MatchType:  MatchTypeRegex,
					Pattern:    `^https://api\.example\.com/v1/order/\d+$`,
					MockStatus: 201,
					MockBody:   `{"ok":true}`,
				},
				{
					ID:        "r-rw-res-1",
					Name:      "Rewrite Step 1",
					Enabled:   true,
					Type:      RuleTypeRewriteResponse,
					MatchType: MatchTypeWildcard,
					Pattern:   "https://api.example.com/v1/*",
					HeaderMods: []HeaderMod{
						{Op: "set", Key: "X-Step-1", Value: "yes"},
					},
					BodyMod: BodyMod{
						Mode:    "string_replace",
						Find:    "prod",
						Replace: "staging",
					},
				},
				{
					ID:        "r-rw-res-2",
					Name:      "Rewrite Step 2",
					Enabled:   true,
					Type:      RuleTypeRewriteResponse,
					MatchType: MatchTypeWildcard,
					Pattern:   "https://api.example.com/v1/*",
					HeaderMods: []HeaderMod{
						{Op: "set", Key: "X-Step-2", Value: "yes"},
					},
					BodyMod: BodyMod{
						Mode:    "regex_replace",
						Find:    `"env":"staging"`,
						Replace: `"env":"local"`,
					},
				},
			},
		},
	}

	eng := NewRuleEngine(groups)

	// 1. Disabled group skipped & Map Remote first-match-wins with preserved path & query.
	dst, name, ok := eng.MatchMapRemote("GET", "https://api.example.com/v1/items?page=2")
	if !ok || dst != "http://127.0.0.1:3000/v1/items?page=2" || name != "Dev/API To Localhost" {
		t.Fatalf("unexpected MapRemote result: ok=%v dst=%q name=%q", ok, dst, name)
	}

	// 2. Map Local single file & directory normal access.
	res, _, ok := eng.MatchLocalOrMock("GET", "https://api.example.com/v1/user")
	if !ok || res.Status != 200 || string(res.Body) != `{"user":"local"}` {
		t.Fatalf("unexpected single-file MapLocal: %+v ok=%v", res, ok)
	}
	res, _, ok = eng.MatchLocalOrMock("GET", "https://cdn.example.com/assets/app.js")
	if !ok || res.Status != 200 || string(res.Body) != "console.log('local');" {
		t.Fatalf("unexpected dir MapLocal: %+v ok=%v", res, ok)
	}

	// 3. [Review Focus #2] Path traversal via literal ".." and encoded "%2e%2e%2f" must be rejected with 403.
	for _, attackURL := range []string{
		"https://cdn.example.com/assets/../../secret.txt",
		"https://cdn.example.com/assets/%2e%2e/secret.txt",
		"https://cdn.example.com/assets/sub/%2e%2e%2f%2e%2e%2fsecret.txt",
	} {
		res, _, ok = eng.MatchLocalOrMock("GET", attackURL)
		if !ok || res.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for traversal %q, got ok=%v status=%d body=%q", attackURL, ok, res.Status, string(res.Body))
		}
		if bytes.Contains(res.Body, []byte("TOP_SECRET")) {
			t.Fatalf("path traversal leaked secret file for %q", attackURL)
		}
	}

	// 4. Mock method filter + regex match.
	if _, _, ok := eng.MatchLocalOrMock("GET", "https://api.example.com/v1/order/42"); ok {
		t.Fatalf("GET should not match POST-only mock rule")
	}
	mockRes, _, ok := eng.MatchLocalOrMock("POST", "https://api.example.com/v1/order/42")
	if !ok || mockRes.Status != 201 || string(mockRes.Body) != `{"ok":true}` {
		t.Fatalf("unexpected mock result: %+v ok=%v", mockRes, ok)
	}

	// 5. [Review Focus #3] Compressed gzip and brotli responses rewritten sequentially:
	//    decompressed, composed in order, Content-Encoding removed, Content-Length recalculated.
	origPayload := []byte(`{"env":"prod","count":1}`)
	for _, tc := range []struct {
		encoding string
		body     []byte
	}{
		{"gzip", compressGzip(t, origPayload)},
		{"deflate", compressZlibDeflate(t, origPayload)},
		{"br", compressBrotli(t, origPayload)},
	} {
		hdr := http.Header{
			"Content-Type":     []string{"application/json"},
			"Content-Encoding": []string{tc.encoding},
			"Content-Length":   []string{strconv.Itoa(len(tc.body))},
		}
		st, outHdr, outBody, matched, err := eng.ApplyResponseRewrite("https://api.example.com/v1/config", "GET", 200, hdr, tc.body)
		if err != nil {
			t.Fatalf("ApplyResponseRewrite(%s) error: %v", tc.encoding, err)
		}
		if st != 200 || len(matched) != 2 {
			t.Fatalf("expected 2 matched rewrite rules for %s, got status=%d matched=%v", tc.encoding, st, matched)
		}
		wantBody := `{"env":"local","count":1}`
		if string(outBody) != wantBody {
			t.Fatalf("(%s) got body %q, want %q", tc.encoding, string(outBody), wantBody)
		}
		if gotEnc := outHdr.Get("Content-Encoding"); gotEnc != "" {
			t.Fatalf("(%s) expected Content-Encoding cleared, got %q", tc.encoding, gotEnc)
		}
		if gotLen := outHdr.Get("Content-Length"); gotLen != strconv.Itoa(len(wantBody)) {
			t.Fatalf("(%s) got Content-Length %q, want %d", tc.encoding, gotLen, len(wantBody))
		}
		if outHdr.Get("X-Step-1") != "yes" || outHdr.Get("X-Step-2") != "yes" {
			t.Fatalf("(%s) expected composed headers, got %v", tc.encoding, outHdr)
		}
	}

	// 6. Unmutated BodyMod (empty Find) must keep compressed bytes and Content-Encoding intact.
	noopEng := NewRuleEngine([]RuleGroup{{
		ID: "g-noop", Name: "Noop", Enabled: true,
		Rules: []Rule{{
			ID: "r-noop", Name: "EmptyFind", Enabled: true, Type: RuleTypeRewriteResponse,
			MatchType: MatchTypeWildcard, Pattern: "https://api.example.com/*",
			BodyMod: BodyMod{Mode: "string_replace", Find: "", Replace: "x"},
		}, {
			ID: "r-req-body", Name: "ReqBodyRewrite", Enabled: true, Type: RuleTypeRewriteRequest,
			MatchType: MatchTypeWildcard, Pattern: "https://api.example.com/*",
			BodyMod: BodyMod{Mode: "replace_all", Content: "tiny"},
		}},
	}})
	gzOrig := compressGzip(t, origPayload)
	hdr := http.Header{
		"Content-Encoding": []string{"gzip"},
		"Content-Length":   []string{strconv.Itoa(len(gzOrig))},
	}
	_, outHdr, outBody, _, err := noopEng.ApplyResponseRewrite("https://api.example.com/x", "GET", 200, hdr, gzOrig)
	if err != nil {
		t.Fatalf("noop rewrite error: %v", err)
	}
	if outHdr.Get("Content-Encoding") != "gzip" || !bytes.Equal(outBody, gzOrig) {
		t.Fatalf("unmutated BodyMod corrupted compressed response: enc=%q len=%d", outHdr.Get("Content-Encoding"), len(outBody))
	}

	// 7. Request rewrite with skipBodyMod=true must preserve Content-Length/Content-Encoding and return skipped rule.
	req, _ := http.NewRequest("POST", "https://api.example.com/upload", nil)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Length", "3145728")
	req.ContentLength = 3145728
	_, _, skipped := noopEng.ApplyRequestRewriteWithSkipped("https://api.example.com/upload", req, nil, true)
	if len(skipped) != 1 || req.Header.Get("Content-Length") != "3145728" || req.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("skipBodyMod did not preserve headers or record skipped rule: skipped=%+v hdr=%v", skipped, req.Header)
	}
}
