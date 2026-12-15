//go:build !darwin && !windows

package proxy

import (
	"fmt"
	"runtime"
)

func isCertTrusted(_ string, _, _ string) (bool, error) {
	return false, fmt.Errorf("automatic certificate trust check is not supported on %s", runtime.GOOS)
}

func installTrustedCert(certPath string) error {
	return fmt.Errorf("automatic certificate installation is not supported on %s; install %s manually", runtime.GOOS, certPath)
}
