package proxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type mockSysProxyDriver struct {
	current       SystemProxySnapshot
	pointingPorts map[int]bool

	captureCalls int
	applyCalls   []int
	restoreCalls []SystemProxySnapshot
	captureErr   error
	applyErr     error
	restoreErr   error
	onApply      func(port int, snap SystemProxySnapshot)
	onRestore    func(snap SystemProxySnapshot)
}

func (m *mockSysProxyDriver) CaptureSnapshot() (SystemProxySnapshot, error) {
	m.captureCalls++
	if m.captureErr != nil {
		return SystemProxySnapshot{}, m.captureErr
	}
	return m.current, nil
}

func (m *mockSysProxyDriver) ApplyGitDockProxy(port int, snap SystemProxySnapshot) error {
	m.applyCalls = append(m.applyCalls, port)
	if m.onApply != nil {
		m.onApply(port, snap)
	}
	if m.applyErr != nil {
		return m.applyErr
	}
	m.pointingPorts = map[int]bool{port: true}
	return nil
}

func (m *mockSysProxyDriver) RestoreSnapshot(snap SystemProxySnapshot) error {
	m.restoreCalls = append(m.restoreCalls, snap)
	if m.onRestore != nil {
		m.onRestore(snap)
	}
	if m.restoreErr != nil {
		return m.restoreErr
	}
	m.current = snap
	m.pointingPorts = nil
	return nil
}

func (m *mockSysProxyDriver) IsPointingToPort(port int) bool {
	return m.pointingPorts[port]
}

