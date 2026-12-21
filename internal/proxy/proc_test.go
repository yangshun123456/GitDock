package proxy

import (
	"testing"
)

func TestNormalizeAppNameFromPath(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/120/Helpers/Google Chrome Helper (Renderer).app/Contents/MacOS/Google Chrome Helper (Renderer)", "Google Chrome"},
		{"/Applications/WeChat.app/Contents/MacOS/WeChat", "WeChat"},
		{"/Applications/Apifox.app/Contents/MacOS/Apifox", "Apifox"},
		{"/usr/bin/curl", "curl"},
		{"/opt/homebrew/bin/node", "node"},
		{`C:\Program Files\Google\Chrome\Application\chrome.exe`, "Google Chrome"},
		{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, "Microsoft Edge"},
	}
	for _, tc := range cases {
		got, _ := NormalizeAppNameFromPath(tc.path)
		if got != tc.want {
			t.Fatalf("NormalizeAppNameFromPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestAppMatchesSelection(t *testing.T) {
	if !AppMatchesSelection("Google Chrome", nil) {
		t.Fatalf("empty selection should match all")
	}
	if !AppMatchesSelection("Google Chrome", []string{"chrome", "WeChat"}) {
		t.Fatalf("expected Google Chrome to match chrome")
	}
	if AppMatchesSelection("Safari", []string{"Google Chrome", "WeChat"}) {
		t.Fatalf("Safari should not match Chrome/WeChat")
	}
}

func TestListRunningAppsNonEmpty(t *testing.T) {
	apps := ListRunningApps()
	if len(apps) == 0 {
		t.Fatalf("expected non-empty running apps list")
	}
}
