package proxy

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestConfigStoreDefaultsAndNormalization(t *testing.T) {
	dir := t.TempDir()
	st := NewConfigStore(dir)

	cfg, err := st.Load()
	if err != nil {
		t.Fatalf("Load() on missing file returned error: %v", err)
	}

	if cfg.Port != 8899 {
		t.Fatalf("expected default Port 8899, got %d", cfg.Port)
	}
	if cfg.HttpsDecryptMode != HttpsDecryptAllExceptBlacklist {
		t.Fatalf("expected HttpsDecryptMode %q, got %q", HttpsDecryptAllExceptBlacklist, cfg.HttpsDecryptMode)
	}
	if cfg.MaxEntries != 3000 {
		t.Fatalf("expected default MaxEntries 3000, got %d", cfg.MaxEntries)
	}
	if cfg.MaxBodyBytes != 2*1024*1024 {
		t.Fatalf("expected default MaxBodyBytes %d, got %d", 2*1024*1024, cfg.MaxBodyBytes)
	}
	if cfg.BreakpointTimeoutSec != 120 {
		t.Fatalf("expected default BreakpointTimeoutSec 120, got %d", cfg.BreakpointTimeoutSec)
	}
	if cfg.AllowLAN {
		t.Fatalf("expected default AllowLAN false, got true")
	}
	if cfg.Upstream.Mode != UpstreamModeAuto {
		t.Fatalf("expected default Upstream.Mode %q, got %q", UpstreamModeAuto, cfg.Upstream.Mode)
	}
	if !cfg.VerifyUpstreamTLS {
		t.Fatalf("expected default VerifyUpstreamTLS true, got false")
	}
	if !slices.Contains(DefaultHTTPSBlacklist, "*.apple.com") {
		t.Fatalf("expected DefaultHTTPSBlacklist to contain *.apple.com, got %v", DefaultHTTPSBlacklist)
	}
	if !slices.Contains(cfg.HttpsBlacklist, "*.apple.com") {
		t.Fatalf("expected default cfg.HttpsBlacklist to contain *.apple.com, got %v", cfg.HttpsBlacklist)
	}

	// Verify AllowLAN is never persisted and MaxEntries is clamped.
	cfg.AllowLAN = true
	cfg.MaxEntries = 999999
	cfg.VerifyUpstreamTLS = false
	if err := st.Save(cfg); err != nil {
		t.Fatalf("Save() returned error: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatalf("Stat(config.json) error: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected config.json perm 0600, got %o", perm)
		}
	}

	loaded, err := st.Load()
	if err != nil {
		t.Fatalf("Load() after Save returned error: %v", err)
	}
	if loaded.MaxEntries != 10000 {
		t.Fatalf("expected clamped MaxEntries 10000, got %d", loaded.MaxEntries)
	}
	if loaded.AllowLAN {
		t.Fatalf("expected AllowLAN reset to false after Save/Load, got true")
	}
	if loaded.VerifyUpstreamTLS {
		t.Fatalf("expected VerifyUpstreamTLS false to persist, got true")
	}
}

func TestNormalizeConfigBoundsAndFallback(t *testing.T) {
	cfg := ProxyConfig{
		Port:                 0,
		AllowLAN:             true,
		HttpsDecryptMode:     "invalid",
		MaxEntries:           100,
		MaxBodyBytes:         -5,
		BreakpointTimeoutSec: 0,
		Upstream: UpstreamConfig{
			Mode: "unknown",
		},
	}
	NormalizeConfig(&cfg)

	if cfg.Port != DefaultPort {
		t.Fatalf("expected Port %d, got %d", DefaultPort, cfg.Port)
	}
	if cfg.AllowLAN {
		t.Fatalf("expected AllowLAN false after NormalizeConfig")
	}
	if cfg.HttpsDecryptMode != HttpsDecryptAllExceptBlacklist {
		t.Fatalf("expected HttpsDecryptMode %q, got %q", HttpsDecryptAllExceptBlacklist, cfg.HttpsDecryptMode)
	}
	if cfg.MaxEntries != MinMaxEntries {
		t.Fatalf("expected MaxEntries clamped to %d, got %d", MinMaxEntries, cfg.MaxEntries)
	}
	if cfg.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Fatalf("expected MaxBodyBytes %d, got %d", DefaultMaxBodyBytes, cfg.MaxBodyBytes)
	}
	if cfg.BreakpointTimeoutSec != DefaultBreakpointTimeoutSec {
		t.Fatalf("expected BreakpointTimeoutSec %d, got %d", DefaultBreakpointTimeoutSec, cfg.BreakpointTimeoutSec)
	}
	if cfg.Upstream.Mode != UpstreamModeAuto {
		t.Fatalf("expected Upstream.Mode %q, got %q", UpstreamModeAuto, cfg.Upstream.Mode)
	}
	if cfg.RuleGroups == nil || cfg.HttpsBlacklist == nil || cfg.HttpsWhitelist == nil || cfg.IgnoreUpstreamTLSHosts == nil {
		t.Fatalf("expected slice fields to be non-nil after NormalizeConfig")
	}

	dir, err := DefaultProxyDir()
	if err != nil {
		t.Fatalf("DefaultProxyDir() error: %v", err)
	}
	suffix := filepath.Join("GitDock", "proxy")
	if !strings.HasSuffix(dir, suffix) {
		t.Fatalf("expected DefaultProxyDir() to end with %q, got %q", suffix, dir)
	}
}

func TestConfigStoreMalformedJSONAndEntrySummary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}
	st := NewConfigStore(dir)
	cfg, err := st.Load()
	if err == nil {
		t.Fatalf("expected error on malformed JSON, got nil")
	}
	if cfg.Port != DefaultPort || !cfg.VerifyUpstreamTLS || cfg.AllowLAN {
		t.Fatalf("expected default config fallback on malformed JSON, got %+v", cfg)
	}

	detail := EntryDetail{
		ID:           "req-1",
		Seq:          42,
		Method:       "POST",
		Scheme:       "https",
		Host:         "api.example.com",
		Path:         "/v1/users",
		URL:          "https://api.example.com/v1/users",
		Status:       201,
		ContentType:  "application/json",
		ReqSize:      128,
		ResSize:      512,
		DurationMs:   35,
		StartedAt:    1700000000000,
		Protocol:     "HTTP/1.1",
		MatchedRules: []string{"mock-users"},
		Imported:     true,
	}
	sum := detail.Summary()
	if sum.ID != detail.ID || sum.Seq != detail.Seq || sum.Method != detail.Method ||
		sum.URL != detail.URL || sum.Status != detail.Status || !sum.Imported ||
		len(sum.MatchedRules) != 1 || sum.MatchedRules[0] != "mock-users" {
		t.Fatalf("unexpected EntryDetail.Summary(): %+v", sum)
	}
}