func TestDetectUpstreamAndLoopbackGuard(t *testing.T) {
	tests := []struct {
		name     string
		snap     SystemProxySnapshot
		selfPort int
		want     DetectedUpstream
	}{
		{
			name: "darwin HTTP proxy detected",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Wi-Fi",
						Web:     ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "http", Address: "127.0.0.1:7890"},
		},
		{
			name: "darwin HTTPS-only proxy detected as http",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service:   "Wi-Fi",
						SecureWeb: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7891},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "http", Address: "127.0.0.1:7891"},
		},
		{
			name: "darwin SOCKS5 only detected",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Wi-Fi",
						SOCKS:   ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 1080},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "socks5", Address: "127.0.0.1:1080"},
		},
		{
			name: "darwin HTTP takes priority over SOCKS5 and PAC",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service:          "Wi-Fi",
						Web:              ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
						SOCKS:            ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7891},
						AutoProxyEnabled: true,
						AutoProxyURL:     "http://127.0.0.1:7890/pac",
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "http", Address: "127.0.0.1:7890"},
		},
		{
			name: "darwin PAC enabled when HTTP and SOCKS5 disabled",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service:          "Wi-Fi",
						AutoProxyEnabled: true,
						AutoProxyURL:     "http://127.0.0.1:7890/pac",
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "pac", PACURL: "http://127.0.0.1:7890/pac"},
		},
		{
			name: "darwin prefers active service over inactive stale service",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Thunderbolt Bridge",
						Active:  false,
						Web:     ProxyEndpoint{Enabled: true, Server: "10.0.0.2", Port: 3128},
					},
					{
						Service: "Wi-Fi",
						Active:  true,
						SOCKS:   ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 1080},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "socks5", Address: "127.0.0.1:1080"},
		},
		{
			name: "windows bare ProxyServer detected as http",
			snap: SystemProxySnapshot{
				OS: "windows",
				WinReg: &WinProxyState{
					ProxyEnable: true,
					ProxyServer: "127.0.0.1:7890",
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "http", Address: "127.0.0.1:7890"},
		},
		{
			name: "windows per-protocol HTTP over SOCKS",
			snap: SystemProxySnapshot{
				OS: "windows",
				WinReg: &WinProxyState{
					ProxyEnable: true,
					ProxyServer: "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:1080",
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "http", Address: "127.0.0.1:7890"},
		},
		{
			name: "windows socks-only ProxyServer detected as socks5",
			snap: SystemProxySnapshot{
				OS: "windows",
				WinReg: &WinProxyState{
					ProxyEnable: true,
					ProxyServer: "socks=127.0.0.1:1080",
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "socks5", Address: "127.0.0.1:1080"},
		},
		{
			name: "windows ProxyEnable false ignores ProxyServer and picks PAC",
			snap: SystemProxySnapshot{
				OS: "windows",
				WinReg: &WinProxyState{
					ProxyEnable:   false,
					ProxyServer:   "127.0.0.1:7890",
					AutoConfigURL: "http://127.0.0.1:7890/pac",
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "pac", PACURL: "http://127.0.0.1:7890/pac"},
		},
		// Review Focus #1: loopback self-guard across all loopback/wildcard host variants
		{
			name: "loopback guard darwin 127.0.0.1 selfPort",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service:   "Wi-Fi",
						Web:       ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
						SecureWeb: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "direct"},
		},
		{
			name: "loopback guard darwin localhost selfPort",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Wi-Fi",
						Web:     ProxyEndpoint{Enabled: true, Server: "localhost", Port: 8899},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "direct"},
		},
		{
			name: "loopback guard darwin IPv6 ::1 selfPort",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Wi-Fi",
						SOCKS:   ProxyEndpoint{Enabled: true, Server: "::1", Port: 8899},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "direct"},
		},
		{
			name: "loopback guard darwin 0.0.0.0 selfPort",
			snap: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service: "Wi-Fi",
						Web:     ProxyEndpoint{Enabled: true, Server: "0.0.0.0", Port: 8899},
					},
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "direct"},
		},
		{
			name: "loopback guard windows localhost and [::1] and 0.0.0.0 selfPort",
			snap: SystemProxySnapshot{
				OS: "windows",
				WinReg: &WinProxyState{
					ProxyEnable:   true,
					ProxyServer:   "http=localhost:8899;https=[::1]:8899;socks=0.0.0.0:8899",
					AutoConfigURL: "http://127.0.0.1:8899/proxy.pac",
				},
			},
			selfPort: 8899,
			want:     DetectedUpstream{Kind: "direct"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectUpstreamFromSnapshot(tc.snap, tc.selfPort)
			if got != tc.want {
				t.Fatalf("DetectUpstreamFromSnapshot() = %+v, want %+v", got, tc.want)
			}
		})
	}

	// Verify leftover backup crash recovery end-to-end with mockDriver.
	t.Run("RecoverIfNeeded restores leftover snapshot and deletes backup", func(t *testing.T) {
		dir := t.TempDir()
		backupPath := filepath.Join(dir, sysProxyBackupFileName)
		original := SystemProxySnapshot{
			OS:          "darwin",
			GitDockPort: 8899,
			CapturedAt:  time.Now().UTC().Add(-time.Minute),
			Services: []ServiceProxyState{
				{
					Service:          "Wi-Fi",
					Web:              ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
					SecureWeb:        ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
					AutoProxyEnabled: false,
					BypassDomains:    []string{"localhost", "*.local"},
				},
			},
		}
		raw, err := json.MarshalIndent(original, "", "  ")
		if err != nil {
			t.Fatalf("marshal backup: %v", err)
		}
		if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
			t.Fatalf("write backup: %v", err)
		}

		driver := &mockSysProxyDriver{
			current: SystemProxySnapshot{
				OS: "darwin",
				Services: []ServiceProxyState{
					{
						Service:   "Wi-Fi",
						Web:       ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
						SecureWeb: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
					},
				},
			},
			pointingPorts: map[int]bool{8899: true},
		}

		ctrl := newSystemProxyControllerWithDriver(dir, driver)
		recovered, detail, err := ctrl.RecoverIfNeeded()
		if err != nil {
			t.Fatalf("RecoverIfNeeded() error: %v", err)
		}
		if !recovered {
			t.Fatalf("RecoverIfNeeded() recovered = false, want true")
		}
		if detail == "" {
			t.Fatalf("RecoverIfNeeded() returned empty detail")
		}
		if len(driver.restoreCalls) != 1 {
			t.Fatalf("restore calls = %d, want 1", len(driver.restoreCalls))
		}
		if driver.restoreCalls[0].Services[0].Web.Port != 7890 {
			t.Fatalf("restored web port = %d, want 7890", driver.restoreCalls[0].Services[0].Web.Port)
		}
		if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected backup file %s to be deleted, stat err = %v", backupPath, err)
		}
	})
}

