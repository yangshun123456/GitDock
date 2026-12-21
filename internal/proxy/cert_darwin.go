//go:build darwin

package proxy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func isCertTrusted(certPath string, sha256Hex, sha1Hex string) (bool, error) {
	// First check whether the matching CA fingerprint exists in any active keychain.
	out, err := exec.Command("security", "find-certificate", "-a", "-c", RootCACommonName, "-Z").CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("security find-certificate failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if !parseDarwinSecurityCertOutput(string(out), sha256Hex, sha1Hex) {
		return false, nil
	}
	// Verify that macOS actually trusts this Root CA (not merely imported without trust settings).
	if strings.TrimSpace(certPath) != "" {
		if verifyOut, vErr := exec.Command("security", "verify-cert", "-c", certPath).CombinedOutput(); vErr != nil {
			_ = verifyOut
			return false, nil
		}
	}
	return true, nil
}

func darwinLoginKeychainPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	dbPath := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	if _, err := os.Stat(dbPath); err == nil {
		return dbPath, nil
	}
	return filepath.Join(home, "Library", "Keychains", "login.keychain"), nil
}

func installTrustedCert(certPath string) error {
	absPath, err := filepath.Abs(certPath)
	if err != nil {
		return fmt.Errorf("resolve certificate path: %w", err)
	}

	// Modern macOS blocks `osascript ... with administrator privileges` from setting
	// admin-domain trust settings (`SecTrustSettingsSetTrustSettings: authorization denied`).
	// Installing into the user's login keychain triggers macOS's native Touch ID / password sheet
	// directly (same path used by Proxyman) and is immediately trusted by Chrome/Safari/system TLS.
	loginKC, err := darwinLoginKeychainPath()
	if err != nil {
		return err
	}

	out, err := exec.Command("security", "add-trusted-cert", "-r", "trustRoot", "-k", loginKC, absPath).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("安装并信任根证书失败: %s（也可导出证书后在「钥匙串访问」中手动设为始终信任）", msg)
		}
		return fmt.Errorf("安装并信任根证书失败: %w", err)
	}
	return nil
}
