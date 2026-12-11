package fs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// InkscapeInfo reports whether local Inkscape CLI is available for high-fidelity SVG path conversion.
type InkscapeInfo struct {
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Version   string `json:"version"`
}

func findInkscapeBinary() string {
	if p, err := exec.LookPath("inkscape"); err == nil && p != "" {
		return p
	}
	candidates := []string{}
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates,
			"/Applications/Inkscape.app/Contents/MacOS/inkscape",
			"/opt/homebrew/bin/inkscape",
			"/usr/local/bin/inkscape",
		)
	case "windows":
		candidates = append(candidates,
			`C:\Program Files\Inkscape\bin\inkscape.exe`,
			`C:\Program Files\Inkscape\inkscape.exe`,
			`C:\Program Files (x86)\Inkscape\bin\inkscape.exe`,
		)
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// DetectInkscape checks if Inkscape CLI is installed on the host machine.
func DetectInkscape() InkscapeInfo {
	bin := findInkscapeBinary()
	if bin == "" {
		return InkscapeInfo{Available: false}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	ver := ""
	if err == nil {
		ver = strings.TrimSpace(strings.Split(strings.TrimSpace(string(out)), "\n")[0])
	}
	return InkscapeInfo{
		Available: true,
		Path:      bin,
		Version:   ver,
	}
}

// ConvertSvgWithInkscape runs local Inkscape CLI to perform exact object-to-path, stroke-to-path,
// and text-to-path conversion, returning the exported Plain SVG text.
func ConvertSvgWithInkscape(rawSvg string) (string, error) {
	if strings.TrimSpace(rawSvg) == "" {
		return "", errors.New("SVG 内容为空")
	}
	bin := findInkscapeBinary()
	if bin == "" {
		return "", errors.New("未在本机检测到 Inkscape，请先安装 Inkscape 或切换回内置引擎")
	}

	tmpDir, err := os.MkdirTemp("", "gitdock-inkscape-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	inPath := filepath.Join(tmpDir, "input.svg")
	outPath := filepath.Join(tmpDir, "output.svg")
	if err := os.WriteFile(inPath, []byte(rawSvg), 0o600); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		bin,
		inPath,
		"--export-plain-svg",
		"--export-text-to-path",
		"--export-filename="+outPath,
		"--actions=select-all:all;object-to-path;object-stroke-to-path;export-do",
	)
	outBytes, runErr := cmd.CombinedOutput()
	data, readErr := os.ReadFile(outPath)
	if readErr != nil || len(data) == 0 {
		if runErr != nil {
			msg := strings.TrimSpace(string(outBytes))
			if msg == "" {
				msg = runErr.Error()
			}
			return "", errors.New("Inkscape 转换失败：" + msg)
		}
		return "", errors.New("Inkscape 未生成输出 SVG 文件")
	}
	return string(data), nil
}
