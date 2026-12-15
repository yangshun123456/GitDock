//go:build !darwin && !windows

package proxy

import (
	"fmt"
	"runtime"
)

type unsupportedSysProxyDriver struct{}

func newPlatformSysProxyDriver() sysProxyDriver {
	return unsupportedSysProxyDriver{}
}

func (unsupportedSysProxyDriver) CaptureSnapshot() (SystemProxySnapshot, error) {
	return SystemProxySnapshot{}, fmt.Errorf("system proxy management is not supported on %s", runtime.GOOS)
}

func (unsupportedSysProxyDriver) ApplyGitDockProxy(_ int, _ SystemProxySnapshot) error {
	return fmt.Errorf("system proxy management is not supported on %s", runtime.GOOS)
}

func (unsupportedSysProxyDriver) RestoreSnapshot(_ SystemProxySnapshot) error {
	return fmt.Errorf("system proxy management is not supported on %s", runtime.GOOS)
}

func (unsupportedSysProxyDriver) IsPointingToPort(_ int) bool {
	return false
}
