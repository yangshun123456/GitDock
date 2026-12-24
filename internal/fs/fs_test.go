package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestListDirectory_IgnoresHeavyDirsAndSortsDirsFirst(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{".git", "node_modules", "dist", "src"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".env"), []byte("KEY=1"), 0o644)

	entries, err := ListDirectory(root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Name != "src" || entries[1].Name != "README.md" {
		t.Fatalf("expected [dir:src, file:README.md], got %+v", entries)
	}

	withHidden, err := ListDirectory(root, "", true)
	if err != nil {
		t.Fatal(err)
	}
	var hasEnv, hasGit bool
	for _, e := range withHidden {
		if e.Name == ".env" {
			hasEnv = true
		}
		if e.Name == ".git" || e.Name == "node_modules" {
			hasGit = true
		}
	}
	if !hasEnv || hasGit {
		t.Fatalf("expected .env shown and .git/node_modules still ignored, got %+v", withHidden)
	}
}

func TestReadWriteTextFile_RejectsTraversalAndSymlinkEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	outside := filepath.Join(parent, "secret.txt")
	_ = os.MkdirAll(root, 0o755)
	_ = os.WriteFile(outside, []byte("secret"), 0o644)
	_ = os.Symlink(outside, filepath.Join(root, "leak.txt"))

	if _, err := ReadTextFile(root, "../secret.txt"); err == nil {
		t.Fatalf("expected traversal error for ../secret.txt")
	}
	if _, err := ReadTextFile(root, "leak.txt"); err == nil {
		t.Fatalf("expected symlink escape error for leak.txt")
	}
	if err := WriteTextFile(root, "../pwn.txt", "x"); err == nil {
		t.Fatalf("expected traversal error on write")
	}
	if err := WriteTextFile(root, "leak.txt", "x"); err == nil {
		t.Fatalf("expected symlink escape error on write")
	}
}

func TestWriteTextFile_RejectsNestedMissingDirInsideSymlinkAndCaseVariantDotGit(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	outsideDir := filepath.Join(parent, "outside")
	_ = os.MkdirAll(root, 0o755)
	_ = os.MkdirAll(outsideDir, 0o755)
	_ = os.Symlink(outsideDir, filepath.Join(root, "sym"))

	if err := WriteTextFile(root, "sym/newdir/pwn.txt", "evil"); err == nil {
		t.Fatalf("expected error writing through symlinked ancestor with missing subdir")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "newdir")); !os.IsNotExist(err) {
		t.Fatalf("outside directory must not be created through symlink")
	}

	if err := WriteTextFile(root, ".GIT/config", "evil"); err == nil {
		t.Fatalf("expected error writing .GIT/config")
	}
	if err := WriteTextFile(root, "sub/.Git/hooks/post-checkout", "evil"); err == nil {
		t.Fatalf("expected error writing nested .Git directory")
	}
}

func TestReadTextFile_GuardsBinaryAndOver2MB(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "bin.dat"), []byte{'a', 'b', 0x00, 'c'}, 0o644)
	_ = os.WriteFile(filepath.Join(root, "big.txt"), []byte(strings.Repeat("x", MaxEditableBytes+10)), 0o644)

	binRes, err := ReadTextFile(root, "bin.dat")
	if err != nil || !binRes.IsBinary || binRes.Content != "" {
		t.Fatalf("expected IsBinary=true with empty content, got %+v (err=%v)", binRes, err)
	}

	bigRes, err := ReadTextFile(root, "big.txt")
	if err != nil || !bigRes.TooLarge || bigRes.Content != "" {
		t.Fatalf("expected TooLarge=true with empty content, got %+v (err=%v)", bigRes, err)
	}
}

func TestWriteTextFile_RoundTripChineseContent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "中文 仓库")
	_ = os.MkdirAll(filepath.Join(root, "src"), 0o755)
	rel := "src/说明 文档.md"
	want := "# 标题\n你好 GitDock\n"

	if err := WriteTextFile(root, rel, want); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	got, err := ReadTextFile(root, rel)
	if err != nil || got.Content != want {
		t.Fatalf("expected %q, got %+v (err=%v)", want, got, err)
	}
}

func TestReadTextFile_ImageAndSVGPreview(t *testing.T) {
	root := t.TempDir()
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00}
	svgText := `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="10"/></svg>`

	if err := os.WriteFile(filepath.Join(root, "logo.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "icon.svg"), []byte(svgText), 0o644); err != nil {
		t.Fatal(err)
	}

	pngRes, err := ReadTextFile(root, "logo.png")
	if err != nil || !pngRes.IsImage || pngRes.MimeType != "image/png" || !strings.HasPrefix(pngRes.DataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected PNG preview result: %+v err=%v", pngRes, err)
	}

	svgRes, err := ReadTextFile(root, "icon.svg")
	if err != nil || !svgRes.IsImage || svgRes.IsBinary || svgRes.MimeType != "image/svg+xml" || svgRes.Content != svgText || !strings.HasPrefix(svgRes.DataURL, "data:image/svg+xml;base64,") {
		t.Fatalf("unexpected SVG preview result: %+v err=%v", svgRes, err)
	}
}

func TestListDirectory_MarksGitIgnoredEntries(t *testing.T) {
	root := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Tester", "-c", "user.email=tester@example.com"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "front")
	if err := os.MkdirAll(filepath.Join(sub, "dist-standalone"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("dist-standalone/\n*.log\n!/.env\nforce-tracked.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"front/dist-standalone/bundle.js",
		"front/debug.log",
		"front/cache.tmp",
		"front/.env",
		"front/force-tracked.log",
		"front/index.ts",
	} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".gitignore", "front/.gitignore", "front/.env", "front/index.ts")
	runGit("add", "-f", "front/force-tracked.log")
	runGit("commit", "-m", "init")

	entries, err := ListDirectory(root, "front", true)
	if err != nil {
		t.Fatalf("ListDirectory(front) failed: %v", err)
	}
	ignoredByName := make(map[string]bool, len(entries))
	for _, e := range entries {
		ignoredByName[e.Name] = e.IsIgnored
	}
	if !ignoredByName["dist-standalone"] {
		t.Fatalf("expected dist-standalone dir to be marked IsIgnored=true, got %+v", ignoredByName)
	}
	if !ignoredByName["debug.log"] || !ignoredByName["cache.tmp"] {
		t.Fatalf("expected debug.log and cache.tmp to be marked IsIgnored=true, got %+v", ignoredByName)
	}
	if ignoredByName[".env"] || ignoredByName["index.ts"] || ignoredByName["force-tracked.log"] {
		t.Fatalf("expected .env, index.ts, and force-tracked.log to have IsIgnored=false, got %+v", ignoredByName)
	}

	nested, err := ListDirectory(root, "front/dist-standalone", true)
	if err != nil {
		t.Fatalf("ListDirectory(front/dist-standalone) failed: %v", err)
	}
	if len(nested) != 1 || !nested[0].IsIgnored {
		t.Fatalf("expected bundle.js inside ignored dir to be marked IsIgnored=true, got %+v", nested)
	}
}
