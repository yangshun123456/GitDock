//go:build !darwin && !windows

package proxy

func lookupLocalClientPID(_ int, _ int) int {
	return 0
}

func lookupAppInfoByPID(pid int) AppInfo {
	return AppInfo{PID: pid, Name: "本机应用"}
}

func ListRunningApps() []string {
	return []string{"Google Chrome", "Firefox", "curl", "node", "go", "python3"}
}
