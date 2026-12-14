package fs

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestResolveImportPath(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "holdem.js", "import { bestHand } from './holdem-core.js';\n")
	writeTestFile(t, repo, "holdem-core.js", "export function bestHand() {}\n")
	writeTestFile(t, repo, "src/app.ts", "import { helper } from './utils';\n")
	writeTestFile(t, repo, "src/utils.ts", "export const helper = () => 1;\n")
	writeTestFile(t, repo, "src/components/index.ts", "export const Btn = {};\n")
	writeTestFile(t, repo, "tsconfig.json", `{
  // JSONC comment should be tolerated
  "compilerOptions": {
    "baseUrl": ".",
    "paths": {
      "@/*": ["src/*"]
    }
  }
}`)

	cases := []struct {
		name      string
		from      string
		specifier string
		want      string
	}{
		{"direct relative", "holdem.js", "./holdem-core.js", "holdem-core.js"},
		{"extensionless ts", "src/app.ts", "./utils", "src/utils.ts"},
		{"directory index", "src/app.ts", "./components", "src/components/index.ts"},
		{"tsconfig alias", "src/components/index.ts", "@/utils", "src/utils.ts"},
		{"missing file", "src/app.ts", "./does-not-exist", ""},
		{"traversal blocked", "src/app.ts", "../../../../etc/passwd", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveImportPath(repo, tc.from, tc.specifier)
			if tc.name == "traversal blocked" {
				if got != "" {
					t.Fatalf("expected empty resolved path for traversal, got %q (err=%v)", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolveImportPath(%q, %q) = %q, want %q", tc.from, tc.specifier, got, tc.want)
			}
		})
	}
}

func TestListImportPathCandidates(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "src/app.ts", "")
	writeTestFile(t, repo, "src/utils.ts", "")
	writeTestFile(t, repo, "src/components/Button.vue", "")
	writeTestFile(t, repo, "src/node_modules/pkg/index.js", "")
	writeTestFile(t, repo, "src/.git/HEAD", "")

	cands, err := ListImportPathCandidates(repo, "src/app.ts", "./")
	if err != nil {
		t.Fatalf("ListImportPathCandidates error: %v", err)
	}
	foundUtils := false
	foundComponents := false
	for _, c := range cands {
		if c.Label == "node_modules" || c.Label == ".git" {
			t.Fatalf("ignored dir leaked into candidates: %+v", c)
		}
		if c.RelPath == "src/utils.ts" {
			foundUtils = true
		}
		if c.RelPath == "src/components" && c.IsDir {
			foundComponents = true
		}
	}
	if !foundUtils || !foundComponents {
		t.Fatalf("expected utils.ts and components dir in candidates, got %+v", cands)
	}
}

func TestExtractFileExports(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "core.ts", `const helper = () => 1
export function bestHand(cards: string[]) {
  return cards
}
export const MAX_PLAYERS = 6
export { helper, helper as calcHelper }
export default class Deck {}
`)
	writeTestFile(t, repo, "Comp.vue", `<template>
  <div>
    <span>hello</span>
  </div>
</template>
<script setup lang="ts">
export interface Props {
  title: string
}
export const VERSION = '1.0'
</script>
`)
	writeTestFile(t, repo, "svc.go", `package svc

type Config struct {
	Name string
}

func ExportedFn(a int) string {
	return ""
}

func unexportedFn() {}
`)

	tsExports, err := ExtractFileExports(repo, "core.ts")
	if err != nil {
		t.Fatalf("ExtractFileExports(core.ts): %v", err)
	}
	byName := map[string]ExportedSymbol{}
	for _, e := range tsExports {
		byName[e.Name] = e
	}
	if byName["bestHand"].Line != 2 {
		t.Fatalf("expected bestHand at line 2, got %+v", byName["bestHand"])
	}
	if byName["MAX_PLAYERS"].Line != 5 {
		t.Fatalf("expected MAX_PLAYERS at line 5, got %+v", byName["MAX_PLAYERS"])
	}
	if byName["calcHelper"].Line != 6 {
		t.Fatalf("expected calcHelper at line 6, got %+v", byName["calcHelper"])
	}
	if byName["Deck"].Line != 7 {
		t.Fatalf("expected Deck at line 7, got %+v", byName["Deck"])
	}

	vueExports, err := ExtractFileExports(repo, "Comp.vue")
	if err != nil {
		t.Fatalf("ExtractFileExports(Comp.vue): %v", err)
	}
	vueByName := map[string]ExportedSymbol{}
	for _, e := range vueExports {
		vueByName[e.Name] = e
	}
	if vueByName["Props"].Line != 7 {
		t.Fatalf("expected Vue Props at real file line 7, got %+v", vueByName["Props"])
	}
	if vueByName["VERSION"].Line != 10 {
		t.Fatalf("expected Vue VERSION at real file line 10, got %+v", vueByName["VERSION"])
	}

	goExports, err := ExtractFileExports(repo, "svc.go")
	if err != nil {
		t.Fatalf("ExtractFileExports(svc.go): %v", err)
	}
	goByName := map[string]ExportedSymbol{}
	for _, e := range goExports {
		goByName[e.Name] = e
	}
	if goByName["Config"].Line != 3 || goByName["ExportedFn"].Line != 7 {
		t.Fatalf("unexpected Go exports: %+v", goExports)
	}
	if _, leaked := goByName["unexportedFn"]; leaked {
		t.Fatalf("unexported Go function should not be listed as export")
	}
}

func TestSearchCodeSymbols(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "holdem-core.js", `export function bestHand(cards) {
  return cards[0]
}
`)
	writeTestFile(t, repo, "holdem.js", `import { bestHand } from './holdem-core.js'

const winner = () => {
  return bestHand(['As', 'Ks'])
}
`)
	writeTestFile(t, repo, "node_modules/pkg/index.js", `export function bestHand() { return 0 }
bestHand()
`)

	res, err := SearchCodeSymbols(repo, "bestHand", "holdem.js")
	if err != nil {
		t.Fatalf("SearchCodeSymbols error: %v", err)
	}
	if len(res.Definitions) != 1 || res.Definitions[0].RelPath != "holdem-core.js" || res.Definitions[0].Line != 1 {
		t.Fatalf("unexpected definitions: %+v", res.Definitions)
	}
	foundCall := false
	for _, ref := range res.References {
		if ref.RelPath == "node_modules/pkg/index.js" {
			t.Fatalf("node_modules should be ignored")
		}
		if ref.RelPath == "holdem.js" && ref.Line == 4 {
			foundCall = true
		}
	}
	if !foundCall {
		t.Fatalf("expected call reference in holdem.js:4, got %+v", res.References)
	}
}
