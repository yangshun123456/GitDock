package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestManager_CreateWriteOutputResizeAndClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "term space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu     sync.Mutex
		output strings.Builder
		exited = make(chan ExitEvent, 2)
	)

	mgr := NewManager(func(ev OutputEvent) {
		mu.Lock()
		output.WriteString(ev.Data)
		mu.Unlock()
	}, func(ev ExitEvent) {
		exited <- ev
	})
	defer mgr.CloseAll()

	shells := mgr.AvailableShells()
	if len(shells) == 0 {
		t.Fatalf("expected at least one shell option")
	}

	sess, err := mgr.Create(dir, shells[0].ID, 80, 24)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if sess.SessionID == "" || sess.RepoPath != dir {
		t.Fatalf("unexpected session info: %+v", sess)
	}

	if err := mgr.Resize(sess.SessionID, 100, 30); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if err := mgr.Write(sess.SessionID, "echo __GITDOCK_OK__\n"); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		mu.Lock()
		if strings.Contains(output.String(), "__GITDOCK_OK__") {
			found = true
			mu.Unlock()
			break
		}
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		mu.Lock()
		t.Fatalf("did not receive expected output, got:\n%s", output.String())
		mu.Unlock()
	}

	if err := mgr.Close(sess.SessionID); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	select {
	case ev := <-exited:
		if ev.SessionID != sess.SessionID {
			t.Fatalf("unexpected exited session %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for terminal exit event")
	}
}

func TestManager_MultiRepoIsolationAndCloseAll(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "repoA")
	dirB := filepath.Join(t.TempDir(), "repoB")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)

	mgr := NewManager(func(OutputEvent) {}, func(ExitEvent) {})
	defer mgr.CloseAll()

	sA, err := mgr.Create(dirA, "", 80, 24)
	if err != nil {
		t.Fatalf("Create A failed: %v", err)
	}
	sB, err := mgr.Create(dirB, "", 80, 24)
	if err != nil {
		t.Fatalf("Create B failed: %v", err)
	}

	if err := mgr.CloseRepo(dirA); err != nil {
		t.Fatalf("CloseRepo A failed: %v", err)
	}
	if err := mgr.Write(sA.SessionID, "echo no\n"); err == nil {
		t.Fatalf("expected closed session A write to fail")
	}
	if err := mgr.Write(sB.SessionID, "echo still_alive\n"); err != nil {
		t.Fatalf("expected session B to remain alive, got %v", err)
	}

	mgr.CloseAll()
	if err := mgr.Write(sB.SessionID, "echo no\n"); err == nil {
		t.Fatalf("expected session B closed after CloseAll")
	}
}

func TestManager_CreateInDirCustomTitle(t *testing.T) {
	repoDir := t.TempDir()
	subDir := filepath.Join(repoDir, "apps", "web")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu     sync.Mutex
		output strings.Builder
	)
	mgr := NewManager(func(ev OutputEvent) {
		mu.Lock()
		output.WriteString(ev.Data)
		mu.Unlock()
	}, func(ExitEvent) {})
	defer mgr.CloseAll()

	sess, err := mgr.CreateInDir(repoDir, "apps/web", "dev", "", 80, 24)
	if err != nil {
		t.Fatalf("CreateInDir failed: %v", err)
	}
	if sess.RepoPath != repoDir {
		t.Fatalf("expected RepoPath=%s, got %s", repoDir, sess.RepoPath)
	}
	if sess.Title != "dev" {
		t.Fatalf("expected Title=dev, got %s", sess.Title)
	}

	if err := mgr.Write(sess.SessionID, "pwd\n"); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		mu.Lock()
		if strings.Contains(output.String(), "apps/web") {
			found = true
			mu.Unlock()
			break
		}
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		mu.Lock()
		t.Fatalf("expected pwd to contain apps/web, got:\n%s", output.String())
		mu.Unlock()
	}
}