func TestSystemProxyControllerLifecycleAndDoubleEnable(t *testing.T) {
	dir := t.TempDir()
	backupPath := filepath.Join(dir, sysProxyBackupFileName)

	origSnap := SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service:       "Wi-Fi",
				Web:           ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
				BypassDomains: []string{"10.*"},
			},
		},
	}

	var sawBackupBeforeApply bool
	driver := &mockSysProxyDriver{
		current: origSnap,
		onApply: func(port int, snap SystemProxySnapshot) {
			if _, err := os.Stat(backupPath); err == nil {
				sawBackupBeforeApply = true
			}
		},
	}

	ctrl := newSystemProxyControllerWithDriver(dir, driver)

	// 1. First Enable(8899)
	up, err := ctrl.Enable(8899)
	if err != nil {
		t.Fatalf("Enable(8899) error: %v", err)
	}
	if !sawBackupBeforeApply {
		t.Fatalf("backup file was not written before ApplyGitDockProxy")
	}
	if up.Kind != "http" || up.Address != "127.0.0.1:7890" {
		t.Fatalf("Enable(8899) upstream = %+v, want http 127.0.0.1:7890", up)
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("backup file mode = %o, want 0600", info.Mode().Perm())
	}

	// Simulate OS current state having changed to GitDock 8899.
	driver.current = SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service:   "Wi-Fi",
				Web:       ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
				SecureWeb: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899},
			},
		},
	}

	// 2. Second Enable(8901) while backup exists must NOT recapture GitDock's own proxy.
	up2, err := ctrl.Enable(8901)
	if err != nil {
		t.Fatalf("Enable(8901) error: %v", err)
	}
	if driver.captureCalls != 1 {
		t.Fatalf("captureCalls = %d, want 1 (must reuse original backup)", driver.captureCalls)
	}
	if up2.Kind != "http" || up2.Address != "127.0.0.1:7890" {
		t.Fatalf("Enable(8901) upstream = %+v, want original http 127.0.0.1:7890", up2)
	}
	data, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	var saved SystemProxySnapshot
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("unmarshal backup: %v", err)
	}
	if saved.GitDockPort != 8901 {
		t.Fatalf("saved GitDockPort = %d, want 8901", saved.GitDockPort)
	}
	if saved.Services[0].Web.Port != 7890 {
		t.Fatalf("saved original port = %d, want 7890", saved.Services[0].Web.Port)
	}

	// 3. Disable failure keeps backup file intact.
	driver.restoreErr = errors.New("networksetup failed")
	if err := ctrl.Disable(); err == nil {
		t.Fatalf("Disable() expected error when RestoreSnapshot fails")
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("backup file must remain when RestoreSnapshot fails: %v", err)
	}

	// 4. Disable success restores original snapshot and deletes backup.
	driver.restoreErr = nil
	if err := ctrl.Disable(); err != nil {
		t.Fatalf("Disable() error: %v", err)
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected backup removed after Disable, stat err = %v", err)
	}
	if driver.current.Services[0].Web.Port != 7890 {
		t.Fatalf("restored port = %d, want 7890", driver.current.Services[0].Web.Port)
	}

	// 5. Idempotent Disable when no backup exists.
	if err := ctrl.Disable(); err != nil {
		t.Fatalf("second Disable() error: %v", err)
	}

	// 6. Invalid port and CaptureSnapshot failure leave no backup file.
	if _, err := ctrl.Enable(0); err == nil {
		t.Fatalf("Enable(0) expected error")
	}
	if _, err := ctrl.Enable(70000); err == nil {
		t.Fatalf("Enable(70000) expected error")
	}
	driver.captureErr = errors.New("capture failed")
	if _, err := ctrl.Enable(8899); err == nil {
		t.Fatalf("Enable() expected error when CaptureSnapshot fails")
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no backup written when CaptureSnapshot fails, stat err = %v", err)
	}
	driver.captureErr = nil

	// 7. Apply failure rolls back via RestoreSnapshot and removes backup on rollback success.
	driver.applyErr = errors.New("apply failed")
	driver.restoreCalls = nil
	if _, err := ctrl.Enable(8899); err == nil {
		t.Fatalf("Enable() expected error when ApplyGitDockProxy fails")
	}
	if len(driver.restoreCalls) != 1 {
		t.Fatalf("rollback restoreCalls = %d, want 1", len(driver.restoreCalls))
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected backup removed after successful rollback, stat err = %v", err)
	}

	// 7. Apply failure + rollback failure retains backup for next startup recovery.
	driver.restoreErr = errors.New("rollback failed")
	if _, err := ctrl.Enable(8899); err == nil {
		t.Fatalf("Enable() expected error when apply and rollback both fail")
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("expected backup retained when rollback fails, stat err = %v", err)
	}
}

