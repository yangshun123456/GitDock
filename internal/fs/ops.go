package fs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func joinRel(parentRelDir, name string) (string, error) {
	cleanName := strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	cleanName = strings.Trim(cleanName, "/")
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		return "", errors.New("名称不能为空或包含非法路径")
	}
	for _, seg := range strings.Split(cleanName, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return "", errors.New("名称包含非法路径段: " + seg)
		}
	}
	parent := strings.Trim(strings.TrimSpace(strings.ReplaceAll(parentRelDir, "\\", "/")), "/")
	if parent == "" || parent == "." {
		return cleanName, nil
	}
	return parent + "/" + cleanName, nil
}

// CreateFile creates a new empty file inside parentRelDir within repoPath without overwriting existing entries.
func CreateFile(repoPath, parentRelDir, name string) (string, error) {
	relPath, err := joinRel(parentRelDir, name)
	if err != nil {
		return "", err
	}
	_, target, err := resolveSafePath(repoPath, relPath, false)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(target); statErr == nil {
		return "", errors.New("目标文件或文件夹已存在: " + relPath)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return filepath.ToSlash(relPath), nil
}

// CreateDirectory creates a new directory inside parentRelDir within repoPath.
func CreateDirectory(repoPath, parentRelDir, name string) (string, error) {
	relPath, err := joinRel(parentRelDir, name)
	if err != nil {
		return "", err
	}
	_, target, err := resolveSafePath(repoPath, relPath, false)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(target); statErr == nil {
		return "", errors.New("目标文件夹或文件已存在: " + relPath)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	return filepath.ToSlash(relPath), nil
}

// RenameEntry renames an existing file or directory in place within its parent folder.
func RenameEntry(repoPath, oldRelPath, newName string) (string, error) {
	cleanOld := strings.Trim(strings.TrimSpace(strings.ReplaceAll(oldRelPath, "\\", "/")), "/")
	if cleanOld == "" || cleanOld == "." {
		return "", errors.New("禁止重命名仓库根目录")
	}
	cleanNewName := strings.TrimSpace(newName)
	if cleanNewName == "" || strings.ContainsAny(cleanNewName, `/\`) || cleanNewName == "." || cleanNewName == ".." || strings.EqualFold(cleanNewName, ".git") {
		return "", errors.New("请输入有效的新名称（不能包含斜杠）")
	}
	rootReal, oldTarget, err := resolveSafePath(repoPath, cleanOld, true)
	if err != nil {
		return "", err
	}
	if oldTarget == rootReal {
		return "", errors.New("禁止重命名仓库根目录")
	}
	parentRel := filepath.ToSlash(filepath.Dir(cleanOld))
	if parentRel == "." {
		parentRel = ""
	}
	newRel, err := joinRel(parentRel, cleanNewName)
	if err != nil {
		return "", err
	}
	if newRel == cleanOld {
		return cleanOld, nil
	}
	_, newTarget, err := resolveSafePath(repoPath, newRel, false)
	if err != nil {
		return "", err
	}
	// Allow case-only rename on case-insensitive filesystems, otherwise reject collision
	if !strings.EqualFold(oldTarget, newTarget) {
		if _, statErr := os.Stat(newTarget); statErr == nil {
			return "", errors.New("同名文件或文件夹已存在: " + cleanNewName)
		}
	}
	if err := os.Rename(oldTarget, newTarget); err != nil {
		return "", err
	}
	return filepath.ToSlash(newRel), nil
}

// DeleteEntry deletes a file or directory safely within repoPath.
func DeleteEntry(repoPath, relPath string) error {
	cleanRel := strings.Trim(strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/")), "/")
	if cleanRel == "" || cleanRel == "." {
		return errors.New("禁止删除仓库根目录")
	}
	rootReal, target, err := resolveSafePath(repoPath, cleanRel, true)
	if err != nil {
		return err
	}
	if target == rootReal {
		return errors.New("禁止删除仓库根目录")
	}
	return os.RemoveAll(target)
}

func uniqueDestPath(destDir, baseName string, isDir bool) string {
	candidate := filepath.Join(destDir, baseName)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := ""
	stem := baseName
	if !isDir {
		ext = filepath.Ext(baseName)
		stem = strings.TrimSuffix(baseName, ext)
	}
	for i := 1; i < 1000; i++ {
		suffix := "-copy"
		if i > 1 {
			suffix = fmt.Sprintf("-copy-%d", i)
		}
		next := filepath.Join(destDir, stem+suffix+ext)
		if _, err := os.Stat(next); os.IsNotExist(err) {
			return next
		}
	}
	return filepath.Join(destDir, stem+"-copy"+ext)
}

func copyFileContent(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyRecursive(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Resolve regular target safely for external/internal copy
		resolved, err := filepath.EvalSymlinks(src)
		if err != nil {
			return err
		}
		info, err = os.Stat(resolved)
		if err != nil {
			return err
		}
		src = resolved
	}
	if !info.IsDir() {
		return copyFileContent(src, dst, info.Mode())
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), ".git") {
			continue
		}
		if err := copyRecursive(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// CopyEntry copies a file or folder inside repoPath into destDirRelPath (auto-deduplicating names).
func CopyEntry(repoPath, srcRelPath, destDirRelPath string) (string, error) {
	rootReal, srcTarget, err := resolveSafePath(repoPath, srcRelPath, true)
	if err != nil {
		return "", err
	}
	if srcTarget == rootReal {
		return "", errors.New("不能复制整个仓库根目录")
	}
	_, destDir, err := resolveSafePath(repoPath, destDirRelPath, true)
	if err != nil {
		return "", err
	}
	destInfo, err := os.Stat(destDir)
	if err != nil || !destInfo.IsDir() {
		return "", errors.New("目标粘贴位置必须是文件夹")
	}
	srcInfo, err := os.Stat(srcTarget)
	if err != nil {
		return "", err
	}
	if srcInfo.IsDir() && isWithinRoot(srcTarget, destDir) {
		return "", errors.New("不能将文件夹复制到其自身或子目录中")
	}

	finalDest := uniqueDestPath(destDir, filepath.Base(srcTarget), srcInfo.IsDir())
	if err := copyRecursive(srcTarget, finalDest); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootReal, finalDest)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// MoveEntry moves a file or folder inside repoPath into destDirRelPath.
func MoveEntry(repoPath, srcRelPath, destDirRelPath string) (string, error) {
	rootReal, srcTarget, err := resolveSafePath(repoPath, srcRelPath, true)
	if err != nil {
		return "", err
	}
	if srcTarget == rootReal {
		return "", errors.New("不能移动仓库根目录")
	}
	_, destDir, err := resolveSafePath(repoPath, destDirRelPath, true)
	if err != nil {
		return "", err
	}
	destInfo, err := os.Stat(destDir)
	if err != nil || !destInfo.IsDir() {
		return "", errors.New("目标位置必须是文件夹")
	}
	srcInfo, err := os.Stat(srcTarget)
	if err != nil {
		return "", err
	}
	if srcInfo.IsDir() && isWithinRoot(srcTarget, destDir) {
		return "", errors.New("不能将文件夹移动到其自身或子目录中")
	}
	finalDest := filepath.Join(destDir, filepath.Base(srcTarget))
	if filepath.Clean(finalDest) == filepath.Clean(srcTarget) {
		rel, _ := filepath.Rel(rootReal, srcTarget)
		return filepath.ToSlash(rel), nil
	}
	if _, statErr := os.Stat(finalDest); statErr == nil {
		return "", errors.New("目标目录已存在同名项: " + filepath.Base(srcTarget))
	}
	if err := os.Rename(srcTarget, finalDest); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootReal, finalDest)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// ImportExternalPaths copies external files or directories from host absolute paths into destDirRelPath.
func ImportExternalPaths(repoPath, destDirRelPath string, absPaths []string) ([]string, error) {
	if len(absPaths) == 0 {
		return nil, errors.New("没有可导入的文件或文件夹")
	}
	rootReal, destDir, err := resolveSafePath(repoPath, destDirRelPath, true)
	if err != nil {
		return nil, err
	}
	destInfo, err := os.Stat(destDir)
	if err != nil || !destInfo.IsDir() {
		return nil, errors.New("目标导入位置必须是文件夹")
	}

	imported := make([]string, 0, len(absPaths))
	for _, raw := range absPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		cleanAbs := filepath.Clean(p)
		info, statErr := os.Stat(cleanAbs)
		if statErr != nil {
			continue
		}
		if strings.EqualFold(filepath.Base(cleanAbs), ".git") {
			continue
		}
		realSrc, err := filepath.EvalSymlinks(cleanAbs)
		if err != nil {
			realSrc = cleanAbs
		}
		if info.IsDir() && isWithinRoot(realSrc, destDir) {
			return imported, errors.New("不能将包含当前目标的父目录复制到自身内部: " + filepath.Base(cleanAbs))
		}
		finalDest := uniqueDestPath(destDir, filepath.Base(cleanAbs), info.IsDir())
		if err := copyRecursive(realSrc, finalDest); err != nil {
			return imported, err
		}
		if rel, relErr := filepath.Rel(rootReal, finalDest); relErr == nil {
			imported = append(imported, filepath.ToSlash(rel))
		}
	}
	if len(imported) == 0 {
		return nil, errors.New("未找到可复制的有效文件")
	}
	return imported, nil
}

// parseClipboardPathLines parses newline-separated file:// URIs or absolute host paths.
// It returns paths only if every non-empty line resolves to an existing file or directory on disk.
func parseClipboardPathLines(raw string) []string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	seen := make(map[string]struct{})
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
		if s == "" {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(s), "file://") {
			u, err := url.Parse(s)
			if err != nil || !strings.EqualFold(u.Scheme, "file") {
				return nil
			}
			p := u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			s = filepath.FromSlash(p)
		}
		clean := filepath.Clean(s)
		if !filepath.IsAbs(clean) {
			return nil
		}
		if _, err := os.Stat(clean); err != nil {
			return nil
		}
		if _, dup := seen[clean]; !dup {
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type darwinClipboardPayload struct {
	Paths []string `json:"paths"`
	Text  string   `json:"text"`
}

// GetSystemClipboardChangeCount returns a lightweight signature that changes whenever the OS clipboard updates.
func GetSystemClipboardChangeCount() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command(
			"osascript",
			"-l", "JavaScript",
			"-e", `ObjC.import("AppKit"); String($.NSPasteboard.generalPasteboard.changeCount);`,
		).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	case "windows":
		paths, err := GetSystemClipboardFiles()
		if err != nil || len(paths) == 0 {
			return ""
		}
		return strings.Join(paths, "\n")
	default:
		return ""
	}
}

// GetSystemClipboardFiles reads file/folder paths copied in macOS Finder or Windows Explorer
// (with fallbacks for NSFilenamesPboardType, raw public.file-url items, and copied absolute path lines).
func GetSystemClipboardFiles() ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		script := `ObjC.import("AppKit");
var pb = $.NSPasteboard.generalPasteboard;
var out = [];
var seen = {};
function addPath(p) {
  if (!p || typeof p !== "string") return;
  if (!seen[p]) { seen[p] = true; out.push(p); }
}
var urls = pb.readObjectsForClassesOptions($([$.NSURL]), $({NSPasteboardURLReadingFileURLsOnlyKey: true}));
if (urls && urls.count > 0) {
  for (var i = 0; i < urls.count; i++) {
    var u = urls.objectAtIndex(i);
    if (u && u.fileURL) {
      var resolved = u.filePathURL || u;
      addPath(ObjC.unwrap(resolved.path));
    }
  }
}
if (out.length === 0) {
  var names = pb.propertyListForType($.NSFilenamesPboardType);
  if (names && names.count > 0) {
    for (var j = 0; j < names.count; j++) {
      addPath(ObjC.unwrap(names.objectAtIndex(j)));
    }
  }
}
if (out.length === 0) {
  var items = pb.pasteboardItems;
  if (items && items.count > 0) {
    for (var k = 0; k < items.count; k++) {
      var s = items.objectAtIndex(k).stringForType($("public.file-url"));
      if (s) {
        var fu = $.NSURL.URLWithString(s);
        if (fu && fu.fileURL) {
          var rf = fu.filePathURL || fu;
          addPath(ObjC.unwrap(rf.path));
        }
      }
    }
  }
}
var text = "";
if (out.length === 0) {
  var strObj = pb.stringForType($.NSPasteboardTypeString);
  if (strObj) {
    text = ObjC.unwrap(strObj);
  }
}
JSON.stringify({ paths: out, text: text });`
		out, err := exec.Command("osascript", "-l", "JavaScript", "-e", script).Output()
		if err != nil {
			return []string{}, nil
		}
		var payload darwinClipboardPayload
		if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &payload); jsonErr != nil {
			return []string{}, nil
		}
		if len(payload.Paths) > 0 {
			return payload.Paths, nil
		}
		if fallback := parseClipboardPathLines(payload.Text); len(fallback) > 0 {
			return fallback, nil
		}
		return []string{}, nil

	case "windows":
		out, err := exec.Command(
			"powershell",
			"-NoProfile",
			"-NonInteractive",
			"-Command",
			"Get-Clipboard -Format FileDropList | ForEach-Object { $_.FullName }",
		).Output()
		if err == nil {
			var paths []string
			for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
				if t := strings.TrimSpace(line); t != "" {
					paths = append(paths, t)
				}
			}
			if len(paths) > 0 {
				return paths, nil
			}
		}
		rawOut, rawErr := exec.Command(
			"powershell",
			"-NoProfile",
			"-NonInteractive",
			"-Command",
			"Get-Clipboard -Raw",
		).Output()
		if rawErr == nil {
			if fallback := parseClipboardPathLines(string(rawOut)); len(fallback) > 0 {
				return fallback, nil
			}
		}
		return []string{}, nil

	default:
		return []string{}, nil
	}
}

// PasteSystemFilesToDir pastes files copied in the OS file manager into destDirRelPath inside repoPath.
func PasteSystemFilesToDir(repoPath, destDirRelPath string) ([]string, error) {
	paths, err := GetSystemClipboardFiles()
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("系统剪贴板中没有文件（请先在访达/资源管理器中复制文件，或在左侧树中右键复制）")
	}
	return ImportExternalPaths(repoPath, destDirRelPath, paths)
}

// RevealInFileManager opens the OS file manager highlighting the specified entry inside repoPath.
func RevealInFileManager(repoPath, relPath string) error {
	_, target, err := resolveSafePath(repoPath, relPath, true)
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", target).Start()
	case "windows":
		return exec.Command("explorer", "/select,"+target).Start()
	default:
		dir := target
		if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() {
			dir = filepath.Dir(target)
		}
		return exec.Command("xdg-open", dir).Start()
	}
}

// ReadExternalFile reads an arbitrary host file (outside the current repo) for read-only preview.
func ReadExternalFile(absPath string) (TextFileContent, error) {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || !filepath.IsAbs(clean) {
		return TextFileContent{}, errors.New("外部预览路径必须为有效的绝对路径")
	}
	return readFileContentAt(clean, filepath.ToSlash(clean))
}
