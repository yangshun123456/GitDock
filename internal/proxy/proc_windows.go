//go:build windows

package proxy

import (
	"encoding/binary"
	"os"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIPHelper           = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTbl = modIPHelper.NewProc("GetExtendedTcpTable")
)

const (
	tcpTableOwnerPIDConnections = 4
	afInet                      = 2
	mibTCPStateEstab            = 5
)

type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

func lookupLocalClientPID(clientPort int, listenPort int) int {
	selfPID := uint32(os.Getpid())
	var size uint32
	_, _, _ = procGetExtendedTcpTbl.Call(
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		afInet,
		tcpTableOwnerPIDConnections,
		0,
	)
	if size == 0 {
		return 0
	}
	buf := make([]byte, size)
	ret, _, _ := procGetExtendedTcpTbl.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		afInet,
		tcpTableOwnerPIDConnections,
		0,
	)
	if ret != 0 || len(buf) < 4 {
		return 0
	}
	count := binary.LittleEndian.Uint32(buf[:4])
	rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
	fallback := 0
	for i := uint32(0); i < count; i++ {
		off := 4 + int(i)*rowSize
		if off+rowSize > len(buf) {
			break
		}
		row := (*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[off]))
		if row.OwningPID == 0 || row.OwningPID == selfPID || row.State != mibTCPStateEstab {
			continue
		}
		lPort := int(ntohs(uint16(row.LocalPort)))
		rPort := int(ntohs(uint16(row.RemotePort)))
		if lPort == clientPort {
			if listenPort <= 0 || rPort == listenPort {
				return int(row.OwningPID)
			}
			if fallback == 0 {
				fallback = int(row.OwningPID)
			}
		}
	}
	return fallback
}

func ntohs(v uint16) uint16 {
	return (v>>8)&0xff | (v<<8)&0xff00
}

func lookupAppInfoByPID(pid int) AppInfo {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return AppInfo{PID: pid, Name: "本机应用"}
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil || n == 0 {
		return AppInfo{PID: pid, Name: "本机应用"}
	}
	execPath := windows.UTF16ToString(buf[:n])
	name, bundle := NormalizeAppNameFromPath(execPath)
	return AppInfo{
		PID:        pid,
		Name:       name,
		Process:    execPath,
		BundlePath: bundle,
	}
}

// ListRunningApps returns currently running user processes plus common dev presets on Windows.
func ListRunningApps() []string {
	seen := make(map[string]struct{})
	var apps []string

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err == nil {
		defer windows.CloseHandle(snap)
		var entry windows.ProcessEntry32
		entry.Size = uint32(unsafe.Sizeof(entry))
		if windows.Process32First(snap, &entry) == nil {
			for {
				exe := windows.UTF16ToString(entry.ExeFile[:])
				name, _ := NormalizeAppNameFromPath(exe)
				if name != "" && !strings.EqualFold(name, "GitDock") && !strings.EqualFold(name, "svchost") && !strings.EqualFold(name, "System") {
					key := strings.ToLower(name)
					if _, ok := seen[key]; !ok {
						seen[key] = struct{}{}
						apps = append(apps, name)
					}
				}
				if windows.Process32Next(snap, &entry) != nil {
					break
				}
			}
		}
	}

	sort.Slice(apps, func(i, j int) bool {
		return strings.ToLower(apps[i]) < strings.ToLower(apps[j])
	})
	for _, preset := range []string{"Google Chrome", "Microsoft Edge", "WeChat", "curl", "node", "go", "python"} {
		key := strings.ToLower(preset)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			apps = append(apps, preset)
		}
	}
	return apps
}