func TestPointingToPortHelpers(t *testing.T) {
	if !windowsProxyPointsToPort(&WinProxyState{ProxyEnable: true, ProxyServer: "127.0.0.1:8899"}, 8899) {
		t.Fatalf("expected bare 127.0.0.1:8899 to match")
	}
	if !windowsProxyPointsToPort(&WinProxyState{ProxyEnable: true, ProxyServer: "http=localhost:8899;https=[::1]:8899"}, 8899) {
		t.Fatalf("expected per-protocol localhost/::1 to match")
	}
	if windowsProxyPointsToPort(&WinProxyState{ProxyEnable: false, ProxyServer: "127.0.0.1:8899"}, 8899) {
		t.Fatalf("disabled ProxyEnable must return false")
	}
	if windowsProxyPointsToPort(&WinProxyState{ProxyEnable: true, ProxyServer: "127.0.0.1:7890"}, 8899) {
		t.Fatalf("non-matching port must return false")
	}
	if !darwinServicePointsToPort(ServiceProxyState{Web: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 8899}}, 8899) {
		t.Fatalf("expected darwin web proxy 127.0.0.1:8899 to match")
	}
	if darwinServicePointsToPort(ServiceProxyState{Web: ProxyEndpoint{Enabled: false, Server: "127.0.0.1", Port: 8899}}, 8899) {
		t.Fatalf("disabled darwin web proxy must return false")
	}
}

func TestSystemProxyRecoverIfNeededEdgeCases(t *testing.T) {
	t.Run("no backup file", func(t *testing.T) {
		ctrl := newSystemProxyControllerWithDriver(t.TempDir(), &mockSysProxyDriver{})
		recovered, detail, err := ctrl.RecoverIfNeeded()
		if err != nil || recovered || detail != "" {
			t.Fatalf("RecoverIfNeeded() = (%v, %q, %v), want (false, \"\", nil)", recovered, detail, err)
		}
	})

	t.Run("stale backup when proxy no longer points to GitDock does not clobber", func(t *testing.T) {
		dir := t.TempDir()
		backupPath := filepath.Join(dir, sysProxyBackupFileName)
		snap := SystemProxySnapshot{
			OS:          "darwin",
			GitDockPort: 8899,
			Services: []ServiceProxyState{
				{Service: "Wi-Fi", Web: ProxyEndpoint{Enabled: false}},
			},
		}
		raw, _ := json.Marshal(snap)
		if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
			t.Fatalf("write backup: %v", err)
		}

		driver := &mockSysProxyDriver{
			pointingPorts: map[int]bool{}, // user manually switched proxy away from 8899
		}
		ctrl := newSystemProxyControllerWithDriver(dir, driver)
		recovered, _, err := ctrl.RecoverIfNeeded()
		if err != nil {
			t.Fatalf("RecoverIfNeeded() error: %v", err)
		}
		if recovered {
			t.Fatalf("recovered = true, want false when OS proxy does not point to GitDock")
		}
		if len(driver.restoreCalls) != 0 {
			t.Fatalf("restoreCalls = %d, want 0", len(driver.restoreCalls))
		}
		if _, err := os.Stat(backupPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected stale backup file deleted, stat err = %v", err)
		}
	})

	t.Run("restore error keeps backup file", func(t *testing.T) {
		dir := t.TempDir()
		backupPath := filepath.Join(dir, sysProxyBackupFileName)
		snap := SystemProxySnapshot{
			OS:          "windows",
			GitDockPort: 8899,
			WinReg:      &WinProxyState{ProxyEnable: false},
		}
		raw, _ := json.Marshal(snap)
		if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
			t.Fatalf("write backup: %v", err)
		}

		driver := &mockSysProxyDriver{
			pointingPorts: map[int]bool{8899: true},
			restoreErr:    errors.New("registry write denied"),
		}
		ctrl := newSystemProxyControllerWithDriver(dir, driver)
		recovered, _, err := ctrl.RecoverIfNeeded()
		if err == nil {
			t.Fatalf("RecoverIfNeeded() expected error")
		}
		if recovered {
			t.Fatalf("recovered = true on error, want false")
		}
		if _, statErr := os.Stat(backupPath); statErr != nil {
			t.Fatalf("expected backup retained on restore failure, stat err = %v", statErr)
		}
	})

	t.Run("corrupt backup returns error", func(t *testing.T) {
		dir := t.TempDir()
		backupPath := filepath.Join(dir, sysProxyBackupFileName)
		if err := os.WriteFile(backupPath, []byte("{not-json"), 0o600); err != nil {
			t.Fatalf("write corrupt backup: %v", err)
		}
		ctrl := newSystemProxyControllerWithDriver(dir, &mockSysProxyDriver{})
		recovered, _, err := ctrl.RecoverIfNeeded()
		if err == nil || recovered {
			t.Fatalf("RecoverIfNeeded(corrupt) = (%v, %v), want (false, err)", recovered, err)
		}
	})
}

