//go:build windows

package proxy

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	winInetSettingsRegPath        = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetOptionRefresh         = 37
	internetOptionSettingsChanged = 39
)

var (
	wininetDLL         = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOpt = wininetDLL.NewProc("InternetSetOptionW")
)

type windowsSysProxyDriver struct{}

func newPlatformSysProxyDriver() sysProxyDriver {
	return windowsSysProxyDriver{}
}

func (windowsSysProxyDriver) CaptureSnapshot() (SystemProxySnapshot, error) {
	state, err := readWindowsProxyState()
	if err != nil {
		return SystemProxySnapshot{}, err
	}
	return SystemProxySnapshot{
		OS:         "windows",
		WinReg:     state,
		CapturedAt: time.Now().UTC(),
	}, nil
}

func (windowsSysProxyDriver) ApplyGitDockProxy(port int, snap SystemProxySnapshot) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, winInetSettingsRegPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("open Windows Internet Settings registry key: %w", err)
	}
	defer k.Close()

	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return fmt.Errorf("set ProxyEnable: %w", err)
	}
	if err := k.SetStringValue("ProxyServer", fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
		return fmt.Errorf("set ProxyServer: %w", err)
	}

	existingOverride := ""
	if snap.WinReg != nil {
		existingOverride = snap.WinReg.ProxyOverride
	}
	if err := k.SetStringValue("ProxyOverride", mergeWindowsProxyOverride(existingOverride)); err != nil {
		return fmt.Errorf("set ProxyOverride: %w", err)
	}

	if err := deleteRegValueIfExist(k, "AutoConfigURL"); err != nil {
		return fmt.Errorf("disable AutoConfigURL: %w", err)
	}

	return notifyWinInetProxyChanged()
}

func (windowsSysProxyDriver) RestoreSnapshot(snap SystemProxySnapshot) error {
	if snap.WinReg == nil {
		return errors.New("missing Windows proxy state in snapshot")
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, winInetSettingsRegPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Windows Internet Settings registry key: %w", err)
	}
	defer k.Close()

	w := snap.WinReg
	if w.HasProxyEnable || w.ProxyEnable {
		var val uint32
		if w.ProxyEnable {
			val = 1
		}
		if err := k.SetDWordValue("ProxyEnable", val); err != nil {
			return fmt.Errorf("restore ProxyEnable: %w", err)
		}
	} else if err := deleteRegValueIfExist(k, "ProxyEnable"); err != nil {
		return fmt.Errorf("delete ProxyEnable: %w", err)
	}

	if w.HasProxyServer || w.ProxyServer != "" {
		if err := k.SetStringValue("ProxyServer", w.ProxyServer); err != nil {
			return fmt.Errorf("restore ProxyServer: %w", err)
		}
	} else if err := deleteRegValueIfExist(k, "ProxyServer"); err != nil {
		return fmt.Errorf("delete ProxyServer: %w", err)
	}

	if w.HasProxyOverride || w.ProxyOverride != "" {
		if err := k.SetStringValue("ProxyOverride", w.ProxyOverride); err != nil {
			return fmt.Errorf("restore ProxyOverride: %w", err)
		}
	} else if err := deleteRegValueIfExist(k, "ProxyOverride"); err != nil {
		return fmt.Errorf("delete ProxyOverride: %w", err)
	}

	if w.HasAutoConfigURL || w.AutoConfigURL != "" {
		if err := k.SetStringValue("AutoConfigURL", w.AutoConfigURL); err != nil {
			return fmt.Errorf("restore AutoConfigURL: %w", err)
		}
	} else if err := deleteRegValueIfExist(k, "AutoConfigURL"); err != nil {
		return fmt.Errorf("delete AutoConfigURL: %w", err)
	}

	return notifyWinInetProxyChanged()
}

func (windowsSysProxyDriver) IsPointingToPort(port int) bool {
	if port <= 0 {
		return false
	}
	state, err := readWindowsProxyState()
	if err != nil {
		return false
	}
	return windowsProxyPointsToPort(state, port)
}

func readWindowsProxyState() (*WinProxyState, error) {
	state := &WinProxyState{}
	k, err := registry.OpenKey(registry.CURRENT_USER, winInetSettingsRegPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return state, nil
		}
		return nil, fmt.Errorf("open Windows Internet Settings registry key: %w", err)
	}
	defer k.Close()

	if v, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		state.HasProxyEnable = true
		state.ProxyEnable = v != 0
	} else if !errors.Is(err, registry.ErrNotExist) {
		return nil, fmt.Errorf("read ProxyEnable: %w", err)
	}

	if v, _, err := k.GetStringValue("ProxyServer"); err == nil {
		state.HasProxyServer = true
		state.ProxyServer = v
	} else if !errors.Is(err, registry.ErrNotExist) {
		return nil, fmt.Errorf("read ProxyServer: %w", err)
	}

	if v, _, err := k.GetStringValue("ProxyOverride"); err == nil {
		state.HasProxyOverride = true
		state.ProxyOverride = v
	} else if !errors.Is(err, registry.ErrNotExist) {
		return nil, fmt.Errorf("read ProxyOverride: %w", err)
	}

	if v, _, err := k.GetStringValue("AutoConfigURL"); err == nil {
		state.HasAutoConfigURL = true
		state.AutoConfigURL = v
	} else if !errors.Is(err, registry.ErrNotExist) {
		return nil, fmt.Errorf("read AutoConfigURL: %w", err)
	}

	return state, nil
}

func deleteRegValueIfExist(k registry.Key, name string) error {
	err := k.DeleteValue(name)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	return err
}

func notifyWinInetProxyChanged() error {
	for _, opt := range []uintptr{internetOptionSettingsChanged, internetOptionRefresh} {
		r1, _, err := procInternetSetOpt.Call(0, opt, 0, 0)
		if r1 == 0 {
			if err != nil && err != windows.ERROR_SUCCESS {
				return fmt.Errorf("InternetSetOptionW(%d): %w", opt, err)
			}
			return fmt.Errorf("InternetSetOptionW(%d) failed", opt)
		}
	}
	return nil
}
