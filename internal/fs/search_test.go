package fs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSearchProjectText(t *testing.T) {
	root := t.TempDir()

	writeFile := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeFile("src/App.vue", []byte("<template>\n  <div>你好 HelloWorld</div>\n</template>\n"))
	writeFile("apps/mobile/main.ts", []byte("const greeting = 'helloWorld'\nconst second = 'HELLOWORLD'\n"))
	writeFile("node_modules/pkg/index.js", []byte("export const helloWorld = 1\n"))
	writeFile(".git/config", []byte("helloWorld = true\n"))
	writeFile("assets/bin.dat", []byte{0x00, 0x01, 'h', 'e', 'l', 'l', 'o', 'W', 'o', 'r', 'l', 'd'})

	// 1. Case-insensitive plain search skips ignored dirs & binary files and reports UTF-8 rune columns
	res, err := SearchProjectText(root, "helloworld", false, false, "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Truncated {
		t.Fatalf("expected Truncated=false")
	}
	if res.FileCount != 2 {
		t.Fatalf("expected FileCount=2, got %d", res.FileCount)
	}
	if len(res.Matches) != 3 {
		t.Fatalf("expected 3 matches, got %d: %+v", len(res.Matches), res.Matches)
	}
	// Sorted by RelPath: apps/mobile/main.ts first, then src/App.vue
	if res.Matches[0].RelPath != "apps/mobile/main.ts" || res.Matches[0].Line != 1 || res.Matches[0].Col != 19 || res.Matches[0].EndCol != 29 {
		t.Fatalf("unexpected match[0]: %+v", res.Matches[0])
	}
	// "  <div>你好 HelloWorld</div>" -> 1-based UTF-8 rune col of 'H' is 11, endCol is 21
	if res.Matches[2].RelPath != "src/App.vue" || res.Matches[2].Line != 2 || res.Matches[2].Col != 11 || res.Matches[2].EndCol != 21 {
		t.Fatalf("unexpected match[2]: %+v", res.Matches[2])
	}

	// 2. Case-sensitive search
	csRes, err := SearchProjectText(root, "HelloWorld", true, false, "", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(csRes.Matches) != 1 || csRes.Matches[0].RelPath != "src/App.vue" {
		t.Fatalf("expected 1 case-sensitive match in src/App.vue, got %+v", csRes.Matches)
	}

	// 3. File glob & path substring filter
	globRes, err := SearchProjectText(root, "helloworld", false, false, "*.vue", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(globRes.Matches) != 1 || globRes.Matches[0].RelPath != "src/App.vue" {
		t.Fatalf("expected 1 match for *.vue, got %+v", globRes.Matches)
	}
	dirRes, err := SearchProjectText(root, "helloworld", false, false, "apps/mobile", 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(dirRes.Matches) != 2 {
		t.Fatalf("expected 2 matches for apps/mobile, got %+v", dirRes.Matches)
	}

	// 4. Regex search & invalid regex error
	reRes, err := SearchProjectText(root, `const\s+\w+\s*=\s*'hello`, false, true, "", 100)
	if err != nil {
		t.Fatalf("unexpected regex error: %v", err)
	}
	if len(reRes.Matches) != 2 {
		t.Fatalf("expected 2 regex matches, got %+v", reRes.Matches)
	}
	if _, err := SearchProjectText(root, "[invalid(", false, true, "", 100); err == nil {
		t.Fatalf("expected error for invalid regex")
	}

	// 5. Truncation when maxResults is small
	truncRes, err := SearchProjectText(root, "helloworld", false, false, "", 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !truncRes.Truncated || len(truncRes.Matches) != 2 {
		t.Fatalf("expected truncated to 2 matches, got truncated=%v len=%d", truncRes.Truncated, len(truncRes.Matches))
	}
}
