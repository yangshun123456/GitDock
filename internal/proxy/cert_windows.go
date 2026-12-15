//go:build windows

package proxy

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func isCertTrusted(_ string, sha256Hex, sha1Hex string) (bool, error) {
	cmd := exec.Command("certutil", "-user", "-verifystore", "Root")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("certutil -user -verifystore Root failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseWindowsCertutilOutput(string(out), sha256Hex, sha1Hex), nil
}

func installTrustedCert(certPath string) error {
	absPath, err := filepath.Abs(certPath)
	if err != nil {
		return fmt.Errorf("resolve certificate path: %w", err)
	}

	cmd := exec.Command("certutil", "-user", "-addstore", "Root", absPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("install trusted root certificate on Windows: %w (%s)", err, msg)
		}
		return fmt.Errorf("install trusted root certificate on Windows: %w", err)
	}
	return nil
}