func TestDarwinNetworksetupParsers(t *testing.T) {
	servicesOut := strings.Join([]string{
		"An asterisk (*) denotes that a network service is disabled.",
		"AX88179A",
		"*Bluetooth PAN",
		"Wi-Fi",
		"Thunderbolt Bridge",
		"*iPhone USB",
		"",
	}, "\n")
	gotSvcs := parseDarwinNetworkServices(servicesOut)
	wantSvcs := []string{"AX88179A", "Wi-Fi", "Thunderbolt Bridge"}
	if !reflect.DeepEqual(gotSvcs, wantSvcs) {
		t.Fatalf("parseDarwinNetworkServices() = %v, want %v", gotSvcs, wantSvcs)
	}

	webOut := strings.Join([]string{
		"Enabled: Yes",
		"Server: 127.0.0.1",
		"Port: 7899",
		"Authenticated Proxy Enabled: 0",
	}, "\n")
	ep := parseDarwinProxyEndpoint(webOut)
	if !ep.Enabled || ep.Server != "127.0.0.1" || ep.Port != 7899 || ep.Authenticated {
		t.Fatalf("parseDarwinProxyEndpoint() = %+v", ep)
	}

	emptyEp := parseDarwinProxyEndpoint("Enabled: No\nServer:\nPort: 0\nAuthenticated Proxy Enabled: 1\n")
	if emptyEp.Enabled || emptyEp.Server != "" || emptyEp.Port != 0 || !emptyEp.Authenticated {
		t.Fatalf("parseDarwinProxyEndpoint(empty) = %+v", emptyEp)
	}

	autoEnabled, autoURL := parseDarwinAutoProxyURL("URL: http://127.0.0.1:7890/proxy.pac?t=1\nEnabled: Yes\n")
	if !autoEnabled || autoURL != "http://127.0.0.1:7890/proxy.pac?t=1" {
		t.Fatalf("parseDarwinAutoProxyURL() = (%v, %q)", autoEnabled, autoURL)
	}

	nullAutoEnabled, nullAutoURL := parseDarwinAutoProxyURL("URL: (null)\nEnabled: No\n")
	if nullAutoEnabled || nullAutoURL != "" {
		t.Fatalf("parseDarwinAutoProxyURL(null) = (%v, %q)", nullAutoEnabled, nullAutoURL)
	}

	bypass := parseDarwinBypassDomains("localhost\n*.local\n192.168.*\n")
	if !reflect.DeepEqual(bypass, []string{"localhost", "*.local", "192.168.*"}) {
		t.Fatalf("parseDarwinBypassDomains() = %v", bypass)
	}

	emptyBypass := parseDarwinBypassDomains("There aren't any bypass domains set on Wi-Fi.\n")
	if len(emptyBypass) != 0 {
		t.Fatalf("parseDarwinBypassDomains(empty) = %v, want empty", emptyBypass)
	}

	orderOut := strings.Join([]string{
		"An asterisk (*) denotes that a network service is disabled.",
		"(1) AX88179A",
		"(Hardware Port: AX88179A, Device: en7)",
		"",
		"(2) *Bluetooth PAN",
		"(Hardware Port: Bluetooth PAN, Device: en5)",
		"",
		"(3) Wi-Fi",
		"(Hardware Port: Wi-Fi, Device: en0)",
	}, "\n")
	orderMap := parseDarwinServiceOrder(orderOut)
	if orderMap["en0"] != "Wi-Fi" || orderMap["en7"] != "AX88179A" || orderMap["en5"] != "" {
		t.Fatalf("parseDarwinServiceOrder() = %v", orderMap)
	}

	routeOut := "   route to: default\n  interface: en0\n"
	if iface := parseDarwinDefaultRouteInterface(routeOut); iface != "en0" {
		t.Fatalf("parseDarwinDefaultRouteInterface() = %q, want en0", iface)
	}
}

func TestBypassDomainMerge(t *testing.T) {
	gotDarwin := mergeBypassDomains([]string{"10.*", "LOCALHOST", "*.internal"})
	wantDarwin := []string{"10.*", "LOCALHOST", "*.internal", "127.0.0.1", "::1", "*.local"}
	if !reflect.DeepEqual(gotDarwin, wantDarwin) {
		t.Fatalf("mergeBypassDomains() = %v, want %v", gotDarwin, wantDarwin)
	}

	gotWin := mergeWindowsProxyOverride("<local>;10.*;localhost")
	wantWin := "<local>;10.*;localhost;127.0.0.1;::1;*.local"
	if gotWin != wantWin {
		t.Fatalf("mergeWindowsProxyOverride() = %q, want %q", gotWin, wantWin)
	}
}
