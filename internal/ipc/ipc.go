package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OpenFileRequest describes a request from code-inspector-plugin / external CLI to jump to a file location.
type OpenFileRequest struct {
	FilePath string `json:"filePath"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
}

// DefaultSocketPath returns the per-user Unix domain socket path for single-instance GitDock IPC.
func DefaultSocketPath() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		return filepath.Join(os.TempDir(), "gitdock-ipc.sock")
	}
	return filepath.Join(cfgDir, "GitDock", "ipc.sock")
}

func parsePositiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func isWindowsDrivePath(s string) bool {
	return len(s) >= 3 &&
		((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) &&
		s[1] == ':' &&
		(s[2] == '\\' || s[2] == '/')
}

func splitFileLineCol(raw string) (string, int, int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, 0
	}
	minColonIdx := 0
	if isWindowsDrivePath(s) {
		minColonIdx = 2
	}

	// Check trailing :line:col or :line
	lastColon := strings.LastIndex(s, ":")
	if lastColon > minColonIdx {
		if n1, ok := parsePositiveInt(s[lastColon+1:]); ok {
			head := s[:lastColon]
			prevColon := strings.LastIndex(head, ":")
			if prevColon > minColonIdx {
				if n2, ok2 := parsePositiveInt(head[prevColon+1:]); ok2 {
					return head[:prevColon], n2, n1
				}
			}
			return head, n1, 0
		}
	}
	return s, 0, 0
}

func parseURLScheme(raw string) (OpenFileRequest, bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "gitdock") {
		return OpenFileRequest{}, false
	}
	q := u.Query()
	fp := strings.TrimSpace(q.Get("file"))
	if fp == "" {
		fp = strings.TrimSpace(q.Get("path"))
	}
	if fp == "" {
		return OpenFileRequest{}, false
	}
	line := 1
	if n, ok := parsePositiveInt(q.Get("line")); ok {
		line = n
	}
	col := 1
	if n, ok := parsePositiveInt(q.Get("col")); ok {
		col = n
	} else if n, ok := parsePositiveInt(q.Get("column")); ok {
		col = n
	}
	return OpenFileRequest{FilePath: fp, Line: line, Col: col}, true
}

// ParseOpenFileArgs parses common IDE CLI invocation arguments (including code-inspector-plugin / launch-ide).
func ParseOpenFileArgs(args []string) (OpenFileRequest, bool) {
	if len(args) == 0 {
		return OpenFileRequest{}, false
	}

	var (
		filePath string
		line     int
		col      int
		nums     []int
	)

	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		// macOS LaunchServices passes -psn_0_xxxxxx when launching app bundles
		if strings.HasPrefix(arg, "-psn_") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(arg), "gitdock://") {
			return parseURLScheme(arg)
		}
		if arg == "-g" || arg == "--goto" || arg == "-r" || arg == "--reuse-window" || arg == "--" {
			continue
		}
		if arg == "-l" || arg == "--line" {
			if i+1 < len(args) {
				if n, ok := parsePositiveInt(args[i+1]); ok {
					line = n
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--line=") {
			if n, ok := parsePositiveInt(strings.TrimPrefix(arg, "--line=")); ok {
				line = n
			}
			continue
		}
		if arg == "-c" || arg == "--col" || arg == "--column" {
			if i+1 < len(args) {
				if n, ok := parsePositiveInt(args[i+1]); ok {
					col = n
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--column=") {
			if n, ok := parsePositiveInt(strings.TrimPrefix(arg, "--column=")); ok {
				col = n
			}
			continue
		}
		if strings.HasPrefix(arg, "--col=") {
			if n, ok := parsePositiveInt(strings.TrimPrefix(arg, "--col=")); ok {
				col = n
			}
			continue
		}
		if arg == "-f" || arg == "--file" {
			if i+1 < len(args) {
				fp, ln, cl := splitFileLineCol(args[i+1])
				filePath = fp
				if ln > 0 {
					line = ln
				}
				if cl > 0 {
					col = cl
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "+") && len(arg) > 1 {
			parts := strings.SplitN(arg[1:], ":", 2)
			if n, ok := parsePositiveInt(parts[0]); ok {
				line = n
				if len(parts) == 2 {
					if c, ok2 := parsePositiveInt(parts[1]); ok2 {
						col = c
					}
				}
				continue
			}
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}

		if filePath != "" {
			if n, ok := parsePositiveInt(arg); ok {
				nums = append(nums, n)
				continue
			}
		}

		if filePath == "" {
			fp, ln, cl := splitFileLineCol(arg)
			filePath = fp
			if ln > 0 {
				line = ln
			}
			if cl > 0 {
				col = cl
			}
		}
	}

	if filePath == "" {
		return OpenFileRequest{}, false
	}

	if line == 0 && len(nums) >= 1 {
		line = nums[0]
	}
	if col == 0 && len(nums) >= 2 {
		col = nums[1]
	}
	if line <= 0 {
		line = 1
	}
	if col <= 0 {
		col = 1
	}

	// Resolve relative paths cleanly (leave Windows drive paths untouched on Unix tests)
	if !filepath.IsAbs(filePath) && !isWindowsDrivePath(filePath) {
		if abs, err := filepath.Abs(filePath); err == nil {
			filePath = abs
		}
	}

	return OpenFileRequest{
		FilePath: filePath,
		Line:     line,
		Col:      col,
	}, true
}

// Server listens on a local Unix socket and dispatches incoming OpenFileRequest payloads.
type Server struct {
	sockPath  string
	ln        net.Listener
	closeOnce sync.Once
}

// StartServer listens at DefaultSocketPath().
func StartServer(handler func(OpenFileRequest)) (*Server, error) {
	return StartServerAt(DefaultSocketPath(), handler)
}

// StartServerAt starts a local Unix domain socket server at sockPath.
func StartServerAt(sockPath string, handler func(OpenFileRequest)) (*Server, error) {
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, err
	}
	// Remove stale socket file if previous instance crashed
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(sockPath, 0o600)

	srv := &Server{
		sockPath: sockPath,
		ln:       ln,
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleConn(conn, handler)
		}
	}()

	return srv, nil
}

func handleConn(conn net.Conn, handler func(OpenFileRequest)) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)
	if !scanner.Scan() {
		return
	}
	var req OpenFileRequest
	if err := json.Unmarshal(scanner.Bytes(), &req); err != nil || strings.TrimSpace(req.FilePath) == "" {
		_, _ = conn.Write([]byte("err\n"))
		return
	}
	if req.Line <= 0 {
		req.Line = 1
	}
	if req.Col <= 0 {
		req.Col = 1
	}
	if handler != nil {
		handler(req)
	}
	_, _ = conn.Write([]byte("ok\n"))
}

// Close shuts down the IPC server and removes the socket file.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		_ = s.ln.Close()
		_ = os.Remove(s.sockPath)
	})
}

// SendOpenFile forwards an OpenFileRequest to the running primary GitDock instance.
func SendOpenFile(req OpenFileRequest) error {
	return SendOpenFileTo(DefaultSocketPath(), req)
}

// SendOpenFileTo forwards an OpenFileRequest to sockPath and waits for acknowledgment.
func SendOpenFileTo(sockPath string, req OpenFileRequest) error {
	conn, err := net.DialTimeout("unix", sockPath, 800*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))

	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		return err
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return err
	}
	if strings.TrimSpace(reply) != "ok" {
		return errors.New("ipc server rejected open-file request")
	}
	return nil
}
