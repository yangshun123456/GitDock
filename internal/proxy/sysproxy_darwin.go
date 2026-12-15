//go:build darwin

package proxy

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type darwinSysProxyDriver struct{}

func newPlatformSysProxyDriver() sysProxyDriver {
	return darwinSysProxyDriver{}
}

func (darwinSysProxyDriver) CaptureSnapshot() (SystemProxySnapshot, error) {
	services, err := listEnabledDarwinServices()
	if err != nil {
		return SystemProxySnapshot{}, err
	}

	activeService := detectActiveDarwinService()
	states := make([]ServiceProxyState, 0, len(services))
	for _, svc := range services {
		state, err := captureDarwinServiceState(svc, activeService != "" && svc == activeService)
		if err != nil {
			return SystemProxySnapshot{}, err
		}
		states = append(states, state)
	}

	return SystemProxySnapshot{
		OS:         "darwin",
		Services:   states,
		CapturedAt: time.Now().UTC(),
	}, nil
}

func (darwinSysProxyDriver) ApplyGitDockProxy(port int, snap SystemProxySnapshot) error {
	if len(snap.Services) == 0 {
		return errors.New("no enabled macOS network services found")
	}

	portStr := strconv.Itoa(port)
	for _, svcState := range snap.Services {
		svc := svcState.Service
		if _, err := runNetworkSetup("-setsocksfirewallproxystate", svc, "off"); err != nil {
			return err
		}
		if _, err := runNetworkSetup("-setautoproxystate", svc, "off"); err != nil {
			return err
		}
		if _, err := runNetworkSetup("-setwebproxy", svc, "127.0.0.1", portStr); err != nil {
			return err
		}
		if _, err := runNetworkSetup("-setsecurewebproxy", svc, "127.0.0.1", portStr); err != nil {
			return err
		}
		bypass := mergeBypassDomains(svcState.BypassDomains)
		args := append([]string{"-setproxybypassdomains", svc}, bypass...)
		if _, err := runNetworkSetup(args...); err != nil {
			return err
		}
	}
	return nil
}

func (darwinSysProxyDriver) RestoreSnapshot(snap SystemProxySnapshot) error {
	var errs []error
	for _, svcState := range snap.Services {
		svc := svcState.Service
		if err := restoreDarwinProxyEndpoint(svc, "-setwebproxy", "-setwebproxystate", svcState.Web); err != nil {
			errs = append(errs, err)
		}
		if err := restoreDarwinProxyEndpoint(svc, "-setsecurewebproxy", "-setsecurewebproxystate", svcState.SecureWeb); err != nil {
			errs = append(errs, err)
		}
		if err := restoreDarwinProxyEndpoint(svc, "-setsocksfirewallproxy", "-setsocksfirewallproxystate", svcState.SOCKS); err != nil {
			errs = append(errs, err)
		}
		if err := restoreDarwinAutoProxy(svc, svcState.AutoProxyEnabled, svcState.AutoProxyURL); err != nil {
			errs = append(errs, err)
		}
		if err := restoreDarwinBypassDomains(svc, svcState.BypassDomains); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (darwinSysProxyDriver) IsPointingToPort(port int) bool {
	if port <= 0 {
		return false
	}
	services, err := listEnabledDarwinServices()
	if err != nil {
		return false
	}
	for _, svc := range services {
		web, err := getDarwinProxyEndpoint(svc, "-getwebproxy")
		if err == nil && web.Enabled && web.Port == port && isLoopbackOrWildcardHost(web.Server) {
			return true
		}
		secure, err := getDarwinProxyEndpoint(svc, "-getsecurewebproxy")
		if err == nil && secure.Enabled && secure.Port == port && isLoopbackOrWildcardHost(secure.Server) {
			return true
		}
	}
	return false
}

func listEnabledDarwinServices() ([]string, error) {
	out, err := runNetworkSetup("-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	return parseDarwinNetworkServices(out), nil
}

func detectActiveDarwinService() string {
	routeOut, err := exec.Command("route", "-n", "get", "default").CombinedOutput()
	if err != nil {
		return ""
	}
	iface := parseDarwinDefaultRouteInterface(string(routeOut))
	if iface == "" {
		return ""
	}
	orderOut, err := runNetworkSetup("-listnetworkserviceorder")
	if err != nil {
		return ""
	}
	return parseDarwinServiceOrder(orderOut)[iface]
}

func captureDarwinServiceState(svc string, active bool) (ServiceProxyState, error) {
	web, err := getDarwinProxyEndpoint(svc, "-getwebproxy")
	if err != nil {
		return ServiceProxyState{}, err
	}
	secure, err := getDarwinProxyEndpoint(svc, "-getsecurewebproxy")
	if err != nil {
		return ServiceProxyState{}, err
	}
	socks, err := getDarwinProxyEndpoint(svc, "-getsocksfirewallproxy")
	if err != nil {
		return ServiceProxyState{}, err
	}
	autoOut, err := runNetworkSetup("-getautoproxyurl", svc)
	if err != nil {
		return ServiceProxyState{}, err
	}
	autoEnabled, autoURL := parseDarwinAutoProxyURL(autoOut)

	bypassOut, err := runNetworkSetup("-getproxybypassdomains", svc)
	if err != nil {
		return ServiceProxyState{}, err
	}

	return ServiceProxyState{
		Service:          svc,
		Active:           active,
		Web:              web,
		SecureWeb:        secure,
		SOCKS:            socks,
		AutoProxyEnabled: autoEnabled,
		AutoProxyURL:     autoURL,
		BypassDomains:    parseDarwinBypassDomains(bypassOut),
	}, nil
}

func getDarwinProxyEndpoint(svc, cmdFlag string) (ProxyEndpoint, error) {
	out, err := runNetworkSetup(cmdFlag, svc)
	if err != nil {
		return ProxyEndpoint{}, err
	}
	return parseDarwinProxyEndpoint(out), nil
}

func restoreDarwinProxyEndpoint(svc, setCmd, stateCmd string, ep ProxyEndpoint) error {
	if ep.Enabled && ep.Server != "" && ep.Port > 0 {
		if _, err := runNetworkSetup(setCmd, svc, ep.Server, strconv.Itoa(ep.Port)); err != nil {
			return err
		}
		_, err := runNetworkSetup(stateCmd, svc, "on")
		return err
	}
	if ep.Server != "" && ep.Port > 0 {
		if _, err := runNetworkSetup(setCmd, svc, ep.Server, strconv.Itoa(ep.Port)); err != nil {
			return err
		}
	}
	_, err := runNetworkSetup(stateCmd, svc, "off")
	return err
}

func restoreDarwinAutoProxy(svc string, enabled bool, pacURL string) error {
	if enabled && pacURL != "" {
		_, err := runNetworkSetup("-setautoproxyurl", svc, pacURL)
		return err
	}
	if pacURL != "" {
		if _, err := runNetworkSetup("-setautoproxyurl", svc, pacURL); err != nil {
			return err
		}
	}
	_, err := runNetworkSetup("-setautoproxystate", svc, "off")
	return err
}

func restoreDarwinBypassDomains(svc string, domains []string) error {
	if len(domains) > 0 {
		args := append([]string{"-setproxybypassdomains", svc}, domains...)
		_, err := runNetworkSetup(args...)
		return err
	}
	_, err := runNetworkSetup("-setproxybypassdomains", svc, "Empty")
	return err
}

func runNetworkSetup(args ...string) (string, error) {
	out, err := exec.Command("networksetup", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("networksetup %s: %w (%s)", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("networksetup %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}
