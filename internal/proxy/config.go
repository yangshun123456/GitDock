package proxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ConfigStore persists ProxyConfig atomically inside the proxy data directory.
type ConfigStore struct {
	dir  string
	path string
}

// DefaultProxyDir returns <UserConfigDir>/GitDock/proxy.
func DefaultProxyDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "GitDock", "proxy"), nil
}

// DefaultConfig returns a fresh ProxyConfig populated with safe defaults.
func DefaultConfig() ProxyConfig {
	blacklist := make([]string, len(DefaultHTTPSBlacklist))
	copy(blacklist, DefaultHTTPSBlacklist)

	return ProxyConfig{
		Port:                   DefaultPort,
		AllowLAN:               false,
		SystemProxyOnStart:     true,
		HttpsDecryptEnabled:    true,
		HttpsDecryptMode:       HttpsDecryptAllExceptBlacklist,
		HttpsBlacklist:         blacklist,
		HttpsWhitelist:         []string{},
		VerifyUpstreamTLS:      true,
		IgnoreUpstreamTLSHosts: []string{},
		Upstream: UpstreamConfig{
			Mode: UpstreamModeAuto,
		},
		Throttle: ThrottleConfig{
			Enabled:      false,
			Preset:       "none",
			MatchDomains: []string{},
		},
		BreakpointsEnabled:   true,
		BreakpointTimeoutSec: DefaultBreakpointTimeoutSec,
		MaxEntries:           DefaultMaxEntries,
		MaxBodyBytes:         DefaultMaxBodyBytes,
		AppFilterMode:        AppFilterModeAll,
		SelectedApps:         []string{},
		RuleGroups:           []RuleGroup{},
	}
}

// NormalizeConfig clamps numeric fields to valid bounds, populates nil slices,
// and forces AllowLAN to false so LAN exposure is never persisted across restarts.
func NormalizeConfig(cfg *ProxyConfig) {
	if cfg == nil {
		return
	}

	// Never persist or restore LAN listener mode across process restarts.
	cfg.AllowLAN = false

	if cfg.Port < 1 || cfg.Port > 65535 {
		cfg.Port = DefaultPort
	}

	switch cfg.HttpsDecryptMode {
	case HttpsDecryptAllExceptBlacklist, HttpsDecryptWhitelistOnly:
	default:
		cfg.HttpsDecryptMode = HttpsDecryptAllExceptBlacklist
	}

	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = DefaultMaxEntries
	} else if cfg.MaxEntries < MinMaxEntries {
		cfg.MaxEntries = MinMaxEntries
	} else if cfg.MaxEntries > MaxMaxEntries {
		cfg.MaxEntries = MaxMaxEntries
	}

	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}

	if cfg.BreakpointTimeoutSec <= 0 {
		cfg.BreakpointTimeoutSec = DefaultBreakpointTimeoutSec
	}

	switch cfg.Upstream.Mode {
	case UpstreamModeAuto, UpstreamModeDirect, UpstreamModeHTTP, UpstreamModeSOCKS5:
	default:
		cfg.Upstream.Mode = UpstreamModeAuto
	}

	if cfg.Throttle.Preset == "" {
		cfg.Throttle.Preset = "none"
	}
	if cfg.Throttle.DownlinkKbps < 0 {
		cfg.Throttle.DownlinkKbps = 0
	}
	if cfg.Throttle.UplinkKbps < 0 {
		cfg.Throttle.UplinkKbps = 0
	}
	if cfg.Throttle.LatencyMs < 0 {
		cfg.Throttle.LatencyMs = 0
	}
	if cfg.Throttle.JitterMs < 0 {
		cfg.Throttle.JitterMs = 0
	}
	if cfg.Throttle.MatchDomains == nil {
		cfg.Throttle.MatchDomains = []string{}
	}

	if cfg.HttpsBlacklist == nil {
		cfg.HttpsBlacklist = []string{}
	}
	if cfg.HttpsWhitelist == nil {
		cfg.HttpsWhitelist = []string{}
	}
	if cfg.IgnoreUpstreamTLSHosts == nil {
		cfg.IgnoreUpstreamTLSHosts = []string{}
	}
	if cfg.AppFilterMode != AppFilterModeAll && cfg.AppFilterMode != AppFilterModeSelectedOnly {
		cfg.AppFilterMode = AppFilterModeAll
	}
	if cfg.SelectedApps == nil {
		cfg.SelectedApps = []string{}
	}
	if cfg.RuleGroups == nil {
		cfg.RuleGroups = []RuleGroup{}
	}
	for i := range cfg.RuleGroups {
		if cfg.RuleGroups[i].Rules == nil {
			cfg.RuleGroups[i].Rules = []Rule{}
		}
	}
}

// NewConfigStore creates a ConfigStore storing config.json inside dir.
func NewConfigStore(dir string) *ConfigStore {
	return &ConfigStore{
		dir:  dir,
		path: filepath.Join(dir, "config.json"),
	}
}

// Load reads config.json from disk, returning normalized defaults when missing.
func (s *ConfigStore) Load() (ProxyConfig, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), err
	}
	NormalizeConfig(&cfg)
	return cfg, nil
}

// Save normalizes cfg and writes config.json atomically with 0600 permissions.
func (s *ConfigStore) Save(cfg ProxyConfig) error {
	NormalizeConfig(&cfg)

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(s.dir, "config-*.json.tmp")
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
