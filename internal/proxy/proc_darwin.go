//go:build darwin

package proxy

import (
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

func lookupLocalClientPID(clientPort int, listenPort int) int {
	selfPID := os.Getpid()
	// Query established TCP sockets touching clientPort; filter out our own proxy process PID.
	out, err := exec.Command(
		"lsof", "-nP",
		"-iTCP:"+strconv.Itoa(clientPort),
		"-sTCP:ESTABLISHED",
		"-F", "pn",
	).Output()
	if err != nil || len(out) == 0 {
		return 0
	}
	return parseDarwinLsofClientPID(string(out), clientPort, listenPort, selfPID)
}

func parseDarwinLsofClientPID(output string, clientPort, listenPort, selfPID int) int {
	curPID := 0
	fallbackPID := 0
	portSuffix := ":" + strconv.Itoa(clientPort) + "->"
	listenSuffix := ":" + strconv.Itoa(listenPort)

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if p, err := strconv.Atoi(line[1:]); err == nil {
				curPID = p
			} else {
				curPID = 0
			}
		case 'n':
			if curPID <= 0 || curPID == selfPID {
				continue
			}
			val := line[1:]
			// Client socket typically appears as "127.0.0.1:<clientPort>->127.0.0.1:<listenPort>"
			if strings.Contains(val, portSuffix) {
				if listenPort <= 0 || strings.HasSuffix(val, listenSuffix) {
					return curPID
				}
				if fallbackPID == 0 {
					fallbackPID = curPID
				}
			} else if fallbackPID == 0 {
				fallbackPID = curPID
			}
		}
	}
	return fallbackPID
}

func lookupAppInfoByPID(pid int) AppInfo {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return AppInfo{PID: pid, Name: "本机应用"}
	}
	execPath := strings.TrimSpace(string(out))
	name, bundle := NormalizeAppNameFromPath(execPath)
	procBase := execPath
	if idx := strings.LastIndex(procBase, "/"); idx >= 0 {
		procBase = procBase[idx+1:]
	}
	return AppInfo{
		PID:        pid,
		Name:       name,
		Process:    procBase,
		BundlePath: bundle,
	}
}

// ListRunningApps returns a deduplicated list of currently running desktop applications and common dev CLI tools.
func ListRunningApps() []string {
	seen := make(map[string]struct{})
	var guiApps []string

	out, err := exec.Command("ps", "-ax", "-o", "comm=").Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			p := strings.TrimSpace(line)
			if p == "" {
				continue
			}
			// Prioritize user desktop apps under /Applications, ~/Applications, /System/Applications
			if strings.Contains(p, ".app/") &&
				(strings.HasPrefix(p, "/Applications/") ||
					strings.HasPrefix(p, "/System/Applications/") ||
					strings.Contains(p, "/Applications/")) {
				name, _ := NormalizeAppNameFromPath(p)
				if name == "" || strings.EqualFold(name, "GitDock") {
					continue
				}
				key := strings.ToLower(name)
				if _, ok := seen[key]; !ok {
					seen[key] = struct{}{}
					guiApps = append(guiApps, name)
				}
			}
		}
	}

	sort.Slice(guiApps, func(i, j int) bool {
		return strings.ToLower(guiApps[i]) < strings.ToLower(guiApps[j])
	})

	// Append common developer CLI / runtime presets so users can target them before running a command.
	for _, preset := range []string{"Google Chrome", "Safari", "WeChat", "curl", "node", "go", "python3"} {
		key := strings.ToLower(preset)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			guiApps = append(guiApps, preset)
		}
	}
	return guiApps
}
