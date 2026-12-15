//go:build darwin

package proxy

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

func isCertTrusted(_ string, sha256Hex, sha1Hex string) (bool, error) {
	out, err := exec.Command("security", "find-certificate", "-a", "-c", RootCACommonName, "-Z").CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("security find-certificate failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseDarwinSecurityCertOutput(string(out), sha256Hex, sha1Hex), nil
}

func installTrustedCert(certPath string) error {
	absPath, err := filepath.Abs(certPath)
	if err != nil {
		return fmt.Errorf("resolve certificate path: %w", err)
	}

	script, err := buildDarwinTrustAppleScript(absPath)
	if err != nil {
		return err
	}

	out, err := exec.Command("osascript", "-e", script).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("install trusted root certificate on macOS: %w (%s)", err, msg)
		}
		return fmt.Errorf("install trusted root certificate on macOS: %w", err)
	}
	return nil
}
