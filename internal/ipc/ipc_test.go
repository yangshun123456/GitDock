package ipc

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseOpenFileArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantOK   bool
		wantFile string
		wantLine int
		wantCol  int
	}{
		{
			name:   "empty",
			args:   nil,
			wantOK: false,
		},
		{
			name:   "macOS psn launch flag ignored",
			args:   []string{"-psn_0_123456"},
			wantOK: false,
		},
		{
			name:     "file:line:col",
			args:     []string{"/Users/dev/app/src/App.vue:42:10"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 42,
			wantCol:  10,
		},
		{
			name:     "file:line only",
			args:     []string{"/Users/dev/app/src/App.vue:18"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 18,
			wantCol:  1,
		},
		{
			name:     "vscode --goto flag",
			args:     []string{"--goto", "/Users/dev/app/src/App.vue:7:3"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 7,
			wantCol:  3,
		},
		{
			name:     "positional file line col",
			args:     []string{"/Users/dev/app/src/App.vue", "25", "9"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 25,
			wantCol:  9,
		},
		{
			name:     "webstorm --line --column flags",
			args:     []string{"--line", "15", "--column", "6", "/Users/dev/app/src/App.vue"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 15,
			wantCol:  6,
		},
		{
			name:     "plus line syntax",
			args:     []string{"+33:4", "/Users/dev/app/src/App.vue"},
			wantOK:   true,
			wantFile: "/Users/dev/app/src/App.vue",
			wantLine: 33,
			wantCol:  4,
		},
		{
			name:     "windows path with drive letter and line:col",
			args:     []string{`C:\work\app\App.vue:12:5`},
			wantOK:   true,
			wantFile: `C:\work\app\App.vue`,
			wantLine: 12,
			wantCol:  5,
		},
		{
			name:     "gitdock url scheme",
			args:     []string{"gitdock://open?file=%2FUsers%2Fdev%2FApp.vue&line=99&column=8"},
			wantOK:   true,
			wantFile: "/Users/dev/App.vue",
			wantLine: 99,
			wantCol:  8,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, ok := ParseOpenFileArgs(tc.args)
			if ok != tc.wantOK {
				t.Fatalf("ParseOpenFileArgs(%v) ok=%v, want %v (req=%+v)", tc.args, ok, tc.wantOK, req)
			}
			if !tc.wantOK {
				return
			}
			if req.FilePath != tc.wantFile || req.Line != tc.wantLine || req.Col != tc.wantCol {
				t.Fatalf("got %+v, want file=%q line=%d col=%d", req, tc.wantFile, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestIPCServerRoundTrip(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "gitdock-test.sock")
	received := make(chan OpenFileRequest, 1)

	srv, err := StartServerAt(sockPath, func(req OpenFileRequest) {
		received <- req
	})
	if err != nil {
		t.Fatalf("StartServerAt failed: %v", err)
	}
	defer srv.Close()

	want := OpenFileRequest{
		FilePath: "/Users/dev/proj/src/Home.vue",
		Line:     58,
		Col:      12,
	}
	if err := SendOpenFileTo(sockPath, want); err != nil {
		t.Fatalf("SendOpenFileTo failed: %v", err)
	}

	select {
	case got := <-received:
		if got != want {
			t.Fatalf("received %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for IPC open-file request")
	}
}
